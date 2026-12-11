//go:build lifecycle

package lifecycle

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/retry"

	libk8s "canette.dev/lib/k8s"
)

// The controller retries a cleanup or volume deletion whose objects are
// still terminating every terminatingRetry (15s,
// apps/controller/internal/controller/controller.go), on its next poll.
const terminatingRetry = 15 * time.Second

// Scenario 3 of #330 (see #333): a delayed cleanup retry never deletes a
// later app's objects, and the slug stays reserved, with what the cleanup
// waits for, until the deleted app's objects are gone.
//
// The API refuses a slug while its cleanup is queued, so a later app can't
// take it while a retry is due. The test holds the deleted app's PVC with a
// finalizer, which keeps the cleanup retrying, and creates objects the way a
// later app with the same slug has them: the same names and slug label,
// another app id. The retries must leave them alone.
func TestSlugReuseAfterDelete(t *testing.T) {
	p := newProject(t, "slug-reuse")
	a := newApp(t, p, "web")
	ns := p.namespace()
	addPVCVolume(t, a, "/data", "100Mi")
	deployLive(t, a)
	stopApp(t, a)
	waitWorkloadGone(t, ns, a.Slug, 2*time.Minute)

	pvcs := appPVCs(t, ns, a.Slug)
	if len(pvcs) != 1 {
		t.Fatalf("PVCs in %s after deploy = %v, want one", ns, pvcs)
	}
	var held string
	for name := range pvcs {
		held = name
	}
	holdPVC(t, ns, held)

	deleteApp(t, a)
	eventually(t, 2*time.Minute, pollInterval, "creating app "+a.Slug+" to be refused while its PVC terminates", func() (bool, error) {
		status, msg, err := tryCreateApp(p, a.Slug)
		if err != nil {
			return false, err
		}
		if status/100 == 2 {
			t.Fatalf("app %s was created again while the deleted app's PVC %s was still there", a.Slug, held)
		}
		if status != http.StatusConflict || !strings.Contains(msg, "still being cleaned up") || !strings.Contains(msg, "1 volume") {
			return false, fmt.Errorf("HTTP %d %s, want 409 still being cleaned up, waiting for 1 volume", status, msg)
		}
		return true, nil
	})

	later := createLaterAppObjects(t, ns, a.Slug, newUUID())
	time.Sleep(4 * (terminatingRetry + pollInterval)) // several cleanup retries
	requireObjectsKept(t, ns, later)
	requireSlugPending(t, p, a.Slug)

	releasePVC(t, ns, held)
	waitControllerLog(t, 2*time.Minute, `"msg":"deleted app resources"`, `"namespace":"`+ns+`"`)
	requireObjectsKept(t, ns, later)
	if _, err := kube.CoreV1().PersistentVolumeClaims(ns).Get(context.Background(), held, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Errorf("PVC %s/%s of the deleted app is still there after its cleanup (err %v)", ns, held, err)
	}
	newApp(t, p, a.Slug) // the slug is free again
}

