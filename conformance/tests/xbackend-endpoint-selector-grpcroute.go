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

	pb "sigs.k8s.io/gateway-api-conformance-images/echo-basic/grpcechoserver"
	v1 "sigs.k8s.io/gateway-api/apis/v1"
	"sigs.k8s.io/gateway-api/conformance/utils/grpc"
	"sigs.k8s.io/gateway-api/conformance/utils/kubernetes"
	confsuite "sigs.k8s.io/gateway-api/conformance/utils/suite"
	"sigs.k8s.io/gateway-api/pkg/features"
)

func init() {
	ConformanceTests = append(ConformanceTests, XBackendEndpointSelectorGRPCRoute)
}

var XBackendEndpointSelectorGRPCRoute = confsuite.ConformanceTest{
	ShortName:   "XBackendEndpointSelectorGRPCRoute",
	Description: "A GRPCRoute referencing EndpointSelector XBackends (with omitted protocol and explicit H2C) routes gRPC traffic to selected Service-less pods",
	Features: []features.FeatureName{
		features.SupportGateway,
		features.SupportGRPCRoute,
		features.SupportBackend,
	},
	Manifests: []string{"tests/xbackend-endpoint-selector-grpcroute.yaml"},
	Test: func(t *testing.T, suite *confsuite.ConformanceTestSuite) {
		ns := confsuite.InfrastructureNamespace
		routeNN := types.NamespacedName{Name: "xbackend-endpoint-selector-grpcroute", Namespace: ns}
		gwNN := types.NamespacedName{Name: "same-namespace", Namespace: ns}
		defaultBackendNN := types.NamespacedName{Name: "xbackend-grpc-default", Namespace: ns}
		h2cBackendNN := types.NamespacedName{Name: "xbackend-grpc-h2c", Namespace: ns}

		kubernetes.NamespacesMustBeReady(t, suite.Client, suite.TimeoutConfig, []string{ns})

		gwAddr := kubernetes.GatewayAndRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), &v1.GRPCRoute{}, true, routeNN)
		kubernetes.RouteMustHaveParents(t, suite.Client, suite.TimeoutConfig, routeNN, []v1.RouteParentStatus{{
			ParentRef: v1.ParentReference{
				Group:     new(v1.Group(v1.GroupVersion.Group)),
				Kind:      new(v1.Kind("Gateway")),
				Name:      v1.ObjectName(gwNN.Name),
				Namespace: new(v1.Namespace(ns)),
			},
			ControllerName: v1.GatewayController(suite.ControllerName),
			Conditions: []metav1.Condition{
				{
					Type:   string(v1.RouteConditionAccepted),
					Status: metav1.ConditionTrue,
					Reason: string(v1.RouteReasonAccepted),
				},
				{
					Type:   string(v1.RouteConditionResolvedRefs),
					Status: metav1.ConditionTrue,
					Reason: string(v1.RouteReasonResolvedRefs),
				},
			},
		}}, false, &v1.GRPCRoute{})

		kubernetes.XBackendMustHaveAcceptedAndResolvedRefs(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, defaultBackendNN, gwNN)
		kubernetes.XBackendMustHaveAcceptedAndResolvedRefs(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, h2cBackendNN, gwNN)

		const authority = "xbackend-grpc.example.com"
		t.Run("gRPC Echo reaches EndpointSelector XBackend with omitted protocol", func(t *testing.T) {
			grpc.MakeRequestAndExpectEventuallyConsistentResponse(t, suite.GRPCClient, suite.TimeoutConfig, gwAddr, grpc.ExpectedResponse{
				EchoRequest: &pb.EchoRequest{},
				RequestMetadata: &grpc.RequestMetadata{
					Authority: authority,
				},
				Backend:   "xbackend-grpc-default-echo",
				Namespace: ns,
			})
			kubernetes.ValidateXBackendGeneratedServices(t, suite.Client, suite.TimeoutConfig, defaultBackendNN, suite.ControllerName)
		})

		t.Run("gRPC EchoTwo reaches EndpointSelector XBackend with protocol H2C", func(t *testing.T) {
			grpc.MakeRequestAndExpectEventuallyConsistentResponse(t, suite.GRPCClient, suite.TimeoutConfig, gwAddr, grpc.ExpectedResponse{
				EchoTwoRequest: &pb.EchoRequest{},
				RequestMetadata: &grpc.RequestMetadata{
					Authority: authority,
				},
				Backend:   "xbackend-grpc-h2c-echo",
				Namespace: ns,
			})
			kubernetes.ValidateXBackendGeneratedServices(t, suite.Client, suite.TimeoutConfig, h2cBackendNN, suite.ControllerName)
		})
	},
}
