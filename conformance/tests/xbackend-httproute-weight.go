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
	"fmt"
	"testing"

	"k8s.io/apimachinery/pkg/types"

	"sigs.k8s.io/gateway-api/conformance/utils/http"
	"sigs.k8s.io/gateway-api/conformance/utils/kubernetes"
	confsuite "sigs.k8s.io/gateway-api/conformance/utils/suite"
	"sigs.k8s.io/gateway-api/conformance/utils/weight"
	"sigs.k8s.io/gateway-api/pkg/features"
)

func init() {
	ConformanceTests = append(ConformanceTests, XBackendHTTPRouteWeight)
}

var XBackendHTTPRouteWeight = confsuite.ConformanceTest{
	ShortName:   "XBackendHTTPRouteWeight",
	Description: "An HTTPRoute splits weighted traffic across multiple XBackends and across mixed Service and XBackend backendRefs",
	Manifests:   []string{"tests/xbackend-httproute-weight.yaml"},
	Features: []features.FeatureName{
		features.SupportGateway,
		features.SupportHTTPRoute,
		features.SupportBackend,
	},
	Test: func(t *testing.T, suite *confsuite.ConformanceTestSuite) {
		ns := confsuite.InfrastructureNamespace
		routeNN := types.NamespacedName{Name: "xbackend-httproute-weight", Namespace: ns}
		gwNN := types.NamespacedName{Name: "same-namespace", Namespace: ns}
		backendV1NN := types.NamespacedName{Name: "xbackend-weight-v1", Namespace: ns}
		backendV2NN := types.NamespacedName{Name: "xbackend-weight-v2", Namespace: ns}
		backendV3NN := types.NamespacedName{Name: "xbackend-weight-v3", Namespace: ns}

		kubernetes.NamespacesMustBeReady(t, suite.Client, suite.TimeoutConfig, []string{ns})

		gwAddr := kubernetes.GatewayAndHTTPRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), routeNN)
		kubernetes.HTTPRouteMustHaveResolvedRefsConditionsTrue(t, suite.Client, suite.TimeoutConfig, routeNN, gwNN)

		for _, backendNN := range []types.NamespacedName{backendV1NN, backendV2NN, backendV3NN} {
			kubernetes.XBackendMustHaveAcceptedAndResolvedRefs(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, backendNN, gwNN)
		}

		assertWeightedDistribution := func(t *testing.T, path string, expectedWeights map[string]float64) {
			t.Helper()
			expected := http.ExpectedResponse{
				Request: http.Request{Path: path},
				Response: http.Response{
					StatusCodes: []int{200},
				},
				Namespace: ns,
			}

			http.MakeRequestAndExpectEventuallyConsistentResponse(t, suite.RoundTripper, suite.TimeoutConfig, gwAddr, expected)

			sender := weight.NewFunctionBasedSender(func() (string, error) {
				uniqueExpected := expected
				if err := http.AddEntropy(&uniqueExpected); err != nil {
					return "", fmt.Errorf("error adding entropy: %w", err)
				}
				req := http.MakeRequest(t, &uniqueExpected, gwAddr, "HTTP", "http")
				cReq, cRes, err := suite.RoundTripper.CaptureRoundTrip(req)
				if err != nil {
					return "", fmt.Errorf("failed to roundtrip request: %w", err)
				}
				if err := http.CompareRoundTrip(t, &req, cReq, cRes, expected); err != nil {
					return "", fmt.Errorf("response expectation failed for request: %w", err)
				}
				return cReq.Pod, nil
			})

			for i := range weight.MaxTestRetries {
				if err := weight.TestWeightedDistribution(sender, expectedWeights); err != nil {
					t.Logf("Traffic distribution test failed (%d/%d): %s", i+1, weight.MaxTestRetries, err)
				} else {
					return
				}
			}
			t.Fatal("Weighted distribution tests failed")
		}

		t.Run("Weighted split across three XBackends", func(t *testing.T) {
			assertWeightedDistribution(t, "/xbackend-weight", map[string]float64{
				"xbackend-weight-v1": 0.7,
				"xbackend-weight-v2": 0.3,
				"xbackend-weight-v3": 0.0,
			})
		})

		t.Run("Weighted split across mixed Service and XBackend backendRefs", func(t *testing.T) {
			assertWeightedDistribution(t, "/xbackend-weight-mixed", map[string]float64{
				confsuite.InfraBackendServiceNameV1: 0.5,
				"xbackend-weight-v1":                0.5,
			})
		})

		t.Run("Generated Service invariants hold", func(t *testing.T) {
			for _, backendNN := range []types.NamespacedName{backendV1NN, backendV2NN, backendV3NN} {
				kubernetes.ValidateXBackendGeneratedServices(t, suite.Client, suite.TimeoutConfig, backendNN, suite.ControllerName)
			}
		})
	},
}
