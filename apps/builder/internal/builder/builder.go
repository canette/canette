// Package builder implements the poll loop and per-deployment build orchestration.
package builder

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.uber.org/zap"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/kubernetes"

	"canette.dev/builder/internal/gitdest"
	"canette.dev/builder/internal/githubapp"
	k8sjobs "canette.dev/builder/internal/k8s"
	"canette.dev/builder/internal/registry"
	"canette.dev/builder/internal/scanner"
	"canette.dev/builder/internal/store"
	"canette.dev/lib/canetteyaml"
	"canette.dev/lib/crypto"
)

func base64Decode(s string) ([]byte, error) {
	return base64.StdEncoding.DecodeString(s)
}

// Builder polls the database for pending deployments and runs them as K8s Jobs.
// Storer is the subset of store.Store methods used by the builder.
type Storer interface {
	ClaimPending(ctx context.Context, limit int) ([]store.PendingDeployment, error)
	AppendLog(ctx context.Context, deploymentID, stream, line string) error
	MarkFailed(ctx context.Context, deploymentID, errMsg string) error
	Requeue(ctx context.Context, deploymentID string) (bool, error)
	FailAbandoned(ctx context.Context, errMsg string) ([]string, error)
	GetGitCredential(ctx context.Context, id string) (*store.GitCredential, error)
	SetDeploymentCanetteConfig(ctx context.Context, deploymentID, yamlContent string) error
	UpdateCommitSha(ctx context.Context, deploymentID, sha string) error
	MarkScanning(ctx context.Context, deploymentID, scanJobName string) error
	SetScanResults(ctx context.Context, deploymentID, scanStatus, scanSummary, findings, sbom string) error
	MarkDeploying(ctx context.Context, deploymentID, imageDigest string) error
	SupersedeReplaced(ctx context.Context, deploymentID string) (bool, error)
}

type Builder struct {
	store            Storer
	k8s              kubernetes.Interface
	cfg              k8sjobs.BuildConfig
	cryptoKey        []byte
	log              *zap.Logger
	pollInterval     time.Duration
	maxConcurrent    int
	registryConfig   registry.Config
	scanProvider     scanner.Provider
	scanProviderName string // resolved provider name, used for MarkScanning job name

	// replacedCheckInterval is how often a running build or scan checks that
	// its deployment is still wanted (whileWanted).
	replacedCheckInterval time.Duration

	// logRetryInterval is how often a log tail checks whether a container
	// has started.
	logRetryInterval time.Duration
}

// whileWanted runs wait while the deployment is still wanted. Every
// replacedCheckInterval it asks SupersedeReplaced, which records it as
// superseded when a newer deploy or a Stop replaced it (#354). From then on it
// calls onReplaced (if set) and deletes the Job jobName, retrying on every
// check until the delete succeeds, and only then ends wait's context: a Job
// that is still running would keep its build or scan going, and its TTL only
// starts once it finishes. It reports whether the deployment was replaced.
// Deleting the Job stops its pod, and with it the build's buildctl session,
// which makes BuildKit cancel the build. Layers already built stay cached.
func (b *Builder) whileWanted(ctx context.Context, log *zap.Logger, deploymentID, jobName string, onReplaced func(), wait func(context.Context)) bool {
	waitCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var replaced atomic.Bool
	checked := make(chan struct{})
	go func() {
		defer close(checked)
		ticker := time.NewTicker(b.replacedCheckInterval)
		defer ticker.Stop()
		for {
			select {
			case <-waitCtx.Done():
				return
			case <-ticker.C:
			}
			if !replaced.Load() {
				ok, err := b.store.SupersedeReplaced(waitCtx, deploymentID)
				if err != nil {
					if waitCtx.Err() == nil {
						log.Warn("check whether the deployment is still wanted failed", zap.Error(err))
					}
					continue
				}
				if !ok {
					continue
				}
				replaced.Store(true)
				log.Info("deployment replaced by a newer deploy or a Stop; cancelling", zap.String("job", jobName))
				if onReplaced != nil {
					onReplaced()
				}
			}
			delCtx, delCancel := context.WithTimeout(waitCtx, 30*time.Second)
			err := k8sjobs.DeleteJob(delCtx, b.k8s, b.cfg.Namespace, jobName)
			delCancel()
			if err != nil {
				log.Warn("delete replaced job failed; retrying", zap.String("job", jobName), zap.Error(err))
				continue
			}
			cancel()
			return
		}
	}()
	wait(waitCtx)
	cancel()
	<-checked
	return replaced.Load()
}

