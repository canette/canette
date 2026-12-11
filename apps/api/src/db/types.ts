// Database interface for Kysely — one interface per table, snake_case columns.
// The better-auth tables (user, session, account, verification) use camelCase
// column names because better-auth created them that way via quoted identifiers.

export interface Database {
  // ── better-auth tables (camelCase column names) ───────────────────────────

  user: {
    id: string
    name: string
    email: string
    emailVerified: boolean
    image: string | null
    role: string
    banned: boolean | null
    createdAt: string
    updatedAt: string
  }

  session: {
    id: string
    expiresAt: string
    token: string
    createdAt: string
    updatedAt: string
    ipAddress: string | null
    userAgent: string | null
    userId: string
  }

  account: {
    id: string
    accountId: string
    providerId: string
    userId: string
    accessToken: string | null
    refreshToken: string | null
    idToken: string | null
    accessTokenExpiresAt: string | null
    refreshTokenExpiresAt: string | null
    scope: string | null
    password: string | null
    createdAt: string
    updatedAt: string
  }

  verification: {
    id: string
    identifier: string
    value: string
    expiresAt: string
    createdAt: string | null
    updatedAt: string | null
  }

  // ── Application tables (snake_case column names) ──────────────────────────

  teams: {
    id: string
    name: string
    is_personal: boolean
    owner_id: string
    created_at: string
    updated_at: string
  }

  team_members: {
    id: string
    team_id: string
    user_id: string
    created_at: string
  }

  projects: {
    id: string
    team_id: string
    name: string
    slug: string
    description: string | null
    created_by: string | null
    created_at: string
    updated_at: string
  }

  git_credentials: {
    id: string
    team_id: string | null  // null for system credentials (e.g. cluster GitHub App)
    name: string
    provider: string
    type: string
    encrypted_value: string
    ssh_known_hosts: string | null
    installation_id: string | null  // only set for github_app type (per-team installations)
    connected_by_user_id: string | null  // user who connected this GitHub App installation
    created_at: string
  }

  apps: {
    id: string
    project_id: string
    name: string
    slug: string
    source_type: string
    git_url: string
    git_branch: string
    git_credential_id: string | null
    app_path: string
    image_url: string
    image_tag: string
    port: number
    deployment_type: string
    schedule: string | null
    password_gate_enabled: boolean
    password_gate_password_hash: string | null
    // live_url is still in the schema, unused (app_runtime.live_url replaced
    // it), and is dropped in the next release.
    canette_config: string | null
    position: number
    created_at: string
    updated_at: string
  }

  deployments: {
    id: string
    app_id: string
    status: string
    commit_sha: string
    commit_message: string | null
    image_digest: string | null
    triggered_by: string | null
    error_message: string | null
    scan_status: string | null
    scan_summary: string | null
    applied_manifest: string | null
    // The stored config, with the repository's canette.yaml layered over it
    // once the builder has run.
    canette_config: string | null
    // The repository's canette.yaml as the build found it, written by the
    // builder and copied by a redeploy (#404). The controller layers it over
    // canette_config.
    repo_canette_config: string | null
    deployment_snapshot: string | null
    claimed_at: string | null
    // Only cleared, for v1.5.0 during an upgrade or a rollback (see
    // cancelPendingTeardowns). Dropped in the next release.
    teardown_requested_at: string | null
    // The Kubernetes workload (Deployment or CronJob) the controller applied
    // for this attempt (#332). Written only by the controller: the object's
    // UID and the metadata.generation the apply wrote, and the
    // deployment.kubernetes.io/revision its rollout reached (null when the
    // rollout failed, and for CronJobs). They are Kubernetes identifiers, not
    // canette concepts: show them only in diagnostics next to
    // applied_manifest, never as fields of the main API.
    workload_uid: string | null
    workload_generation: string | number | null
    workload_revision: string | null
    created_at: string
    updated_at: string
  }

  build_logs: {
    id: string
    deployment_id: string
    line: string
    stream: string
    created_at: string
  }

