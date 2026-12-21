import type { DB } from "../db/db"
import type { ScanFindings, ScanSummary } from "@canette/types"
import { load, dump } from "js-yaml"
import { freshKubernetesStatus } from "./apps"

// AppPodTarget identifies an app's pods for the logstreamer, which derives
// the Kubernetes namespace from projectId + projectSlug itself.
// servingDeploymentId is the deployment whose pods logs and metrics show by
// default (see servingDeployment).
export interface AppPodTarget {
  appSlug: string
  projectId: string
  projectSlug: string
  deploymentType: string
  servingDeploymentId: string | null
}

// getAppPodTarget returns what the logstreamer needs to locate an app's pods
// (log stream/tail, metrics). Returns null if the user does not have access
// to the app.
export async function getAppPodTarget(
  db: DB,
  appId: string,
  userId: string
): Promise<AppPodTarget | null> {
  const row = await db
    .selectFrom("apps as a")
    .innerJoin("projects as p", "p.id", "a.project_id")
    .innerJoin("team_members as tm", "tm.team_id", "p.team_id")
    .leftJoin("app_runtime as r", "r.app_id", "a.id")
    .leftJoin("app_intents as i", "i.app_id", "a.id")
    .leftJoin("app_observed_status as o", "o.app_id", "a.id")
    .select([
      "a.slug as app_slug",
      "a.deployment_type",
      "p.id as project_id",
      "p.slug as project_slug",
      "r.applied_deployment_id",
      "i.desired_state",
      "o.kubernetes_status",
      "o.kubernetes_status_observed_at",
    ])
    .where("a.id", "=", appId)
    .where("tm.user_id", "=", userId)
    .executeTakeFirst()
  if (!row) return null

  const servingDeploymentId = servingDeployment(
    row.desired_state === "stopped" ? null : (row.applied_deployment_id ?? null),
    freshKubernetesStatus(row.kubernetes_status, row.kubernetes_status_observed_at)?.serving,
  )
  let deploymentType = row.deployment_type
  if (servingDeploymentId) {
    const dep = await db
      .selectFrom("deployments")
      .select("deployment_snapshot")
      .where("id", "=", servingDeploymentId)
      .where("app_id", "=", appId)
      .executeTakeFirst()
    deploymentType = snapshotDeploymentType(dep?.deployment_snapshot ?? null) ?? deploymentType
  }

  return {
    appSlug: row.app_slug,
    projectId: row.project_id,
    projectSlug: row.project_slug,
    deploymentType,
    servingDeploymentId,
  }
}

// snapshotDeploymentType returns the workload type a deployment was rolled
// out as. The app's current deployment_type can differ until the next deploy
// (a web app edited to cronjob still runs a Deployment). Snapshots from
// before the field existed are web; null when the snapshot can't be read.
function snapshotDeploymentType(snapshot: string | null): string | null {
  if (!snapshot) return null
  try {
    const parsed = JSON.parse(snapshot) as { app?: { deployment_type?: string } }
    return parsed.app?.deployment_type || "web"
  } catch {
    return null
  }
}

// servingDeployment picks the deployment whose pods logs and metrics show by
// default (#332): the one the controller last rolled out (applied) while its
// pods are among the ready ones, else the one with the most ready pods, as
// last observed. With no fresh observation it is the applied one. During a
// rolling update the applied one serves next to the new one until the
// rollout succeeds, and after a failed rollout it is usually still the only
// one serving.
export function servingDeployment(
  applied: string | null,
  serving: { deploymentId: string }[] | undefined,
): string | null {
  if (!serving?.length || serving.some((s) => s.deploymentId === applied)) return applied
  return serving[0].deploymentId
}

// getScanSbom returns the CycloneDX SBOM for a deployment from scan_sboms.
// Returns null if the user does not have access or no SBOM exists.
export async function getScanSbom(
  db: DB,
  deploymentId: string,
  userId: string
): Promise<string | null> {
  const row = await db
    .selectFrom("scan_sboms as s")
    .innerJoin("deployments as d", "d.id", "s.deployment_id")
    .innerJoin("apps as a", "a.id", "d.app_id")
    .innerJoin("projects as p", "p.id", "a.project_id")
    .innerJoin("team_members as tm", "tm.team_id", "p.team_id")
    .select("s.content")
    .where("s.deployment_id", "=", deploymentId)
    .where("tm.user_id", "=", userId)
    .executeTakeFirst()
  if (!row) return null
  return row.content
}

// SbomPackage is one component of a deployment's CycloneDX SBOM.
export interface SbomPackage {
  name: string
  version?: string
  type?: string
  ecosystem?: string
  purl?: string
  licenses?: string[]
}

