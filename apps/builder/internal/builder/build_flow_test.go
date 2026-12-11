package builder

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/zap"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	k8sjobs "canette.dev/builder/internal/k8s"
	"canette.dev/builder/internal/scanner"
	"canette.dev/builder/internal/store"
	"canette.dev/lib/crypto"
)

// fakeStore satisfies Storer for tests. ClaimPending returns a fixed set of
// deployments on the first call and nothing thereafter.
type fakeStore struct {
	deployments []store.PendingDeployment
	called      bool
	credential  *store.GitCredential

	appendedLogs []string
	markedFailed []string
	markedDeploy []string

	replaced   map[string]bool // deployments SupersedeReplaced reports as replaced
	replacedOn map[string]int  // ... from this call on (1 is the check before the build)
	checks     map[string]int
	superseded []string

	requeued  []string
	abandoned []string // returned once by FailAbandoned
}

func (f *fakeStore) ClaimPending(_ context.Context, _ int) ([]store.PendingDeployment, error) {
	if f.called {
		return nil, nil
	}
	f.called = true
	return f.deployments, nil
}
func (f *fakeStore) AppendLog(_ context.Context, _ string, _ string, line string) error {
	f.appendedLogs = append(f.appendedLogs, line)
	return nil
}

// MarkFailed and Requeue fail on a cancelled context, as a database write does.
func (f *fakeStore) MarkFailed(ctx context.Context, id, _ string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.markedFailed = append(f.markedFailed, id)
	return nil
}
func (f *fakeStore) Requeue(ctx context.Context, id string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	f.requeued = append(f.requeued, id)
	return true, nil
}
func (f *fakeStore) FailAbandoned(_ context.Context, _ string) ([]string, error) {
	ids := f.abandoned
	f.abandoned = nil
	return ids, nil
}
func (f *fakeStore) GetGitCredential(_ context.Context, _ string) (*store.GitCredential, error) {
	return f.credential, nil
}
func (f *fakeStore) SetDeploymentCanetteConfig(_ context.Context, _, _, _ string) error { return nil }
func (f *fakeStore) UpdateCommitSha(_ context.Context, _, _ string) error            { return nil }
func (f *fakeStore) MarkScanning(_ context.Context, _, _ string) error               { return nil }
func (f *fakeStore) SetScanResults(_ context.Context, _, _, _, _, _ string) error    { return nil }
func (f *fakeStore) MarkDeploying(_ context.Context, id, _ string) error {
	f.markedDeploy = append(f.markedDeploy, id)
	return nil
}
func (f *fakeStore) SupersedeReplaced(_ context.Context, id string) (bool, error) {
	if f.checks == nil {
		f.checks = map[string]int{}
	}
	f.checks[id]++
	if f.replaced[id] || (f.replacedOn[id] > 0 && f.checks[id] >= f.replacedOn[id]) {
		f.superseded = append(f.superseded, id)
		return true, nil
	}
	return false, nil
}

// genericRepo is a plain registry URL — DetectProvider returns "generic" so
// no AWS calls are made during tests.
const genericRepo = "registry.example.com/canette/"

// pendingDep returns a minimal PendingDeployment with no git credentials.
func pendingDep(id string) store.PendingDeployment {
	return store.PendingDeployment{
		ID:          id,
		CommitSha:   "abc1234",
		AppID:       "app-1",
		AppSlug:     "myapp",
		ProjectSlug: "myproject",
		SourceType:  "git",
		GitURL:      "https://github.com/example/repo.git",
		GitBranch:   "main",
	}
}

// runBuildOnce triggers one processPending cycle on the builder and returns
// after all goroutines spawned by that cycle complete.
func runBuildOnce(t *testing.T, b *Builder) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := b.processPending(ctx); err != nil {
		t.Fatalf("processPending: %v", err)
	}
}

func newBuildFlowBuilder(t *testing.T, fs *fakeStore, k8s *fake.Clientset, authType string) *Builder {
	t.Helper()
	return New(
		fs,
		k8s,
		k8sjobs.BuildConfig{
			Namespace:        "canette-system",
			ImageRepo:        genericRepo,
			BuildkitdAddr:    "tcp://buildkitd:1234",
			BuilderImage:     "registry.example.com/canette-builder:latest",
			GitInitImage:     "registry.example.com/canette-git-init:latest",
			RegistryAuthType: authType,
		},
		nil, // cryptoKey — not needed (no git credentials in these tests)
		zap.NewNop(),
		time.Second,
		1,
		scanner.Config{}, // NoneProvider
	)
}

