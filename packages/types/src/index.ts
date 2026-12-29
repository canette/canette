// Shared API response types — used by both apps/api and apps/ui.
// These mirror the database schema. Never include encrypted fields here.

export type UserRole = "admin" | "developer"

export interface User {
  id: string
  name: string
  email: string
  image?: string
  role: UserRole
  createdAt: string
  hasPassword?: boolean
}

export interface Team {
  id: string
  name: string
  isPersonal: boolean
  ownerId: string
  memberCount: number
  createdAt: string
  updatedAt: string
}

export interface TeamMember {
  userId: string
  name: string
  email: string
  image?: string
  joinedAt: string
}

export interface Project {
  id: string
  teamId: string
  name: string
  slug: string
  description?: string
  createdBy?: string
  createdAt: string
  updatedAt: string
}

export type GitProvider = "github" | "gitlab" | "gitea" | "generic"
export type GitCredentialType = "pat" | "ssh_key" | "github_app"

export interface GitCredential {
  id: string
  teamId: string | null  // null for system credentials (e.g. cluster GitHub App)
  name: string
  provider: GitProvider
  type: GitCredentialType
  installationId?: string    // only present for github_app type (per-team installations)
  connectedByUserId?: string // only present for github_app type (per-team installations)
  createdAt: string
  // encrypted_value is never returned by the API
}

export type AppSourceType = "git" | "image"
export type AppDeploymentType = "web" | "private" | "cronjob"

// Whether the app's CURRENT pod is actually healthy right now, independent of
// deploymentType.status: deployments.status ("live") means the deploy
// operation succeeded; runtimeHealth is a live signal from the controller's
// background health watcher that can flip to "unhealthy" long after a
// successful deploy (e.g. a later crash) or stay "unknown" for apps with no
// meaningful long-running-pod signal (cronjobs, stopped apps).
export type RuntimeHealth = "healthy" | "unhealthy" | "unknown"

// What Kubernetes itself reports for the app's workload object ("Kubernetes
// readiness"), separate from runtimeHealth, which is the verdict on the pods.
// Mirrors KubernetesStatus in apps/controller/internal/health/kubestatus.go.
export interface KubernetesStatus {
  // Whether the Deployment (web, private) or CronJob (cronjob) exists.
  workload: "present" | "missing"
  // Set for a present Deployment. available < desired means the app is
  // serving at reduced capacity.
  replicas?: { desired: number; ready: number; available: number; updated: number }
  // Set for a present Deployment: the deployments whose pods are ready, most
  // ready pods first. During a rolling update both the old and the new one
  // serve. Absent when no pod is ready.
  serving?: { deploymentId: string; readyPods: number }[]
  // Set for a present CronJob.
  cronJob?: {
    suspended: boolean
    lastScheduleTime?: string
    lastSuccessfulTime?: string
    // The newest Job the CronJob still owns. Absent with no lastScheduleTime:
    // the schedule has never run (not an error). Absent with a
    // lastScheduleTime: the Job was already cleaned up.
    lastJob?: {
      name: string
      outcome: "running" | "succeeded" | "failed"
      reason?: string
      startedAt?: string
      finishedAt?: string
    }
  }
}

export interface App {
  id: string
  projectId: string
  name: string
  slug: string
  sourceType: AppSourceType
  deploymentType: AppDeploymentType
  // Git source (empty string when sourceType === 'image')
  gitUrl: string
  gitBranch: string
  gitCredentialId?: string
  appPath: string
  // Image source (empty string when sourceType === 'git')
  imageUrl: string
  imageTag: string
  port: number
  schedule?: string
  liveUrl?: string
  // The status of the app's newest deployment, which may be superseded or
  // still in progress. Use lifecycleStatus for the state of the app.
  latestDeploymentStatus?: DeploymentStatus
  // The state of the app, from what it should run and how far canette has
  // got with that (#354). Absent for an app that was never deployed.
  lifecycleStatus?: AppLifecycleStatus
  // Why the controller's last change for the app failed, e.g. an admin
  // re-sync of the live deployment whose apply or rollout failed while the
  // app kept serving. Cleared by the next change that succeeds.
  lifecycleError?: string
  canetteConfig?: string
  // Manual sort order within the project, shared across the team — lower sorts first.
  position: number
  // Already "unknown" when the verdict is stale (not confirmed by the
  // controller in the last 10 minutes), so clients use it as is.
  runtimeHealth: RuntimeHealth
  runtimeHealthReason?: string
  // When the controller last confirmed the verdict.
  runtimeHealthUpdatedAt?: string
  // Absent when the controller hasn't read it in the last 10 minutes (same
  // freshness rule as runtimeHealth), so clients use it as is.
  kubernetesStatus?: KubernetesStatus
  // When the controller last read kubernetesStatus from Kubernetes.
  kubernetesStatusObservedAt?: string
  createdAt: string
  updatedAt: string
}

