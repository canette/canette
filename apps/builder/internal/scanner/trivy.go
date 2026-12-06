package scanner

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"go.uber.org/zap"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/kubernetes"

	k8sjobs "canette.dev/builder/internal/k8s"
	libk8s "canette.dev/lib/k8s"
)

// TrivyProvider runs a Trivy K8s Job and streams its output to get scan results.
type TrivyProvider struct {
	k8s           kubernetes.Interface
	namespace     string
	trivyImage    string
	regAuthSecret string
	insecure      bool // true when scanning from an HTTP (non-TLS) registry
	sbomEnabled   bool
	policy        Policy
	logAppender   LogAppender
	log           *zap.Logger
}

func newTrivyProvider(cfg Config) *TrivyProvider {
	log := cfg.Log
	if log == nil {
		log = zap.NewNop()
	}
	// Auto-detect HTTP registries that need --insecure: in-cluster registry and localhost.
	insecure := strings.Contains(cfg.ImageRepo, ".svc.cluster.local") ||
		strings.HasPrefix(cfg.ImageRepo, "localhost") ||
		strings.HasPrefix(cfg.ImageRepo, "127.0.0.1")
	return &TrivyProvider{
		k8s:           cfg.K8sClient,
		namespace:     cfg.Namespace,
		trivyImage:    cfg.TrivyImage,
		regAuthSecret: cfg.RegAuthSecret,
		insecure:      insecure,
		sbomEnabled:   cfg.SBOMEnabled,
		policy:        cfg.policy(),
		logAppender:   cfg.LogAppender,
		log:           log,
	}
}

func (p *TrivyProvider) HasScan() bool { return true }

// Scan creates a Trivy K8s Job and waits for it to complete.
func (p *TrivyProvider) Scan(ctx context.Context, deploymentID, imageRef string) (*ScanResult, error) {
	log := p.log.With(zap.String("deployment", deploymentID))
	jobName := ScanName(deploymentID, "trivy")

	job := p.buildJob(deploymentID, imageRef, jobName)
	if err := k8sjobs.CreateJob(ctx, p.k8s, p.namespace, job); err != nil {
		return &ScanResult{Status: "error"}, fmt.Errorf("create trivy scan job: %w", err)
	}
	log.Info("trivy scan job created", zap.String("job", jobName))

	podName, err := p.waitForPod(ctx, log, jobName)
	if err != nil {
		return &ScanResult{Status: "error"}, fmt.Errorf("wait for trivy pod: %w", err)
	}

	var report, sbomB64 string
	logDone := make(chan struct{})
	go func() {
		defer close(logDone)
		p.streamLogs(ctx, log, deploymentID, podName, &report, &sbomB64)
	}()

	succeeded, err := k8sjobs.WaitForJob(ctx, p.k8s, p.namespace, jobName, log)
	<-logDone
	if err != nil {
		return &ScanResult{Status: "error"}, fmt.Errorf("watch trivy job: %w", err)
	}
	if !succeeded {
		return &ScanResult{Status: "error"}, fmt.Errorf("trivy scan job failed")
	}

	if report == "" {
		return &ScanResult{Status: "error"}, fmt.Errorf("trivy scan output had no findings report")
	}
	findings, err := parseTrivyReport(report)
	if err != nil {
		return &ScanResult{Status: "error"}, err
	}
	return p.policy.result(findings, true, decodeSBOM(sbomB64))
}

// trivyReport is the part of Trivy's JSON report canette reads.
type trivyReport struct {
	Results []struct {
		Target          string `json:"Target"`
		Class           string `json:"Class"`
		Vulnerabilities []struct {
			VulnerabilityID  string `json:"VulnerabilityID"`
			PkgName          string `json:"PkgName"`
			InstalledVersion string `json:"InstalledVersion"`
			FixedVersion     string `json:"FixedVersion"`
			Severity         string `json:"Severity"`
			Title            string `json:"Title"`
			PrimaryURL       string `json:"PrimaryURL"`
		} `json:"Vulnerabilities"`
	} `json:"Results"`
}