// sbomPackages reads the components of a CycloneDX SBOM, nested ones
// included, sorted by name and version. ecosystem is the purl type (npm,
// pypi, deb, apk, golang, ...). Returns null when the SBOM isn't CycloneDX
// JSON.
export function sbomPackages(content: string): SbomPackage[] | null {
  let doc: unknown
  try {
    doc = JSON.parse(content)
  } catch {
    return null
  }
  if (!isRecord(doc) || !Array.isArray(doc.components)) return null
  const out: SbomPackage[] = []
  const walk = (components: unknown[]) => {
    for (const c of components) {
      if (!isRecord(c)) continue
      if (typeof c.name === "string") {
        const purl = typeof c.purl === "string" ? c.purl : undefined
        const ecosystem = purl?.match(/^pkg:([^/]+)\//)?.[1]
        const licenses = sbomLicenses(c.licenses)
        out.push({
          name: c.name,
          ...(typeof c.version === "string" ? { version: c.version } : {}),
          ...(typeof c.type === "string" ? { type: c.type } : {}),
          ...(ecosystem ? { ecosystem } : {}),
          ...(purl ? { purl } : {}),
          ...(licenses.length ? { licenses } : {}),
        })
      }
      if (Array.isArray(c.components)) walk(c.components)
    }
  }
  walk(doc.components)
  return out.sort((a, b) => a.name.localeCompare(b.name) || (a.version ?? "").localeCompare(b.version ?? ""))
}

function sbomLicenses(licenses: unknown): string[] {
  if (!Array.isArray(licenses)) return []
  return licenses.flatMap((l) => {
    if (!isRecord(l)) return []
    if (typeof l.expression === "string") return [l.expression]
    const license = l.license
    if (!isRecord(license)) return []
    const id = license.id ?? license.name
    return typeof id === "string" ? [id] : []
  })
}

// getScanFindings returns a deployment's stored scan findings with its scan
// summary. Returns null if the user does not have access to the deployment or
// it has no stored findings (not scanned, the scan errored, or it ran before
// findings were stored).
export async function getScanFindings(
  db: DB,
  deploymentId: string,
  userId: string
): Promise<ScanFindings | null> {
  const row = await db
    .selectFrom("scan_findings as s")
    .innerJoin("deployments as d", "d.id", "s.deployment_id")
    .innerJoin("apps as a", "a.id", "d.app_id")
    .innerJoin("projects as p", "p.id", "a.project_id")
    .innerJoin("team_members as tm", "tm.team_id", "p.team_id")
    .select(["s.content", "d.scan_summary"])
    .where("s.deployment_id", "=", deploymentId)
    .where("tm.user_id", "=", userId)
    .executeTakeFirst()
  if (!row) return null
  let parsed: ScanFindings
  try {
    parsed = JSON.parse(row.content) as ScanFindings
  } catch {
    return null
  }
  let summary: ScanSummary | undefined
  try {
    summary = row.scan_summary ? (JSON.parse(row.scan_summary) as ScanSummary) : undefined
  } catch {
    summary = undefined
  }
  return {
    findings: Array.isArray(parsed.findings) ? parsed.findings : [],
    total: parsed.total ?? 0,
    truncated: !!parsed.truncated,
    fixInfo: !!parsed.fixInfo,
    summary,
  }
}

// getDeploymentManifest returns the stored YAML manifest for a deployment:
// what the controller applied when it rolled the deployment out, not a fresh
// read of the cluster. Returns null if the user does not have access or the
// manifest hasn't been set.
export async function getDeploymentManifest(
  db: DB,
  deploymentId: string,
  userId: string
): Promise<string | null> {
  const row = await db
    .selectFrom("deployments as d")
    .innerJoin("apps as a", "a.id", "d.app_id")
    .innerJoin("projects as p", "p.id", "a.project_id")
    .innerJoin("team_members as tm", "tm.team_id", "p.team_id")
    .select("d.applied_manifest")
    .where("d.id", "=", deploymentId)
    .where("tm.user_id", "=", userId)
    .executeTakeFirst()
  if (!row || row.applied_manifest === null) return null
  return redactManifest(row.applied_manifest)
}

// ManifestDocument is one resource of a stored manifest.
export interface ManifestDocument {
  kind: string
  name: string
  yaml: string
}

// splitManifest splits a manifest into its YAML documents, skipping empty
// ones. A document that doesn't parse keeps an empty kind and name.
export function splitManifest(manifest: string): ManifestDocument[] {
  return manifest
    .split(/^---[ \t]*$/m)
    .map((part) => part.replace(/^\n+/, ""))
    .filter((part) => part.trim() !== "")
    .map((yaml) => {
      const doc = parseDocument(yaml)
      const metadata = doc?.metadata
      return {
        kind: typeof doc?.kind === "string" ? doc.kind : "",
        name: isRecord(metadata) && typeof metadata.name === "string" ? metadata.name : "",
        yaml,
      }
    })
}

// redactManifest replaces every value of a Secret's data and stringData with
// REDACTED. The controller already stores Secrets redacted (RenderManifest);
// this keeps a value from leaving the API if a manifest ever holds one, and
// leaves every other document as it was stored. A document that doesn't parse
// could hide a Secret, so it is withheld.
export function redactManifest(manifest: string): string {
  return splitManifest(manifest)
    .map(({ kind, yaml }) => {
      if (kind === "Secret") return "---\n" + dump(redactSecret(parseDocument(yaml)!), { lineWidth: -1 })
      if (kind === "") return "---\n# [document withheld: it could not be parsed]\n"
      return "---\n" + (yaml.endsWith("\n") ? yaml : yaml + "\n")
    })
    .join("")
}

function redactSecret(doc: Record<string, unknown>): Record<string, unknown> {
  const out = { ...doc }
  for (const field of ["data", "stringData"]) {
    const values = doc[field]
    if (isRecord(values)) out[field] = Object.fromEntries(Object.keys(values).map((k) => [k, "REDACTED"]))
    else if (values !== undefined && values !== null) out[field] = "REDACTED"
  }
  return out
}

function parseDocument(yaml: string): Record<string, unknown> | null {
  try {
    const doc = load(yaml)
    return isRecord(doc) ? doc : null
  } catch {
    return null
  }
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value)
}
