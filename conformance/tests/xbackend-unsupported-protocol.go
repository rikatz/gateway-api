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

	xv1alpha1 "sigs.k8s.io/gateway-api/apisx/v1alpha1"
	"sigs.k8s.io/gateway-api/conformance/utils/kubernetes"
	confsuite "sigs.k8s.io/gateway-api/conformance/utils/suite"
	"sigs.k8s.io/gateway-api/pkg/features"
)

func init() {
	ConformanceTests = append(ConformanceTests, XBackendUnsupportedProtocol)
}

var XBackendUnsupportedProtocol = confsuite.ConformanceTest{
	ShortName:   "XBackendUnsupportedProtocol",
	Description: "When the MCP backend protocol is not supported, an XBackend configured with protocol MCP must report Accepted=False with reason UnsupportedProtocol",
	Features: []features.FeatureName{
		features.SupportGateway,
		features.SupportHTTPRoute,
		features.SupportBackend,
	},
	Test: func(t *testing.T, suite *confsuite.ConformanceTestSuite) {
		// Return early rather than calling t.Skip so ConformanceReport Extended.Result stays Success, matching TLSRouteListenerTerminateNotSupported.
		if suite.SupportedFeatures.Has(features.SupportBackendProtocolMCP) {
			return
		}

		suite.Applier.MustApplyWithCleanup(t, suite.Client, suite.TimeoutConfig, "tests/xbackend-unsupported-protocol.yaml", suite.CleanupTestResources)

		ns := confsuite.InfrastructureNamespace
		gwNN := types.NamespacedName{Name: "same-namespace", Namespace: ns}
		backendNN := types.NamespacedName{Name: "xbackend-unsupported-protocol", Namespace: ns}

		t.Run("XBackend with unsupported protocol MCP must have Accepted=False with reason UnsupportedProtocol", func(t *testing.T) {
			kubernetes.XBackendMustHaveCondition(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, backendNN, gwNN, metav1.Condition{
				Type:   string(xv1alpha1.BackendConditionAccepted),
				Status: metav1.ConditionFalse,
				Reason: string(xv1alpha1.BackendReasonUnsupportedProtocol),
			})
		})
	},
}
