// Typed API client — thin wrapper around fetch.
// All requests go through Next.js rewrites → API server.
// Never call the API directly from the browser with a hardcoded URL.

import type { AdminProjectOverview, AdminSignupSettings, AdminTeamOverview, App, AppHostname, AppMetricsTimeseries, AppMetricsUsage, AppPasswordGate, AppSecret, AppTemplate, AppVolume, BuildLog, Deployment, EnvVar, GitCredential, GitCredentialType, GitProvider, MetricsInfo, PaginatedResponse, Project, ResourceDefaults, ScanFindings, ScanInfo, SignupSettings, SyncResult, Team, TeamMember, User, UserDeletionImpact, UserRole, VolumeConfig, VolumeType, WebhookConfig, WebhookSettings } from "@canette/types"

const base = "/api/v1"

export class ApiError extends Error {
  status: number
  code?: string

  constructor(status: number, message: string, code?: string) {
    super(message)
    this.status = status
    this.code = code
  }
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(`${base}${path}`, {
    ...init,
    headers: { "Content-Type": "application/json", ...init?.headers },
    credentials: "include",
  })
  if (!res.ok) {
    if (res.status === 401) {
      // Session has expired or is invalid. Force a full navigation to /login
      // so the middleware clears the stale cookie and the user can re-auth.
      // We still throw so callers get a clean rejection rather than a hung promise.
      if (typeof window !== "undefined") {
        window.location.replace("/login")
      }
      throw new ApiError(401, "Session expired")
    }
    const body = await res.json().catch(() => ({}))
    throw new ApiError(res.status, body.error ?? `HTTP ${res.status}`, body.code)
  }
  if (res.status === 204) return undefined as T
  return res.json()
}

// Teams
export const teams = {
  list: () => request<Team[]>("/teams"),
  get: (id: string) => request<Team & { members: TeamMember[] }>(`/teams/${id}`),
  listCredentials: (teamId: string) =>
    request<GitCredential[]>(`/teams/${teamId}/credentials`),
  createCredential: (teamId: string, body: { name: string; provider: GitProvider; type: GitCredentialType; value?: string; sshKnownHosts?: string }) =>
    request<GitCredential>(`/teams/${teamId}/credentials`, { method: "POST", body: JSON.stringify(body) }),
  updateCredential: (teamId: string, id: string, value: string) =>
    request<GitCredential>(`/teams/${teamId}/credentials/${id}`, { method: "PATCH", body: JSON.stringify({ value }) }),
  deleteCredential: (teamId: string, id: string) =>
    request<void>(`/teams/${teamId}/credentials/${id}`, { method: "DELETE" }),
}

// GitHub App
export const githubApp = {
  getInstallUrl: (teamId: string) =>
    request<{ available: boolean; url?: string }>(`/github-app/install-url?teamId=${teamId}`),
  getLinkableInstallations: (teamId: string) =>
    request<{ installations: { installationId: string; name: string }[] }>(`/github-app/linkable?teamId=${teamId}`),
  linkInstallation: (teamId: string, installationId: string) =>
    request<GitCredential>(`/github-app/link`, { method: "POST", body: JSON.stringify({ teamId, installationId }) }),
}

// Projects
export const projects = {
  list: () => request<PaginatedResponse<Project>>("/projects"),
  get: (idOrSlug: string) => request<Project>(`/projects/${idOrSlug}`),
  create: (body: { teamId: string; name: string; slug: string; description?: string }) =>
    request<Project>("/projects", { method: "POST", body: JSON.stringify(body) }),
  update: (id: string, body: { name?: string; description?: string; slug?: string }) =>
    request<Project>(`/projects/${id}`, { method: "PATCH", body: JSON.stringify(body) }),
  delete: (id: string) => request<void>(`/projects/${id}`, { method: "DELETE" }),
  listCredentials: (idOrSlug: string) => request<GitCredential[]>(`/projects/${idOrSlug}/credentials`),
}

// Apps
export const apps = {
  list: (projectId: string) => request<PaginatedResponse<App>>(`/projects/${projectId}/apps`),
  get: (id: string) => request<App>(`/apps/${id}`),
  getBySlug: (projectSlug: string, appSlug: string) =>
    request<App>(`/projects/${projectSlug}/apps/${appSlug}`),
  create: (
    projectId: string,
    body: {
      name: string
      slug: string
      sourceType?: "git" | "image"
      deploymentType?: "web" | "private" | "cronjob"
      schedule?: string
      gitUrl?: string
      gitBranch?: string
      appPath?: string
      imageUrl?: string
      imageTag?: string
      port?: number
    }
  ) => request<App>(`/projects/${projectId}/apps`, { method: "POST", body: JSON.stringify(body) }),
  update: (
    id: string,
    body: {
      name?: string
      sourceType?: "git" | "image"
      deploymentType?: "web" | "private" | "cronjob"
      schedule?: string | null
      gitUrl?: string
      gitBranch?: string
      appPath?: string
      imageUrl?: string
      imageTag?: string
      port?: number
      gitCredentialId?: string | null
      canetteConfig?: string | null
    }
  ) => request<App>(`/apps/${id}`, { method: "PATCH", body: JSON.stringify(body) }),
  stop: (id: string) => request<{ ok: boolean }>(`/apps/${id}/stop`, { method: "POST" }),
  delete: (id: string) => request<void>(`/apps/${id}`, { method: "DELETE" }),
}

