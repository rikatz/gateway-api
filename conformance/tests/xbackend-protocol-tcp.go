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

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	v1 "sigs.k8s.io/gateway-api/apis/v1"
	"sigs.k8s.io/gateway-api/conformance/utils/kubernetes"
	confsuite "sigs.k8s.io/gateway-api/conformance/utils/suite"
	"sigs.k8s.io/gateway-api/conformance/utils/tcp"
	"sigs.k8s.io/gateway-api/pkg/features"
)

func init() {
	ConformanceTests = append(ConformanceTests, XBackendProtocolTCP)
}

var XBackendProtocolTCP = confsuite.ConformanceTest{
	ShortName:   "XBackendProtocolTCP",
	Description: "A TCPRoute referencing an EndpointSelector XBackend with explicit protocol TCP routes TCP traffic to selected Service-less pods",
	Features: []features.FeatureName{
		features.SupportGateway,
		features.SupportTCPRoute,
		features.SupportBackend,
		features.SupportBackendProtocolTCP,
	},
	Manifests: []string{"tests/xbackend-protocol-tcp.yaml"},
	Test: func(t *testing.T, suite *confsuite.ConformanceTestSuite) {
		ns := confsuite.InfrastructureNamespace
		gwNN := types.NamespacedName{Name: "xbackend-proto-tcp-gateway", Namespace: ns}
		routeNN := types.NamespacedName{Name: "xbackend-protocol-tcp", Namespace: ns}
		backendNN := types.NamespacedName{Name: "xbackend-proto-tcp", Namespace: ns}

		kubernetes.NamespacesMustBeReady(t, suite.Client, suite.TimeoutConfig, []string{ns})

		gwAddr := kubernetes.GatewayAndTCPRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN, "tcp"), routeNN)
		kubernetes.TCPRouteMustHaveCondition(t, suite.Client, suite.TimeoutConfig, routeNN, gwNN, metav1.Condition{
			Type:   string(v1.RouteConditionResolvedRefs),
			Status: metav1.ConditionTrue,
			Reason: string(v1.RouteReasonResolvedRefs),
		})
		kubernetes.XBackendMustHaveAcceptedAndResolvedRefs(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, backendNN, gwNN)

		t.Run("TCP request should reach EndpointSelector XBackend with protocol TCP", func(t *testing.T) {
			tcp.MakeTCPRequestAndExpectEventuallyValidResponse(t, suite.TimeoutConfig, gwAddr, nil, "", false, tcp.ExpectedResponse{
				BackendIsTLS: false,
				Backend:      "xbackend-proto-tcp-echo",
				Namespace:    ns,
			})
		})

		t.Run("Generated Service invariants hold", func(t *testing.T) {
			kubernetes.ValidateXBackendGeneratedServices(t, suite.Client, suite.TimeoutConfig, backendNN, suite.ControllerName)
		})
	},
}
