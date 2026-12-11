//go:build lifecycle

package lifecycle

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/retry"

	libk8s "canette.dev/lib/k8s"
)

// The controller's status reader reads every live app's workload once a
// minute (statusReadInterval in apps/controller/internal/health/kubestatus.go).
const (
	statusReadInterval = time.Minute
	statusTimeout      = 3 * statusReadInterval
)

// Scenario 6 of #330 (see #332, #334, #349): each status names what
// Kubernetes reports.
func TestStatus(t *testing.T) {
	t.Run("partial-replicas", testPartialReplicas)
	t.Run("failed-rollout-old-serving", testFailedRolloutOldServing)
	t.Run("httproute-rejected", testRouteRejected)
	t.Run("cronjob-never-run", testCronJobNeverRun)
}

// An app serving at reduced capacity reports available below desired, while
// its pods' health stays healthy and the URL answers (#334). A ResourceQuota
// keeps the ReplicaSet from replacing a deleted pod.
func testPartialReplicas(t *testing.T) {
	p := newProject(t, "partial")
	a := newApp(t, p, "web")
	ns := p.namespace()
	setCanetteConfig(t, a, "replicas: 2\n")
	live := deployLive(t, a)
	waitReplicas(t, a, 2, 2)

	limitPods(t, ns, 1)
	pods := appPodUIDs(t, ns, a.Slug)
	if len(pods) != 2 {
		t.Fatalf("app pods = %v, want 2", pods)
	}
	deleteOnePod(t, ns, a.Slug)

	got := waitReplicas(t, a, 2, 1)
	if s := got.KubernetesStatus.Serving; len(s) != 1 || s[0].DeploymentID != live.ID || s[0].ReadyPods != 1 {
		t.Errorf("serving = %+v, want one ready pod of %s", s, live.ID)
	}
	requireHealth(t, a, "healthy", time.Minute)
	requireServing(t, a)

	unlimitPods(t, ns)
	// The ReplicaSet controller backs off after the refused creates (up to
	// about 16 minutes); an update to the ReplicaSet syncs it at once.
	nudgeReplicaSets(t, ns, a.Slug)
	waitReplicas(t, a, 2, 2)
}

// A rollout that fails while the previous deployment still serves: the new
// attempt is failed, the live deployment is still the previous one, and
// Kubernetes reports only its pods as serving (#332). The new pods crash on
// a command stored in the app's config; the rolling update keeps the old pod
// until a new one is available. The stored config also carries the fixture's
// readiness probe: a redeploy runs the stored config only, without the
// repository's canette.yaml, and without a probe a pod that starts and then
// exits counts as available and replaces the old one.
func testFailedRolloutOldServing(t *testing.T) {
	p := newProject(t, "rollout-fail")
	a := newApp(t, p, "web")
	ns := p.namespace()
	live := deployLive(t, a)
	waitServingOnly(t, a, live.ID, statusTimeout)

	setCanetteConfig(t, a, `runtime:
  command: ["sh", "-c", "exit 3"]
healthcheck:
  path: /
  initial_delay: 1
  period: 2
`)
	attempt := redeploy(t, live)
	failed := waitDeployment(t, a, attempt.ID, "failed", deployTimeout)
	if !strings.Contains(failed.ErrorMessage, "rollout failed") {
		t.Errorf("failed rollout's error = %q, want a rollout failure", failed.ErrorMessage)
	}
	// Kubernetes keeps the failed template; its pods never become ready.
	requireWorkloadOf(t, ns, a.Slug, attempt.ID, "")

	time.Sleep(statusReadInterval + pollInterval) // a status read after the failure
	waitServingOnly(t, a, live.ID, 0)
	requireLiveDeployment(t, a, live.ID)
	if d, _ := getDeployment(t, a, live.ID); d.Status != "live" {
		t.Errorf("previous deployment %s is %s, want live", live.ID, d.Status)
	}
	requireServing(t, a)
}