// parseTrivyReport decodes the CAN_SCAN_FINDINGS payload: Trivy's JSON
// report, gzipped (or not) and base64-encoded.
func parseTrivyReport(b64 string) ([]Finding, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil {
		return nil, fmt.Errorf("decode trivy report: %w", err)
	}
	if len(raw) >= 2 && raw[0] == 0x1f && raw[1] == 0x8b {
		zr, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, fmt.Errorf("decompress trivy report: %w", err)
		}
		if raw, err = io.ReadAll(io.LimitReader(zr, 256<<20)); err != nil {
			return nil, fmt.Errorf("decompress trivy report: %w", err)
		}
	}
	var rep trivyReport
	if err := json.Unmarshal(raw, &rep); err != nil {
		return nil, fmt.Errorf("parse trivy report: %w", err)
	}
	var out []Finding
	for _, r := range rep.Results {
		for _, v := range r.Vulnerabilities {
			out = append(out, Finding{
				ID:        v.VulnerabilityID,
				Pkg:       v.PkgName,
				Installed: v.InstalledVersion,
				Fixed:     v.FixedVersion,
				Severity:  v.Severity,
				Title:     v.Title,
				URL:       v.PrimaryURL,
				Target:    r.Target,
				Class:     r.Class,
			})
		}
	}
	return out, nil
}

// scanScriptTmpl is the Trivy container script template.
// If sbomEnabled is true a second trivy image pass generates a CycloneDX SBOM;
// otherwise only the vulnerability findings pass runs.
const scanScriptTmpl = `set -eu
IMAGE_REF="${IMAGE_REF}"

echo "Scanning ${IMAGE_REF} ..."
trivy image \
  --format json \
  --output /results/findings.json \
  --scanners vuln \
  --exit-code 0 \
  "${IMAGE_REF}" || { echo "[canette] trivy scan step failed"; exit 1; }
%s
REPORT_B64=$(gzip -c /results/findings.json | base64 | tr -d '\n')
echo "CAN_SCAN_FINDINGS=${REPORT_B64}"
%s`

const sbomBlock = `
echo "Generating SBOM ..."
trivy image \
  --format cyclonedx \
  --output /results/sbom.json \
  --scanners vuln \
  --exit-code 0 \
  "${IMAGE_REF}" || { echo "[canette] trivy sbom step failed"; exit 1; }
`

const sbomEmit = `
SBOM_B64=$(base64 < /results/sbom.json | tr -d '\n')
echo "CAN_SCAN_SBOM=${SBOM_B64}"
`

func (p *TrivyProvider) buildEnv(imageRef string) []corev1.EnvVar {
	env := []corev1.EnvVar{
		{Name: "IMAGE_REF", Value: imageRef},
		// The DB download's progress bar redraws itself with carriage
		// returns, which the build log stores as one unreadable line.
		{Name: "TRIVY_NO_PROGRESS", Value: "true"},
	}
	if p.insecure {
		env = append(env, corev1.EnvVar{Name: "TRIVY_INSECURE", Value: "true"})
	}
	return env
}

func (p *TrivyProvider) buildScript() string {
	if p.sbomEnabled {
		return fmt.Sprintf(scanScriptTmpl, sbomBlock, sbomEmit)
	}
	return fmt.Sprintf(scanScriptTmpl, "", "")
}

func (p *TrivyProvider) buildJob(deploymentID, imageRef, jobName string) *batchv1.Job {
	ttl := int32(600)
	backoff := int32(0)

	jobLabels := map[string]string{
		libk8s.LabelManagedBy:    libk8s.LabelManagedByVal,
		"app.kubernetes.io/name": "canette-builder",
		libk8s.LabelComponent:    "builder",
		libk8s.LabelDeployment:   deploymentID,
	}

	volumeMounts := []corev1.VolumeMount{
		{Name: "results", MountPath: "/results"},
	}
	volumes := []corev1.Volume{
		{Name: "results", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}},
	}
	if p.regAuthSecret != "" {
		volumes = append(volumes, corev1.Volume{
			Name: "registry-auth",
			VolumeSource: corev1.VolumeSource{
				Secret: &corev1.SecretVolumeSource{
					SecretName: p.regAuthSecret,
					Items:      []corev1.KeyToPath{{Key: ".dockerconfigjson", Path: "config.json"}},
				},
			},
		})
		volumeMounts = append(volumeMounts, corev1.VolumeMount{
			Name:      "registry-auth",
			MountPath: "/root/.docker",
			ReadOnly:  true,
		})
	}

	falseVal := false
	return &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name:      jobName,
			Namespace: p.namespace,
			Labels:    jobLabels,
			Annotations: map[string]string{
				libk8s.AnnotDeploymentID: deploymentID,
			},
		},
		Spec: batchv1.JobSpec{
			TTLSecondsAfterFinished: &ttl,
			BackoffLimit:            &backoff,
			ActiveDeadlineSeconds:   ptrInt64(600),
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: jobLabels},
				Spec: corev1.PodSpec{
					RestartPolicy:                corev1.RestartPolicyNever,
					AutomountServiceAccountToken: &falseVal,
					SecurityContext: &corev1.PodSecurityContext{
						SeccompProfile: &corev1.SeccompProfile{
							Type: corev1.SeccompProfileTypeRuntimeDefault,
						},
					},
					Volumes: volumes,
					Containers: []corev1.Container{
						{
							Name:         "trivy",
							Image:        p.trivyImage,
							Command:      []string{"sh", "-c", p.buildScript()},
							Env:          p.buildEnv(imageRef),
							VolumeMounts: volumeMounts,
							Resources: corev1.ResourceRequirements{
								Requests: corev1.ResourceList{
									corev1.ResourceCPU:    resource.MustParse("100m"),
									corev1.ResourceMemory: resource.MustParse("256Mi"),
								},
								Limits: corev1.ResourceList{
									corev1.ResourceCPU:    resource.MustParse("500m"),
									corev1.ResourceMemory: resource.MustParse("1Gi"),
								},
							},
							SecurityContext: &corev1.SecurityContext{
								AllowPrivilegeEscalation: &falseVal,
							},
						},
					},
				},
			},
		},
	}
}

