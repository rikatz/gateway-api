/*
Copyright 2022 The Kubernetes Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package kubernetes

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
	xv1alpha1 "sigs.k8s.io/gateway-api/apisx/v1alpha1"
	"sigs.k8s.io/gateway-api/conformance/utils/config"
)

// -----------------------------------------------------------------------------
// Test - Public Functions
// -----------------------------------------------------------------------------

func TestNewGatewayRef(t *testing.T) {
	tests := []struct {
		name          string
		nsn           types.NamespacedName
		listenerNames []string
	}{
		{
			name: "verifying the contents of a GatewayRef with no provided listeners",
			nsn:  types.NamespacedName{Namespace: corev1.NamespaceDefault, Name: "fake-gateway"},
		},
		{
			name:          "verifying the contents of a GatewayRef listeners with one listener provided",
			nsn:           types.NamespacedName{Namespace: corev1.NamespaceDefault, Name: "fake-gateway"},
			listenerNames: []string{"fake-listener-1"},
		},
		{
			name: "verifying the contents of a GatewayRef listeners with multiple listeners provided",
			nsn:  types.NamespacedName{Namespace: corev1.NamespaceDefault, Name: "fake-gateway"},
			listenerNames: []string{
				"fake-listener-1",
				"fake-listener-2",
				"fake-listener-3",
			},
		},
	}

	for i := range tests {
		test := tests[i]
		t.Run(test.name, func(t *testing.T) {
			ref := NewGatewayRef(test.nsn, test.listenerNames...)
			require.IsType(t, GatewayRef{}, ref)
			if test.listenerNames == nil {
				require.Len(t, ref.listenerNames, 1)
				assert.Empty(t, string(*ref.listenerNames[0]))
			} else {
				require.Len(t, ref.listenerNames, len(test.listenerNames))
				for i := 0; i < len(ref.listenerNames); i++ {
					assert.Equal(t, test.listenerNames[i], string(*ref.listenerNames[i]))
				}
			}
			assert.Equal(t, test.nsn, ref.NamespacedName)
		})
	}
}

func TestVerifyConditionsMatchGeneration(t *testing.T) {
	tests := []struct {
		name       string
		obj        metav1.Object
		conditions []metav1.Condition
		expected   error
	}{
		{},
		{
			name: "if no conditions are provided this technically passes verification",
		},
		{
			name: "conditions where all match the generation pass verification",
			obj:  &gatewayv1.Gateway{Name: "fake-gateway", Generation: 20},
			conditions: []metav1.Condition{
				{Type: "FakeCondition1", ObservedGeneration: 20},
				{Type: "FakeCondition2", ObservedGeneration: 20},
				{Type: "FakeCondition3", ObservedGeneration: 20},
			},
		},
		{
			name: "a StaleConditionType condition is exempt from the generation check",
			obj:  &gatewayv1.Gateway{Name: "fake-gateway", Generation: 20},
			conditions: []metav1.Condition{
				{Type: "FakeCondition1", ObservedGeneration: 20},
				{Type: StaleConditionType, ObservedGeneration: 3},
			},
		},
		{
			name: "the StaleConditionType exemption does not extend to other conditions",
			obj:  &gatewayv1.Gateway{Name: "fake-gateway", Generation: 20},
			conditions: []metav1.Condition{
				{Type: "FakeCondition1", ObservedGeneration: 19},
				{Type: StaleConditionType, ObservedGeneration: 3},
			},
			expected: fmt.Errorf("expected observedGeneration to be updated to 20 for all conditions, only 1/2 were updated. stale conditions are: FakeCondition1 (generation 19)"),
		},
		{
			name: "conditions where one does not match the generation fail verification",
			obj:  &gatewayv1.Gateway{Name: "fake-gateway", Generation: 20},
			conditions: []metav1.Condition{
				{Type: "FakeCondition1", ObservedGeneration: 20},
				{Type: "FakeCondition2", ObservedGeneration: 19},
				{Type: "FakeCondition3", ObservedGeneration: 20},
			},
			expected: fmt.Errorf("expected observedGeneration to be updated to 20 for all conditions, only 2/3 were updated. stale conditions are: FakeCondition2 (generation 19)"),
		},
		{
			name: "conditions where most do not match the generation fail verification",
			obj:  &gatewayv1.Gateway{Name: "fake-gateway", Generation: 20},
			conditions: []metav1.Condition{
				{Type: "FakeCondition1", ObservedGeneration: 18},
				{Type: "FakeCondition2", ObservedGeneration: 18},
				{Type: "FakeCondition3", ObservedGeneration: 14},
				{Type: "FakeCondition4", ObservedGeneration: 20},
				{Type: "FakeCondition5", ObservedGeneration: 16},
				{Type: "FakeCondition6", ObservedGeneration: 15},
			},
			expected: fmt.Errorf("expected observedGeneration to be updated to 20 for all conditions, only 1/6 were updated. stale conditions are: FakeCondition1 (generation 18), FakeCondition2 (generation 18), FakeCondition3 (generation 14), FakeCondition5 (generation 16), FakeCondition6 (generation 15)"),
		},
	}

	for i := range tests {
		test := tests[i]
		t.Run(test.name, func(t *testing.T) {
			err := ConditionsHaveLatestObservedGeneration(test.obj, test.conditions)
			assert.Equal(t, test.expected, err)
		})
	}
}

func TestHTTPRouteMustBeAcceptedAndResolved(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, InstallGatewayV1(scheme))

	routeNN := types.NamespacedName{Name: "test-route", Namespace: "default"}
	gatewayNN := types.NamespacedName{Name: "test-gateway", Namespace: "default"}

	gwNamespace := gatewayv1.Namespace(gatewayNN.Namespace)
	route := &gatewayv1.HTTPRoute{
		Name:      routeNN.Name,
		Namespace: routeNN.Namespace,
		Status: gatewayv1.HTTPRouteStatus{
			RouteStatus: gatewayv1.RouteStatus{
				Parents: []gatewayv1.RouteParentStatus{
					{
						ParentRef: gatewayv1.ParentReference{
							Name:      gatewayv1.ObjectName(gatewayNN.Name),
							Namespace: &gwNamespace,
						},
						Conditions: []metav1.Condition{
							{
								Type:               string(gatewayv1.RouteConditionAccepted),
								Status:             metav1.ConditionTrue,
								Reason:             string(gatewayv1.RouteReasonAccepted),
								LastTransitionTime: metav1.Now(),
							},
							{
								Type:               string(gatewayv1.RouteConditionResolvedRefs),
								Status:             metav1.ConditionTrue,
								Reason:             string(gatewayv1.RouteReasonResolvedRefs),
								LastTransitionTime: metav1.Now(),
							},
						},
					},
				},
			},
		},
	}

	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(route).Build()

	timeoutConfig := config.TimeoutConfig{
		HTTPRouteMustHaveCondition: 5 * time.Second,
		DefaultPollInterval:        100 * time.Millisecond,
	}

	HTTPRouteMustBeAcceptedAndResolved(t, c, timeoutConfig, routeNN, gatewayNN)

	DeleteHTTPRoute(t, c, routeNN)

	err := c.Get(context.TODO(), routeNN, &gatewayv1.HTTPRoute{})
	assert.True(t, apierrors.IsNotFound(err))
}

// -----------------------------------------------------------------------------
// Test - Private Functions
// -----------------------------------------------------------------------------

func Test_listenersMatch(t *testing.T) {
	tests := []struct {
		name     string
		expected []gatewayv1.ListenerStatus
		actual   []gatewayv1.ListenerStatus
		want     bool
	}{
		{
			name: "listeners do not match if a different number of actual and expected listeners are provided",
			expected: []gatewayv1.ListenerStatus{
				{
					SupportedKinds: []gatewayv1.RouteGroupKind{
						{
							Group: (*gatewayv1.Group)(&gatewayv1.GroupVersion.Group),
							Kind:  gatewayv1.Kind("HTTPRoute"),
						},
					},
				},
				{
					SupportedKinds: []gatewayv1.RouteGroupKind{
						{
							Group: (*gatewayv1.Group)(&gatewayv1.GroupVersion.Group),
							Kind:  gatewayv1.Kind("GRPCRoute"),
						},
					},
				},
			},
			actual: []gatewayv1.ListenerStatus{
				{
					SupportedKinds: []gatewayv1.RouteGroupKind{
						{
							Group: (*gatewayv1.Group)(&gatewayv1.GroupVersion.Group),
							Kind:  gatewayv1.Kind("HTTPRoute"),
						},
					},
				},
			},
			want: false,
		},
		{
			name: "SupportedKinds: expected empty and actual is non empty",
			expected: []gatewayv1.ListenerStatus{
				{
					SupportedKinds: []gatewayv1.RouteGroupKind{},
				},
			},
			actual: []gatewayv1.ListenerStatus{
				{
					SupportedKinds: []gatewayv1.RouteGroupKind{
						{
							Group: (*gatewayv1.Group)(&gatewayv1.GroupVersion.Group),
							Kind:  gatewayv1.Kind("HTTPRoute"),
						},
					},
				},
			},
			want: false,
		},
		{
			name: "SupportedKinds: expected and actual are equal",
			expected: []gatewayv1.ListenerStatus{
				{
					SupportedKinds: []gatewayv1.RouteGroupKind{
						{
							Group: (*gatewayv1.Group)(&gatewayv1.GroupVersion.Group),
							Kind:  gatewayv1.Kind("HTTPRoute"),
						},
					},
				},
			},
			actual: []gatewayv1.ListenerStatus{
				{
					SupportedKinds: []gatewayv1.RouteGroupKind{
						{
							Group: (*gatewayv1.Group)(&gatewayv1.GroupVersion.Group),
							Kind:  gatewayv1.Kind("HTTPRoute"),
						},
					},
				},
			},
			want: true,
		},
		{
			name: "SupportedKinds: expected and actual are equal values, Group pointers are different",
			expected: []gatewayv1.ListenerStatus{
				{
					SupportedKinds: []gatewayv1.RouteGroupKind{
						{
							Group: (*gatewayv1.Group)(&gatewayv1.GroupVersion.Group),
							Kind:  gatewayv1.Kind("HTTPRoute"),
						},
					},
				},
			},
			actual: []gatewayv1.ListenerStatus{
				{
					SupportedKinds: []gatewayv1.RouteGroupKind{
						{
							Group: new(gatewayv1.Group("gateway.networking.k8s.io")),
							Kind:  gatewayv1.Kind("HTTPRoute"),
						},
					},
				},
			},
			want: true,
		},
		{
			name: "SupportedKinds: expected kind not found in actual",
			expected: []gatewayv1.ListenerStatus{
				{
					SupportedKinds: []gatewayv1.RouteGroupKind{
						{
							Group: (*gatewayv1.Group)(&gatewayv1.GroupVersion.Group),
							Kind:  gatewayv1.Kind("HTTPRoute"),
						},
					},
				},
			},
			actual: []gatewayv1.ListenerStatus{
				{
					SupportedKinds: []gatewayv1.RouteGroupKind{
						{
							Group: (*gatewayv1.Group)(&gatewayv1.GroupVersion.Group),
							Kind:  gatewayv1.Kind("GRPCRoute"),
						},
					},
				},
			},
			want: false,
		},
		{
			name: "SupportedKinds: expected is a subset of actual",
			expected: []gatewayv1.ListenerStatus{
				{
					SupportedKinds: []gatewayv1.RouteGroupKind{
						{
							Group: (*gatewayv1.Group)(&gatewayv1.GroupVersion.Group),
							Kind:  gatewayv1.Kind("HTTPRoute"),
						},
					},
				},
			},
			actual: []gatewayv1.ListenerStatus{
				{
					SupportedKinds: []gatewayv1.RouteGroupKind{
						{
							Group: (*gatewayv1.Group)(&gatewayv1.GroupVersion.Group),
							Kind:  gatewayv1.Kind("GRPCRoute"),
						},
						{
							Group: (*gatewayv1.Group)(&gatewayv1.GroupVersion.Group),
							Kind:  gatewayv1.Kind("HTTPRoute"),
						},
					},
				},
			},
			want: true,
		},
		{
			name: "expected and actual can be in different orders",
			expected: []gatewayv1.ListenerStatus{
				{Name: "listener-2"},
				{Name: "listener-3"},
				{Name: "listener-1"},
			},
			actual: []gatewayv1.ListenerStatus{
				{Name: "listener-1"},
				{Name: "listener-2"},
				{Name: "listener-3"},
			},
			want: true,
		},
		{
			name: "SupportedKinds: expected kind without a Group is not found in an empty actual list",
			expected: []gatewayv1.ListenerStatus{
				{
					SupportedKinds: []gatewayv1.RouteGroupKind{
						{Kind: gatewayv1.Kind("HTTPRoute")},
					},
				},
			},
			actual: []gatewayv1.ListenerStatus{{}},
			want:   false,
		},
		{
			name: "SupportedKinds: expected kind without a Group defaults to the Gateway API group",
			expected: []gatewayv1.ListenerStatus{
				{
					SupportedKinds: []gatewayv1.RouteGroupKind{
						{Kind: gatewayv1.Kind("HTTPRoute")},
					},
				},
			},
			actual: []gatewayv1.ListenerStatus{
				{
					SupportedKinds: []gatewayv1.RouteGroupKind{
						{
							Group: (*gatewayv1.Group)(&gatewayv1.GroupVersion.Group),
							Kind:  gatewayv1.Kind("HTTPRoute"),
						},
					},
				},
			},
			want: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, gatewayListenersMatch(t, test.expected, test.actual))
		})
	}
}

func Test_listenerSetListenersMatch(t *testing.T) {
	tests := []struct {
		name     string
		expected []gatewayv1.ListenerEntryStatus
		actual   []gatewayv1.ListenerEntryStatus
		want     bool
	}{
		{
			name: "SupportedKinds: expected kind without a Group is not found in an empty actual list",
			expected: []gatewayv1.ListenerEntryStatus{
				{
					SupportedKinds: []gatewayv1.RouteGroupKind{
						{Kind: gatewayv1.Kind("HTTPRoute")},
					},
				},
			},
			actual: []gatewayv1.ListenerEntryStatus{{}},
			want:   false,
		},
		{
			name: "SupportedKinds: expected kind without a Group defaults to the Gateway API group",
			expected: []gatewayv1.ListenerEntryStatus{
				{
					SupportedKinds: []gatewayv1.RouteGroupKind{
						{Kind: gatewayv1.Kind("HTTPRoute")},
					},
				},
			},
			actual: []gatewayv1.ListenerEntryStatus{
				{
					SupportedKinds: []gatewayv1.RouteGroupKind{
						{
							Group: (*gatewayv1.Group)(&gatewayv1.GroupVersion.Group),
							Kind:  gatewayv1.Kind("HTTPRoute"),
						},
					},
				},
			},
			want: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, listenerSetListenersMatch(t, test.expected, test.actual))
		})
	}
}

func Test_parentRefToString(t *testing.T) {
	tests := []struct {
		name string
		ref  gatewayv1.ParentReference
		want string
	}{
		{
			name: "no namespace",
			ref:  gatewayv1.ParentReference{Name: "gw"},
			want: "gw",
		},
		{
			name: "empty namespace",
			ref:  gatewayv1.ParentReference{Name: "gw", Namespace: new(gatewayv1.Namespace(""))},
			want: "gw",
		},
		{
			name: "namespace is printed by value",
			ref:  gatewayv1.ParentReference{Name: "gw", Namespace: new(gatewayv1.Namespace("ns1"))},
			want: "ns1/gw",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, parentRefToString(test.ref))
		})
	}
}

// TestRouteMustHaveParentsIgnoresStaleControllerEntries seeds an entry that is
// stale on purpose: it sits at generation 1 while the Route is at generation 2,
// so the wait only succeeds if entries owned by StaleControllerName are left out
// of the observedGeneration check.
func TestRouteMustHaveParentsIgnoresStaleControllerEntries(t *testing.T) {
	const ownController = gatewayv1.GatewayController("example.com/gateway-controller")

	scheme := runtime.NewScheme()
	require.NoError(t, InstallGatewayV1(scheme))

	routeNN := types.NamespacedName{Name: "test-route", Namespace: "default"}
	gwNamespace := gatewayv1.Namespace("default")

	acceptedCondition := func(observedGeneration int64) []metav1.Condition {
		return []metav1.Condition{{
			Type:               string(gatewayv1.RouteConditionAccepted),
			Status:             metav1.ConditionTrue,
			Reason:             string(gatewayv1.RouteReasonAccepted),
			ObservedGeneration: observedGeneration,
			LastTransitionTime: metav1.Now(),
		}}
	}

	route := &gatewayv1.HTTPRoute{
		Name:       routeNN.Name,
		Namespace:  routeNN.Namespace,
		Generation: 2,
		Status: gatewayv1.HTTPRouteStatus{
			RouteStatus: gatewayv1.RouteStatus{
				Parents: []gatewayv1.RouteParentStatus{
					{
						ParentRef: gatewayv1.ParentReference{
							Name:      "test-gateway",
							Namespace: &gwNamespace,
						},
						ControllerName: ownController,
						Conditions:     acceptedCondition(2),
					},
					{
						ParentRef: gatewayv1.ParentReference{
							Name:      "unmanaged-gateway",
							Namespace: &gwNamespace,
						},
						ControllerName: StaleControllerName,
						Conditions:     acceptedCondition(1),
					},
				},
			},
		},
	}

	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(route).Build()

	timeoutConfig := config.TimeoutConfig{
		RouteMustHaveParents: 2 * time.Second,
		DefaultPollInterval:  100 * time.Millisecond,
	}

	HTTPRouteMustHaveParents(t, c, timeoutConfig, routeNN, []gatewayv1.RouteParentStatus{
		{
			ParentRef: gatewayv1.ParentReference{
				Name:      "test-gateway",
				Namespace: &gwNamespace,
			},
			ControllerName: ownController,
			Conditions: []metav1.Condition{{
				Type:   string(gatewayv1.RouteConditionAccepted),
				Status: metav1.ConditionTrue,
			}},
		},
	}, true)
}

func Test_staleParentStatus(t *testing.T) {
	const (
		ownController   = gatewayv1.GatewayController("example.com/gateway-controller")
		otherController = gatewayv1.GatewayController("example.com/other-controller")
	)

	route := &gatewayv1.HTTPRoute{Generation: 2}

	parent := func(controller gatewayv1.GatewayController, observedGeneration int64) gatewayv1.RouteParentStatus {
		return gatewayv1.RouteParentStatus{
			ParentRef:      gatewayv1.ParentReference{Name: "test-gateway"},
			ControllerName: controller,
			Conditions: []metav1.Condition{{
				Type:               string(gatewayv1.RouteConditionAccepted),
				Status:             metav1.ConditionTrue,
				Reason:             string(gatewayv1.RouteReasonAccepted),
				ObservedGeneration: observedGeneration,
			}},
		}
	}

	tests := []struct {
		name      string
		parents   []gatewayv1.RouteParentStatus
		wantOwner gatewayv1.GatewayController
	}{
		{
			name:    "every entry has caught up",
			parents: []gatewayv1.RouteParentStatus{parent(ownController, 2), parent(otherController, 2)},
		},
		{
			name:      "own entry is behind",
			parents:   []gatewayv1.RouteParentStatus{parent(ownController, 1)},
			wantOwner: ownController,
		},
		{
			name:    "sentinel entry is exempt while it is behind",
			parents: []gatewayv1.RouteParentStatus{parent(ownController, 2), parent(StaleControllerName, 1)},
		},
		{
			name:      "the exemption does not extend to other foreign entries",
			parents:   []gatewayv1.RouteParentStatus{parent(ownController, 2), parent(otherController, 1)},
			wantOwner: otherController,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stale, err := staleParentStatus(route, tt.parents)

			if tt.wantOwner == "" {
				require.NoError(t, err)
				return
			}

			require.Error(t, err)
			require.Equal(t, tt.wantOwner, stale.ControllerName)
		})
	}
}

// TestBackendTLSPolicyMustHaveConditionIgnoresStaleAncestors seeds an ancestor
// that is stale on purpose: it sits at generation 1 while the policy is at
// generation 2, so the wait only succeeds if ancestors owned by
// StaleControllerName are left out of the observedGeneration check.
func TestBackendTLSPolicyMustHaveConditionIgnoresStaleAncestors(t *testing.T) {
	const ownController = gatewayv1.GatewayController("example.com/gateway-controller")

	scheme := runtime.NewScheme()
	require.NoError(t, InstallGatewayV1(scheme))

	policyNN := types.NamespacedName{Name: "test-policy", Namespace: "default"}
	gwNN := types.NamespacedName{Name: "test-gateway", Namespace: "default"}
	gwNamespace := gatewayv1.Namespace(gwNN.Namespace)

	ancestor := func(name gatewayv1.ObjectName, controller gatewayv1.GatewayController, observedGeneration int64) gatewayv1.PolicyAncestorStatus {
		return gatewayv1.PolicyAncestorStatus{
			AncestorRef: gatewayv1.ParentReference{
				Name:      name,
				Namespace: &gwNamespace,
			},
			ControllerName: controller,
			Conditions: []metav1.Condition{{
				Type:               string(gatewayv1.PolicyConditionAccepted),
				Status:             metav1.ConditionTrue,
				Reason:             string(gatewayv1.PolicyReasonAccepted),
				ObservedGeneration: observedGeneration,
				LastTransitionTime: metav1.Now(),
			}},
		}
	}

	policy := &gatewayv1.BackendTLSPolicy{
		Name:       policyNN.Name,
		Namespace:  policyNN.Namespace,
		Generation: 2,
		Status: gatewayv1.PolicyStatus{
			Ancestors: []gatewayv1.PolicyAncestorStatus{
				ancestor(gatewayv1.ObjectName(gwNN.Name), ownController, 2),
				ancestor("unmanaged-gateway", StaleControllerName, 1),
			},
		},
	}

	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(policy).Build()

	timeoutConfig := config.TimeoutConfig{
		HTTPRouteMustHaveCondition: 2 * time.Second,
		DefaultPollInterval:        100 * time.Millisecond,
	}

	BackendTLSPolicyMustHaveCondition(t, c, timeoutConfig, policyNN, gwNN, metav1.Condition{
		Type:   string(gatewayv1.PolicyConditionAccepted),
		Status: metav1.ConditionTrue,
		Reason: string(gatewayv1.PolicyReasonAccepted),
	})

	BackendTLSPolicyMustHaveLatestConditions(t, policy)
}

// TestRouteMustHaveParentsChecksTheStatusItJustRead pins the order of the two
// steps inside the poll: the status has to be read before the
// observedGeneration check runs against it. When the read came last, the first
// iteration checked an empty slice, so a Route whose conditions still carried a
// stale observedGeneration satisfied the wait right away and the check never
// ran at all on the common fast path.
func TestRouteMustHaveParentsChecksTheStatusItJustRead(t *testing.T) {
	const ownController = gatewayv1.GatewayController("example.com/gateway-controller")

	scheme := runtime.NewScheme()
	require.NoError(t, InstallGatewayV1(scheme))

	routeNN := types.NamespacedName{Name: "test-route", Namespace: "default"}
	gwNamespace := gatewayv1.Namespace("default")

	route := &gatewayv1.HTTPRoute{
		Name:       routeNN.Name,
		Namespace:  routeNN.Namespace,
		Generation: 2,
		Status: gatewayv1.HTTPRouteStatus{
			RouteStatus: gatewayv1.RouteStatus{
				Parents: []gatewayv1.RouteParentStatus{{
					ParentRef: gatewayv1.ParentReference{
						Name:      "test-gateway",
						Namespace: &gwNamespace,
					},
					ControllerName: ownController,
					Conditions: []metav1.Condition{{
						Type:               string(gatewayv1.RouteConditionAccepted),
						Status:             metav1.ConditionTrue,
						Reason:             string(gatewayv1.RouteReasonAccepted),
						ObservedGeneration: 1,
						LastTransitionTime: metav1.Now(),
					}},
				}},
			},
		},
	}

	var reads int
	c := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(route).
		WithInterceptorFuncs(interceptor.Funcs{
			Get: func(ctx context.Context, cli client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
				if err := cli.Get(ctx, key, obj, opts...); err != nil {
					return err
				}

				// The implementation catches up, but only after the first read.
				reads++
				if reads > 1 {
					obj.(*gatewayv1.HTTPRoute).Status.Parents[0].Conditions[0].ObservedGeneration = 2
				}

				return nil
			},
		}).
		Build()

	timeoutConfig := config.TimeoutConfig{
		RouteMustHaveParents: 2 * time.Second,
		DefaultPollInterval:  100 * time.Millisecond,
	}

	HTTPRouteMustHaveParents(t, c, timeoutConfig, routeNN, []gatewayv1.RouteParentStatus{
		{
			ParentRef: gatewayv1.ParentReference{
				Name:      "test-gateway",
				Namespace: &gwNamespace,
			},
			ControllerName: ownController,
			Conditions: []metav1.Condition{{
				Type:   string(gatewayv1.RouteConditionAccepted),
				Status: metav1.ConditionTrue,
			}},
		},
	}, true)

	require.Greater(t, reads, 1, "wait was satisfied by the first read, leaving the stale observedGeneration unchecked")
}

func TestXBackendMustHaveConditionAndLatestConditions(t *testing.T) {
	const (
		ownController   = gatewayv1.GatewayController("example.com/gateway-controller")
		otherController = gatewayv1.GatewayController("example.com/other-controller")
	)

	scheme := runtime.NewScheme()
	require.NoError(t, xv1alpha1.Install(scheme))

	backendNN := types.NamespacedName{Name: "test-backend", Namespace: "backend-ns"}
	sameNSGwNN := types.NamespacedName{Name: "same-ns-gateway", Namespace: "backend-ns"}
	crossNSGwNN := types.NamespacedName{Name: "cross-ns-gateway", Namespace: "gw-ns"}
	crossNS := gatewayv1.Namespace(crossNSGwNN.Namespace)

	conditions := func(gen int64) []metav1.Condition {
		return []metav1.Condition{
			{
				Type:               string(xv1alpha1.BackendConditionAccepted),
				Status:             metav1.ConditionTrue,
				Reason:             string(xv1alpha1.BackendReasonAccepted),
				ObservedGeneration: gen,
				LastTransitionTime: metav1.Now(),
			},
			{
				Type:               string(xv1alpha1.BackendConditionResolvedRefs),
				Status:             metav1.ConditionTrue,
				Reason:             string(xv1alpha1.BackendReasonResolvedRefs),
				ObservedGeneration: gen,
				LastTransitionTime: metav1.Now(),
			},
		}
	}

	backend := &xv1alpha1.XBackend{
		Name:       backendNN.Name,
		Namespace:  backendNN.Namespace,
		Generation: 2,
		Status: xv1alpha1.BackendStatus{
			Ancestors: []xv1alpha1.BackendAncestorStatus{
				{
					// Another controller is stale at generation 1; must not stall checks
					// scoped to ownController, and must not satisfy them either.
					AncestorRef: gatewayv1.ParentReference{
						Name: gatewayv1.ObjectName(sameNSGwNN.Name),
					},
					ControllerName: otherController,
					Conditions:     conditions(1),
				},
				{
					// Cross-namespace gateway with nil Namespace must NOT match crossNSGwNN.
					AncestorRef: gatewayv1.ParentReference{
						Name: gatewayv1.ObjectName(crossNSGwNN.Name),
					},
					ControllerName: ownController,
					Conditions:     conditions(2),
				},
				{
					// Same-namespace gateway with nil Namespace; starts stale at generation 1.
					AncestorRef: gatewayv1.ParentReference{
						Name: gatewayv1.ObjectName(sameNSGwNN.Name),
					},
					ControllerName: ownController,
					Conditions:     conditions(1),
				},
				{
					AncestorRef: gatewayv1.ParentReference{
						Name:      "unmanaged-gateway",
						Namespace: &crossNS,
					},
					ControllerName: StaleControllerName,
					Conditions:     conditions(1),
				},
			},
		},
	}

	var reads int
	c := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(backend).
		WithInterceptorFuncs(interceptor.Funcs{
			Get: func(ctx context.Context, cli client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
				reads++
				if reads == 1 {
					return apierrors.NewNotFound(xv1alpha1.Resource("xbackends"), key.Name)
				}
				if err := cli.Get(ctx, key, obj, opts...); err != nil {
					return err
				}
				if reads > 2 {
					xb := obj.(*xv1alpha1.XBackend)
					for i := range xb.Status.Ancestors[2].Conditions {
						xb.Status.Ancestors[2].Conditions[i].ObservedGeneration = 2
					}
					// Add properly namespaced cross-namespace gateway ancestor on later read.
					xb.Status.Ancestors = append(xb.Status.Ancestors, xv1alpha1.BackendAncestorStatus{
						AncestorRef: gatewayv1.ParentReference{
							Name:      gatewayv1.ObjectName(crossNSGwNN.Name),
							Namespace: &crossNS,
						},
						ControllerName: ownController,
						Conditions:     conditions(2),
					})
				}
				return nil
			},
		}).
		Build()

	timeoutConfig := config.TimeoutConfig{
		HTTPRouteMustHaveCondition: 2 * time.Second,
		DefaultPollInterval:        20 * time.Millisecond,
	}

	// Succeeds even though otherController is still at generation 1 and first Get returned NotFound.
	XBackendMustHaveAcceptedAndResolvedRefs(t, c, timeoutConfig, string(ownController), backendNN, sameNSGwNN)
	require.Greater(t, reads, 2, "expected poll to retry transient NotFound and wait for ownController observedGeneration catch-up")

	// Cross-namespace gateway only matches once explicit Namespace is present.
	XBackendMustHaveAcceptedAndResolvedRefs(t, c, timeoutConfig, string(ownController), backendNN, crossNSGwNN)

	// Empty controllerName matches any non-stale controller once all non-stale controllers catch up.
	var emptyCtrlReads int
	cAllCaughtUp := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(backend.DeepCopy()).
		WithInterceptorFuncs(interceptor.Funcs{
			Get: func(ctx context.Context, cli client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
				if err := cli.Get(ctx, key, obj, opts...); err != nil {
					return err
				}
				emptyCtrlReads++
				if emptyCtrlReads > 1 {
					xb := obj.(*xv1alpha1.XBackend)
					xb.Status.Ancestors[0].Conditions = conditions(2)
					xb.Status.Ancestors[2].Conditions = conditions(2)
				}
				return nil
			},
		}).
		Build()
	XBackendMustHaveAcceptedAndResolvedRefs(t, cAllCaughtUp, timeoutConfig, "", backendNN, sameNSGwNN)
	require.Greater(t, emptyCtrlReads, 1, "expected controllerName=\"\" to wait until all non-stale controllers catch up")

	// Latest conditions check ignores StaleControllerName.
	backend.Status.Ancestors[0].Conditions = conditions(2)
	backend.Status.Ancestors[2].Conditions = conditions(2)
	XBackendMustHaveLatestConditions(t, backend)
}

func Test_staleBackendAncestorStatus(t *testing.T) {
	const (
		ownController   = gatewayv1.GatewayController("example.com/gateway-controller")
		otherController = gatewayv1.GatewayController("example.com/other-controller")
	)

	ancestor := func(controller gatewayv1.GatewayController, observedGeneration int64) xv1alpha1.BackendAncestorStatus {
		return xv1alpha1.BackendAncestorStatus{
			AncestorRef:    gatewayv1.ParentReference{Name: "test-gateway"},
			ControllerName: controller,
			Conditions: []metav1.Condition{{
				Type:               string(xv1alpha1.BackendConditionAccepted),
				Status:             metav1.ConditionTrue,
				Reason:             string(xv1alpha1.BackendReasonAccepted),
				ObservedGeneration: observedGeneration,
			}},
		}
	}

	tests := []struct {
		name      string
		ancestors []xv1alpha1.BackendAncestorStatus
		wantOwner gatewayv1.GatewayController
	}{
		{
			name:      "all ancestors caught up",
			ancestors: []xv1alpha1.BackendAncestorStatus{ancestor(ownController, 2), ancestor(otherController, 2)},
		},
		{
			name:      "own controller ancestor is stale",
			ancestors: []xv1alpha1.BackendAncestorStatus{ancestor(ownController, 1)},
			wantOwner: ownController,
		},
		{
			name:      "StaleControllerName is exempt when behind",
			ancestors: []xv1alpha1.BackendAncestorStatus{ancestor(ownController, 2), ancestor(StaleControllerName, 1)},
		},
		{
			name:      "other non-stale controller is not exempt when behind",
			ancestors: []xv1alpha1.BackendAncestorStatus{ancestor(ownController, 2), ancestor(otherController, 1)},
			wantOwner: otherController,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			backend := &xv1alpha1.XBackend{
				Generation: 2,
				Status:     xv1alpha1.BackendStatus{Ancestors: tt.ancestors},
			}
			stale, err := staleBackendAncestorStatus(backend)
			if tt.wantOwner == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			require.Equal(t, tt.wantOwner, stale.ControllerName)
		})
	}
}

func Test_ancestorRefMatchesGateway(t *testing.T) {
	gwNN := types.NamespacedName{Name: "gw-1", Namespace: "ns-1"}
	tests := []struct {
		name             string
		backendNamespace string
		ref              gatewayv1.ParentReference
		want             bool
	}{
		{
			name:             "default group and kind with matching name and namespace",
			backendNamespace: "other-ns",
			ref: gatewayv1.ParentReference{
				Name:      "gw-1",
				Namespace: new(gatewayv1.Namespace("ns-1")),
			},
			want: true,
		},
		{
			name:             "explicit gateway group and kind match",
			backendNamespace: "ns-1",
			ref: gatewayv1.ParentReference{
				Group:     new(gatewayv1.Group(gatewayv1.GroupVersion.Group)),
				Kind:      new(GatewayKind),
				Name:      "gw-1",
				Namespace: new(gatewayv1.Namespace("ns-1")),
			},
			want: true,
		},
		{
			name:             "nil namespace defaults to backend namespace and matches same namespace",
			backendNamespace: "ns-1",
			ref:              gatewayv1.ParentReference{Name: "gw-1"},
			want:             true,
		},
		{
			name:             "nil namespace does not match cross-namespace gateway",
			backendNamespace: "backend-ns",
			ref:              gatewayv1.ParentReference{Name: "gw-1"},
			want:             false,
		},
		{
			name:             "explicit empty group (core) does not match Gateway",
			backendNamespace: "ns-1",
			ref: gatewayv1.ParentReference{
				Group: new(gatewayv1.Group("")),
				Name:  "gw-1",
			},
			want: false,
		},
		{
			name:             "explicit empty kind does not match Gateway",
			backendNamespace: "ns-1",
			ref: gatewayv1.ParentReference{
				Kind: new(gatewayv1.Kind("")),
				Name: "gw-1",
			},
			want: false,
		},
		{
			name:             "different namespace does not match",
			backendNamespace: "ns-1",
			ref: gatewayv1.ParentReference{
				Name:      "gw-1",
				Namespace: new(gatewayv1.Namespace("other-ns")),
			},
			want: false,
		},
		{
			name:             "different group does not match",
			backendNamespace: "ns-1",
			ref: gatewayv1.ParentReference{
				Group:     new(gatewayv1.Group("other.example.io")),
				Name:      "gw-1",
				Namespace: new(gatewayv1.Namespace("ns-1")),
			},
			want: false,
		},
		{
			name:             "different kind does not match",
			backendNamespace: "ns-1",
			ref: gatewayv1.ParentReference{
				Kind:      new(gatewayv1.Kind("ListenerSet")),
				Name:      "gw-1",
				Namespace: new(gatewayv1.Namespace("ns-1")),
			},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, ancestorRefMatchesGateway(tt.ref, tt.backendNamespace, gwNN))
		})
	}
}

func TestXBackendMustNotHaveAncestor(t *testing.T) {
	const (
		ownController   = gatewayv1.GatewayController("example.com/gateway-controller")
		otherController = gatewayv1.GatewayController("example.com/other-controller")
	)

	scheme := runtime.NewScheme()
	require.NoError(t, xv1alpha1.Install(scheme))

	backendNN := types.NamespacedName{Name: "test-backend", Namespace: "default"}
	gwNN := types.NamespacedName{Name: "test-gateway", Namespace: "default"}
	gwNamespace := gatewayv1.Namespace(gwNN.Namespace)

	backend := &xv1alpha1.XBackend{
		Name:      backendNN.Name,
		Namespace: backendNN.Namespace,
		Status: xv1alpha1.BackendStatus{
			Ancestors: []xv1alpha1.BackendAncestorStatus{
				{
					AncestorRef:    gatewayv1.ParentReference{Name: gatewayv1.ObjectName(gwNN.Name), Namespace: &gwNamespace},
					ControllerName: ownController,
				},
				{
					AncestorRef:    gatewayv1.ParentReference{Name: gatewayv1.ObjectName(gwNN.Name), Namespace: &gwNamespace},
					ControllerName: otherController,
				},
				{
					AncestorRef:    gatewayv1.ParentReference{Name: gatewayv1.ObjectName(gwNN.Name), Namespace: &gwNamespace},
					ControllerName: StaleControllerName,
				},
			},
		},
	}

	var reads int
	c := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(backend).
		WithInterceptorFuncs(interceptor.Funcs{
			Get: func(ctx context.Context, cli client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
				reads++
				if reads == 1 {
					return apierrors.NewNotFound(xv1alpha1.Resource("xbackends"), key.Name)
				}
				if err := cli.Get(ctx, key, obj, opts...); err != nil {
					return err
				}
				xb := obj.(*xv1alpha1.XBackend)
				switch {
				case reads == 2:
					// Present on first successful read.
				case reads == 3:
					// Transiently absent (single poll must not satisfy the 2-consecutive-polls requirement).
					xb.Status.Ancestors = xb.Status.Ancestors[1:]
				case reads == 4:
					// Ancestor briefly reappears (resets consecutive absent counter).
				case reads == 5 || reads == 6:
					// Own controller removes its ancestor for 2 consecutive polls; otherController and StaleControllerName remain.
					xb.Status.Ancestors = xb.Status.Ancestors[1:]
				case reads >= 7:
					// Only StaleControllerName remains.
					xb.Status.Ancestors = xb.Status.Ancestors[2:]
				}
				return nil
			},
		}).
		Build()

	timeoutConfig := config.TimeoutConfig{
		HTTPRouteMustNotHaveParents: 2 * time.Second,
		DefaultPollInterval:         20 * time.Millisecond,
	}

	XBackendMustNotHaveAncestor(t, c, timeoutConfig, string(ownController), backendNN, gwNN)
	require.Equal(t, 6, reads, "expected poll to retry NotFound, reject a single transient absent poll, and require 2 consecutive absent reads")

	// Empty controllerName waits until all non-stale controllers remove the ancestor across 2 consecutive polls.
	XBackendMustNotHaveAncestor(t, c, timeoutConfig, "", backendNN, gwNN)
	require.Equal(t, 8, reads, "expected controllerName=\"\" to require 2 consecutive absent polls with only StaleControllerName remaining")
}

func TestValidateXBackendGeneratedServices(t *testing.T) {
	const (
		ownController   = "example.com/gateway-controller"
		otherController = "other.io/ctrl"
		backendUID      = types.UID("uid-backend-1")
		otherBackendUID = types.UID("uid-backend-2")
	)

	matchLabels := map[gatewayv1.LabelKey]gatewayv1.LabelValue{"app": "echo-direct"}
	selector := map[string]string{"app": "echo-direct"}

	backend := &xv1alpha1.XBackend{
		Name:      "direct-backend",
		Namespace: "default",
		UID:       backendUID,
		Spec: xv1alpha1.BackendSpec{
			Type: xv1alpha1.BackendTypeEndpointSelector,
			Port: xv1alpha1.BackendPort{Number: 8080},
			EndpointSelector: &xv1alpha1.EndpointSelectorBackend{
				MatchLabels: matchLabels,
			},
		},
	}

	validOwnerRef := []metav1.OwnerReference{{
		APIVersion: xv1alpha1.GroupVersion.String(),
		Kind:       "XBackend",
		Name:       backend.Name,
		UID:        backendUID,
	}}

	otherBackendOwnerRef := []metav1.OwnerReference{{
		APIVersion: xv1alpha1.GroupVersion.String(),
		Kind:       "XBackend",
		Name:       "other-backend",
		UID:        otherBackendUID,
	}}

	foreignGroupOwnerRef := []metav1.OwnerReference{{
		APIVersion: "other.io/v1alpha1",
		Kind:       "XBackend",
		Name:       backend.Name,
		UID:        backendUID,
	}}

	t.Run("validateXBackendGeneratedService rules", func(t *testing.T) {
		tests := []struct {
			name                   string
			svc                    *corev1.Service
			wantCandidate          bool
			wantUnannotatedWarning bool
			wantHardErrs           int
			wantWarnings           int
		}{
			{
				name: "valid headless generated service with explicit targetPort",
				svc: &corev1.Service{
					Name:            "xb-abcde",
					GenerateName:    "xb-",
					Namespace:       "default",
					Annotations:     map[string]string{xv1alpha1.ControllerNameAnnotationKey: ownController},
					OwnerReferences: validOwnerRef,
					Spec: corev1.ServiceSpec{
						ClusterIP: corev1.ClusterIPNone,
						Selector:  selector,
						Ports:     []corev1.ServicePort{{Port: 80, TargetPort: intstr.FromInt32(8080)}},
					},
				},
				wantCandidate: true,
				wantHardErrs:  0,
				wantWarnings:  0,
			},
			{
				name: "valid headless generated service with unset targetPort defaulting to port",
				svc: &corev1.Service{
					Name:            "xb-fghij",
					GenerateName:    "xb-",
					Namespace:       "default",
					Annotations:     map[string]string{xv1alpha1.ControllerNameAnnotationKey: ownController},
					OwnerReferences: validOwnerRef,
					Spec: corev1.ServiceSpec{
						ClusterIP: corev1.ClusterIPNone,
						Selector:  selector,
						Ports:     []corev1.ServicePort{{Port: 8080}},
					},
				},
				wantCandidate: true,
				wantHardErrs:  0,
				wantWarnings:  0,
			},
			{
				name: "valid headless generated service with named targetPort produces no warnings",
				svc: &corev1.Service{
					Name:            "xb-named-port",
					GenerateName:    "xb-",
					Namespace:       "default",
					Annotations:     map[string]string{xv1alpha1.ControllerNameAnnotationKey: ownController},
					OwnerReferences: validOwnerRef,
					Spec: corev1.ServiceSpec{
						ClusterIP: corev1.ClusterIPNone,
						Selector:  selector,
						Ports:     []corev1.ServicePort{{Port: 80, TargetPort: intstr.FromString("http")}},
					},
				},
				wantCandidate: true,
				wantHardErrs:  0,
				wantWarnings:  0,
			},
			{
				name: "controller-annotated service with extra selector labels is matched via subset check",
				svc: &corev1.Service{
					Name:         "xb-extra-sel",
					GenerateName: "xb-",
					Namespace:    "default",
					Annotations:  map[string]string{xv1alpha1.ControllerNameAnnotationKey: ownController},
					Spec: corev1.ServiceSpec{
						ClusterIP: corev1.ClusterIPNone,
						Selector:  map[string]string{"app": "echo-direct", "controller-gen": "hash123"},
						Ports:     []corev1.ServicePort{{Port: 80, TargetPort: intstr.FromInt32(8080)}},
					},
				},
				wantCandidate: true,
				wantHardErrs:  0,
				wantWarnings:  1,
			},
			{
				name: "non-headless clusterIP, missing ownerRef, and mismatched targetPort produce warnings only",
				svc: &corev1.Service{
					Name:         "xb-warn",
					GenerateName: "xb-",
					Namespace:    "default",
					Annotations:  map[string]string{xv1alpha1.ControllerNameAnnotationKey: ownController},
					Spec: corev1.ServiceSpec{
						ClusterIP: "10.0.0.1",
						Selector:  selector,
						Ports:     []corev1.ServicePort{{Port: 80, TargetPort: intstr.FromInt32(9090)}},
					},
				},
				wantCandidate: true,
				wantHardErrs:  0,
				wantWarnings:  3,
			},
			{
				name: "missing controller-name annotation on owned service is a hard failure",
				svc: &corev1.Service{
					Name:            "xb-no-ann",
					GenerateName:    "xb-",
					Namespace:       "default",
					OwnerReferences: validOwnerRef,
					Spec: corev1.ServiceSpec{
						ClusterIP: corev1.ClusterIPNone,
						Selector:  selector,
						Ports:     []corev1.ServicePort{{Port: 8080}},
					},
				},
				wantCandidate: true,
				wantHardErrs:  1,
				wantWarnings:  0,
			},
			{
				name: "missing controller-name annotation on unowned generateName service is a hard failure",
				svc: &corev1.Service{
					Name:         "xb-gen-no-ann",
					GenerateName: "xb-",
					Namespace:    "default",
					Spec: corev1.ServiceSpec{
						ClusterIP: corev1.ClusterIPNone,
						Selector:  selector,
						Ports:     []corev1.ServicePort{{Port: 8080}},
					},
				},
				wantCandidate: true,
				wantHardErrs:  1,
				wantWarnings:  1,
			},
			{
				name: "unannotated static service without generateName or ownerRef is not a candidate and triggers warning path",
				svc: &corev1.Service{
					Name:      "user-static-svc",
					Namespace: "default",
					Spec: corev1.ServiceSpec{
						ClusterIP: "10.0.0.5",
						Selector:  selector,
						Ports:     []corev1.ServicePort{{Port: 8080}},
					},
				},
				wantCandidate:          false,
				wantUnannotatedWarning: true,
			},
			{
				name: "empty generateName is a hard failure",
				svc: &corev1.Service{
					Name:            "direct-backend-svc",
					Namespace:       "default",
					Annotations:     map[string]string{xv1alpha1.ControllerNameAnnotationKey: ownController},
					OwnerReferences: validOwnerRef,
					Spec: corev1.ServiceSpec{
						ClusterIP: corev1.ClusterIPNone,
						Selector:  selector,
						Ports:     []corev1.ServicePort{{Port: 8080}},
					},
				},
				wantCandidate: true,
				wantHardErrs:  1,
				wantWarnings:  0,
			},
			{
				name: "foreign controller service without generateName is ignored",
				svc: &corev1.Service{
					Name:        "foreign-static-svc",
					Namespace:   "default",
					Annotations: map[string]string{xv1alpha1.ControllerNameAnnotationKey: otherController},
					Spec: corev1.ServiceSpec{
						ClusterIP: "10.0.0.2",
						Selector:  selector,
					},
				},
				wantCandidate: false,
			},
			{
				name: "service owned by another XBackend sharing matchLabels is ignored",
				svc: &corev1.Service{
					Name:            "other-xb-svc",
					Namespace:       "default",
					Annotations:     map[string]string{xv1alpha1.ControllerNameAnnotationKey: ownController},
					OwnerReferences: otherBackendOwnerRef,
					Spec: corev1.ServiceSpec{
						ClusterIP: corev1.ClusterIPNone,
						Selector:  selector,
						Ports:     []corev1.ServicePort{{Port: 9090}},
					},
				},
				wantCandidate: false,
			},
			{
				name: "ownerReference with Kind XBackend in another API group is not treated as XBackend ownerRef (non-matching selector)",
				svc: &corev1.Service{
					Name:            "other-group-svc",
					Namespace:       "default",
					Annotations:     map[string]string{xv1alpha1.ControllerNameAnnotationKey: ownController},
					OwnerReferences: foreignGroupOwnerRef,
					Spec: corev1.ServiceSpec{
						ClusterIP: corev1.ClusterIPNone,
						Selector:  map[string]string{"app": "something-else"},
					},
				},
				wantCandidate: false,
			},
			{
				name: "ownerReference with Kind XBackend in another API group still warns about missing XBackend ownerRef when matched by selector",
				svc: &corev1.Service{
					Name:            "other-group-matching-sel",
					GenerateName:    "xb-",
					Namespace:       "default",
					Annotations:     map[string]string{xv1alpha1.ControllerNameAnnotationKey: ownController},
					OwnerReferences: foreignGroupOwnerRef,
					Spec: corev1.ServiceSpec{
						ClusterIP: corev1.ClusterIPNone,
						Selector:  selector,
						Ports:     []corev1.ServicePort{{Port: 8080}},
					},
				},
				wantCandidate: true,
				wantHardErrs:  0,
				wantWarnings:  1,
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				gotCandidate := isCandidateXBackendGeneratedService(tt.svc, backend.UID, backend.Name, matchLabels, ownController)
				require.Equal(t, tt.wantCandidate, gotCandidate)
				assert.Equal(t, tt.wantUnannotatedWarning, isUnannotatedStaticMatchingService(tt.svc, backend.UID, backend.Name, matchLabels))
				if !gotCandidate {
					return
				}

				hardErrs, warnings := validateXBackendGeneratedService(backend, tt.svc, ownController)
				assert.Len(t, hardErrs, tt.wantHardErrs)
				assert.Len(t, warnings, tt.wantWarnings)
			})
		}
	})

	t.Run("end-to-end ValidateXBackendGeneratedServices passing scenarios", func(t *testing.T) {
		scheme := runtime.NewScheme()
		require.NoError(t, corev1.AddToScheme(scheme))
		require.NoError(t, xv1alpha1.Install(scheme))

		backendNN := types.NamespacedName{Name: backend.Name, Namespace: backend.Namespace}
		timeoutConfig := config.TimeoutConfig{GetTimeout: 2 * time.Second}

		cases := []struct {
			name     string
			backend  *xv1alpha1.XBackend
			services []client.Object
		}{
			{
				name:     "zero services in namespace passes",
				backend:  backend.DeepCopy(),
				services: nil,
			},
			{
				name: "non-EndpointSelector XBackend returns early without inspecting Services",
				backend: &xv1alpha1.XBackend{
					Name:      backend.Name,
					Namespace: backend.Namespace,
					UID:       backendUID,
					Spec: xv1alpha1.BackendSpec{
						Type: xv1alpha1.BackendTypeExternalHostname,
						Port: xv1alpha1.BackendPort{Number: 443},
						ExternalHostname: &xv1alpha1.ExternalHostnameBackend{
							Hostname: "example.com",
						},
					},
				},
				services: []client.Object{
					&corev1.Service{
						Name:            "unrelated-owned-svc",
						Namespace:       "default",
						OwnerReferences: validOwnerRef,
						Spec:            corev1.ServiceSpec{Selector: selector},
					},
				},
			},
			{
				name:    "valid headless generated service passes alongside another XBackend's service sharing matchLabels",
				backend: backend.DeepCopy(),
				services: []client.Object{
					&corev1.Service{
						Name:            "xb-abcde",
						GenerateName:    "xb-",
						Namespace:       "default",
						Annotations:     map[string]string{xv1alpha1.ControllerNameAnnotationKey: ownController},
						OwnerReferences: validOwnerRef,
						Spec: corev1.ServiceSpec{
							ClusterIP: corev1.ClusterIPNone,
							Selector:  selector,
							Ports:     []corev1.ServicePort{{Port: 80, TargetPort: intstr.FromInt32(8080)}},
						},
					},
					&corev1.Service{
						// Even though this Service has no generateName and targets port 9090,
						// it is owned by other-backend and must not cross-contaminate validation of direct-backend.
						Name:            "other-xb-static-svc",
						Namespace:       "default",
						Annotations:     map[string]string{xv1alpha1.ControllerNameAnnotationKey: ownController},
						OwnerReferences: otherBackendOwnerRef,
						Spec: corev1.ServiceSpec{
							ClusterIP: corev1.ClusterIPNone,
							Selector:  selector,
							Ports:     []corev1.ServicePort{{Port: 9090}},
						},
					},
				},
			},
			{
				name:    "warnings-only generated service, unannotated static user service, and foreign controller service pass",
				backend: backend.DeepCopy(),
				services: []client.Object{
					&corev1.Service{
						Name:         "xb-warn",
						GenerateName: "xb-",
						Namespace:    "default",
						Annotations:  map[string]string{xv1alpha1.ControllerNameAnnotationKey: ownController},
						Spec: corev1.ServiceSpec{
							ClusterIP: "10.0.0.1",
							Selector:  selector,
							Ports:     []corev1.ServicePort{{Port: 80, TargetPort: intstr.FromInt32(9090)}},
						},
					},
					&corev1.Service{
						Name:      "user-static-svc",
						Namespace: "default",
						Spec: corev1.ServiceSpec{
							ClusterIP: "10.0.0.5",
							Selector:  selector,
							Ports:     []corev1.ServicePort{{Port: 8080}},
						},
					},
					&corev1.Service{
						Name:        "foreign-static-svc",
						Namespace:   "default",
						Annotations: map[string]string{xv1alpha1.ControllerNameAnnotationKey: otherController},
						Spec: corev1.ServiceSpec{
							ClusterIP: "10.0.0.2",
							Selector:  selector,
						},
					},
				},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				objs := append([]client.Object{tc.backend}, tc.services...)
				c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build()
				ValidateXBackendGeneratedServices(t, c, timeoutConfig, backendNN, ownController)
			})
		}
	})
}

func TestCheckXBackendGeneratedServicesDeleted(t *testing.T) {
	const (
		ownController   = "example.com/gateway-controller"
		otherController = "other.io/ctrl"
		backendUID      = types.UID("uid-backend-del")
		otherBackendUID = types.UID("uid-backend-other")
	)

	scheme := runtime.NewScheme()
	require.NoError(t, corev1.AddToScheme(scheme))

	backendNN := types.NamespacedName{Name: "deleted-backend", Namespace: "default"}
	matchLabels := map[gatewayv1.LabelKey]gatewayv1.LabelValue{"app": "echo-direct"}
	selector := map[string]string{"app": "echo-direct"}

	ownSvc := &corev1.Service{
		Name:         "xb-own",
		GenerateName: "xb-",
		Namespace:    "default",
		Annotations:  map[string]string{xv1alpha1.ControllerNameAnnotationKey: ownController},
		OwnerReferences: []metav1.OwnerReference{{
			APIVersion: xv1alpha1.GroupVersion.String(),
			Kind:       "XBackend",
			Name:       backendNN.Name,
			UID:        backendUID,
		}},
		Spec: corev1.ServiceSpec{
			ClusterIP: corev1.ClusterIPNone,
			Selector:  selector,
		},
	}

	otherBackendSvc := &corev1.Service{
		Name:         "xb-other-backend",
		GenerateName: "xb-",
		Namespace:    "default",
		Annotations:  map[string]string{xv1alpha1.ControllerNameAnnotationKey: ownController},
		OwnerReferences: []metav1.OwnerReference{{
			APIVersion: xv1alpha1.GroupVersion.String(),
			Kind:       "XBackend",
			Name:       "other-backend",
			UID:        otherBackendUID,
		}},
		Spec: corev1.ServiceSpec{
			ClusterIP: corev1.ClusterIPNone,
			Selector:  selector,
		},
	}

	foreignSvc := &corev1.Service{
		Name:        "foreign-svc",
		Namespace:   "default",
		Annotations: map[string]string{xv1alpha1.ControllerNameAnnotationKey: otherController},
		Spec: corev1.ServiceSpec{
			ClusterIP: corev1.ClusterIPNone,
			Selector:  selector,
		},
	}

	t.Run("deleted before timeout returns cleanly", func(t *testing.T) {
		var lists int
		c := fake.NewClientBuilder().
			WithScheme(scheme).
			WithObjects(ownSvc, otherBackendSvc, foreignSvc).
			WithInterceptorFuncs(interceptor.Funcs{
				List: func(ctx context.Context, cli client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
					lists++
					if lists == 1 {
						return fmt.Errorf("transient list error")
					}
					if err := cli.List(ctx, list, opts...); err != nil {
						return err
					}
					if lists > 2 {
						// Own generated Service is deleted; other XBackend's Service and foreign controller Service remain.
						svcList := list.(*corev1.ServiceList)
						svcList.Items = []corev1.Service{*otherBackendSvc, *foreignSvc}
					}
					return nil
				},
			}).
			Build()

		timeoutConfig := config.TimeoutConfig{
			DeleteTimeout:       2 * time.Second,
			DefaultPollInterval: 20 * time.Millisecond,
		}

		CheckXBackendGeneratedServicesDeleted(t, c, timeoutConfig, backendNN, backendUID, matchLabels, ownController)
		require.Greater(t, lists, 2, "expected poll to retry transient error and wait until own generated Service was deleted")
	})

	t.Run("leftover generated service logs warning without failing", func(t *testing.T) {
		var lists int
		c := fake.NewClientBuilder().
			WithScheme(scheme).
			WithObjects(ownSvc, otherBackendSvc, foreignSvc).
			WithInterceptorFuncs(interceptor.Funcs{
				List: func(ctx context.Context, cli client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
					lists++
					return cli.List(ctx, list, opts...)
				},
			}).
			Build()

		timeoutConfig := config.TimeoutConfig{
			DeleteTimeout:       60 * time.Millisecond,
			DefaultPollInterval: 20 * time.Millisecond,
		}

		CheckXBackendGeneratedServicesDeleted(t, c, timeoutConfig, backendNN, backendUID, matchLabels, ownController)
		require.GreaterOrEqual(t, lists, 1, "expected at least one poll before timeout warning")
	})
}