// Scenario 3 of #330 (see #333): a PVC volume removed while a pod still mounts
// it stays queued for deletion until the pod is gone. A volume added on the
// same path meanwhile gets a numbered name (data-2) and a PVC of its own,
// which the queued deletion never removes.
func TestVolumeRecreateSameName(t *testing.T) {
	p := newProject(t, "vol-recreate")
	a := newApp(t, p, "web")
	ns := p.namespace()
	old := addPVCVolume(t, a, "/data", "100Mi")
	live := deployLive(t, a)
	oldPVC := libk8s.PVCName(a.Slug, old.Name)

	deleteVolume(t, a, old)
	// The running pod mounts it, so Kubernetes keeps it until a deploy
	// without the volume replaces the pod.
	eventually(t, 2*time.Minute, 2*time.Second, "PVC "+oldPVC+" to be terminating", func() (bool, error) {
		pvc, err := kube.CoreV1().PersistentVolumeClaims(ns).Get(context.Background(), oldPVC, metav1.GetOptions{})
		if err != nil {
			return false, err
		}
		return pvc.DeletionTimestamp != nil, nil
	})

	added := addPVCVolume(t, a, "/data", "100Mi")
	if want := old.Name + "-2"; added.Name != want {
		t.Fatalf("volume added on %s while %s is queued for deletion is named %q, want %q", "/data", old.Name, added.Name, want)
	}
	newPVC := libk8s.PVCName(a.Slug, added.Name)

	next := redeploy(t, live)
	waitDeployment(t, a, next.ID, "live", deployTimeout)
	pvc, err := kube.CoreV1().PersistentVolumeClaims(ns).Get(context.Background(), newPVC, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("PVC of the added volume: %v", err)
	}
	if got := pvc.Labels[libk8s.LabelVolumeID]; got != added.ID {
		t.Errorf("PVC %s/%s is labelled with volume %q, want %q", ns, newPVC, got, added.ID)
	}

	eventually(t, 2*time.Minute, 3*time.Second, "PVC "+oldPVC+" to be deleted", func() (bool, error) {
		_, err := kube.CoreV1().PersistentVolumeClaims(ns).Get(context.Background(), oldPVC, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return true, nil
		}
		return false, err
	})
	time.Sleep(2 * (terminatingRetry + pollInterval)) // let a late retry run
	requireSamePVCs(t, ns, a.Slug, map[string]types.UID{newPVC: pvc.UID})
	requireServing(t, a)
}

// holdFinalizer keeps an object terminating until the test releases it.
const holdFinalizer = "lifecycle.canette.dev/hold"

// holdPVC adds holdFinalizer to the PVC, so it stays terminating once it is
// deleted. It is released when the test ends, if releasePVC hasn't run.
func holdPVC(t *testing.T, ns, name string) {
	t.Helper()
	updatePVCFinalizers(t, ns, name, func(f []string) []string { return append(f, holdFinalizer) })
	t.Cleanup(func() { releasePVC(t, ns, name) })
}

// releasePVC removes holdFinalizer from the PVC, if it is still there.
func releasePVC(t *testing.T, ns, name string) {
	t.Helper()
	updatePVCFinalizers(t, ns, name, func(f []string) []string {
		return slices.DeleteFunc(f, func(s string) bool { return s == holdFinalizer })
	})
}

func updatePVCFinalizers(t *testing.T, ns, name string, change func([]string) []string) {
	t.Helper()
	pvcs := kube.CoreV1().PersistentVolumeClaims(ns)
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		pvc, err := pvcs.Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		pvc.Finalizers = change(pvc.Finalizers)
		_, err = pvcs.Update(context.Background(), pvc, metav1.UpdateOptions{})
		return err
	})
	if err != nil && !apierrors.IsNotFound(err) {
		t.Fatalf("update finalizers of PVC %s/%s: %v", ns, name, err)
	}
}

// laterObject is an object createLaterAppObjects made, by kind and name.
type laterObject struct {
	kind, name string
	uid        types.UID
}