// pinnedRef turns repo:tag into repo@digest, the immutable reference of the
// image the build pushed. A tag is only the part after the last ":" that
// follows the last "/", so a registry port is kept.
func pinnedRef(imageRef, digest string) string {
	repo, _, _ := strings.Cut(imageRef, "@")
	if slash, colon := strings.LastIndex(repo, "/"), strings.LastIndex(repo, ":"); colon > slash {
		repo = repo[:colon]
	}
	return repo + "@" + digest
}

// logReplaced tells the deployment's log that its build or scan was cancelled.
func (b *Builder) logReplaced(ctx context.Context, log *zap.Logger, deploymentID, what string) {
	log.Info(what + " cancelled: a newer deployment or a Stop replaced it")
	_ = b.store.AppendLog(ctx, deploymentID, "stdout", "[canette] "+what+" cancelled: a newer deployment or a Stop replaced it")
}

// effectiveCanetteConfig merges the repository's canette.yaml over the app's
// stored canette config (dep.CanetteConfig, read from the database, never from
// the build pod) field by field, so a repo file that omits a field, such as the
// security block, doesn't drop the stored value. It fails when the repo file
// loosens hardened mode the stored config turns on, or the two can't be
// combined.
func effectiveCanetteConfig(dep store.PendingDeployment, repo string) (string, error) {
	if err := canetteyaml.CheckSecurityOverride(dep.CanetteConfig, repo); err != nil {
		return "", err
	}
	// Fails closed: falling back to either layer alone could drop settings,
	// hardened mode among them, that the other one sets.
	merged, err := canetteyaml.MergeConfig(dep.CanetteConfig, repo)
	if err != nil {
		return "", fmt.Errorf("could not combine the repository's canette.yaml with the app's canette config: %w", err)
	}
	if err := canetteyaml.CheckMergedSecurity(dep.CanetteConfig, merged); err != nil {
		return "", err
	}
	return merged, nil
}

// cleanupTimeout bounds the writes and deletes a build makes after its
// context ended: on shutdown that context is already cancelled.
const cleanupTimeout = 10 * time.Second

// detached returns a context for cleanup that outlives ctx's cancellation.
func detached(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
}

// deleteSecret removes a per-build Secret, also when the build was cancelled
// by shutdown, so a git credential is never left behind in the namespace.
func (b *Builder) deleteSecret(ctx context.Context, name string) {
	cctx, cancel := detached(ctx)
	defer cancel()
	k8sjobs.DeleteSecret(cctx, b.k8s, b.cfg.Namespace, name)
}

// deleteBuildObjects removes a deployment's build and scan Jobs and its
// per-build Secrets. Errors are logged: what's left is replaced by the next
// attempt (CreateJob, createSecret) or removed by the Jobs' TTL.
func (b *Builder) deleteBuildObjects(ctx context.Context, log *zap.Logger, deploymentID string) {
	for _, job := range []string{k8sjobs.JobName(deploymentID), scanner.ScanName(deploymentID, b.scanProviderName)} {
		if err := k8sjobs.DeleteJob(ctx, b.k8s, b.cfg.Namespace, job); err != nil {
			log.Warn("delete build job failed", zap.String("job", job), zap.Error(err))
		}
	}
	k8sjobs.DeleteSecret(ctx, b.k8s, b.cfg.Namespace, k8sjobs.CredSecretName(deploymentID))
	k8sjobs.DeleteSecret(ctx, b.k8s, b.cfg.Namespace, k8sjobs.RegistryAuthSecretName(deploymentID))
}

// requeueInterrupted puts a build the builder is shutting down on back in the
// queue, so the next builder starts it again, instead of leaving it in
// building, where nothing would claim it. Its Jobs are deleted first, so
// nothing of this attempt runs on once the deployment is queued. If the
// requeue fails, the next builder fails it at startup (failAbandoned).
func (b *Builder) requeueInterrupted(ctx context.Context, log *zap.Logger, deploymentID string) {
	cctx, cancel := detached(ctx)
	defer cancel()
	b.deleteBuildObjects(cctx, log, deploymentID)
	requeued, err := b.store.Requeue(cctx, deploymentID)
	if err != nil {
		log.Error("requeue interrupted build failed", zap.Error(err))
		return
	}
	if requeued {
		log.Info("build interrupted by shutdown; queued again")
		_ = b.store.AppendLog(cctx, deploymentID, "stdout", "[canette] build interrupted: the builder restarted. It starts again from the beginning.")
	}
}

