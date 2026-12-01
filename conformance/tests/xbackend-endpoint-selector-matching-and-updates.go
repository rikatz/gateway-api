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
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"sigs.k8s.io/gateway-api/conformance/utils/http"
	"sigs.k8s.io/gateway-api/conformance/utils/kubernetes"
	confsuite "sigs.k8s.io/gateway-api/conformance/utils/suite"
	"sigs.k8s.io/gateway-api/conformance/utils/tlog"
	"sigs.k8s.io/gateway-api/conformance/utils/weight"
	"sigs.k8s.io/gateway-api/pkg/features"
)

func init() {
	ConformanceTests = append(ConformanceTests, XBackendEndpointSelectorMatchingAndUpdates)
}

var XBackendEndpointSelectorMatchingAndUpdates = confsuite.ConformanceTest{
	ShortName:   "XBackendEndpointSelectorMatchingAndUpdates",
	Description: "An EndpointSelector XBackend evaluates matchLabels with AND semantics and dynamically updates its endpoints as pod labels change",
	Features: []features.FeatureName{
		features.SupportGateway,
		features.SupportHTTPRoute,
		features.SupportBackend,
	},
	Manifests: []string{"tests/xbackend-endpoint-selector-matching-and-updates.yaml"},
	Test: func(t *testing.T, suite *confsuite.ConformanceTestSuite) {
		ns := confsuite.InfrastructureNamespace
		routeNN := types.NamespacedName{Name: "xbackend-matching-and-updates", Namespace: ns}
		gwNN := types.NamespacedName{Name: "same-namespace", Namespace: ns}
		multiBackendNN := types.NamespacedName{Name: "xbackend-match-multi", Namespace: ns}
		dynamicBackendNN := types.NamespacedName{Name: "xbackend-match-dynamic", Namespace: ns}

		kubernetes.NamespacesMustBeReady(t, suite.Client, suite.TimeoutConfig, []string{ns})

		gwAddr := kubernetes.GatewayAndHTTPRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), routeNN)
		kubernetes.HTTPRouteMustHaveResolvedRefsConditionsTrue(t, suite.Client, suite.TimeoutConfig, routeNN, gwNN)
		kubernetes.XBackendMustHaveAcceptedAndResolvedRefs(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, multiBackendNN, gwNN)
		kubernetes.XBackendMustHaveAcceptedAndResolvedRefs(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, dynamicBackendNN, gwNN)

		t.Run("Multi-label matchLabels selects only pods matching all labels", func(t *testing.T) {
			expected := http.ExpectedResponse{
				Request:   http.Request{Path: "/xbackend-match-labels"},
				Response:  http.Response{StatusCodes: []int{200}},
				Backend:   "xbackend-match-tier-a",
				Namespace: ns,
			}
			http.MakeRequestAndExpectEventuallyConsistentResponse(t, suite.RoundTripper, suite.TimeoutConfig, gwAddr, expected)

			const sampleRequests = 30
			var sampleErr error
			for attempt := range weight.MaxTestRetries {
				sampleErr = nil
				for range sampleRequests {
					uniqueExpected := expected
					require.NoError(t, http.AddEntropy(&uniqueExpected))
					req := http.MakeRequest(t, &uniqueExpected, gwAddr, "HTTP", "http")
					cReq, cRes, err := suite.RoundTripper.CaptureRoundTrip(req)
					if err != nil {
						sampleErr = fmt.Errorf("failed to roundtrip request: %w", err)
						tlog.Logf(t, "Multi-label sample check failed (%d/%d): %v", attempt+1, weight.MaxTestRetries, sampleErr)
						break
					}
					require.Falsef(t, strings.HasPrefix(cReq.Pod, "xbackend-match-tier-b"), "unexpected traffic routed to non-matching pod %q", cReq.Pod)
					if err := http.CompareRoundTrip(t, &req, cReq, cRes, expected); err != nil {
						sampleErr = fmt.Errorf("response expectation failed: %w", err)
						tlog.Logf(t, "Multi-label sample check failed (%d/%d): %v", attempt+1, weight.MaxTestRetries, sampleErr)
						break
					}
					require.Truef(t, strings.HasPrefix(cReq.Pod, "xbackend-match-tier-a"), "expected pod prefix xbackend-match-tier-a, got %q", cReq.Pod)
				}
				if sampleErr == nil {
					break
				}
			}
			require.NoError(t, sampleErr, "multi-label matchLabels sample verification failed after %d attempts", weight.MaxTestRetries)

			kubernetes.ValidateXBackendGeneratedServices(t, suite.Client, suite.TimeoutConfig, multiBackendNN, suite.ControllerName)
		})

		t.Run("Endpoints update dynamically when pod labels change", func(t *testing.T) {
			http.MakeRequestAndExpectEventuallyConsistentResponse(t, suite.RoundTripper, suite.TimeoutConfig, gwAddr, http.ExpectedResponse{
				Request:   http.Request{Path: "/xbackend-match-dynamic"},
				Response:  http.Response{StatusCodes: []int{200}},
				Backend:   "xbackend-dyn-a",
				Namespace: ns,
			})

			patchPodsLabel := func(ctx context.Context, workloadLabel, poolValue string) error {
				podList := &corev1.PodList{}
				if err := suite.Client.List(ctx, podList,
					client.InNamespace(ns),
					client.MatchingLabels{"workload": workloadLabel},
				); err != nil {
					return fmt.Errorf("error listing pods with workload=%s: %w", workloadLabel, err)
				}
				var patched int
				for i := range podList.Items {
					if podList.Items[i].DeletionTimestamp != nil {
						continue
					}
					podNN := types.NamespacedName{Name: podList.Items[i].Name, Namespace: ns}
					err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
						pod := &corev1.Pod{}
						if getErr := suite.Client.Get(ctx, podNN, pod); getErr != nil {
							return getErr
						}
						orig := pod.DeepCopy()
						if pod.Labels == nil {
							pod.Labels = map[string]string{}
						}
						pod.Labels["xbackend-dyn-pool"] = poolValue
						return suite.Client.Patch(ctx, pod, client.MergeFrom(orig))
					})
					if err != nil {
						return fmt.Errorf("error updating label on pod %s: %w", podNN, err)
					}
					patched++
				}
				if patched == 0 {
					return fmt.Errorf("expected at least one running pod with workload=%s", workloadLabel)
				}
				return nil
			}

			// Restore original pod labels on cleanup so re-runs with -cleanup-test-resources=false start cleanly.
			// Use context.Background() because t.Context() is canceled before t.Cleanup callbacks run.
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.Background(), suite.TimeoutConfig.CreateTimeout)
				defer cancel()
				if err := patchPodsLabel(ctx, "xbackend-dyn-a", "blue"); err != nil {
					tlog.Logf(t, "failed to restore label on xbackend-dyn-a pods: %v", err)
				}
				if err := patchPodsLabel(ctx, "xbackend-dyn-b", "green"); err != nil {
					tlog.Logf(t, "failed to restore label on xbackend-dyn-b pods: %v", err)
				}
			})

			// Label xbackend-dyn-b into the active pool before moving xbackend-dyn-a to standby
			// to avoid a zero-endpoint window without mutating the XBackend or HTTPRoute.
			require.NoError(t, patchPodsLabel(t.Context(), "xbackend-dyn-b", "blue"))
			require.NoError(t, patchPodsLabel(t.Context(), "xbackend-dyn-a", "standby"))

			http.MakeRequestAndExpectEventuallyConsistentResponse(t, suite.RoundTripper, suite.TimeoutConfig, gwAddr, http.ExpectedResponse{
				Request:   http.Request{Path: "/xbackend-match-dynamic"},
				Response:  http.Response{StatusCodes: []int{200}},
				Backend:   "xbackend-dyn-b",
				Namespace: ns,
			})

			kubernetes.ValidateXBackendGeneratedServices(t, suite.Client, suite.TimeoutConfig, dynamicBackendNN, suite.ControllerName)
		})
	},
}
