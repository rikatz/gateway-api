/*
Copyright The Kubernetes Authors.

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

package tests

import (
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/retry"

	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
	xv1alpha1 "sigs.k8s.io/gateway-api/apisx/v1alpha1"
	"sigs.k8s.io/gateway-api/conformance/utils/kubernetes"
	confsuite "sigs.k8s.io/gateway-api/conformance/utils/suite"
	"sigs.k8s.io/gateway-api/pkg/features"
)

func init() {
	ConformanceTests = append(ConformanceTests, XBackendPreserveForeignStatus)
}

var XBackendPreserveForeignStatus = confsuite.ConformanceTest{
	ShortName: "XBackendPreserveForeignStatus",
	Description: "An implementation must not remove or modify XBackend status.ancestors " +
		"entries whose controllerName belongs to another implementation.",
	Features: []features.FeatureName{
		features.SupportGateway,
		features.SupportHTTPRoute,
		features.SupportBackend,
	},
	Manifests:   []string{"tests/xbackend-preserve-foreign-status.yaml"},
	Provisional: true,
	Test: func(t *testing.T, suite *confsuite.ConformanceTestSuite) {
		ns := confsuite.InfrastructureNamespace
		routeNN := types.NamespacedName{Name: "xbackend-preserve-foreign-status", Namespace: ns}
		gwNN := types.NamespacedName{Name: "same-namespace", Namespace: ns}
		backendNN := types.NamespacedName{Name: "xbackend-preserve-foreign-status", Namespace: ns}

		kubernetes.NamespacesMustBeReady(t, suite.Client, suite.TimeoutConfig, []string{ns})
		kubernetes.GatewayAndHTTPRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), routeNN)
		kubernetes.HTTPRouteMustHaveResolvedRefsConditionsTrue(t, suite.Client, suite.TimeoutConfig, routeNN, gwNN)
		kubernetes.XBackendMustHaveAcceptedAndResolvedRefs(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, backendNN, gwNN)

		var seeded xv1alpha1.BackendAncestorStatus
		err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
			backend := &xv1alpha1.XBackend{}
			if err := suite.Client.Get(t.Context(), backendNN, backend); err != nil {
				return err
			}
			backend.Status.Ancestors = append(backend.Status.Ancestors, xv1alpha1.BackendAncestorStatus{
				AncestorRef: gatewayv1.ParentReference{
					Group:     new(gatewayv1.Group(gatewayv1.GroupVersion.Group)),
					Kind:      new(gatewayv1.Kind("Gateway")),
					Name:      "unmanaged-gateway",
					Namespace: new(gatewayv1.Namespace(ns)),
				},
				ControllerName: kubernetes.StaleControllerName,
				Conditions: []metav1.Condition{{
					Type:               string(xv1alpha1.BackendConditionAccepted),
					Status:             metav1.ConditionTrue,
					Reason:             string(xv1alpha1.BackendReasonAccepted),
					ObservedGeneration: backend.Generation,
					LastTransitionTime: metav1.Now(),
				}},
			})
			if err := suite.Client.Status().Update(t.Context(), backend); err != nil {
				return err
			}
			// Read the entry back off the update response rather than reusing
			// the value written above: the API server truncates
			// lastTransitionTime to second precision.
			stored := foreignXBackendAncestorStatus(backend.Status.Ancestors)
			if stored == nil {
				return errForeignStatusNotStored
			}
			seeded = *stored
			return nil
		})
		require.NoError(t, err, "error seeding a foreign controller's status entry on XBackend %s", backendNN)

		// Bump the generation so the implementation has to run a full
		// read-modify-write cycle on a status that already holds the seeded entry.
		err = retry.RetryOnConflict(retry.DefaultRetry, func() error {
			backend := &xv1alpha1.XBackend{}
			if getErr := suite.Client.Get(t.Context(), backendNN, backend); getErr != nil {
				return getErr
			}
			backend.Spec.Protocol = new(xv1alpha1.BackendProtocolHTTP)
			return suite.Client.Update(t.Context(), backend)
		})
		require.NoError(t, err, "error updating XBackend %s", backendNN)

		// The implementation's own entry catching up to the bumped generation is
		// what proves it wrote status while the seeded entry was there.
		kubernetes.XBackendMustHaveAcceptedAndResolvedRefs(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, backendNN, gwNN)

		backend := &xv1alpha1.XBackend{}
		require.NoError(t, suite.Client.Get(t.Context(), backendNN, backend), "error fetching XBackend %s", backendNN)
		kubernetes.XBackendMustHaveLatestConditions(t, backend)

		stored := foreignXBackendAncestorStatus(backend.Status.Ancestors)
		require.NotNilf(t, stored, "XBackend %s: status entry owned by %s was removed", backendNN, kubernetes.StaleControllerName)
		require.Equalf(t, seeded, *stored, "XBackend %s: status entry owned by %s was modified", backendNN, kubernetes.StaleControllerName)
	},
}

func foreignXBackendAncestorStatus(ancestors []xv1alpha1.BackendAncestorStatus) *xv1alpha1.BackendAncestorStatus {
	for i := range ancestors {
		if ancestors[i].ControllerName == kubernetes.StaleControllerName {
			return &ancestors[i]
		}
	}

	return nil
}
