// Package k8s builds Kubernetes resource manifests for app deployments.
package k8s

import (
	"fmt"
	"path"

	libk8s "canette.dev/lib/k8s"
)

// AppResources holds all K8s objects needed to deploy one app.
type AppResources struct {
	Namespace       map[string]interface{}
	Secret          map[string]interface{} // nil when no secrets
	ImagePullSecret map[string]interface{} // nil when imagePullSecrets not enabled
	Deployment      map[string]interface{} // nil when IsCronJob
	Service         map[string]interface{} // nil when IsCronJob
	HTTPRoute       map[string]interface{} // nil when SkipHTTPRoute or IsCronJob
	CronJob         map[string]interface{} // nil unless IsCronJob
	PVCs            []map[string]interface{}
	ConfigMaps      []map[string]interface{}
	AuthgateSecret  map[string]interface{} // nil unless PasswordGate is enabled (never set for CronJobs)
	NetworkPolicy   map[string]interface{} // nil when NetworkPolicyEnabled is false
	// PodDisruptionBudget is nil for CronJobs and single-replica apps.
	PodDisruptionBudget map[string]interface{}
	ResourceQuota       map[string]interface{} // nil when NamespacePolicy.QuotaHard is empty
	LimitRange          map[string]interface{} // nil when NamespacePolicy.LimitRangeLimits is empty
	AppSlug             string                 // needed by apply.go to clean up a stale AuthgateSecret when AuthgateSecret is nil
	AppID               string                 // checked by apply.go before it deletes a stale object of the app
}

// WorkloadDefaults holds platform-wide workload settings from Helm values.
// A nil field means "leave it out" and use the Kubernetes default. 0 is a
// real value (e.g. backoffLimit: 0 means no retries).
type WorkloadDefaults struct {
	TerminationGracePeriodSeconds  *int
	RevisionHistoryLimit           *int
	CronJobStartingDeadlineSeconds *int
	CronJobBackoffLimit            *int
	CronJobActiveDeadlineSeconds   *int
	CronJobTTLSecondsAfterFinished *int
}

// PodSecurityLevels are the Pod Security Admission levels set as labels on
// every app namespace. An empty level leaves that label off.
type PodSecurityLevels struct {
	Enforce string
	Warn    string
	Audit   string
	// Version ("latest" or e.g. "v1.30") pins the policy version each level is
	// checked against, set as the matching *-version label. Empty leaves the
	// version labels off, which Kubernetes treats as "latest".
	Version string
}

// NamespacePolicy holds platform-wide settings for every app namespace,
// set from Helm values.
type NamespacePolicy struct {
	PodSecurity PodSecurityLevels
	// QuotaHard is a ResourceQuota spec.hard map. Empty means no quota.
	QuotaHard map[string]interface{}
	// LimitRangeLimits is a LimitRange spec.limits list. Empty means no LimitRange.
	LimitRangeLimits []interface{}
}

// Resources holds resolved Kubernetes resource requests and limits.
type Resources struct {
	CPURequest    string
	MemoryRequest string
	CPULimit      string
	MemoryLimit   string
}

// VolumeSpec describes a volume to mount in the app container.
type VolumeSpec struct {
	ID        string // app_volumes.id, set as the canette.dev/volume-id label
	Name      string
	Type      string // "pvc" | "emptyDir" | "configmap"
	MountPath string
	Size      string // PVC (required) and optional emptyDir size limit
	Content   string // configmap only
}

// PasswordGateConfig describes the optional HTTP Basic Auth gate for a web
// app — a single shared password, not individual accounts, so there is no
// username: the authgate sidecar accepts any username alongside the correct
// password.
type PasswordGateConfig struct {
	Enabled      bool
	PasswordHash string // bcrypt hash, e.g. "$2b$10$..." — never a plaintext password
}

// HealthcheckSpec describes a resolved readinessProbe to attach to the main
// container. nil means no probe is generated (canette.yaml has no
// healthcheck block) — the default, unchanged behavior for every app that
// hasn't opted in.
type HealthcheckSpec struct {
	TCP                 bool   // tcpSocket probe instead of httpGet
	Path                string // httpGet path, unused when TCP
	Port                int
	InitialDelaySeconds int
	PeriodSeconds       int
}

// SecuritySpec is the resolved canette.yaml hardened mode for the app
// container. nil leaves the container at the platform defaults.
type SecuritySpec struct {
	User           int64 // runAsUser, runAsGroup and the pod's fsGroup
	ReadOnlyRootFS bool
	WritablePaths  []string // emptyDir mounts, only used when ReadOnlyRootFS
}