const abandonedMessage = "the build stopped without finishing: the builder was stopped or crashed while it ran. Deploy again"

// failAbandoned runs once at startup. It fails the builds a builder that
// crashed or was killed left in building or scanning, and removes their Jobs
// and Secrets. A builder that shuts down cleanly queues its builds again
// instead (requeueInterrupted). These are failed rather than queued again: a
// build that crashes the builder would otherwise crash every builder after it.
// Only safe while no other builder runs, which the chart's strategy: Recreate
// guarantees.
func (b *Builder) failAbandoned(ctx context.Context) {
	ids, err := b.store.FailAbandoned(ctx, abandonedMessage)
	if err != nil {
		if ctx.Err() == nil {
			b.log.Warn("fail abandoned builds", zap.Error(err))
		}
		return
	}
	for _, id := range ids {
		log := b.log.With(zap.String("deployment", id))
		log.Warn("failed an abandoned build")
		_ = b.store.AppendLog(ctx, id, "stdout", "[canette] build failed: "+abandonedMessage)
		b.deleteBuildObjects(ctx, log, id)
	}
}

// New creates a Builder.
func New(
	s Storer,
	k kubernetes.Interface,
	cfg k8sjobs.BuildConfig,
	cryptoKey []byte,
	log *zap.Logger,
	pollInterval time.Duration,
	maxConcurrent int,
	scanCfg scanner.Config,
) *Builder {
	// Resolve registry auth type: explicit env var wins, otherwise detect from image repo URL.
	if cfg.RegistryAuthType == "" {
		if registry.DetectProvider(cfg.ImageRepo) == "ecr" {
			cfg.RegistryAuthType = "irsa"
		} else {
			cfg.RegistryAuthType = "static"
		}
	}

	scanProvider, providerName, err := scanner.NewProvider(scanCfg)
	if err != nil {
		log.Warn("failed to create scan provider, scanning disabled", zap.Error(err))
		scanProvider = &scanner.NoneProvider{}
		providerName = "none"
	}
	log.Info("scan provider ready", zap.String("provider", providerName))

	return &Builder{
		store:         s,
		k8s:           k,
		cfg:           cfg,
		cryptoKey:     cryptoKey,
		log:           log,
		pollInterval:  pollInterval,
		maxConcurrent: maxConcurrent,

		replacedCheckInterval: 5 * time.Second,
		logRetryInterval:      3 * time.Second,
		registryConfig: registry.Config{
			ImageRepo: cfg.ImageRepo,
			AuthType:  cfg.RegistryAuthType,
		},
		scanProvider:     scanProvider,
		scanProviderName: providerName,
	}
}

// Run starts the poll loop and blocks until ctx is cancelled.
func (b *Builder) Run(ctx context.Context) error {
	b.log.Info("builder started",
		zap.Duration("poll_interval", b.pollInterval),
		zap.Int("max_concurrent", b.maxConcurrent),
	)
	b.failAbandoned(ctx)
	ticker := time.NewTicker(b.pollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			b.log.Info("builder shutting down")
			return nil
		case <-ticker.C:
			if err := b.processPending(ctx); err != nil {
				b.log.Error("poll cycle error", zap.Error(err))
			}
		}
	}
}

func (b *Builder) processPending(ctx context.Context) error {
	deps, err := b.store.ClaimPending(ctx, b.maxConcurrent)
	if err != nil {
		return fmt.Errorf("claim pending: %w", err)
	}
	if len(deps) == 0 {
		return nil
	}
	var wg sync.WaitGroup
	for _, dep := range deps {
		wg.Add(1)
		go func(d store.PendingDeployment) {
			defer wg.Done()
			b.build(ctx, d)
		}(dep)
	}
	wg.Wait()
	return nil
}