// A route the Gateway rejects fails the deploy with the Gateway's reason, and
// the previous deployment stays the live one (#349, checked at deploy time
// by #368). The test limits the Gateway's listeners to namespaces without a
// label, and labels the app's namespace.
func testRouteRejected(t *testing.T) {
	p := newProject(t, "route-rejected")
	a := newApp(t, p, "web")
	ns := p.namespace()
	live := deployLive(t, a)

	labelNamespace(t, ns, rejectRoutesLabel, "true")
	restrictGatewayListeners(t)
	waitRouteAccepted(t, ns, a.Slug, "False", 2*time.Minute)

	attempt := redeploy(t, live)
	failed := waitDeployment(t, a, attempt.ID, "failed", deployTimeout)
	if !strings.Contains(failed.ErrorMessage, "the Gateway did not accept the HTTPRoute") {
		t.Errorf("deploy's error = %q, want the Gateway's rejection", failed.ErrorMessage)
	}
	t.Logf("rejected deploy: %s", failed.ErrorMessage)
	requireLiveDeployment(t, a, live.ID)
	if d, _ := getDeployment(t, a, live.ID); d.Status != "live" {
		t.Errorf("previous deployment %s is %s, want live", live.ID, d.Status)
	}

	// Once the Gateway accepts the route again, a deploy goes live.
	restoreGatewayListeners(t)
	unlabelNamespace(t, ns, rejectRoutesLabel)
	waitRouteAccepted(t, ns, a.Slug, "True", 2*time.Minute)
	next := redeploy(t, live)
	waitDeployment(t, a, next.ID, "live", deployTimeout)
	requireServing(t, a)
}

// A CronJob that hasn't run yet is present, not suspended, has no last
// schedule and no Job, and the app isn't reported as failed or unhealthy
// (#334).
func testCronJobNeverRun(t *testing.T) {
	p := newProject(t, "cron-new")
	// Once a year, on 1 January: it won't run during the test, unless that
	// runs over midnight on New Year's Eve.
	a := newCronApp(t, p, "cron", "0 0 1 1 *")
	deployLive(t, a)

	var got app
	eventually(t, statusTimeout, pollInterval, "the CronJob's Kubernetes status", func() (bool, error) {
		got = getApp(t, a.ID)
		return got.KubernetesStatus != nil && got.KubernetesStatus.CronJob != nil, nil
	})
	ks := got.KubernetesStatus
	if ks.Workload != "present" {
		t.Errorf("workload %q, want present", ks.Workload)
	}
	if cj := ks.CronJob; cj.Suspended || cj.LastScheduleTime != nil || cj.LastJob != nil {
		t.Errorf("CronJob status %s, want not suspended, never scheduled and no Job", asJSON(cj))
	}
	if got.LifecycleStatus != "live" {
		t.Errorf("app status %q, want live", got.LifecycleStatus)
	}
	if got.RuntimeHealth == "unhealthy" {
		t.Errorf("runtime health unhealthy (%s) for a CronJob that hasn't run", got.RuntimeHealthReason)
	}
}

// waitReplicas waits until the app's Kubernetes status reports desired and
// available replicas, and returns the app.
func waitReplicas(t *testing.T, a app, desired, available int32) app {
	t.Helper()
	var got app
	eventually(t, 5*time.Minute, pollInterval, fmt.Sprintf("%d of %d replicas available", available, desired), func() (bool, error) {
		got = getApp(t, a.ID)
		ks := got.KubernetesStatus
		if ks == nil || ks.Replicas == nil {
			return false, fmt.Errorf("no replica status")
		}
		if ks.Replicas.Desired != desired || ks.Replicas.Available != available {
			return false, fmt.Errorf("replicas %s", asJSON(ks.Replicas))
		}
		return true, nil
	})
	return got
}

// waitServingOnly waits until the app's Kubernetes status reports the pods
// of deploymentID, and only those, as serving (a zero timeout checks once).
func waitServingOnly(t *testing.T, a app, deploymentID string, timeout time.Duration) {
	t.Helper()
	eventually(t, timeout, pollInterval, "only deployment "+deploymentID+" serving", func() (bool, error) {
		ks := getApp(t, a.ID).KubernetesStatus
		if ks == nil {
			return false, fmt.Errorf("no Kubernetes status")
		}
		if len(ks.Serving) != 1 || ks.Serving[0].DeploymentID != deploymentID {
			return false, fmt.Errorf("serving %s", asJSON(ks.Serving))
		}
		return true, nil
	})
}