func TestBuildFlow_StaticAuth_NoServiceAccount(t *testing.T) {
	dep := pendingDep("d59d1c36-0000-0000-0000-000000000001")
	fs := &fakeStore{deployments: []store.PendingDeployment{dep}}
	k8s := fake.NewSimpleClientset()

	b := newBuildFlowBuilder(t, fs, k8s, "static")
	spec := runUntilJob(t, b, k8s, anyJob).Spec.Template.Spec

	if spec.ServiceAccountName != "" {
		t.Errorf("ServiceAccountName = %q, want empty for static auth", spec.ServiceAccountName)
	}
	if spec.AutomountServiceAccountToken == nil || *spec.AutomountServiceAccountToken {
		t.Error("AutomountServiceAccountToken must be false for static auth")
	}
}

func TestBuildFlow_NoServiceAccountOnBuildPod(t *testing.T) {
	// Build job pods must never carry a service account regardless of auth type.
	// Registry credentials are passed via a mounted docker config Secret, not pod identity.
	for _, authType := range []string{"static", "irsa"} {
		t.Run(authType, func(t *testing.T) {
			dep := pendingDep("d59d1c36-0000-0000-0000-000000000002")
			fs := &fakeStore{deployments: []store.PendingDeployment{dep}}
			k8s := fake.NewSimpleClientset()

			b := newBuildFlowBuilder(t, fs, k8s, authType)
			spec := runUntilJob(t, b, k8s, anyJob).Spec.Template.Spec

			if spec.ServiceAccountName != "" {
				t.Errorf("ServiceAccountName = %q, want empty — build job pod needs no SA", spec.ServiceAccountName)
			}
			if spec.AutomountServiceAccountToken == nil || *spec.AutomountServiceAccountToken {
				t.Error("AutomountServiceAccountToken must be false")
			}
		})
	}
}

func TestBuildFlow_ECRRepo_AutoDetectsIRSA(t *testing.T) {
	dep := pendingDep("d59d1c36-0000-0000-0000-000000000003")
	dep.ProjectSlug = "myproject"
	dep.AppSlug = "myapp"
	fs := &fakeStore{deployments: []store.PendingDeployment{dep}}
	k8s := fake.NewSimpleClientset()

	// RegistryAuthType is empty — should auto-detect "irsa" from ECR URL.
	b := New(
		fs,
		k8s,
		k8sjobs.BuildConfig{
			Namespace:     "canette-system",
			ImageRepo:     "123456789012.dkr.ecr.us-east-1.amazonaws.com/canette/",
			BuildkitdAddr: "tcp://buildkitd:1234",
			BuilderImage:  "registry.example.com/canette-builder:latest",
			GitInitImage:  "registry.example.com/canette-git-init:latest",
			// RegistryAuthType intentionally omitted
		},
		nil,
		zap.NewNop(),
		time.Second,
		1,
		scanner.Config{},
	)

	// Resolved auth type must be "irsa" before any build happens.
	if b.cfg.RegistryAuthType != "irsa" {
		t.Fatalf("auto-detected RegistryAuthType = %q, want %q", b.cfg.RegistryAuthType, "irsa")
	}
	if b.registryConfig.AuthType != "irsa" {
		t.Fatalf("registryConfig.AuthType = %q, want %q", b.registryConfig.AuthType, "irsa")
	}
}