func (b *Builder) build(ctx context.Context, dep store.PendingDeployment) {
	log := b.log.With(
		zap.String("deployment", dep.ID),
		zap.String("app", dep.AppSlug),
		zap.String("commit", dep.CommitSha),
	)

	jobName := k8sjobs.JobName(dep.ID)

	// Ensure MarkFailed is called on any error path. On shutdown the build is
	// queued again instead: it didn't fail, the builder stopped. This runs
	// after the deferred Secret deletes below.
	var lastErr error
	defer func() {
		if ctx.Err() != nil {
			b.requeueInterrupted(ctx, log, dep.ID)
			return
		}
		if lastErr != nil {
			log.Error("build failed", zap.Error(lastErr))
			_ = b.store.AppendLog(ctx, dep.ID, "stdout", "[canette] build failed: "+lastErr.Error())
			if err := b.store.MarkFailed(ctx, dep.ID, lastErr.Error()); err != nil {
				log.Error("failed to mark deployment failed", zap.Error(err))
			}
		}
	}()

	// 1. Deployment was claimed atomically by ClaimPending. Skip it if a newer
	// deploy or a Stop replaced it while it waited.
	if superseded, err := b.store.SupersedeReplaced(ctx, dep.ID); err != nil {
		log.Warn("supersede check failed; building anyway", zap.Error(err))
	} else if superseded {
		log.Info("build skipped: a newer deploy or a Stop replaced it")
		_ = b.store.AppendLog(ctx, dep.ID, "stdout", "[canette] build skipped: a newer deployment or a Stop replaced it")
		return
	}
	log.Info("build started", zap.String("job", jobName))

	// 2. Resolve git credentials if the app has them.
	credType := "none"
	credSecretName := ""
	if dep.GitCredID != nil {
		cred, err := b.store.GetGitCredential(ctx, *dep.GitCredID)
		if err != nil {
			lastErr = fmt.Errorf("get credential: %w", err)
			return
		}
		if cred != nil {
			// Refuse before minting a token or decrypting a PAT: the git URL is
			// user-controlled and the token would be sent to whatever host it names.
			if err := gitdest.Check(cred.Provider, cred.Type, dep.GitURL); err != nil {
				lastErr = fmt.Errorf("git credential rejected: %w", err)
				return
			}
			credSecretName = k8sjobs.CredSecretName(dep.ID)

			var secretCredType, secretCredValue string
			var secretKnownHosts *string

			switch cred.Type {
			case "github_app":
				// Use per-credential installation ID if set; otherwise fall back to env var (system credential).
				perCredInstallID := ""
				if cred.InstallationID != nil {
					perCredInstallID = *cred.InstallationID
				}
				token, tokenErr := githubapp.GenerateInstallationToken(ctx, perCredInstallID)
				if tokenErr != nil {
					lastErr = fmt.Errorf("generate GitHub App token: %w", tokenErr)
					return
				}
				secretCredType = "pat" // git-init uses x-access-token, same as PAT
				secretCredValue = token
			case "ssh_key":
				if cred.EncryptedValue == nil {
					lastErr = fmt.Errorf("ssh_key credential has no encrypted value")
					return
				}
				decrypted, decErr := crypto.Decrypt(*cred.EncryptedValue, b.cryptoKey)
				if decErr != nil {
					lastErr = fmt.Errorf("decrypt credential: %w", decErr)
					return
				}
				secretCredType = "ssh_key"
				secretCredValue = decrypted
				secretKnownHosts = cred.SSHKnownHosts
			default: // "pat"
				if cred.EncryptedValue == nil {
					lastErr = fmt.Errorf("pat credential has no encrypted value")
					return
				}
				decrypted, decErr := crypto.Decrypt(*cred.EncryptedValue, b.cryptoKey)
				if decErr != nil {
					lastErr = fmt.Errorf("decrypt credential: %w", decErr)
					return
				}
				secretCredType = "pat"
				secretCredValue = decrypted
			}

			credType = secretCredType
			if err := k8sjobs.CreateGitCredSecret(ctx, b.k8s,
				b.cfg.Namespace, credSecretName,
				secretCredType, secretCredValue, secretKnownHosts,
			); err != nil {
				lastErr = fmt.Errorf("create credential secret: %w", err)
				return
			}
			defer b.deleteSecret(ctx, credSecretName)
		}
	}

	// 3. Ensure registry repository exists (auto-creation for ECR).
	repoName := dep.ProjectSlug + "/" + dep.AppSlug
	provider, err := registry.NewProvider(b.registryConfig)
	if err != nil {
		lastErr = fmt.Errorf("create registry provider: %w", err)
		return
	}
	if err := provider.EnsureRepository(ctx, repoName); err != nil {
		lastErr = fmt.Errorf("ensure registry repository: %w", err)
		return
	}
	log.Info("registry repository ready", zap.String("repo", repoName))

	// 3b. Fetch registry credentials for this build.
	// For IRSA/ECR, the builder daemon uses its own IAM role to get a short-lived
	// ECR token, writes it to a per-build Secret, and mounts it into the build job.
	// buildctl reads it and forwards the auth to buildkitd on push.
	// For static auth, an operator-managed Secret is referenced via cfg.RegistryAuthSecret.
	jobCfg := b.cfg
	auth, err := provider.GetAuthConfig(ctx)
	if err != nil {
		lastErr = fmt.Errorf("get registry auth: %w", err)
		return
	}
	if auth != nil {
		configJSON, err := registry.BuildDockerConfigJSON(b.registryConfig.ImageRepo, auth)
		if err != nil {
			lastErr = fmt.Errorf("build docker config: %w", err)
			return
		}
		regAuthSecretName := k8sjobs.RegistryAuthSecretName(dep.ID)
		if err := k8sjobs.CreateRegistryAuthSecret(ctx, b.k8s, b.cfg.Namespace, regAuthSecretName, configJSON); err != nil {
			lastErr = fmt.Errorf("create registry auth secret: %w", err)
			return
		}
		defer b.deleteSecret(ctx, regAuthSecretName)
		jobCfg.RegistryAuthSecret = regAuthSecretName
	}

	// 4. Create the build Job.
	job := k8sjobs.BuildJob(
		dep.ID, dep.ProjectSlug, dep.AppSlug, dep.CommitSha,
		dep.GitURL, dep.GitBranch, dep.AppPath,
		credType, credSecretName,
		dep.CanetteConfig,
		jobCfg,
	)
	k8sjobs.LogJobManifest(log, job)
	if err := k8sjobs.CreateJob(ctx, b.k8s, b.cfg.Namespace, job); err != nil {
		lastErr = fmt.Errorf("create job: %w", err)
		return
	}
	log.Info("job created", zap.String("job", jobName))

	// 5–6. Wait for the pod, stream its logs and watch the Job until it
	// succeeds or fails, or until a newer deploy or a Stop replaces the build.
	var capturedDigest, capturedImageRef, capturedCanetteConfigB64, capturedCommitSha string
	var succeeded bool
	logDone := make(chan struct{})
	// The log tail ends with the pod, or as soon as the build is replaced:
	// a pod whose Job can't be deleted yet would keep it open.
	logCtx, cancelLogs := context.WithCancel(ctx)
	defer cancelLogs()
	replaced := b.whileWanted(ctx, log, dep.ID, jobName, cancelLogs, func(waitCtx context.Context) {
		podName, err := b.waitForPod(waitCtx, log, jobName)
		if err != nil {
			close(logDone)
			lastErr = fmt.Errorf("wait for pod: %w", err)
			return
		}

		// Tail logs concurrently — errors here are informational only.
		// Structured marker lines are intercepted in memory and never written to build_logs.
		// On logCtx, not waitCtx: the tail must read to the end after the Job finished.
		go func() {
			defer close(logDone)
			b.tailLogs(logCtx, log, dep.ID, podName, []string{"git-clone", "image-build"}, map[string]*string{
				"CAN_IMAGE_DIGEST=":   &capturedDigest,
				"CAN_IMAGE_REF=":      &capturedImageRef,
				"CAN_CANETTE_CONFIG=": &capturedCanetteConfigB64,
				"CAN_COMMIT_SHA=":     &capturedCommitSha,
			})
		}()

		succeeded, err = k8sjobs.WaitForJob(waitCtx, b.k8s, b.cfg.Namespace, jobName, log)
		if err != nil {
			lastErr = fmt.Errorf("watch job: %w", err)
		}
	})
	<-logDone // wait for log goroutine to finish before transitioning status
	if replaced {
		lastErr = nil // superseded, not failed
		b.logReplaced(ctx, log, dep.ID, "build")
		return
	}
	if lastErr != nil {
		return
	}
	if !succeeded {
		lastErr = fmt.Errorf("build job failed (see build logs for details)")
		return
	}

	// 7. Layer the repo's canette.yaml, if the build found one, over the
	// app's stored canette config, for the controller to read at deploy time.
	if capturedCanetteConfigB64 != "" {
		decoded, decErr := base64Decode(capturedCanetteConfigB64)
		if decErr != nil {
			log.Warn("could not decode canette config from build logs", zap.Error(decErr))
		} else {
			effective, err := effectiveCanetteConfig(dep, string(decoded))
			if err != nil {
				lastErr = err
				return
			}
			if err := b.store.SetDeploymentCanetteConfig(ctx, dep.ID, effective); err != nil {
				log.Warn("failed to store canette config", zap.Error(err))
			}
		}
	}

	// 8. Update the deployment with the real commit SHA resolved by git-clone.
	if capturedCommitSha != "" {
		if err := b.store.UpdateCommitSha(ctx, dep.ID, capturedCommitSha); err != nil {
			log.Warn("failed to update commit sha", zap.Error(err))
		} else {
			log.Info("commit sha resolved", zap.String("sha", capturedCommitSha))
		}
	}

	// 9. Get the exact image ref and digest emitted by the build job — both intercepted in memory.
	imageRef := capturedImageRef
	if imageRef == "" {
		lastErr = fmt.Errorf("build succeeded but CAN_IMAGE_REF not found in build logs")
		return
	}
	digest := capturedDigest
	if digest == "" {
		lastErr = fmt.Errorf("build succeeded but CAN_IMAGE_DIGEST not found in build logs")
		return
	}
	log.Info("image pushed", zap.String("digest", digest), zap.String("ref", imageRef))

	// 10. Optionally run a security scan.
	if b.scanProvider.HasScan() {
		scanName := scanner.ScanName(dep.ID, b.scanProviderName)
		if err := b.store.MarkScanning(ctx, dep.ID, scanName); err != nil {
			lastErr = fmt.Errorf("mark scanning: %w", err)
			return
		}
		var scanResult *scanner.ScanResult
		var scanErr error
		if b.whileWanted(ctx, log, dep.ID, scanName, nil, func(waitCtx context.Context) {
			// The digest, not the tag: overlapping builds of one commit push
			// the same tag, and the scan must cover the image that is deployed.
			scanResult, scanErr = b.scanProvider.Scan(waitCtx, dep.ID, pinnedRef(imageRef, digest))
		}) {
			b.logReplaced(ctx, log, dep.ID, "scan")
			return
		}
		if scanErr != nil {
			log.Warn("scan failed to run", zap.Error(scanErr))
			_ = b.store.AppendLog(ctx, dep.ID, "stdout", "[canette] scan error: "+scanErr.Error())
			_ = b.store.SetScanResults(ctx, dep.ID, "error", "", "", "")
		} else {
			for _, note := range scanResult.Notes {
				_ = b.store.AppendLog(ctx, dep.ID, "stdout", "[canette] "+note)
			}
			if err := b.store.SetScanResults(ctx, dep.ID, scanResult.Status, scanResult.Summary, scanResult.Findings, scanResult.SBOM); err != nil {
				log.Warn("store scan results", zap.Error(err))
			}
			if scanResult.Blocked {
				lastErr = fmt.Errorf("scan blocked deployment: %s", scanResult.Reason)
				return
			}
			log.Info("scan complete", zap.String("status", scanResult.Status))
		}
	}

	// 11. Transition to deploying.
	if err := b.store.MarkDeploying(ctx, dep.ID, digest); err != nil {
		lastErr = fmt.Errorf("mark deploying: %w", err)
		return
	}
	log.Info("build complete, deployment queued for controller")
	lastErr = nil // success — suppress the deferred MarkFailed
}