// DeployConfig carries everything needed to build resources.
type DeployConfig struct {
	ProjectID               string
	ProjectSlug             string
	ProjectOwner            string // user ID who created the project (may be empty)
	AppID                   string // apps.id, set as the canette.dev/app-id label
	AppSlug                 string
	ImageRef                string // full image reference including digest, e.g. "registry/proj/app@sha256:..."
	Port                    int
	Replicas                int
	Resources               Resources
	EnvVars                 map[string]string // plain-text env vars
	SecretData              map[string][]byte // decrypted secret values
	GatewayName             string
	GatewayNamespace        string
	NetworkPolicyEnabled    bool // global toggle for the default per-app NetworkPolicy
	ClusterDomain           string
	Command                 []string // optional command override (canette.yaml runtime.command)
	SkipHTTPRoute           bool     // true when deployment_type == "private" or ingress.enabled == false
	IsCronJob               bool     // true when deployment_type == "cronjob"
	Schedule                string   // cron expression, only used when IsCronJob
	ImagePullSecretName     string   // Name of the imagePullSecret to reference in pod spec
	ImagePullSecretData     []byte   // raw .dockerconfigjson content; Go's JSON marshaler base64-encodes []byte in data fields
	Volumes                 []VolumeSpec
	ExtraHostnames          []string // admin-assigned custom hostnames, added to the HTTPRoute alongside the platform-generated one
	CommitSha               string   // git commit SHA for the deployed revision, surfaced as app.kubernetes.io/version
	DeploymentID            string   // deployments.id row that triggered this apply, surfaced as an annotation
	PasswordGate            PasswordGateConfig
	AuthgateImage           string           // canette-authgate sidecar image ref, only read when PasswordGate.Enabled
	AuthgateImagePullPolicy string           // imagePullPolicy for the authgate sidecar; empty leaves the Kubernetes default
	Healthcheck             *HealthcheckSpec // nil when canette.yaml has no healthcheck block
	Security                *SecuritySpec    // nil when canette.yaml hardened mode is off
	Workload                WorkloadDefaults
	NamespacePolicy         NamespacePolicy
	StorageClassName        string // PVC storage class; empty uses the cluster default
}

// setIfSet sets m[key] = *v only when v is non-nil, so unset defaults are
// left to Kubernetes.
func setIfSet(m map[string]interface{}, key string, v *int) {
	if v != nil {
		m[key] = *v
	}
}

func hasPVC(volumes []VolumeSpec) bool {
	for _, v := range volumes {
		if v.Type == "pvc" {
			return true
		}
	}
	return false
}

// volumeLabels returns the labels of the object backing a volume: the app's
// labels plus the volume's id, which a queued deletion of an earlier volume
// with the same name checks before it deletes (#333).
func volumeLabels(labels map[string]interface{}, volumeID string) map[string]interface{} {
	if volumeID == "" {
		return labels
	}
	out := make(map[string]interface{}, len(labels)+1)
	for k, v := range labels {
		out[k] = v
	}
	out[libk8s.LabelVolumeID] = volumeID
	return out
}

