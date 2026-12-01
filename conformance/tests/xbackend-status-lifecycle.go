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
	"time"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/retry"

	v1 "sigs.k8s.io/gateway-api/apis/v1"
	xv1alpha1 "sigs.k8s.io/gateway-api/apisx/v1alpha1"
	"sigs.k8s.io/gateway-api/conformance/utils/http"
	"sigs.k8s.io/gateway-api/conformance/utils/kubernetes"
	confsuite "sigs.k8s.io/gateway-api/conformance/utils/suite"
	"sigs.k8s.io/gateway-api/conformance/utils/tlog"
	"sigs.k8s.io/gateway-api/pkg/features"
)

func init() {
	ConformanceTests = append(ConformanceTests, XBackendStatusLifecycle)
}

var XBackendStatusLifecycle = confsuite.ConformanceTest{
	ShortName:   "XBackendStatusLifecycle",
	Description: "An XBackend updates observedGeneration when its spec changes and removes its Gateway ancestor status entry when no longer referenced",
	Features: []features.FeatureName{
		features.SupportGateway,
		features.SupportHTTPRoute,
		features.SupportBackend,
	},
	Manifests: []string{"tests/xbackend-status-lifecycle.yaml"},
	Test: func(t *testing.T, suite *confsuite.ConformanceTestSuite) {
		ns := confsuite.InfrastructureNamespace
		gwNN := types.NamespacedName{Name: "same-namespace", Namespace: ns}
		routeNN := types.NamespacedName{Name: "xbackend-status-lifecycle", Namespace: ns}
		backendNN := types.NamespacedName{Name: "xbackend-lifecycle", Namespace: ns}

		kubernetes.NamespacesMustBeReady(t, suite.Client, suite.TimeoutConfig, []string{ns})

		gwAddr := kubernetes.GatewayAndHTTPRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), routeNN)
		kubernetes.HTTPRouteMustHaveResolvedRefsConditionsTrue(t, suite.Client, suite.TimeoutConfig, routeNN, gwNN)
		kubernetes.XBackendMustHaveAcceptedAndResolvedRefs(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, backendNN, gwNN)

		expected := http.ExpectedResponse{
			Request:   http.Request{Path: "/xbackend-lifecycle"},
			Response:  http.Response{StatusCodes: []int{200}},
			Backend:   "xbackend-lifecycle-echo",
			Namespace: ns,
		}
		http.MakeRequestAndExpectEventuallyConsistentResponse(t, suite.RoundTripper, suite.TimeoutConfig, gwAddr, expected)

		t.Run("observedGeneration increments and updated protocol and port take effect", func(t *testing.T) {
			original := &xv1alpha1.XBackend{}
			require.NoError(t, suite.Client.Get(t.Context(), backendNN, original), "error fetching XBackend %s", backendNN)
			kubernetes.XBackendMustHaveLatestConditions(t, original)

			awaitBackendProtocol := func(wantProto string) {
				t.Helper()
				req := http.MakeRequest(t, &expected, gwAddr, "HTTP", "http")
				http.AwaitConvergence(t, suite.TimeoutConfig, func(elapsed time.Duration) bool {
					cReq, cRes, rtErr := suite.RoundTripper.CaptureRoundTrip(req)
					if rtErr != nil {
						tlog.Logf(t, "Request failed, not ready yet: %v (after %v)", rtErr, elapsed)
						return false
					}
					if cmpErr := http.CompareRoundTrip(t, &req, cReq, cRes, expected); cmpErr != nil {
						tlog.Logf(t, "Response expectation failed, not ready yet: %v (after %v)", cmpErr, elapsed)
						return false
					}
					// cReq.Protocol is r.Proto echoed by echo-basic, reflecting the gateway-to-backend wire protocol.
					if cReq.Protocol != wantProto {
						tlog.Logf(t, "Expected updated backend protocol %s, got %q (after %v)", wantProto, cReq.Protocol, elapsed)
						return false
					}
					return true
				})
			}

			// Update 1: update protocol only (HTTP11 on port 3000).
			err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
				backend := &xv1alpha1.XBackend{}
				if getErr := suite.Client.Get(t.Context(), backendNN, backend); getErr != nil {
					return getErr
				}
				backend.Spec.Protocol = new(xv1alpha1.BackendProtocolHTTP11)
				return suite.Client.Update(t.Context(), backend)
			})
			require.NoError(t, err, "error updating protocol on XBackend %s", backendNN)

			kubernetes.XBackendMustHaveAcceptedAndResolvedRefs(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, backendNN, gwNN)

			afterProtocolUpdate := &xv1alpha1.XBackend{}
			require.NoError(t, suite.Client.Get(t.Context(), backendNN, afterProtocolUpdate), "error fetching updated XBackend %s", backendNN)
			require.Greater(t, afterProtocolUpdate.Generation, original.Generation, "generation should increment after protocol update")
			kubernetes.XBackendMustHaveLatestConditions(t, afterProtocolUpdate)
			awaitBackendProtocol("HTTP/1.1")

			// Update 2: update port to 3001 and protocol to H2C.
			err = retry.RetryOnConflict(retry.DefaultRetry, func() error {
				backend := &xv1alpha1.XBackend{}
				if getErr := suite.Client.Get(t.Context(), backendNN, backend); getErr != nil {
					return getErr
				}
				backend.Spec.Port.Number = 3001
				backend.Spec.Protocol = new(xv1alpha1.BackendProtocolH2C)
				return suite.Client.Update(t.Context(), backend)
			})
			require.NoError(t, err, "error updating port and protocol on XBackend %s", backendNN)

			kubernetes.XBackendMustHaveAcceptedAndResolvedRefs(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, backendNN, gwNN)

			afterPortUpdate := &xv1alpha1.XBackend{}
			require.NoError(t, suite.Client.Get(t.Context(), backendNN, afterPortUpdate), "error fetching updated XBackend %s", backendNN)
			require.Greater(t, afterPortUpdate.Generation, afterProtocolUpdate.Generation, "generation should increment after port update")
			kubernetes.XBackendMustHaveLatestConditions(t, afterPortUpdate)
			awaitBackendProtocol("HTTP/2.0")

			kubernetes.ValidateXBackendGeneratedServices(t, suite.Client, suite.TimeoutConfig, backendNN, suite.ControllerName)
		})

		t.Run("Ancestor status entry is removed when referencing HTTPRoute is deleted", func(t *testing.T) {
			route := &v1.HTTPRoute{}
			require.NoError(t, suite.Client.Get(t.Context(), routeNN, route), "error fetching HTTPRoute %s", routeNN)
			require.NoError(t, suite.Client.Delete(t.Context(), route), "error deleting HTTPRoute %s", routeNN)

			kubernetes.XBackendMustNotHaveAncestor(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, backendNN, gwNN)
		})
	},
}