// requireLiveDeployment fails the test unless MCP's get_app reports
// deploymentID as the app's live deployment.
func requireLiveDeployment(t *testing.T, a app, deploymentID string) {
	t.Helper()
	got, err := mcpGetApp(mcpToken(t), a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.LiveDeployment == nil || got.LiveDeployment.ID != deploymentID {
		t.Errorf("live deployment %s, want %s", asJSON(got.LiveDeployment), deploymentID)
	}
}

func asJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

const podQuota = "lifecycle-pods"

// limitPods sets a ResourceQuota of n pods in the namespace, and waits until
// Kubernetes enforces it. It is removed when the test ends.
func limitPods(t *testing.T, ns string, n int64) {
	t.Helper()
	quotas := kube.CoreV1().ResourceQuotas(ns)
	_, err := quotas.Create(context.Background(), &corev1.ResourceQuota{
		ObjectMeta: metav1.ObjectMeta{Name: podQuota},
		Spec: corev1.ResourceQuotaSpec{
			Hard: corev1.ResourceList{corev1.ResourcePods: *resource.NewQuantity(n, resource.DecimalSI)},
		},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("create ResourceQuota in %s: %v", ns, err)
	}
	t.Cleanup(func() { unlimitPods(t, ns) })
	eventually(t, time.Minute, time.Second, "the pod quota to be enforced", func() (bool, error) {
		q, err := quotas.Get(context.Background(), podQuota, metav1.GetOptions{})
		if err != nil {
			return false, err
		}
		_, ok := q.Status.Hard[corev1.ResourcePods]
		return ok, nil
	})
}

func unlimitPods(t *testing.T, ns string) {
	t.Helper()
	err := kube.CoreV1().ResourceQuotas(ns).Delete(context.Background(), podQuota, metav1.DeleteOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		t.Fatalf("delete ResourceQuota in %s: %v", ns, err)
	}
}

// deleteOnePod deletes one of the app's pods.
func deleteOnePod(t *testing.T, ns, appSlug string) {
	t.Helper()
	list, err := kube.CoreV1().Pods(ns).List(context.Background(),
		metav1.ListOptions{LabelSelector: libk8s.AppLabelSelector(appSlug)})
	if err != nil {
		t.Fatalf("list pods in %s: %v", ns, err)
	}
	if len(list.Items) == 0 {
		t.Fatalf("app %s has no pods in %s", appSlug, ns)
	}
	name := list.Items[0].Name
	if err := kube.CoreV1().Pods(ns).Delete(context.Background(), name, metav1.DeleteOptions{}); err != nil {
		t.Fatalf("delete pod %s/%s: %v", ns, name, err)
	}
}

// nudgeReplicaSets annotates the app's ReplicaSets, which makes the
// ReplicaSet controller sync them now instead of after its backoff.
func nudgeReplicaSets(t *testing.T, ns, appSlug string) {
	t.Helper()
	list, err := kube.AppsV1().ReplicaSets(ns).List(context.Background(),
		metav1.ListOptions{LabelSelector: libk8s.AppLabelSelector(appSlug)})
	if err != nil {
		t.Fatalf("list ReplicaSets in %s: %v", ns, err)
	}
	patch := fmt.Appendf(nil, `{"metadata":{"annotations":{"lifecycle.canette.dev/nudged":%q}}}`, time.Now().Format(time.RFC3339Nano))
	for _, rs := range list.Items {
		_, err := kube.AppsV1().ReplicaSets(ns).Patch(context.Background(), rs.Name, types.MergePatchType, patch, metav1.PatchOptions{})
		if err != nil {
			t.Fatalf("annotate ReplicaSet %s/%s: %v", ns, rs.Name, err)
		}
	}
}

// rejectRoutesLabel marks a namespace whose routes restrictGatewayListeners
// makes the Gateway reject.
const rejectRoutesLabel = "lifecycle.canette.dev/reject-routes"

func labelNamespace(t *testing.T, ns, key, value string) {
	t.Helper()
	patchNamespaceLabel(t, ns, key, value)
	t.Cleanup(func() { unlabelNamespace(t, ns, key) })
}

func unlabelNamespace(t *testing.T, ns, key string) {
	t.Helper()
	patchNamespaceLabel(t, ns, key, nil)
}

func patchNamespaceLabel(t *testing.T, ns, key string, value any) {
	t.Helper()
	patch, err := json.Marshal(map[string]any{"metadata": map[string]any{"labels": map[string]any{key: value}}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = kube.CoreV1().Namespaces().Patch(context.Background(), ns, types.MergePatchType, patch, metav1.PatchOptions{})
	if err != nil {
		t.Fatalf("label namespace %s: %v", ns, err)
	}
}

var (
	gvrGateway   = schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "gateways"}
	gvrHTTPRoute = schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"}
)

// savedListeners are the Gateway's listeners restrictGatewayListeners
// replaced, until restoreGatewayListeners puts them back.
var savedListeners []any

// restrictGatewayListeners lets every listener of the run's Gateway accept
// routes only from namespaces without rejectRoutesLabel. The listeners are
// restored when the test ends, if restoreGatewayListeners hasn't run.
func restrictGatewayListeners(t *testing.T) {
	t.Helper()
	gateways := dyn.Resource(gvrGateway).Namespace(env.GatewayNamespace)
	gw, err := gateways.Get(context.Background(), env.GatewayName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get Gateway %s/%s: %v", env.GatewayNamespace, env.GatewayName, err)
	}
	listeners, _, err := unstructured.NestedSlice(gw.Object, "spec", "listeners")
	if err != nil || len(listeners) == 0 {
		t.Fatalf("Gateway %s/%s has no listeners (err %v)", env.GatewayNamespace, env.GatewayName, err)
	}
	savedListeners = runtime.DeepCopyJSONValue(listeners).([]any)
	for _, l := range listeners {
		err := unstructured.SetNestedField(l.(map[string]any), map[string]any{
			"from": "Selector",
			"selector": map[string]any{"matchExpressions": []any{
				map[string]any{"key": rejectRoutesLabel, "operator": "DoesNotExist"},
			}},
		}, "allowedRoutes", "namespaces")
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := unstructured.SetNestedSlice(gw.Object, listeners, "spec", "listeners"); err != nil {
		t.Fatal(err)
	}
	if _, err := gateways.Update(context.Background(), gw, metav1.UpdateOptions{}); err != nil {
		t.Fatalf("restrict Gateway %s/%s: %v", env.GatewayNamespace, env.GatewayName, err)
	}
	t.Cleanup(func() { restoreGatewayListeners(t) })
}

func restoreGatewayListeners(t *testing.T) {
	t.Helper()
	if savedListeners == nil {
		return
	}
	gateways := dyn.Resource(gvrGateway).Namespace(env.GatewayNamespace)
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		gw, err := gateways.Get(context.Background(), env.GatewayName, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if err := unstructured.SetNestedSlice(gw.Object, savedListeners, "spec", "listeners"); err != nil {
			return err
		}
		_, err = gateways.Update(context.Background(), gw, metav1.UpdateOptions{})
		return err
	})
	if err != nil {
		t.Fatalf("restore Gateway %s/%s: %v", env.GatewayNamespace, env.GatewayName, err)
	}
	savedListeners = nil
}

// waitRouteAccepted waits until the run's Gateway reports the app's HTTPRoute
// Accepted with status want ("True" or "False") for the route's current
// generation.
func waitRouteAccepted(t *testing.T, ns, name, want string, timeout time.Duration) {
	t.Helper()
	eventually(t, timeout, 2*time.Second, fmt.Sprintf("the Gateway to report HTTPRoute %s/%s Accepted=%s", ns, name, want), func() (bool, error) {
		route, err := dyn.Resource(gvrHTTPRoute).Namespace(ns).Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return false, err
		}
		status, reason := routeAccepted(route)
		if status != want {
			return false, fmt.Errorf("Accepted=%q (%s)", status, reason)
		}
		return true, nil
	})
}

// routeAccepted returns the status and reason of the Accepted condition the
// run's Gateway reports for the route's current generation, or "" when it
// hasn't reported on it.
func routeAccepted(route *unstructured.Unstructured) (status, reason string) {
	parents, _, _ := unstructured.NestedSlice(route.Object, "status", "parents")
	for _, p := range parents {
		parent, _ := p.(map[string]any)
		name, _, _ := unstructured.NestedString(parent, "parentRef", "name")
		if name != env.GatewayName {
			continue
		}
		conds, _, _ := unstructured.NestedSlice(parent, "conditions")
		for _, c := range conds {
			cond, _ := c.(map[string]any)
			typ, _, _ := unstructured.NestedString(cond, "type")
			gen, _, _ := unstructured.NestedInt64(cond, "observedGeneration")
			if typ != "Accepted" || gen != route.GetGeneration() {
				continue
			}
			status, _, _ = unstructured.NestedString(cond, "status")
			reason, _, _ = unstructured.NestedString(cond, "reason")
			return status, reason
		}
	}
	return "", ""
}