func TestBuildFlow_RejectsCredentialForUnapprovedHost(t *testing.T) {
	// A user-chosen git URL must never receive a stored token. The build fails
	// before any token is minted or credential Secret / Job is created.
	t.Setenv("GIT_CREDENTIAL_ALLOWED_ORIGINS", "")
	for _, cred := range []store.GitCredential{
		{ID: "cred-1", Provider: "github", Type: "github_app"},
		{ID: "cred-1", Provider: "gitea", Type: "pat"},
	} {
		t.Run(cred.Type, func(t *testing.T) {
			dep := pendingDep("d59d1c36-0000-0000-0000-000000000009")
			dep.GitURL = "https://attacker.example/acme/repo.git"
			dep.GitCredID = &cred.ID
			fs := &fakeStore{deployments: []store.PendingDeployment{dep}, credential: &cred}
			k8s := fake.NewSimpleClientset()

			b := newBuildFlowBuilder(t, fs, k8s, "static")
			runBuildOnce(t, b)

			if len(fs.markedFailed) != 1 || fs.markedFailed[0] != dep.ID {
				t.Fatalf("markedFailed = %v, want [%s]", fs.markedFailed, dep.ID)
			}
			secrets, _ := k8s.CoreV1().Secrets("canette-system").List(context.Background(), metav1.ListOptions{})
			if len(secrets.Items) != 0 {
				t.Errorf("created %d Secret(s), want none", len(secrets.Items))
			}
			jobs, _ := k8s.BatchV1().Jobs("canette-system").List(context.Background(), metav1.ListOptions{})
			if len(jobs.Items) != 0 {
				t.Errorf("created %d Job(s), want none", len(jobs.Items))
			}
		})
	}
}

// A build replaced by a newer deploy or a Stop while it waited starts no Job
// and isn't failed.
func TestBuildFlow_SkipsReplacedBuild(t *testing.T) {
	dep := pendingDep("d59d1c36-0000-0000-0000-000000000009")
	fs := &fakeStore{deployments: []store.PendingDeployment{dep}, replaced: map[string]bool{dep.ID: true}}
	k8s := fake.NewSimpleClientset()

	runBuildOnce(t, newBuildFlowBuilder(t, fs, k8s, "static"))

	jobs, err := k8s.BatchV1().Jobs("canette-system").List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs.Items) != 0 {
		t.Errorf("created %d Jobs, want none", len(jobs.Items))
	}
	if len(fs.superseded) != 1 || len(fs.markedFailed) != 0 || len(fs.markedDeploy) != 0 {
		t.Errorf("superseded %v, failed %v, deploying %v; want only superseded", fs.superseded, fs.markedFailed, fs.markedDeploy)
	}
}

// A build replaced while it runs has its Job deleted and ends superseded, not
// failed.
func TestBuildFlow_CancelsBuildReplacedWhileRunning(t *testing.T) {
	dep := pendingDep("d59d1c36-0000-0000-0000-00000000000a")
	fs := &fakeStore{deployments: []store.PendingDeployment{dep}, replacedOn: map[string]int{dep.ID: 2}}
	k8s := fake.NewSimpleClientset()
	b := newBuildFlowBuilder(t, fs, k8s, "static")
	b.replacedCheckInterval = 20 * time.Millisecond

	runBuildOnce(t, b) // the Job's pod never starts in the fake

	jobs, err := k8s.BatchV1().Jobs("canette-system").List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs.Items) != 0 {
		t.Errorf("%d Jobs left, want the build Job deleted", len(jobs.Items))
	}
	if len(fs.superseded) != 1 || len(fs.markedFailed) != 0 || len(fs.markedDeploy) != 0 {
		t.Errorf("superseded %v, failed %v, deploying %v; want only superseded", fs.superseded, fs.markedFailed, fs.markedDeploy)
	}
	if !slices.ContainsFunc(fs.appendedLogs, func(l string) bool { return strings.Contains(l, "build cancelled") }) {
		t.Errorf("logs %q, want a cancellation line", fs.appendedLogs)
	}
}

