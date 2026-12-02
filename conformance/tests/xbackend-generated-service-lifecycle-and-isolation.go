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
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/wait"

	v1 "sigs.k8s.io/gateway-api/apis/v1"
	xv1alpha1 "sigs.k8s.io/gateway-api/apisx/v1alpha1"
	"sigs.k8s.io/gateway-api/conformance/utils/http"
	"sigs.k8s.io/gateway-api/conformance/utils/kubernetes"
	confsuite "sigs.k8s.io/gateway-api/conformance/utils/suite"
	"sigs.k8s.io/gateway-api/pkg/features"
)

func init() {
	ConformanceTests = append(ConformanceTests, XBackendGeneratedServiceLifecycleAndIsolation)
}

var XBackendGeneratedServiceLifecycleAndIsolation = confsuite.ConformanceTest{
	ShortName:   "XBackendGeneratedServiceLifecycleAndIsolation",
	Description: "An implementation ignores Services annotated for foreign controllers, including when the XBackend is deleted, and enforces generated Service invariants",
	Features: []features.FeatureName{
		features.SupportGateway,
		features.SupportHTTPRoute,
		features.SupportBackend,
	},
	Manifests: []string{"tests/xbackend-generated-service-lifecycle-and-isolation.yaml"},
	Test: func(t *testing.T, suite *confsuite.ConformanceTestSuite) {
		const foreignController = "foreign-controller.example.io/test-controller"

		ns := confsuite.InfrastructureNamespace
		gwNN := types.NamespacedName{Name: "same-namespace", Namespace: ns}
		routeNN := types.NamespacedName{Name: "xbackend-service-isolation", Namespace: ns}
		backendNN := types.NamespacedName{Name: "xbackend-iso-target", Namespace: ns}
		foreignWrongNN := types.NamespacedName{Name: "xbackend-foreign-controller-svc", Namespace: ns}
		foreignSameSelNN := types.NamespacedName{Name: "xbackend-foreign-same-selector-svc", Namespace: ns}

		assertForeignServiceIntact := func(t *testing.T, svcNN types.NamespacedName, wantSelector map[string]string) {
			t.Helper()
			svc := &corev1.Service{}
			require.NoErrorf(t, suite.Client.Get(t.Context(), svcNN, svc), "foreign Service %s should still exist", svcNN)
			require.Equalf(t, foreignController, svc.Annotations[xv1alpha1.ControllerNameAnnotationKey], "foreign Service %s controller-name annotation was modified", svcNN)
			require.Equalf(t, corev1.ClusterIPNone, svc.Spec.ClusterIP, "foreign Service %s clusterIP was modified", svcNN)
			require.Equalf(t, wantSelector, svc.Spec.Selector, "foreign Service %s selector was modified", svcNN)
			require.Lenf(t, svc.Spec.Ports, 1, "foreign Service %s ports were modified", svcNN)
			require.Equalf(t, int32(80), svc.Spec.Ports[0].Port, "foreign Service %s port was modified", svcNN)
			require.Equalf(t, intstr.FromInt32(9999), svc.Spec.Ports[0].TargetPort, "foreign Service %s targetPort was modified", svcNN)
		}

		kubernetes.NamespacesMustBeReady(t, suite.Client, suite.TimeoutConfig, []string{ns})

		gwAddr := kubernetes.GatewayAndHTTPRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), routeNN)
		kubernetes.HTTPRouteMustHaveResolvedRefsConditionsTrue(t, suite.Client, suite.TimeoutConfig, routeNN, gwNN)
		kubernetes.XBackendMustHaveAcceptedAndResolvedRefs(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, backendNN, gwNN)

		t.Run("Traffic ignores foreign-controller Services and reaches XBackend pods", func(t *testing.T) {
			http.MakeRequestAndExpectEventuallyConsistentResponse(t, suite.RoundTripper, suite.TimeoutConfig, gwAddr, http.ExpectedResponse{
				Request:   http.Request{Path: "/xbackend-service-isolation"},
				Response:  http.Response{StatusCode: 200},
				Backend:   "xbackend-iso-good",
				Namespace: ns,
			})
		})

		t.Run("Foreign-controller Services are not mutated and generated Service invariants hold", func(t *testing.T) {
			assertForeignServiceIntact(t, foreignWrongNN, map[string]string{"app": "xbackend-iso-wrong"})
			assertForeignServiceIntact(t, foreignSameSelNN, map[string]string{"app": "xbackend-iso-good"})
			kubernetes.ValidateXBackendGeneratedServices(t, suite.Client, suite.TimeoutConfig, backendNN, suite.ControllerName)
		})

		t.Run("Foreign-controller Services remain intact when XBackend is deleted", func(t *testing.T) {
			// Applier's deleteAndWait cleanup tolerates NotFound for resources deleted here.
			route := &v1.HTTPRoute{}
			require.NoError(t, suite.Client.Get(t.Context(), routeNN, route), "error fetching HTTPRoute %s", routeNN)
			require.NoError(t, suite.Client.Delete(t.Context(), route), "error deleting HTTPRoute %s", routeNN)
			backend := &xv1alpha1.XBackend{}
			require.NoError(t, suite.Client.Get(t.Context(), backendNN, backend), "error fetching XBackend %s", backendNN)
			require.NoError(t, suite.Client.Delete(t.Context(), backend), "error deleting XBackend %s", backendNN)

			// Finalizer-based implementations finish their cleanup before the XBackend disappears.
			waitErr := wait.PollUntilContextTimeout(t.Context(), suite.TimeoutConfig.DefaultPollInterval, suite.TimeoutConfig.DeleteTimeout, true, func(ctx context.Context) (bool, error) {
				return apierrors.IsNotFound(suite.Client.Get(ctx, backendNN, &xv1alpha1.XBackend{})), nil
			})
			require.NoError(t, waitErr, "error waiting for XBackend %s to be deleted", backendNN)

			assertForeignServiceIntact(t, foreignWrongNN, map[string]string{"app": "xbackend-iso-wrong"})
			assertForeignServiceIntact(t, foreignSameSelNN, map[string]string{"app": "xbackend-iso-good"})
		})
	},
}