// createLaterAppObjects creates objects of a later app that reused appSlug,
// labelled with its id appID: under the names the deleted app's cleanup
// deletes by name (the Service, the app's Secret) and ones it finds by the
// slug label (a ConfigMap and a PVC). A name the cleanup or the earlier Stop
// hasn't freed yet is tried again.
func createLaterAppObjects(t *testing.T, ns, appSlug, appID string) []laterObject {
	t.Helper()
	ctx := context.Background()
	meta := func(name string) metav1.ObjectMeta {
		return metav1.ObjectMeta{Name: name, Labels: map[string]string{
			libk8s.LabelManagedBy: libk8s.LabelManagedByVal,
			libk8s.LabelApp:       appSlug,
			libk8s.LabelAppID:     appID,
		}}
	}
	creates := []struct {
		kind, name string
		create     func(name string) (types.UID, error)
	}{
		{"Service", appSlug, func(name string) (types.UID, error) {
			o, err := kube.CoreV1().Services(ns).Create(ctx, &corev1.Service{
				ObjectMeta: meta(name),
				Spec: corev1.ServiceSpec{
					Selector: map[string]string{libk8s.LabelApp: appSlug},
					Ports:    []corev1.ServicePort{{Port: 8080}},
				},
			}, metav1.CreateOptions{})
			if err != nil {
				return "", err
			}
			return o.UID, nil
		}},
		// secretName in apps/controller/internal/k8s.
		{"Secret", appSlug + "-secrets", func(name string) (types.UID, error) {
			o, err := kube.CoreV1().Secrets(ns).Create(ctx, &corev1.Secret{ObjectMeta: meta(name)}, metav1.CreateOptions{})
			if err != nil {
				return "", err
			}
			return o.UID, nil
		}},
		{"ConfigMap", appSlug + "-later", func(name string) (types.UID, error) {
			o, err := kube.CoreV1().ConfigMaps(ns).Create(ctx, &corev1.ConfigMap{ObjectMeta: meta(name)}, metav1.CreateOptions{})
			if err != nil {
				return "", err
			}
			return o.UID, nil
		}},
		{"PersistentVolumeClaim", appSlug + "-later", func(name string) (types.UID, error) {
			o, err := kube.CoreV1().PersistentVolumeClaims(ns).Create(ctx, &corev1.PersistentVolumeClaim{
				ObjectMeta: meta(name),
				Spec: corev1.PersistentVolumeClaimSpec{
					AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
					Resources: corev1.VolumeResourceRequirements{
						Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("10Mi")},
					},
				},
			}, metav1.CreateOptions{})
			if err != nil {
				return "", err
			}
			return o.UID, nil
		}},
	}
	var out []laterObject
	for _, c := range creates {
		var uid types.UID
		eventually(t, time.Minute, 2*time.Second, fmt.Sprintf("%s %s/%s to be created", c.kind, ns, c.name), func() (bool, error) {
			var err error
			uid, err = c.create(c.name)
			if apierrors.IsAlreadyExists(err) {
				return false, err // the deleted app's, still going
			}
			if err != nil {
				t.Fatalf("create %s %s/%s: %v", c.kind, ns, c.name, err)
			}
			return true, nil
		})
		out = append(out, laterObject{kind: c.kind, name: c.name, uid: uid})
	}
	return out
}

// requireObjectsKept fails the test unless every object still exists, is the
// same object (UID) and isn't being deleted.
func requireObjectsKept(t *testing.T, ns string, objs []laterObject) {
	t.Helper()
	ctx := context.Background()
	for _, o := range objs {
		var meta metav1.Object
		var err error
		switch o.kind {
		case "Service":
			meta, err = kube.CoreV1().Services(ns).Get(ctx, o.name, metav1.GetOptions{})
		case "Secret":
			meta, err = kube.CoreV1().Secrets(ns).Get(ctx, o.name, metav1.GetOptions{})
		case "ConfigMap":
			meta, err = kube.CoreV1().ConfigMaps(ns).Get(ctx, o.name, metav1.GetOptions{})
		case "PersistentVolumeClaim":
			meta, err = kube.CoreV1().PersistentVolumeClaims(ns).Get(ctx, o.name, metav1.GetOptions{})
		default:
			t.Fatalf("unknown kind %s", o.kind)
		}
		switch {
		case apierrors.IsNotFound(err):
			t.Errorf("%s %s/%s of the later app was deleted", o.kind, ns, o.name)
		case err != nil:
			t.Fatalf("get %s %s/%s: %v", o.kind, ns, o.name, err)
		case meta.GetUID() != o.uid:
			t.Errorf("%s %s/%s was re-created (UID %s, was %s)", o.kind, ns, o.name, meta.GetUID(), o.uid)
		case meta.GetDeletionTimestamp() != nil:
			t.Errorf("%s %s/%s of the later app is being deleted", o.kind, ns, o.name)
		}
	}
}

// newUUID returns a random UUID, as an app id.
func newUUID() string {
	h := randHex(16)
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}