// A Job delete that fails is retried: the replaced build doesn't move on
// while its Job may still be running.
func TestBuildFlow_RetriesFailedJobDelete(t *testing.T) {
	dep := pendingDep("d59d1c36-0000-0000-0000-00000000000b")
	fs := &fakeStore{deployments: []store.PendingDeployment{dep}, replacedOn: map[string]int{dep.ID: 2}}
	k8s := fake.NewSimpleClientset()
	var deletes atomic.Int32
	k8s.PrependReactor("delete", "jobs", func(k8stesting.Action) (bool, runtime.Object, error) {
		if deletes.Add(1) == 1 {
			return true, nil, errors.New("transient API error")
		}
		return false, nil, nil // let the tracker delete it
	})
	b := newBuildFlowBuilder(t, fs, k8s, "static")
	b.replacedCheckInterval = 20 * time.Millisecond

	runBuildOnce(t, b)

	if n := deletes.Load(); n < 2 {
		t.Errorf("tried to delete the Job %d times, want a retry", n)
	}
	jobs, err := k8s.BatchV1().Jobs("canette-system").List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs.Items) != 0 {
		t.Errorf("%d Jobs left after the retry", len(jobs.Items))
	}
	if len(fs.superseded) != 1 || len(fs.markedFailed) != 0 {
		t.Errorf("superseded %v, failed %v; want only superseded", fs.superseded, fs.markedFailed)
	}
}

// The log of a container that hasn't started is not read: it can come back
// empty, which would end the tail before the build printed its markers.
func TestStreamContainerLogs_WaitsForTheContainer(t *testing.T) {
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "can-build-x-abcde", Namespace: "canette-system"},
		Status: corev1.PodStatus{
			Phase:                 corev1.PodPending,
			InitContainerStatuses: []corev1.ContainerStatus{{Name: "git-clone", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "PodInitializing"}}}},
		},
	}
	k8s := fake.NewSimpleClientset(pod)
	b := newBuildFlowBuilder(t, &fakeStore{}, k8s, "static")
	b.logRetryInterval = time.Millisecond
	var written int

	err := b.streamContainerLogs(context.Background(), zap.NewNop(), "d", pod.Name, "git-clone", nil, &written)
	if err == nil || !strings.Contains(err.Error(), "has not started") {
		t.Fatalf("waiting container: err %v, want it not read", err)
	}

	pod.Status.InitContainerStatuses[0].State = corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}
	if _, err := k8s.CoreV1().Pods("canette-system").UpdateStatus(context.Background(), pod, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := b.streamContainerLogs(context.Background(), zap.NewNop(), "d", pod.Name, "git-clone", nil, &written); err != nil {
		t.Fatalf("running container: %v", err)
	}
	if written == 0 {
		t.Error("read no log lines from the running container")
	}
}