func (p *TrivyProvider) streamLogs(ctx context.Context, log *zap.Logger, deploymentID, podName string, report, sbomB64 *string) {
	interceptors := map[string]*string{
		"CAN_SCAN_FINDINGS=": report,
		"CAN_SCAN_SBOM=":     sbomB64,
	}
	if err := p.streamContainerLogs(ctx, log, deploymentID, podName, "trivy", interceptors); err != nil {
		log.Warn("scan log stream ended with error", zap.Error(err))
	}
}

func (p *TrivyProvider) streamContainerLogs(ctx context.Context, log *zap.Logger, deploymentID, podName, container string, interceptors map[string]*string) error {
	// Wait for the container to start: the log of one still waiting can come
	// back empty, which would lose the scan's summary.
	const maxAttempts = 40
	var stream interface {
		Read([]byte) (int, error)
		Close() error
	}
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		pod, err := p.k8s.CoreV1().Pods(p.namespace).Get(ctx, podName, metav1.GetOptions{})
		if err == nil && !k8sjobs.ContainerStarted(pod, container) {
			err = fmt.Errorf("container %s has not started", container)
		}
		if err == nil {
			req := p.k8s.CoreV1().Pods(p.namespace).GetLogs(podName, &corev1.PodLogOptions{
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
			return fmt.Errorf("open scan log stream after %d attempts: %w", maxAttempts, err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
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
		if p.logAppender != nil {
			_ = p.logAppender.AppendLog(ctx, deploymentID, "stdout", line)
		}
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
				writeLine(s[:idx])
				partial.Reset()
				partial.WriteString(s[idx+1:])
			}
		}
		if err != nil {
			if s := partial.String(); s != "" {
				writeLine(s)
			}
			if errors.Is(err, io.EOF) {
				return nil
			}
			return fmt.Errorf("read scan log stream: %w", err)
		}
	}
}

func (p *TrivyProvider) waitForPod(ctx context.Context, log *zap.Logger, jobName string) (string, error) {
	deadline := time.Now().Add(2 * time.Minute)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		default:
		}
		pods, err := p.k8s.CoreV1().Pods(p.namespace).List(ctx, metav1.ListOptions{
			LabelSelector: labels.Set{"job-name": jobName}.String(),
		})
		if err != nil {
			return "", fmt.Errorf("list pods: %w", err)
		}
		for _, pod := range pods.Items {
			if pod.Name != "" && pod.Status.Phase != "" && pod.Status.Phase != corev1.PodUnknown {
				log.Debug("scan pod found", zap.String("pod", pod.Name))
				return pod.Name, nil
			}
		}
		time.Sleep(2 * time.Second)
	}
	return "", fmt.Errorf("scan pod for job %s did not appear within 2 minutes", jobName)
}

func decodeSBOM(b64 string) string {
	if b64 == "" {
		return ""
	}
	data, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return ""
	}
	return string(data)
}

func ptrInt64(i int64) *int64 { return &i }