export interface EnvVar {
  id: string
  appId: string
  key: string
  value: string
  createdAt: string
  updatedAt: string
}

export interface AppSecret {
  id: string
  appId: string
  key: string
  // encrypted_value is intentionally absent — write-only after storage
  createdAt: string
  updatedAt: string
}

export type VolumeType = "pvc" | "emptyDir" | "configmap"

export interface VolumeConfig {
  size?: string     // PVC (required) and emptyDir (optional size limit)
  content?: string  // configmap only
}

export interface AppVolume {
  id: string
  appId: string
  name: string
  type: VolumeType
  mountPath: string
  config: VolumeConfig
  createdAt: string
  updatedAt: string
}

export interface AppHostname {
  id: string
  appId: string
  hostname: string
  createdAt: string
}

export interface AppPasswordGate {
  enabled: boolean // password/hash is never returned by the API
}

export type DeploymentStatus =
  | "pending_build"
  | "building"
  | "scanning"
  | "pending_deployment"
  | "deploying"
  | "live"
  | "failed"
  | "stopped"
  // A newer deploy or a Stop replaced it before it went live, or a newer
  // deployment went live after it.
  | "superseded"

export type ScanStatus = "pass" | "fail" | "error" | "skipped"

export interface ScanSeverityCounts {
  critical: number
  high: number
  medium: number
  low: number
  unknown: number
}

// ScanSummary is the outcome of a deployment's image scan. Summaries written
// before scan findings were stored carry only the severity counts.
export interface ScanSummary extends ScanSeverityCounts {
  // Findings that have a fixed version. Absent when the scanner reports no
  // fixed versions (ECR basic scanning) or for older scans.
  fixable?: ScanSeverityCounts
  // Whether the scanner reports fixed versions. Absent for older scans, which
  // have no stored findings either.
  fixInfo?: boolean
  // Whether the verdict counted only findings with a fix.
  fixableOnly?: boolean
  // Lowest severity that fails the scan (lowercase).
  threshold?: string
  // Whether the scan stopped the deployment (mandatory scanning).
  blocked?: boolean
}

export type ScanSeverity = "critical" | "high" | "medium" | "low" | "unknown"

// ScanFinding is one vulnerable package. class "os-pkgs" is a package of the
// base image's OS (fixed by a newer base image), "lang-pkgs" an application
// dependency (fixed by bumping it).
export interface ScanFinding {
  id: string
  pkg: string
  installed?: string
  fixed?: string
  severity: ScanSeverity
  title?: string
  url?: string
  target?: string
  class: "os-pkgs" | "lang-pkgs"
}

export interface ScanFindings {
  findings: ScanFinding[]
  // Findings in the scan; more than findings.length when truncated.
  total: number
  truncated: boolean
  fixInfo: boolean
  summary?: ScanSummary
}

export interface Deployment {
  id: string
  appId: string
  status: DeploymentStatus
  commitSha: string
  commitMessage?: string
  imageDigest?: string
  triggeredBy?: string
  errorMessage?: string
  scanStatus?: ScanStatus
  scanSummary?: ScanSummary
  hasSbom: boolean
  createdAt: string
  updatedAt: string
}

// ScanInfo is the read-only security config served from env vars (Helm values).
export interface ScanInfo {
  provider: string      // resolved provider name: "trivy" | "ecr" | "none"
  enabled: boolean
  mandatory: boolean
  failSeverity: "CRITICAL" | "HIGH" | "MEDIUM" | "LOW"
  // Whether only findings with a fixed version fail the scan.
  ignoreUnfixed: boolean
}

export interface BuildLog {
  id: string
  deploymentId: string
  createdAt: string
  line: string
}

export interface WebhookConfig {
  appId: string
  provider: string
  watchPath: string
  autoRegistered: boolean
  verifiedAt?: string
  createdAt: string
  webhookUrl: string
}

export interface WebhookSettings {
  baseUrl: string  // empty = use default (UI_URL)
}

// Admin types

