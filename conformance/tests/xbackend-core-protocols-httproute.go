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

	"k8s.io/apimachinery/pkg/types"

	"sigs.k8s.io/gateway-api/conformance/utils/http"
	"sigs.k8s.io/gateway-api/conformance/utils/kubernetes"
	confsuite "sigs.k8s.io/gateway-api/conformance/utils/suite"
	"sigs.k8s.io/gateway-api/conformance/utils/tlog"
	"sigs.k8s.io/gateway-api/pkg/features"
)

func init() {
	ConformanceTests = append(ConformanceTests, XBackendCoreProtocolsHTTPRoute)
}

var XBackendCoreProtocolsHTTPRoute = confsuite.ConformanceTest{
	ShortName:   "XBackendCoreProtocolsHTTPRoute",
	Description: "An HTTPRoute referencing EndpointSelector XBackends with core protocols (omitted, HTTP, HTTP11, H2C) routes traffic using the configured backend protocol",
	Features: []features.FeatureName{
		features.SupportGateway,
		features.SupportHTTPRoute,
		features.SupportBackend,
	},
	Manifests: []string{"tests/xbackend-core-protocols-httproute.yaml"},
	Test: func(t *testing.T, suite *confsuite.ConformanceTestSuite) {
		ns := confsuite.InfrastructureNamespace
		routeNN := types.NamespacedName{Name: "xbackend-core-protocols-httproute", Namespace: ns}
		gwNN := types.NamespacedName{Name: "same-namespace", Namespace: ns}

		testCases := []struct {
			name            string
			backendName     string
			path            string
			wantBackendProt string
		}{
			{
				name:        "protocol omitted defaults to HTTP",
				backendName: "xbackend-proto-default",
				path:        "/xbackend-proto-default",
			},
			{
				name:        "protocol HTTP",
				backendName: "xbackend-proto-http",
				path:        "/xbackend-proto-http",
			},
			{
				name:            "protocol HTTP11 reaches backend over HTTP/1.1",
				backendName:     "xbackend-proto-http11",
				path:            "/xbackend-proto-http11",
				wantBackendProt: "HTTP/1.1",
			},
			{
				name:            "protocol H2C reaches backend over HTTP/2.0",
				backendName:     "xbackend-proto-h2c",
				path:            "/xbackend-proto-h2c",
				wantBackendProt: "HTTP/2.0",
			},
		}

		kubernetes.NamespacesMustBeReady(t, suite.Client, suite.TimeoutConfig, []string{ns})

		gwAddr := kubernetes.GatewayAndHTTPRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), routeNN)
		kubernetes.HTTPRouteMustHaveResolvedRefsConditionsTrue(t, suite.Client, suite.TimeoutConfig, routeNN, gwNN)

		for _, tc := range testCases {
			backendNN := types.NamespacedName{Name: tc.backendName, Namespace: ns}
			kubernetes.XBackendMustHaveAcceptedAndResolvedRefs(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, backendNN, gwNN)
		}

		for _, tc := range testCases {
			t.Run(tc.name, func(t *testing.T) {
				expected := http.ExpectedResponse{
					Request:   http.Request{Path: tc.path},
					Response:  http.Response{StatusCodes: []int{200}},
					Backend:   "xbackend-core-proto-echo",
					Namespace: ns,
				}
				if tc.wantBackendProt == "" {
					http.MakeRequestAndExpectEventuallyConsistentResponse(t, suite.RoundTripper, suite.TimeoutConfig, gwAddr, expected)
				} else {
					req := http.MakeRequest(t, &expected, gwAddr, "HTTP", "http")
					http.AwaitConvergence(t, suite.TimeoutConfig, func(elapsed time.Duration) bool {
						cReq, cRes, err := suite.RoundTripper.CaptureRoundTrip(req)
						if err != nil {
							tlog.Logf(t, "Request failed, not ready yet: %v (after %v)", err, elapsed)
							return false
						}
						if err := http.CompareRoundTrip(t, &req, cReq, cRes, expected); err != nil {
							tlog.Logf(t, "Response expectation failed, not ready yet: %v (after %v)", err, elapsed)
							return false
						}
						// cReq.Protocol is r.Proto echoed by echo-basic, reflecting the gateway-to-backend wire protocol.
						if cReq.Protocol != tc.wantBackendProt {
							tlog.Logf(t, "Expected backend request protocol %q, got %q (after %v)", tc.wantBackendProt, cReq.Protocol, elapsed)
							return false
						}
						return true
					})
				}

				backendNN := types.NamespacedName{Name: tc.backendName, Namespace: ns}
				kubernetes.ValidateXBackendGeneratedServices(t, suite.Client, suite.TimeoutConfig, backendNN, suite.ControllerName)
			})
		}
	},
}