// shortSHA returns the first 7 characters of a commit SHA for display as a version label,
// or the input unchanged if shorter, or "" if empty.
func shortSHA(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

// resourceMeta builds a top-level metadata block, omitting the annotations key when nil.
func resourceMeta(name, namespace string, labels, annotations map[string]interface{}) map[string]interface{} {
	meta := map[string]interface{}{
		"name":      name,
		"namespace": namespace,
		"labels":    labels,
	}
	if annotations != nil {
		meta["annotations"] = annotations
	}
	return meta
}

// templateMeta builds a pod template metadata block, omitting the annotations key when nil.
func templateMeta(labels, annotations map[string]interface{}) map[string]interface{} {
	meta := map[string]interface{}{"labels": labels}
	if annotations != nil {
		meta["annotations"] = annotations
	}
	return meta
}

// AppNamespace returns the K8s namespace for a project: can-{id[:8]}-{slug[:50]}.
var AppNamespace = libk8s.AppNamespace

func secretName(appSlug string) string {
	return appSlug + "-secrets"
}

// authgateSidecarPort is the internal-only port the password-gate authgate
// sidecar listens on. MUST stay in sync with
// apps/api/src/services/reserved-ports.ts' AUTHGATE_SIDECAR_PORT — the
// Service's targetPort switches to this value when the gate is enabled, and
// apps may never declare this as their own runtime port (enforced in the
// API's createApp/updateApp port validation).
const authgateSidecarPort = 39191

const authgateContainerName = "authgate"

const authgateHealthzPath = "/.canette-gate/healthz"

func authgateSecretName(appSlug string) string {
	return appSlug + "-authgate"
}

const networkPolicyName = "canette-default"

const resourceQuotaName = "canette-quota"

const limitRangeName = "canette-limits"

// appContainerSecurityContext returns the app container's securityContext.
// Only the app container: the authgate sidecar keeps its own fixed one.
func appContainerSecurityContext(sec *SecuritySpec) map[string]interface{} {
	sc := map[string]interface{}{"allowPrivilegeEscalation": false}
	if sec == nil {
		return sc
	}
	// Hardened mode: together with the pod-level seccomp profile this meets
	// the Pod Security "restricted" level.
	sc["runAsNonRoot"] = true
	sc["runAsUser"] = sec.User
	sc["runAsGroup"] = sec.User
	sc["readOnlyRootFilesystem"] = sec.ReadOnlyRootFS
	sc["capabilities"] = map[string]interface{}{"drop": []interface{}{"ALL"}}
	return sc
}

// podSecurityContext returns the pod-level securityContext. In hardened mode
// fsGroup makes volumes writable for the app's UID; OnRootMismatch skips the
// recursive chown on every start once ownership is right.
func podSecurityContext(sec *SecuritySpec) map[string]interface{} {
	sc := map[string]interface{}{
		"seccompProfile": map[string]interface{}{"type": "RuntimeDefault"},
	}
	if sec != nil {
		sc["fsGroup"] = sec.User
		sc["fsGroupChangePolicy"] = "OnRootMismatch"
	}
	return sc
}

// writablePathVolumes returns an emptyDir volume and mount for each hardened
// mode writable path. A user volume on the same mount path wins, and volume
// names skip any name a user volume already has.
func writablePathVolumes(paths []string, userVolumes []VolumeSpec) (volumes, mounts []interface{}) {
	usedNames := make(map[string]bool, len(userVolumes))
	usedPaths := make(map[string]bool, len(userVolumes))
	for _, v := range userVolumes {
		usedNames[v.Name] = true
		usedPaths[v.MountPath] = true
	}
	n := 0
	for _, p := range paths {
		if usedPaths[p] {
			continue
		}
		name := fmt.Sprintf("canette-writable-%d", n)
		for usedNames[name] {
			n++
			name = fmt.Sprintf("canette-writable-%d", n)
		}
		n++
		volumes = append(volumes, map[string]interface{}{
			"name": name, "emptyDir": map[string]interface{}{},
		})
		mounts = append(mounts, map[string]interface{}{
			"name": name, "mountPath": p,
		})
	}
	return volumes, mounts
}

// BuildResources constructs all K8s resource manifests for an app deployment.
func BuildResources(cfg DeployConfig) AppResources {
	ns := AppNamespace(cfg.ProjectID, cfg.ProjectSlug)

	// selectorLabels are stable across redeploys of the same app - used only for
	// Deployment.spec.selector.matchLabels and Service.spec.selector, both of which must
	// never contain a per-deploy value (selector is immutable once a Deployment is created).
	selectorLabels := map[string]interface{}{
		libk8s.LabelManagedBy:   libk8s.LabelManagedByVal,
		libk8s.LabelProject:     cfg.ProjectSlug,
		libk8s.LabelProjectID:   cfg.ProjectID,
		libk8s.LabelApp:         cfg.AppSlug,
		libk8s.LabelK8sName:     cfg.AppSlug,
		libk8s.LabelK8sInstance: cfg.AppSlug,
	}

	// resourceLabels is a superset used for every resource's own metadata.labels and for pod
	// template labels - safe to include per-deploy values like the version label here.
	resourceLabels := make(map[string]interface{}, len(selectorLabels)+2)
	for k, v := range selectorLabels {
		resourceLabels[k] = v
	}
	resourceLabels[libk8s.LabelK8sPartOf] = cfg.ProjectSlug
	if cfg.AppID != "" {
		// Deletes check it, so they never remove another app's object that
		// took the same name after a slug reuse (see Owner in apply.go).
		resourceLabels[libk8s.LabelAppID] = cfg.AppID
	}
	if sha := shortSHA(cfg.CommitSha); sha != "" {
		resourceLabels[libk8s.LabelK8sVersion] = sha
	}
	if cfg.DeploymentID != "" {
		// Lets apply.go and the health watcher filter pods to the ones belonging
		// to the deployment currently being reconciled, instead of matching any
		// pod for the app regardless of which (possibly stale, still-terminating)
		// deployment it came from.
		resourceLabels[libk8s.LabelDeployment] = cfg.DeploymentID
	}
	labels := resourceLabels

	var annotations map[string]interface{}
	if cfg.DeploymentID != "" {
		annotations = map[string]interface{}{libk8s.AnnotDeploymentID: cfg.DeploymentID}
	}

	nsLabels := map[string]interface{}{
		libk8s.LabelManagedBy: libk8s.LabelManagedByVal,
		libk8s.LabelProject:   cfg.ProjectSlug,
		libk8s.LabelProjectID: cfg.ProjectID,
	}
	if cfg.ProjectOwner != "" {
		nsLabels[libk8s.LabelOwner] = cfg.ProjectOwner
	}

	// Pod Security Admission labels go on the Namespace only, not on the
	// namespace-level policy objects that reuse nsLabels below.
	namespaceLabels := make(map[string]interface{}, len(nsLabels)+6)
	for k, v := range nsLabels {
		namespaceLabels[k] = v
	}
	for mode, level := range map[string]string{
		"enforce": cfg.NamespacePolicy.PodSecurity.Enforce,
		"warn":    cfg.NamespacePolicy.PodSecurity.Warn,
		"audit":   cfg.NamespacePolicy.PodSecurity.Audit,
	} {
		if level != "" {
			namespaceLabels["pod-security.kubernetes.io/"+mode] = level
			if v := cfg.NamespacePolicy.PodSecurity.Version; v != "" {
				namespaceLabels["pod-security.kubernetes.io/"+mode+"-version"] = v
			}
		}
	}

	namespace := map[string]interface{}{
		"apiVersion": "v1",
		"kind":       "Namespace",
		"metadata": map[string]interface{}{
			"name":   ns,
			"labels": namespaceLabels,
		},
	}

	var resourceQuota, limitRange map[string]interface{}
	if len(cfg.NamespacePolicy.QuotaHard) > 0 {
		resourceQuota = map[string]interface{}{
			"apiVersion": "v1",
			"kind":       "ResourceQuota",
			"metadata":   resourceMeta(resourceQuotaName, ns, nsLabels, nil),
			"spec":       map[string]interface{}{"hard": cfg.NamespacePolicy.QuotaHard},
		}
	}
	if len(cfg.NamespacePolicy.LimitRangeLimits) > 0 {
		limitRange = map[string]interface{}{
			"apiVersion": "v1",
			"kind":       "LimitRange",
			"metadata":   resourceMeta(limitRangeName, ns, nsLabels, nil),
			"spec":       map[string]interface{}{"limits": cfg.NamespacePolicy.LimitRangeLimits},
		}
	}

	var networkPolicy map[string]interface{}
	if cfg.NetworkPolicyEnabled {
		networkPolicy = map[string]interface{}{
			"apiVersion": "networking.k8s.io/v1",
			"kind":       "NetworkPolicy",
			"metadata":   resourceMeta(networkPolicyName, ns, nsLabels, nil),
			"spec": map[string]interface{}{
				"podSelector": map[string]interface{}{}, // all pods in the namespace
				"policyTypes": []interface{}{"Ingress", "Egress"},
				"ingress": []interface{}{
					map[string]interface{}{
						"from": []interface{}{
							map[string]interface{}{
								"namespaceSelector": map[string]interface{}{
									"matchLabels": map[string]interface{}{
										"kubernetes.io/metadata.name": cfg.GatewayNamespace,
									},
								},
							},
							// A bare podSelector (no namespaceSelector) matches pods in the
							// policy's own namespace. A project's apps share one namespace,
							// so this lets them reach each other (e.g. an app's own database).
							map[string]interface{}{
								"podSelector": map[string]interface{}{},
							},
						},
					},
				},
				"egress": []interface{}{
					// Same-namespace egress, mirroring the ingress rule above — otherwise
					// the internet ipBlock's RFC-1918 exclusion (below) blocks pod/Service
					// CIDRs entirely, including traffic to a database in the same namespace.
					map[string]interface{}{
						"to": []interface{}{
							map[string]interface{}{
								"podSelector": map[string]interface{}{},
							},
						},
					},
					// DNS — namespaceSelector + port restriction rather than a bare
					// port-only rule, so 53 isn't open to arbitrary destinations.
					// kube-system is where CoreDNS/kube-dns lives on virtually every
					// distro; a podSelector was considered but rejected since the DNS
					// pod label (k8s-app: kube-dns vs coredns) isn't portable.
					map[string]interface{}{
						"to": []interface{}{
							map[string]interface{}{
								"namespaceSelector": map[string]interface{}{
									"matchLabels": map[string]interface{}{
										"kubernetes.io/metadata.name": "kube-system",
									},
								},
							},
						},
						"ports": []interface{}{
							map[string]interface{}{"protocol": "UDP", "port": int64(53)},
							map[string]interface{}{"protocol": "TCP", "port": int64(53)},
						},
					},
					// Internet egress minus reserved ranges. This also enforces
					// inter-namespace/cluster-internal isolation for free, since pod
					// and Service CIDRs fall inside these same ranges. Keep in sync
					// with the build policies (buildkitd and build Jobs) in
					// charts/canette/templates/_helpers.tpl (canette.buildEgress).
					map[string]interface{}{
						"to": []interface{}{
							map[string]interface{}{
								"ipBlock": map[string]interface{}{
									"cidr": "0.0.0.0/0",
									"except": []interface{}{
										"10.0.0.0/8",
										"172.16.0.0/12",
										"192.168.0.0/16",
										"100.64.0.0/10",
										"169.254.0.0/16",
										"127.0.0.0/8",
									},
								},
							},
						},
					},
				},
			},
		}
	}

	var secretObj map[string]interface{}
	if len(cfg.SecretData) > 0 {
		data := make(map[string]interface{}, len(cfg.SecretData))
		for k, v := range cfg.SecretData {
			data[k] = v
		}
		secretObj = map[string]interface{}{
			"apiVersion": "v1",
			"kind":       "Secret",
			"metadata": map[string]interface{}{
				"name":      secretName(cfg.AppSlug),
				"namespace": ns,
				"labels":    labels,
			},
			"data": data,
		}
	}

	// Create imagePullSecret if enabled and credentials exist
	var imagePullSecret map[string]interface{}
	if cfg.ImagePullSecretName != "" && len(cfg.ImagePullSecretData) > 0 {
		imagePullSecret = map[string]interface{}{
			"apiVersion": "v1",
			"kind":       "Secret",
			"metadata": map[string]interface{}{
				"name":      cfg.ImagePullSecretName,
				"namespace": ns,
				// Shared by every app in the namespace, so it carries the
				// project's labels, and app label selectors never match it.
				"labels": nsLabels,
			},
			"type": "kubernetes.io/dockerconfigjson",
			"data": map[string]interface{}{
				".dockerconfigjson": cfg.ImagePullSecretData,
			},
		}
	}

	port := cfg.Port
	if port == 0 {
		port = 3000
	}

	// Build the env list. For non-CronJob apps, inject PORT first so railpack-built
	// apps bind to the configured port. CronJobs typically don't listen on a port.
	var envList []interface{}
	if !cfg.IsCronJob {
		envList = append(envList, map[string]interface{}{"name": "PORT", "value": fmt.Sprintf("%d", port)})
	}
	for k, v := range cfg.EnvVars {
		envList = append(envList, map[string]interface{}{
			"name":  k,
			"value": v,
		})
	}

	resourceSpec := map[string]interface{}{
		"requests": map[string]interface{}{
			"cpu":    cfg.Resources.CPURequest,
			"memory": cfg.Resources.MemoryRequest,
		},
		"limits": map[string]interface{}{
			"cpu":    cfg.Resources.CPULimit,
			"memory": cfg.Resources.MemoryLimit,
		},
	}

	containerSpec := map[string]interface{}{
		"name":      cfg.AppSlug,
		"image":     cfg.ImageRef,
		"env":       envList,
		"resources": resourceSpec,
		// Blocks setuid escalation (e.g. sudo). Root dropping privileges via
		// gosu/su-exec still works. Stricter settings are opt-in, see below.
		"securityContext": appContainerSecurityContext(cfg.Security),
	}
	if len(cfg.Command) > 0 {
		containerSpec["command"] = cfg.Command
	}
	if !cfg.IsCronJob {
		containerSpec["ports"] = []interface{}{
			map[string]interface{}{"containerPort": port, "protocol": "TCP"},
		}
		// readinessProbe only — no livenessProbe. A failing readinessProbe just
		// pulls the pod from Service endpoints and feeds the health watcher's
		// PodReady check; it never causes Kubernetes to kill/restart the
		// container, so a misconfigured initial_delay/path can't turn a
		// slow-starting app into a new restart-crash-loop.
		if cfg.Healthcheck != nil {
			probe := map[string]interface{}{
				"initialDelaySeconds": cfg.Healthcheck.InitialDelaySeconds,
				"periodSeconds":       cfg.Healthcheck.PeriodSeconds,
			}
			if cfg.Healthcheck.TCP {
				probe["tcpSocket"] = map[string]interface{}{"port": cfg.Healthcheck.Port}
			} else {
				probe["httpGet"] = map[string]interface{}{
					"path": cfg.Healthcheck.Path,
					"port": cfg.Healthcheck.Port,
				}
			}
			containerSpec["readinessProbe"] = probe
		}
	}
	if len(cfg.SecretData) > 0 {
		containerSpec["envFrom"] = []interface{}{
			map[string]interface{}{
				"secretRef": map[string]interface{}{"name": secretName(cfg.AppSlug)},
			},
		}
	}

	// Build volume and volumeMount entries for each configured volume.
	var pvcs []map[string]interface{}
	var configMaps []map[string]interface{}
	var podVolumes []interface{}
	var volumeMounts []interface{}

	for _, v := range cfg.Volumes {
		switch v.Type {
		case "pvc":
			pvcName := libk8s.PVCName(cfg.AppSlug, v.Name)
			pvcSpec := map[string]interface{}{
				"accessModes": []interface{}{"ReadWriteOnce"},
				"resources": map[string]interface{}{
					"requests": map[string]interface{}{"storage": v.Size},
				},
			}
			// Omitted when empty, so the cluster's default StorageClass applies.
			// apply.go keeps an existing PVC's class, since the field is immutable.
			if cfg.StorageClassName != "" {
				pvcSpec["storageClassName"] = cfg.StorageClassName
			}
			pvcs = append(pvcs, map[string]interface{}{
				"apiVersion": "v1",
				"kind":       "PersistentVolumeClaim",
				"metadata": map[string]interface{}{
					"name":      pvcName,
					"namespace": ns,
					"labels":    volumeLabels(labels, v.ID),
				},
				"spec": pvcSpec,
			})
			podVolumes = append(podVolumes, map[string]interface{}{
				"name":                  v.Name,
				"persistentVolumeClaim": map[string]interface{}{"claimName": pvcName},
			})
			volumeMounts = append(volumeMounts, map[string]interface{}{
				"name": v.Name, "mountPath": v.MountPath,
			})

		case "emptyDir":
			emptyDir := map[string]interface{}{}
			if v.Size != "" {
				emptyDir["sizeLimit"] = v.Size
			}
			podVolumes = append(podVolumes, map[string]interface{}{
				"name": v.Name, "emptyDir": emptyDir,
			})
			volumeMounts = append(volumeMounts, map[string]interface{}{
				"name": v.Name, "mountPath": v.MountPath,
			})

		case "configmap":
			cmName := libk8s.VolumeConfigMapName(cfg.AppSlug, v.Name)
			filename := path.Base(v.MountPath)
			configMaps = append(configMaps, map[string]interface{}{
				"apiVersion": "v1",
				"kind":       "ConfigMap",
				"metadata": map[string]interface{}{
					"name":      cmName,
					"namespace": ns,
					"labels":    volumeLabels(labels, v.ID),
				},
				"data": map[string]interface{}{filename: v.Content},
			})
			podVolumes = append(podVolumes, map[string]interface{}{
				"name": v.Name,
				"configMap": map[string]interface{}{
					"name":  cmName,
					"items": []interface{}{map[string]interface{}{"key": filename, "path": filename}},
				},
			})
			volumeMounts = append(volumeMounts, map[string]interface{}{
				"name": v.Name, "mountPath": v.MountPath, "subPath": filename,
			})
		}
	}

	if cfg.Security != nil && cfg.Security.ReadOnlyRootFS {
		wv, wm := writablePathVolumes(cfg.Security.WritablePaths, cfg.Volumes)
		podVolumes = append(podVolumes, wv...)
		volumeMounts = append(volumeMounts, wm...)
	}

	if len(volumeMounts) > 0 {
		containerSpec["volumeMounts"] = volumeMounts
	}

	podSpec := map[string]interface{}{
		"containers": []interface{}{containerSpec},
		// Apps never need the K8s API; without a token, a compromised app can't
		// read namespace secrets such as canette-registry-creds.
		"automountServiceAccountToken": false,
		// All apps in a project share a namespace, so service links would inject
		// e.g. REDIS_PORT=tcp://... from a sibling app named "redis" and break
		// apps that expect a port number there.
		"enableServiceLinks": false,
		"securityContext":    podSecurityContext(cfg.Security),
	}
	setIfSet(podSpec, "terminationGracePeriodSeconds", cfg.Workload.TerminationGracePeriodSeconds)

	// Password-gate sidecar: only meaningful for apps with a Service/HTTPRoute,
	// so it's skipped entirely for CronJobs even if PasswordGate.Enabled is set
	// upstream (defense-in-depth alongside the store-layer guard).
	var authgateSecretObj map[string]interface{}
	if cfg.PasswordGate.Enabled && !cfg.IsCronJob {
		// The password hash is a plain env var value (via envFrom below), never
		// interpolated into a config file — unlike the old rendered Caddyfile,
		// there is no config-syntax injection surface to guard here.
		authgateSecretObj = map[string]interface{}{
			"apiVersion": "v1",
			"kind":       "Secret",
			"metadata": map[string]interface{}{
				"name":      authgateSecretName(cfg.AppSlug),
				"namespace": ns,
				"labels":    labels,
			},
			"data": map[string]interface{}{
				"PASSWORD_HASH": []byte(cfg.PasswordGate.PasswordHash),
			},
		}
		authgateContainer := map[string]interface{}{
			"name":  authgateContainerName,
			"image": cfg.AuthgateImage,
			"ports": []interface{}{
				map[string]interface{}{"containerPort": authgateSidecarPort, "protocol": "TCP"},
			},
			"env": []interface{}{
				map[string]interface{}{"name": "AUTHGATE_UPSTREAM_PORT", "value": fmt.Sprintf("%d", port)},
				map[string]interface{}{"name": "AUTHGATE_APP_SLUG", "value": cfg.AppSlug},
			},
			// prefix: "AUTHGATE_" makes the Secret's PASSWORD_HASH key surface as
			// the AUTHGATE_PASSWORD_HASH env var authgate's main.go reads.
			"envFrom": []interface{}{
				map[string]interface{}{
					"secretRef": map[string]interface{}{"name": authgateSecretName(cfg.AppSlug)},
					"prefix":    "AUTHGATE_",
				},
			},
			// runAsUser is required alongside runAsNonRoot: the FROM scratch
			// authgate image has no USER directive (defaults to UID 0), so without
			// an explicit non-root UID here the kubelet refuses to start the pod
			// ("container has runAsNonRoot and image will run as root"). Matches
			// the same runAsUser: 65534 (nobody) convention as the controller and
			// logstreamer Deployments (charts/canette/templates/*/deployment.yaml).
			"securityContext": map[string]interface{}{
				"runAsNonRoot":             true,
				"runAsUser":                65534,
				"allowPrivilegeEscalation": false,
				"readOnlyRootFilesystem":   true,
				"capabilities":             map[string]interface{}{"drop": []interface{}{"ALL"}},
			},
			// Explicit resources so a namespace ResourceQuota on cpu/memory
			// doesn't reject password-gated pods.
			"resources": map[string]interface{}{
				"requests": map[string]interface{}{"cpu": "10m", "memory": "16Mi"},
				"limits":   map[string]interface{}{"cpu": "100m", "memory": "64Mi"},
			},
			"livenessProbe": map[string]interface{}{
				"httpGet": map[string]interface{}{"path": authgateHealthzPath, "port": authgateSidecarPort},
			},
			"readinessProbe": map[string]interface{}{
				"httpGet": map[string]interface{}{"path": authgateHealthzPath, "port": authgateSidecarPort},
			},
		}
		if cfg.AuthgateImagePullPolicy != "" {
			authgateContainer["imagePullPolicy"] = cfg.AuthgateImagePullPolicy
		}
		podSpec["containers"] = append(podSpec["containers"].([]interface{}), authgateContainer)
	}

	if len(podVolumes) > 0 {
		podSpec["volumes"] = podVolumes
	}
	if cfg.ImagePullSecretName != "" {
		podSpec["imagePullSecrets"] = []interface{}{
			map[string]interface{}{"name": cfg.ImagePullSecretName},
		}
	}

	var deployment, service, httpRoute, cronJob, pdb map[string]interface{}

	if cfg.IsCronJob {
		podSpec["restartPolicy"] = "OnFailure"
		jobSpec := map[string]interface{}{
			"template": map[string]interface{}{
				"metadata": templateMeta(labels, annotations),
				"spec":     podSpec,
			},
		}
		setIfSet(jobSpec, "backoffLimit", cfg.Workload.CronJobBackoffLimit)
		// With concurrencyPolicy: Forbid, a hung run would otherwise block
		// every later run forever.
		setIfSet(jobSpec, "activeDeadlineSeconds", cfg.Workload.CronJobActiveDeadlineSeconds)
		setIfSet(jobSpec, "ttlSecondsAfterFinished", cfg.Workload.CronJobTTLSecondsAfterFinished)

		cronJobSpec := map[string]interface{}{
			"schedule":                   cfg.Schedule,
			"concurrencyPolicy":          "Forbid",
			"failedJobsHistoryLimit":     3,
			"successfulJobsHistoryLimit": 3,
			// The labels make the Jobs findable by app, e.g. by a deleted
			// app's cleanup, which waits for them (RemainingAppObjects).
			"jobTemplate": map[string]interface{}{"metadata": map[string]interface{}{"labels": labels}, "spec": jobSpec},
		}
		// Avoids a burst of missed runs (or "too many missed start times")
		// after controller or cluster downtime.
		setIfSet(cronJobSpec, "startingDeadlineSeconds", cfg.Workload.CronJobStartingDeadlineSeconds)

		cronJob = map[string]interface{}{
			"apiVersion": "batch/v1",
			"kind":       "CronJob",
			"metadata":   resourceMeta(cfg.AppSlug, ns, labels, annotations),
			"spec":       cronJobSpec,
		}
	} else {
		// A ReadWriteOnce PVC can only attach to one node at a time, so a
		// rolling update can deadlock with the new pod waiting for the volume
		// the old pod still holds. Apps with a PVC use Recreate instead.
		strategy := map[string]interface{}{
			"type": "RollingUpdate",
			"rollingUpdate": map[string]interface{}{
				"maxUnavailable": 0,
				"maxSurge":       1,
			},
		}
		if hasPVC(cfg.Volumes) {
			strategy = map[string]interface{}{"type": "Recreate"}
		}

		if cfg.Replicas > 1 {
			// matchLabelKeys scopes the spread to the pods of one ReplicaSet, so
			// old pods being replaced during a rollout don't skew it.
			spread := func(topologyKey string) map[string]interface{} {
				return map[string]interface{}{
					"maxSkew":           1,
					"topologyKey":       topologyKey,
					"whenUnsatisfiable": "ScheduleAnyway",
					"labelSelector":     map[string]interface{}{"matchLabels": selectorLabels},
					"matchLabelKeys":    []interface{}{"pod-template-hash"},
				}
			}
			podSpec["topologySpreadConstraints"] = []interface{}{
				spread("topology.kubernetes.io/zone"),
				spread("kubernetes.io/hostname"),
			}

			pdb = map[string]interface{}{
				"apiVersion": "policy/v1",
				"kind":       "PodDisruptionBudget",
				"metadata":   resourceMeta(cfg.AppSlug, ns, labels, nil),
				"spec": map[string]interface{}{
					"maxUnavailable": 1,
					"selector":       map[string]interface{}{"matchLabels": selectorLabels},
				},
			}
		}

		deploymentSpec := map[string]interface{}{
			"replicas": cfg.Replicas,
			"strategy": strategy,
			"selector": map[string]interface{}{
				"matchLabels": selectorLabels,
			},
			"template": map[string]interface{}{
				"metadata": templateMeta(labels, annotations),
				"spec":     podSpec,
			},
		}
		setIfSet(deploymentSpec, "revisionHistoryLimit", cfg.Workload.RevisionHistoryLimit)

		deployment = map[string]interface{}{
			"apiVersion": "apps/v1",
			"kind":       "Deployment",
			"metadata":   resourceMeta(cfg.AppSlug, ns, labels, annotations),
			"spec":       deploymentSpec,
		}

		// targetPort routes through the authgate sidecar when the password gate
		// is enabled; the external port (and thus the HTTPRoute, which targets
		// the Service by name/port and needs no changes) is unaffected.
		targetPort := port
		if cfg.PasswordGate.Enabled {
			targetPort = authgateSidecarPort
		}
		service = map[string]interface{}{
			"apiVersion": "v1",
			"kind":       "Service",
			"metadata": map[string]interface{}{
				"name":      cfg.AppSlug,
				"namespace": ns,
				"labels":    labels,
			},
			"spec": map[string]interface{}{
				"selector": selectorLabels,
				"ports": []interface{}{
					map[string]interface{}{
						"port":       port,
						"targetPort": targetPort,
						"protocol":   "TCP",
					},
				},
			},
		}

		if !cfg.SkipHTTPRoute {
			hostname := fmt.Sprintf("%s-%s.%s", cfg.AppSlug, cfg.ProjectSlug, cfg.ClusterDomain)
			// Extra hostnames route to the same backend via the same HTTPRoute — Gateway
			// API matches on any listed hostname, so no separate route objects are needed.
			// TLS is out of scope: canette only writes spec.hostnames here, never touches
			// the Gateway's listener certificates, so HTTPS for a custom hostname requires
			// a matching cert to already exist on the Gateway (admin's responsibility).
			hostnames := make([]interface{}, 0, 1+len(cfg.ExtraHostnames))
			hostnames = append(hostnames, hostname)
			for _, h := range cfg.ExtraHostnames {
				hostnames = append(hostnames, h)
			}
			httpRoute = map[string]interface{}{
				"apiVersion": "gateway.networking.k8s.io/v1",
				"kind":       "HTTPRoute",
				"metadata": map[string]interface{}{
					"name":      cfg.AppSlug,
					"namespace": ns,
					"labels":    labels,
				},
				"spec": map[string]interface{}{
					"parentRefs": []interface{}{
						map[string]interface{}{
							"group":     "gateway.networking.k8s.io",
							"kind":      "Gateway",
							"name":      cfg.GatewayName,
							"namespace": cfg.GatewayNamespace,
						},
					},
					"hostnames": hostnames,
					"rules": []interface{}{
						map[string]interface{}{
							"matches": []interface{}{
								map[string]interface{}{
									"path": map[string]interface{}{
										"type":  "PathPrefix",
										"value": "/",
									},
								},
							},
							"backendRefs": []interface{}{
								map[string]interface{}{
									"name": cfg.AppSlug,
									"port": port,
								},
							},
						},
					},
				},
			}
		}
	}

	return AppResources{
		Namespace:           namespace,
		Secret:              secretObj,
		ImagePullSecret:     imagePullSecret,
		Deployment:          deployment,
		Service:             service,
		HTTPRoute:           httpRoute,
		CronJob:             cronJob,
		PVCs:                pvcs,
		ConfigMaps:          configMaps,
		AuthgateSecret:      authgateSecretObj,
		NetworkPolicy:       networkPolicy,
		PodDisruptionBudget: pdb,
		ResourceQuota:       resourceQuota,
		LimitRange:          limitRange,
		AppSlug:             cfg.AppSlug,
		AppID:               cfg.AppID,
	}
}