// waitForPod polls until the pod for jobName has been assigned a name and
// scheduled (phase is not empty and not Unknown). This ensures the pod exists
// before we try to stream its logs.
func (b *Builder) waitForPod(ctx context.Context, log *zap.Logger, jobName string) (string, error) {
	deadline := time.Now().Add(2 * time.Minute)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		default:
		}
		pods, err := b.k8s.CoreV1().Pods(b.cfg.Namespace).List(ctx, metav1.ListOptions{
			LabelSelector: labels.Set{"job-name": jobName}.String(),
		})
		if err != nil {
			return "", fmt.Errorf("list pods: %w", err)
		}
		for _, p := range pods.Items {
			if p.Name != "" && p.Status.Phase != "" && p.Status.Phase != corev1.PodUnknown {
				log.Debug("pod found", zap.String("pod", p.Name), zap.String("phase", string(p.Status.Phase)))
				return p.Name, nil
			}
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	return "", fmt.Errorf("pod for job %s did not appear within 2 minutes", jobName)
}

// maxBuildLogLines is the maximum number of lines stored per deployment.
// Lines beyond this limit are silently dropped (interceptor lines are still captured).
// This prevents a malicious or runaway build from flooding the build_logs table.
const maxBuildLogLines = 50_000

// tailLogs streams logs from the given containers sequentially.
// interceptors maps line prefixes (e.g. "CAN_IMAGE_DIGEST=") to destination pointers;
// matching lines are captured in memory and not written to the build log store.
func (b *Builder) tailLogs(ctx context.Context, log *zap.Logger, deploymentID, podName string, containers []string, interceptors map[string]*string) {
	var linesWritten int
	for _, container := range containers {
		if ctx.Err() != nil {
			return
		}
		log.Info("streaming container logs", zap.String("container", container), zap.String("pod", podName))
		if err := b.streamContainerLogs(ctx, log, deploymentID, podName, container, interceptors, &linesWritten); err != nil {
			log.Warn("log stream ended with error", zap.String("container", container), zap.Error(err))
		} else {
			log.Info("log stream finished", zap.String("container", container))
		}
	}
}

