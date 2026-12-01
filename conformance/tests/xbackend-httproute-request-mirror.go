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

	"github.com/google/uuid"
	"k8s.io/apimachinery/pkg/types"

	"sigs.k8s.io/gateway-api/conformance/utils/http"
	"sigs.k8s.io/gateway-api/conformance/utils/kubernetes"
	confsuite "sigs.k8s.io/gateway-api/conformance/utils/suite"
	"sigs.k8s.io/gateway-api/pkg/features"
)

func init() {
	ConformanceTests = append(ConformanceTests, XBackendHTTPRouteRequestMirror)
}

var XBackendHTTPRouteRequestMirror = confsuite.ConformanceTest{
	ShortName:   "XBackendHTTPRouteRequestMirror",
	Description: "An HTTPRoute with a RequestMirror filter referencing an EndpointSelector XBackend mirrors requests to the target XBackend pods",
	Manifests:   []string{"tests/xbackend-httproute-request-mirror.yaml"},
	Features: []features.FeatureName{
		features.SupportGateway,
		features.SupportHTTPRoute,
		features.SupportHTTPRouteRequestMirror,
		features.SupportBackend,
	},
	Test: func(t *testing.T, suite *confsuite.ConformanceTestSuite) {
		ns := confsuite.InfrastructureNamespace
		routeNN := types.NamespacedName{Name: "xbackend-request-mirror", Namespace: ns}
		gwNN := types.NamespacedName{Name: "same-namespace", Namespace: ns}
		primaryBackendNN := types.NamespacedName{Name: "xbackend-mirror-primary", Namespace: ns}
		mirrorBackendNN := types.NamespacedName{Name: "xbackend-mirror-target", Namespace: ns}

		kubernetes.NamespacesMustBeReady(t, suite.Client, suite.TimeoutConfig, []string{ns})

		gwAddr := kubernetes.GatewayAndHTTPRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), routeNN)
		kubernetes.HTTPRouteMustHaveResolvedRefsConditionsTrue(t, suite.Client, suite.TimeoutConfig, routeNN, gwNN)
		kubernetes.XBackendMustHaveAcceptedAndResolvedRefs(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, primaryBackendNN, gwNN)
		kubernetes.XBackendMustHaveAcceptedAndResolvedRefs(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, mirrorBackendNN, gwNN)

		t.Run("Request is served by primary XBackend and mirrored to target XBackend", func(t *testing.T) {
			tc := http.ExpectedResponse{
				Request: http.Request{
					Path: "/xbackend-mirror",
				},
				ExpectedRequest: &http.ExpectedRequest{
					Path: "/xbackend-mirror",
				},
				Backend: "xbackend-mirror-primary",
				MirroredTo: []http.MirroredBackend{
					{
						Name:      "xbackend-mirror-target",
						Namespace: ns,
					},
				},
				Namespace: ns,
			}
			if err := tc.AddRequestIDQueryParam(uuid.NewString()); err != nil {
				t.Fatalf("Invalid query in path: %v", err)
			}

			waitForMirroredRequests := http.ExpectMirroredRequest(t, suite.Client, suite.Clientset, tc.MirroredTo, tc.Request.Path, suite.TimeoutConfig)
			defer waitForMirroredRequests()
			http.MakeRequestAndExpectEventuallyConsistentResponse(t, suite.RoundTripper, suite.TimeoutConfig, gwAddr, tc)
		})

		t.Run("Generated Service invariants hold", func(t *testing.T) {
			kubernetes.ValidateXBackendGeneratedServices(t, suite.Client, suite.TimeoutConfig, primaryBackendNN, suite.ControllerName)
			kubernetes.ValidateXBackendGeneratedServices(t, suite.Client, suite.TimeoutConfig, mirrorBackendNN, suite.ControllerName)
		})
	},
}