// runUntilJob runs one processPending cycle and shuts it down (cancels its
// context) once the fake has a build Job that ok accepts. The Job's pod never
// starts in the fake, so the build would otherwise wait until the timeout.
// It returns that Job.
func runUntilJob(t *testing.T, b *Builder, k8s *fake.Clientset, ok func(batchv1.Job) bool) batchv1.Job {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	found := make(chan batchv1.Job, 1)
	go func() {
		for ctx.Err() == nil {
			jobs, _ := k8s.BatchV1().Jobs("canette-system").List(context.Background(), metav1.ListOptions{})
			for _, j := range jobs.Items {
				if ok(j) {
					found <- j
					cancel()
					return
				}
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	if err := b.processPending(ctx); err != nil {
		t.Fatalf("processPending: %v", err)
	}
	select {
	case j := <-found:
		return j
	default:
		t.Fatal("no matching build Job was created")
		return batchv1.Job{}
	}
}

func anyJob(batchv1.Job) bool { return true }

// A build interrupted by shutdown is queued again, not failed, and its Job is
// deleted so the next attempt can create it again.
func TestBuildFlow_ShutdownRequeuesBuild(t *testing.T) {
	dep := pendingDep("d59d1c36-0000-0000-0000-00000000000c")
	fs := &fakeStore{deployments: []store.PendingDeployment{dep}}
	k8s := fake.NewSimpleClientset()

	runUntilJob(t, newBuildFlowBuilder(t, fs, k8s, "static"), k8s, anyJob)

	if len(fs.requeued) != 1 || len(fs.markedFailed) != 0 {
		t.Errorf("requeued %v, failed %v; want only requeued", fs.requeued, fs.markedFailed)
	}
	jobs, err := k8s.BatchV1().Jobs("canette-system").List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs.Items) != 0 {
		t.Errorf("%d Jobs left, want the build Job deleted", len(jobs.Items))
	}
	if !slices.ContainsFunc(fs.appendedLogs, func(l string) bool { return strings.Contains(l, "build interrupted") }) {
		t.Errorf("logs %q, want an interruption line", fs.appendedLogs)
	}

	// The next builder claims it again and creates the Job afresh.
	fs.called = false
	runUntilJob(t, newBuildFlowBuilder(t, fs, k8s, "static"), k8s, anyJob)
}

// A leftover Job of the same name (an attempt whose cleanup failed) is
// replaced instead of failing the build with "already exists".
func TestBuildFlow_ReplacesLeftoverJob(t *testing.T) {
	dep := pendingDep("d59d1c36-0000-0000-0000-00000000000d")
	leftover := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{
		Name: k8sjobs.JobName(dep.ID), Namespace: "canette-system", Labels: map[string]string{"leftover": "true"},
	}}
	fs := &fakeStore{deployments: []store.PendingDeployment{dep}}
	k8s := fake.NewSimpleClientset(leftover)

	runUntilJob(t, newBuildFlowBuilder(t, fs, k8s, "static"), k8s, func(j batchv1.Job) bool {
		return j.Name == k8sjobs.JobName(dep.ID) && j.Labels["leftover"] != "true"
	})
	if slices.ContainsFunc(fs.appendedLogs, func(l string) bool { return strings.Contains(l, "already exists") }) {
		t.Errorf("logs %q: the build failed on the leftover Job", fs.appendedLogs)
	}
}

// Builds abandoned by a crashed builder are failed and their Jobs and
// per-build Secrets removed.
func TestFailAbandoned_CleansUp(t *testing.T) {
	id := "d59d1c36-0000-0000-0000-00000000000e"
	ns := "canette-system"
	k8s := fake.NewSimpleClientset(
		&batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: k8sjobs.JobName(id), Namespace: ns}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: k8sjobs.CredSecretName(id), Namespace: ns}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: k8sjobs.RegistryAuthSecretName(id), Namespace: ns}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "unrelated", Namespace: ns}},
	)
	fs := &fakeStore{abandoned: []string{id}}
	b := newBuildFlowBuilder(t, fs, k8s, "static")

	b.failAbandoned(context.Background())

	if jobs, _ := k8s.BatchV1().Jobs(ns).List(context.Background(), metav1.ListOptions{}); len(jobs.Items) != 0 {
		t.Errorf("%d Jobs left, want none", len(jobs.Items))
	}
	secrets, _ := k8s.CoreV1().Secrets(ns).List(context.Background(), metav1.ListOptions{})
	if len(secrets.Items) != 1 || secrets.Items[0].Name != "unrelated" {
		t.Errorf("secrets left: %v, want only the unrelated one", secrets.Items)
	}
	if len(fs.appendedLogs) != 1 || !strings.Contains(fs.appendedLogs[0], "build failed") {
		t.Errorf("logs %q, want one failure line", fs.appendedLogs)
	}
}

// A shutdown mid-build still deletes the per-build git credential Secret:
// the deferred delete must not use the cancelled context.
func TestBuildFlow_ShutdownDeletesCredentialSecret(t *testing.T) {
	key := make([]byte, 32)
	enc, err := crypto.Encrypt("test-token", key)
	if err != nil {
		t.Fatal(err)
	}
	cred := store.GitCredential{ID: "cred-1", Provider: "github", Type: "pat", EncryptedValue: &enc}
	dep := pendingDep("d59d1c36-0000-0000-0000-00000000000f")
	dep.GitCredID = &cred.ID
	fs := &fakeStore{deployments: []store.PendingDeployment{dep}, credential: &cred}
	k8s := fake.NewSimpleClientset()
	b := newBuildFlowBuilder(t, fs, k8s, "static")
	b.cryptoKey = key

	runUntilJob(t, b, k8s, anyJob)

	if len(fs.markedFailed) != 0 {
		t.Fatalf("build failed (%q), want it to reach the Job", fs.appendedLogs)
	}
	secrets, _ := k8s.CoreV1().Secrets("canette-system").List(context.Background(), metav1.ListOptions{})
	for _, s := range secrets.Items {
		if s.Name == k8sjobs.CredSecretName(dep.ID) {
			t.Errorf("credential Secret %s left behind after shutdown", s.Name)
		}
	}
}