func (b *Builder) streamContainerLogs(ctx context.Context, log *zap.Logger, deploymentID, podName, container string, interceptors map[string]*string, linesWritten *int) error {
	// Wait for the container to start before following its logs: the pod
	// can exist before its containers do, and the log of a container that is
	// still waiting can come back empty instead of as an error, which would
	// end the tail before the build printed anything.
	const maxAttempts = 40
	var stream interface {
		Read([]byte) (int, error)
		Close() error
	}
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		pod, err := b.k8s.CoreV1().Pods(b.cfg.Namespace).Get(ctx, podName, metav1.GetOptions{})
		if err == nil && !k8sjobs.ContainerStarted(pod, container) {
			err = fmt.Errorf("container %s has not started", container)
		}
		if err == nil {
			req := b.k8s.CoreV1().Pods(b.cfg.Namespace).GetLogs(podName, &corev1.PodLogOptions{
				Container: container,
				Follow:    true,
			})
			var s io.ReadCloser
			if s, err = req.Stream(ctx); err == nil {
				stream = s
				break
			}
		}
		if attempt == maxAttempts {
			return fmt.Errorf("open log stream for %s after %d attempts: %w", container, maxAttempts, err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(b.logRetryInterval):
		}
	}
	defer stream.Close()

	writeLine := func(line string) {
		for prefix, dest := range interceptors {
			if strings.HasPrefix(line, prefix) {
				*dest = strings.TrimPrefix(line, prefix)
				return
			}
		}
		if *linesWritten >= maxBuildLogLines {
			if *linesWritten == maxBuildLogLines {
				// Write exactly one warning as the final log entry.
				_ = b.store.AppendLog(ctx, deploymentID, "stdout",
					fmt.Sprintf("[canette] build log limit reached (%d lines) — further output suppressed", maxBuildLogLines))
				*linesWritten++
			}
			return
		}
		if werr := b.store.AppendLog(ctx, deploymentID, "stdout", line); werr != nil {
			log.Warn("failed to write build log line", zap.Error(werr))
		}
		*linesWritten++
	}

	buf := make([]byte, 4096)
	var partial strings.Builder
	for {
		n, err := stream.Read(buf)
		if n > 0 {
			partial.Write(buf[:n])
			for {
				s := partial.String()
				idx := strings.IndexByte(s, '\n')
				if idx < 0 {
					break
				}
				line := s[:idx]
				partial.Reset()
				partial.WriteString(s[idx+1:])
				writeLine(line)
			}
		}
		if err != nil {
			if s := partial.String(); s != "" {
				writeLine(s)
			}
			if errors.Is(err, io.EOF) {
				return nil
			}
			return fmt.Errorf("read log stream: %w", err)
		}
	}
}