// Deployments
export const deployments = {
  list: (appId: string, limit = 5) => request<PaginatedResponse<Deployment>>(`/apps/${appId}/deployments?limit=${limit}`),
  trigger: (appId: string) =>
    request<Deployment>(`/apps/${appId}/deployments`, { method: "POST" }),
  logs: (deploymentId: string) => request<{ items: BuildLog[] }>(`/deployments/${deploymentId}/logs`),
  manifest: (deploymentId: string) => request<{ manifest: string }>(`/deployments/${deploymentId}/manifest`),
  sbom: (deploymentId: string) => request<{ sbom: string }>(`/deployments/${deploymentId}/sbom`),
  scan: (deploymentId: string) => request<ScanFindings>(`/deployments/${deploymentId}/scan`),
  redeploy: (deploymentId: string) => request<Deployment>(`/deployments/${deploymentId}/redeploy`, { method: "POST" }),
}

// Volumes
export const volumes = {
  list: (appId: string) => request<{ items: AppVolume[] }>(`/apps/${appId}/volumes`),
  create: (appId: string, body: { type: VolumeType; mountPath: string; config?: VolumeConfig }) =>
    request<AppVolume>(`/apps/${appId}/volumes`, { method: "POST", body: JSON.stringify(body) }),
  update: (appId: string, volumeId: string, body: { config?: VolumeConfig }) =>
    request<AppVolume>(`/apps/${appId}/volumes/${volumeId}`, { method: "PATCH", body: JSON.stringify(body) }),
  delete: (appId: string, volumeId: string) =>
    request<void>(`/apps/${appId}/volumes/${volumeId}`, { method: "DELETE" }),
}

// Custom hostnames (admin-only)
export const hostnames = {
  list: (appId: string) => request<{ items: AppHostname[] }>(`/apps/${appId}/hostnames`),
  create: (appId: string, hostname: string) =>
    request<AppHostname>(`/apps/${appId}/hostnames`, { method: "POST", body: JSON.stringify({ hostname }) }),
  delete: (appId: string, hostnameId: string) =>
    request<void>(`/apps/${appId}/hostnames/${hostnameId}`, { method: "DELETE" }),
}

// Password protection
export const passwordGate = {
  get: (appId: string) => request<AppPasswordGate>(`/apps/${appId}/password-gate`),
  enable: (appId: string, password: string) =>
    request<AppPasswordGate>(`/apps/${appId}/password-gate`, {
      method: "PUT",
      body: JSON.stringify({ password }),
    }),
  disable: (appId: string) => request<AppPasswordGate>(`/apps/${appId}/password-gate`, { method: "DELETE" }),
}

// Webhooks
export const webhooks = {
  get: (appId: string) => request<WebhookConfig>(`/apps/${appId}/webhook`),
  create: (appId: string, watchPath: string) =>
    request<{
      config: WebhookConfig
      webhookUrl: string
      webhookSecret: string
      autoRegistered: boolean
      setupInstructions?: string
    }>(`/apps/${appId}/webhook`, { method: "POST", body: JSON.stringify({ watchPath }) }),
  delete: (appId: string) => request<void>(`/apps/${appId}/webhook`, { method: "DELETE" }),
}

// App runtime logs
export const appLogs = {
  stream: (appId: string) =>
    new EventSource(`${base}/apps/${appId}/logs/stream`, { withCredentials: true }),
}

// App runtime metrics
export const appMetrics = {
  usage: (appId: string) => request<AppMetricsUsage>(`/apps/${appId}/metrics/usage`),
  timeseries: (appId: string) => request<AppMetricsTimeseries>(`/apps/${appId}/metrics/timeseries`),
}

// Current user
export const users = {
  me: () => request<User>("/users/me"),
  updateMe: (body: { name: string }) =>
    request<User>("/users/me", { method: "PATCH", body: JSON.stringify(body) }),
}