// building/deploying: the deployment the app should run is on its way.
// stopping: stopped, the controller is still tearing it down.
// failed: the deployment the app should run failed (an older one may still
// serve).
export type AppLifecycleStatus = "building" | "deploying" | "live" | "failed" | "stopping" | "stopped"

export interface AdminAppSummary {
  id: string
  name: string
  slug: string
  sourceType: AppSourceType
  liveUrl?: string
  latestDeploymentStatus?: DeploymentStatus
  lifecycleStatus?: AppLifecycleStatus
  latestDeploymentAt?: string
}

export interface AdminProjectOverview {
  id: string
  name: string
  slug: string
  teamName: string
  createdAt: string
  apps: AdminAppSummary[]
}

export interface AdminTeamOverview {
  id: string
  name: string
  isPersonal: boolean
  memberCount: number
  projectCount: number
  createdAt: string
}

export interface ResourceDefaults {
  cpuRequest: string
  memoryRequest: string
  cpuLimit: string
  memoryLimit: string
  /** The most one app may ask for. null means no max. */
  max: {
    cpu: string | null
    memory: string | null
    replicas: number | null
  }
}

export interface AppPodMetrics {
  name: string
  ready: boolean
  restarts: number
  cpuRequestMilli?: number
  cpuLimitMilli?: number
  memoryRequestBytes?: number
  memoryLimitBytes?: number
  cpuUsageMilli?: number
  memoryUsageBytes?: number
  // e.g. "OOMKilled", "CrashLoopBackOff", "Error" — set whenever a container
  // has a known past or current termination, even if it has since recovered.
  lastTerminationReason?: string
  lastExitCode?: number
}

export interface AppMetricsUsage {
  usageAvailable: boolean
  usageUnavailableReason?: string
  pods: AppPodMetrics[]
}

export interface AppMetricsSeriesPoint {
  t: number // unix seconds
  v: number
}

export interface AppMetricsTimeseries {
  available: boolean
  unavailableReason?: string
  cpuMilli?: AppMetricsSeriesPoint[]
  memoryBytes?: AppMetricsSeriesPoint[]
}

// AppRuntimeLogs is a one-shot tail of an app's newest pod (logstreamer
// GET /logs/tail). found is false when the app has no pods at all.
export interface AppRuntimeLogs {
  found: boolean
  pod?: string
  phase?: string
  ready: boolean
  restarts: number
  waitingReason?: string // e.g. "CrashLoopBackOff", "ImagePullBackOff"
  lastTerminationReason?: string
  lastExitCode?: number
  // true when logs come from the previous (crashed) container instance
  previous: boolean
  logs: string
  logsError?: string
}

// MetricsInfo is the read-only metrics config served from env vars (Helm values).
export interface MetricsInfo {
  enabled: boolean
  source: "bundled" | "external" | "disabled"
}

export interface SignupSettings {
  mode: "open" | "disabled" | "invite_code"
  magicLinkEnabled: boolean
}

export interface AdminSignupSettings {
  mode: string
  emailProviderConfigured: boolean
  helmDisabled: boolean
}

export interface SyncResult {
  synced: number
  message: string
}

export interface UserDeletionImpact {
  personalTeam: {
    projectCount: number
    appCount: number
    inFlightAppNames: string[]
  } | null
  sharedTeamsReowned: string[]
}

// Template types

export interface AppTemplate {
  name: string
  description?: string
  apps: TemplateApp[]
}

export interface TemplateSecret {
  name: string
  description?: string
  // Builds the value from secrets of apps in the template, by their template
  // slugs. The syntax is in apps/api/src/services/secret-refs.ts.
  valueFrom?: string
}

// The volume's name is derived from the mount path when it is created.
export interface TemplateVolume {
  type: VolumeType
  mountPath: string
  config: VolumeConfig
}

export interface TemplateApp {
  name: string
  slug: string
  sourceType: AppSourceType
  deploymentType?: AppDeploymentType
  gitUrl?: string
  gitBranch?: string
  gitCredentialId?: string
  appPath?: string
  imageUrl?: string
  imageTag?: string
  port?: number
  schedule?: string
  env?: Record<string, string>
  secrets?: TemplateSecret[]
  volumes?: TemplateVolume[]
  canetteConfig?: string
}

// API envelope types

export interface ApiError {
  error: string
  code: string
}

export interface PaginatedResponse<T> {
  items: T[]
  total: number
  page: number
  pageSize: number
}