  env_vars: {
    id: string
    app_id: string
    key: string
    value: string
    created_at: string
    updated_at: string
  }

  secrets: {
    id: string
    app_id: string
    key: string
    encrypted_value: string
    created_at: string
    updated_at: string
  }

  webhook_secrets: {
    id: string
    app_id: string
    provider: string
    secret: string
    watch_path: string
    provider_hook_id: string | null
    verified_at: string | null
    created_at: string
  }

  admin_settings: {
    key: string
    value: string
    updated_at: string
  }

  scan_sboms: {
    deployment_id: string
    format: string
    content: string
    created_at: string
  }

  scan_findings: {
    deployment_id: string
    content: string
    created_at: string
  }

  queued_namespace_cleanups: {
    id: string
    project_id: string
    project_slug: string
    created_at: string
    next_attempt_at: string | null
    blocked_reason: string | null
    claimed_at: string | null
    claim_token: string | null
    // Set once the controller sent the namespace's delete; the row stays
    // until the namespace is gone (000032).
    delete_requested_at: string | null
  }

  queued_app_cleanups: {
    id: string
    project_id: string
    project_slug: string
    app_slug: string
    // The deleted app's id; null on rows queued before 000032.
    app_id: string | null
    created_at: string
    claimed_at: string | null
    claim_token: string | null
    next_attempt_at: string | null
    // What the cleanup is still waiting for, written by the controller.
    pending_reason: string | null
  }

  github_app_install_states: {
    id: string
    team_id: string
    user_id: string
    installation_id: string | null
    code_verifier: string | null
    expires_at: string
    created_at: string
  }

  app_volumes: {
    id: string
    app_id: string
    name: string
    type: string
    mount_path: string
    config: string
    created_at: string
    updated_at: string
  }

  pending_volume_deletions: {
    id: string
    project_id: string | null
    project_slug: string | null
    app_slug: string | null
    volume_name: string | null
    volume_type: string | null
    // Legacy (pre-000018) shape — the API no longer writes these.
    namespace: string | null
    resource_type: string | null
    resource_name: string | null
    // The removed volume's id; null on rows queued before 000032.
    volume_id: string | null
    created_at: string
    claimed_at: string | null
    claim_token: string | null
    next_attempt_at: string | null
  }

  app_hostnames: {
    id: string
    app_id: string
    hostname: string
    created_at: string
  }

  // What the user wants the app to run (#354), written only by the API, in
  // the same transaction as the lifecycle action. See services/intents.ts.
  // generation is a BIGINT, which pg returns as a string.
  app_intents: {
    app_id: string
    generation: string | number
    desired_state: string
    target_deployment_id: string | null
    updated_at: string
    updated_by: string | null
  }

  // What the controller has done about the app's intent (#354), written only
  // by the controller, which creates the row on first use, so read it with a
  // LEFT JOIN. generation columns are BIGINTs, returned as strings by pg.
  app_runtime: {
    app_id: string
    reconciled_generation: string | number
    applied_deployment_id: string | null
    live_url: string | null
    lease_token: string | null
    claimed_at: string | null
    last_error: string | null
    // The Kubernetes workload applied for applied_deployment_id now (#332),
    // the same identifiers as deployments.workload_*. Written only by the
    // controller, which clears them on Stop, and used by it to recognize the
    // object it applied. Diagnostics only, like deployments.workload_*.
    applied_workload_uid: string | null
    applied_workload_generation: string | number | null
    applied_workload_revision: string | null
  }

  // Written only by the controller (what it observed in Kubernetes). A row
  // exists once the controller has written one, so read it with a LEFT JOIN.
  app_observed_status: {
    app_id: string
    kubernetes_status: string | null
    kubernetes_status_observed_at: string | null
    runtime_health: string
    runtime_health_reason: string | null
    runtime_health_updated_at: string | null
  }

  // ── DB Migration tracking ──────────────────────────

  schema_migrations: {
    version: string
    applied_at: string
  }

}