// Admin
export const admin = {
  listUsers: () => request<User[]>("/admin/users"),
  updateUserRole: (id: string, role: UserRole) =>
    request<User>(`/admin/users/${id}`, { method: "PATCH", body: JSON.stringify({ role }) }),
  getUserDeletionImpact: (id: string) => request<UserDeletionImpact>(`/admin/users/${id}/deletion-impact`),
  getTeamMembers: (teamId: string) => request<TeamMember[]>(`/admin/teams/${teamId}/members`),
  deleteUser: (id: string, force?: boolean) =>
    request<void>(`/admin/users/${id}`, { method: "DELETE", body: JSON.stringify({ force }) }),
  getOverview: () => request<AdminProjectOverview[]>("/admin/overview"),
  getTeams: () => request<AdminTeamOverview[]>("/admin/teams"),
  createTeam: (body: { name: string }) =>
    request<Team>("/admin/teams", { method: "POST", body: JSON.stringify(body) }),
  renameTeam: (id: string, name: string) =>
    request<Team>(`/admin/teams/${id}`, { method: "PATCH", body: JSON.stringify({ name }) }),
  deleteTeam: (id: string) => request<void>(`/admin/teams/${id}`, { method: "DELETE" }),
  addTeamMember: (teamId: string, body: { userId?: string; email?: string }) =>
    request<void>(`/admin/teams/${teamId}/members`, { method: "POST", body: JSON.stringify(body) }),
  removeTeamMember: (teamId: string, userId: string) =>
    request<void>(`/admin/teams/${teamId}/members/${userId}`, { method: "DELETE" }),
  sync: () => request<SyncResult>("/admin/sync", { method: "POST" }),
  resetStuck: () => request<SyncResult>("/admin/reset-stuck", { method: "POST" }),
  getSecurityInfo: () => request<ScanInfo>("/admin/settings/security"),
  getWebhookSettings: () => request<WebhookSettings>("/admin/settings/webhooks"),
  getMetricsInfo: () => request<MetricsInfo>("/admin/settings/metrics"),
  getResourceDefaults: () => request<ResourceDefaults>("/admin/settings/resources"),
  getSignupSettings: () => request<AdminSignupSettings>("/admin/settings/signup"),
  updateSignupSettings: (mode: string) =>
    request<AdminSignupSettings>("/admin/settings/signup", { method: "PUT", body: JSON.stringify({ mode }) }),
  resetUserPassword: (id: string) =>
    request<{ password: string }>(`/admin/users/${id}/reset-password`, { method: "POST" }),
}

// Public signup settings — no auth required, used by the login/signup page
export async function getSignupSettings(): Promise<SignupSettings> {
  const res = await fetch(`${base}/signup-settings`)
  if (!res.ok) return { mode: "open", magicLinkEnabled: false }
  return res.json()
}

// Server-side variant — uses the internal API URL, for use in Server Components only
export async function fetchSignupSettings(): Promise<SignupSettings | undefined> {
  const apiBase = process.env.API_INTERNAL_URL ?? "http://localhost:3001"
  try {
    const res = await fetch(`${apiBase}/api/v1/signup-settings`, { cache: "no-store" })
    if (!res.ok) return undefined
    return res.json()
  } catch {
    return undefined
  }
}

// Templates
export const templates = {
  parse: (body: { yaml: string }) =>
    request<AppTemplate>("/templates/parse", { method: "POST", body: JSON.stringify(body) }),
}

// Environment variables and secrets
export const env = {
  list: (appId: string) =>
    request<{ envVars: EnvVar[]; secrets: AppSecret[] }>(`/apps/${appId}/env`),
  putVar: (appId: string, key: string, value: string) =>
    request<EnvVar>(`/apps/${appId}/env/${encodeURIComponent(key)}`, {
      method: "PUT",
      body: JSON.stringify({ value }),
    }),
  deleteVar: (appId: string, key: string) =>
    request<void>(`/apps/${appId}/env/${encodeURIComponent(key)}`, { method: "DELETE" }),
  // replaceEnvVar converts a plain env var of the same name into this secret;
  // without it the API refuses (409) rather than letting the secret shadow it.
  putSecret: (appId: string, key: string, value: string, opts: { replaceEnvVar?: boolean } = {}) =>
    request<AppSecret>(`/apps/${appId}/secrets/${encodeURIComponent(key)}`, {
      method: "PUT",
      body: JSON.stringify({ value, replaceEnvVar: opts.replaceEnvVar }),
    }),
  // Builds the value from other secrets in the project, on the server.
  composeSecret: (appId: string, key: string, valueFrom: string) =>
    request<AppSecret>(`/apps/${appId}/secrets/${encodeURIComponent(key)}`, {
      method: "PUT",
      body: JSON.stringify({ valueFrom }),
    }),
  deleteSecret: (appId: string, key: string) =>
    request<void>(`/apps/${appId}/secrets/${encodeURIComponent(key)}`, { method: "DELETE" }),
}

// Platform config
export const config = {
  get: () => request<{ domain: string }>("/config"),
}
