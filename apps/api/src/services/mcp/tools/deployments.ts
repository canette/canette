import { db } from "../../../db/db"
import { getAppById } from "../../apps"
import { getProjectByRef } from "../../projects"
import {
  createDeployment,
  listDeployments,
  getDeploymentLogTail,
  getDeploymentById,
  getLiveDeployment,
  redeployDeployment,
  stopApp,
} from "../../deployments"
import { getDeploymentManifest, getScanFindings, getScanSbom, sbomPackages, splitManifest } from "../../app-logs"
import { arg, argBool, argInt } from "../args"
import { appUiUrl, defineTool, err, notFound, ok } from "../tool"
import type { BuildLog } from "@canette/types"

const DEFAULT_BUILD_LOG_LINES = 200
const MAX_BUILD_LOG_LINES = 2000
const DEFAULT_DEPLOYMENTS = 10
const MAX_DEPLOYMENTS = 100
const DEFAULT_SCAN_FINDINGS = 50
const MAX_SCAN_FINDINGS = 500
const MAX_MANIFEST_CHARS = 64 * 1024
const DEFAULT_SBOM_PACKAGES = 50
const MAX_SBOM_PACKAGES = 500

export const deploymentTools = [
  defineTool({
    name: "trigger_deployment",
    description:
      "Build and deploy an app from its source: for a Git app this fetches the latest commit and runs a full image build (minutes) before deploying; for a Docker image app it deploys the configured image tag. Use this for the first deployment and whenever the source changed (new commits, branch, repository, image tag). Do NOT use it just to apply changed env vars, secrets or runtime settings — use redeploy_deployment for that, which reuses the existing image and skips the build. A deployment still in progress is replaced: a running build is cancelled and ends 'superseded'.",
    inputSchema: {
      type: "object",
      properties: {
        app_id: { type: "string", description: "App ID" },
      },
      required: ["app_id"],
    },
    handler: async (args, userId) => {
      const appId = arg(args, "app_id")
      if (!appId) return err("app_id is required")
      const app = await getAppById(db, appId, userId)
      if (!app) return notFound("App not found or access denied")
      const deployment = await createDeployment(db, appId, userId)
      return ok(deployment)
    },
  }),
  defineTool({
    name: "list_deployments",
    description: `List an app's most recent deployments, newest first (${DEFAULT_DEPLOYMENTS} by default). Use this to find a deployment_id when troubleshooting a failed deployment that was not triggered by this session, or an earlier live deployment to roll back to.`,
    inputSchema: {
      type: "object",
      properties: {
        app_id: { type: "string", description: "App ID" },
        limit: { type: "number", description: `How many deployments to return (default ${DEFAULT_DEPLOYMENTS}, max ${MAX_DEPLOYMENTS})` },
      },
      required: ["app_id"],
    },
    handler: async (args, userId) => {
      const appId = arg(args, "app_id")
      if (!appId) return err("app_id is required")
      const app = await getAppById(db, appId, userId)
      if (!app) return notFound("App not found or access denied")
      const limit = argInt(args, "limit") ?? DEFAULT_DEPLOYMENTS
      if (!(limit >= 1)) return err("limit must be a positive integer")
      const { items } = await listDeployments(db, appId, Math.min(limit, MAX_DEPLOYMENTS))
      return ok(items)
    },
  }),
  defineTool({
    name: "get_deployment",
    description: "Get deployment details including status and error information.",
    inputSchema: {
      type: "object",
      properties: {
        deployment_id: { type: "string", description: "Deployment ID" },
      },
      required: ["deployment_id"],
    },
    handler: async (args, userId) => {
      const deploymentId = arg(args, "deployment_id")
      if (!deploymentId) return err("deployment_id is required")
      const deployment = await getDeploymentById(db, deploymentId, userId)
      if (!deployment) return notFound("Deployment not found or access denied")
      return ok(deployment)
    },
  }),
  defineTool({
    name: "get_build_logs",
    description: `Retrieve the end of a deployment's build log (the last ${DEFAULT_BUILD_LOG_LINES} lines by default), where a build failure is usually reported. When the log is longer, the first line of the result says which lines are shown and the offset to pass for the lines before them.`,
    inputSchema: {
      type: "object",
      properties: {
        deployment_id: { type: "string", description: "Deployment ID" },
        lines: { type: "number", description: `Number of lines to return (default ${DEFAULT_BUILD_LOG_LINES}, max ${MAX_BUILD_LOG_LINES})` },
        offset: { type: "number", description: "Number of lines to skip from the end of the log, to read further back (default 0)" },
      },
      required: ["deployment_id"],
    },
    handler: async (args, userId) => {
      const deploymentId = arg(args, "deployment_id")
      if (!deploymentId) return err("deployment_id is required")
      const lines = argInt(args, "lines") ?? DEFAULT_BUILD_LOG_LINES
      if (!(lines >= 1)) return err("lines must be a positive integer")
      const offset = argInt(args, "offset") ?? 0
      if (!(offset >= 0)) return err("offset must be a non-negative integer")
      const logs = await getDeploymentLogTail(db, deploymentId, userId, { lines: Math.min(lines, MAX_BUILD_LOG_LINES), skip: offset })
      if (!logs) return notFound("Deployment not found or access denied")
      if (!logs.total) return ok({ message: "No build logs found (image-based deployments skip the build stage)" })
      if (!logs.items.length) return err(`offset ${offset} is past the start of the log, which has ${logs.total} lines`)
      return { content: [{ type: "text", text: buildLogText(logs.items, logs.total, offset) }] }
    },
  }),
  defineTool({
    name: "get_scan_findings",
    description: `List the vulnerabilities the image scan found in a deployment's image, most severe first, fixable first (${DEFAULT_SCAN_FINDINGS} by default). Each finding names the package, the installed version and, when one exists, the fixed version. class 'lang-pkgs' is an application dependency: bump it in the repository's lockfile or manifest to the fixed version and trigger_deployment. class 'os-pkgs' is a package of the base image's OS: a rebuild picks up a patched base image once one is published, or the Dockerfile can pin a newer base. Findings without a fixed version have no fix yet. Use this when get_deployment shows scanStatus 'fail'. The docs page security/fixing-vulnerabilities (get_docs_page) covers language runtimes, base images and findings with no fix yet.`,
    inputSchema: {
      type: "object",
      properties: {
        deployment_id: { type: "string", description: "Deployment ID" },
        class: { type: "string", enum: ["lang-pkgs", "os-pkgs"], description: "Only application dependencies (lang-pkgs) or only base-image OS packages (os-pkgs)" },
        fixable_only: { type: "boolean", description: "Only findings that have a fixed version (default false)" },
        limit: { type: "number", description: `How many findings to return (default ${DEFAULT_SCAN_FINDINGS}, max ${MAX_SCAN_FINDINGS})` },
      },
      required: ["deployment_id"],
    },
    handler: async (args, userId) => {
      const deploymentId = arg(args, "deployment_id")
      if (!deploymentId) return err("deployment_id is required")
      const cls = arg(args, "class")
      if (cls !== undefined && cls !== "lang-pkgs" && cls !== "os-pkgs") return err("class must be 'lang-pkgs' or 'os-pkgs'")
      const limit = argInt(args, "limit") ?? DEFAULT_SCAN_FINDINGS
      if (!(limit >= 1)) return err("limit must be a positive integer")
      const scan = await getScanFindings(db, deploymentId, userId)
      if (!scan) {
        const deployment = await getDeploymentById(db, deploymentId, userId)
        if (!deployment) return notFound("Deployment not found or access denied")
        return ok({ message: deployment.scanStatus
          ? `No stored findings for this deployment (scan status: ${deployment.scanStatus}). Scans that errored, and scans from before canette stored findings, have none; the build log has the scan output.`
          : "This deployment was not scanned." })
      }
      let findings = scan.findings
      if (cls) findings = findings.filter((f) => f.class === cls)
      if (argBool(args, "fixable_only")) findings = findings.filter((f) => !!f.fixed)
      return ok({
        summary: scan.summary,
        fixInfo: scan.fixInfo,
        ...(scan.fixInfo ? {} : { note: "This scanner reports no fixed versions (ECR basic scanning covers OS packages only)." }),
        total: scan.total,
        ...(scan.truncated ? { truncated: `Only the ${scan.findings.length} most severe findings were stored.` } : {}),
        matching: findings.length,
        findings: findings.slice(0, Math.min(limit, MAX_SCAN_FINDINGS)),
      })
    },
  }),
  defineTool({
    name: "search_sbom_packages",
    description: `Search the packages in a deployment image's SBOM (the CycloneDX software bill of materials the image scan stores), sorted by name, ${DEFAULT_SBOM_PACKAGES} at a time. Use it to check whether the image contains a package or which version it has, and to see the ecosystems in the image. It is an inventory, not a vulnerability report: get_scan_findings has what the scan found. get_deployment's hasSbom says whether a deployment has one. Page through all packages with offset; the result links to the app's Deployments page, where the user can download the full SBOM file.`,
    inputSchema: {
      type: "object",
      properties: {
        deployment_id: { type: "string", description: "Deployment ID" },
        query: { type: "string", description: "Only packages whose name or purl contains this text (case-insensitive)" },
        ecosystem: { type: "string", description: "Only packages of this purl type, e.g. npm, pypi, golang, deb, apk" },
        limit: { type: "number", description: `How many packages to return (default ${DEFAULT_SBOM_PACKAGES}, max ${MAX_SBOM_PACKAGES})` },
        offset: { type: "number", description: "How many matching packages to skip, to read the next page (default 0)" },
      },
      required: ["deployment_id"],
    },
    handler: async (args, userId) => {
      const deploymentId = arg(args, "deployment_id")
      if (!deploymentId) return err("deployment_id is required")
      const query = arg(args, "query")?.toLowerCase()
      const ecosystem = arg(args, "ecosystem")?.toLowerCase()
      const limit = argInt(args, "limit") ?? DEFAULT_SBOM_PACKAGES
      if (!(limit >= 1)) return err("limit must be a positive integer")
      const offset = argInt(args, "offset") ?? 0
      if (!(offset >= 0)) return err("offset must be a non-negative integer")
      const content = await getScanSbom(db, deploymentId, userId)
      const deployment = await getDeploymentById(db, deploymentId, userId)
      if (!deployment) return notFound("Deployment not found or access denied")
      if (content === null) {
        return ok({ message: deployment.scanStatus
          ? `No SBOM is stored for this deployment (scan status: ${deployment.scanStatus}). canette stores one when Trivy scanning has SBOM generation turned on; ECR scanning produces none, and neither do scans that errored or were skipped.`
          : "This deployment was not scanned, so it has no SBOM." })
      }
      const all = sbomPackages(content)
      if (!all) return err("The stored SBOM is not CycloneDX JSON and can't be searched.", "UNAVAILABLE")
      const ecosystems: Record<string, number> = {}
      for (const p of all) if (p.ecosystem) ecosystems[p.ecosystem] = (ecosystems[p.ecosystem] ?? 0) + 1
      const matching = all.filter((p) =>
        (!query || p.name.toLowerCase().includes(query) || !!p.purl?.toLowerCase().includes(query)) &&
        (!ecosystem || p.ecosystem?.toLowerCase() === ecosystem))
      const pageSize = Math.min(limit, MAX_SBOM_PACKAGES)
      const packages = matching.slice(offset, offset + pageSize)
      const next = offset + packages.length
      const app = await getAppById(db, deployment.appId, userId)
      const project = app ? await getProjectByRef(db, app.projectId, userId) : null
      return ok({
        note: "Package inventory from the image's SBOM, not a vulnerability report.",
        total: all.length,
        ecosystems,
        matching: matching.length,
        offset,
        packages,
        ...(next < matching.length ? { more: `${matching.length - next} more; pass offset ${next} for the next page.` } : {}),
        ...(app && project ? { fullSbom: `The user can download the full SBOM from the app's Deployments page: ${appUiUrl(project.slug, app.slug, "deployments")}` } : {}),
      })
    },
  }),
  defineTool({
    name: "get_deployment_manifest",
    description: `Get the Kubernetes manifest canette applied for a deployment: the Deployment (or CronJob), Service, HTTPRoute, volumes, quotas and network policy, after platform defaults and canette.yaml overrides. Use it to check the effective resources, probes, env, routing and security context. It is the stored record of what was applied when the deployment rolled out, not a fresh read of the cluster. Secret values are always REDACTED. Filter with kind and name; a manifest over ${MAX_MANIFEST_CHARS / 1024} KiB is only listed until you pick resources from it.`,
    inputSchema: {
      type: "object",
      properties: {
        deployment_id: { type: "string", description: "Deployment ID" },
        kind: { type: "string", description: "Only resources of this kind, e.g. Deployment, Service, HTTPRoute (case-insensitive)" },
        name: { type: "string", description: "Only resources with this metadata.name" },
      },
      required: ["deployment_id"],
    },
    handler: async (args, userId) => {
      const deploymentId = arg(args, "deployment_id")
      if (!deploymentId) return err("deployment_id is required")
      const kind = arg(args, "kind")?.toLowerCase()
      const name = arg(args, "name")
      const manifest = await getDeploymentManifest(db, deploymentId, userId)
      if (manifest === null) {
        const deployment = await getDeploymentById(db, deploymentId, userId)
        if (!deployment) return notFound("Deployment not found or access denied")
        return ok({ message: `No manifest is stored for this deployment (status: ${deployment.status}). canette stores one when the deployment is rolled out, so a deployment that is still building, failed before it was applied or was superseded before it rolled out has none, and a stopped deployment's is removed when the app is deployed again.` })
      }
      const all = splitManifest(manifest)
      const resources = all.map(({ kind, name }) => ({ kind, name }))
      const selected = all.filter((d) => (!kind || d.kind.toLowerCase() === kind) && (!name || d.name === name))
      if (!selected.length) return ok({ message: "No resource in the manifest matches kind and name.", resources })
      const yaml = selected.map((d) => "---\n" + (d.yaml.endsWith("\n") ? d.yaml : d.yaml + "\n")).join("")
      const filtered = !!(kind || name)
      if (yaml.length > MAX_MANIFEST_CHARS && !filtered) {
        return ok({ message: `The manifest is ${Math.ceil(yaml.length / 1024)} KiB. Pass kind (and name) to read some of its resources.`, resources })
      }
      return ok({
        note: "The manifest as applied when this deployment rolled out, not the cluster's current state. Secret values are redacted.",
        resources,
        ...(filtered ? { matching: selected.length } : {}),
        manifest: yaml.slice(0, MAX_MANIFEST_CHARS),
        ...(yaml.length > MAX_MANIFEST_CHARS ? { truncated: `Only the first ${MAX_MANIFEST_CHARS / 1024} KiB of ${Math.ceil(yaml.length / 1024)} KiB are shown. Pass name to read one resource.` } : {}),
      })
    },
  }),
  defineTool({
    name: "redeploy_deployment",
    description:
      "Deploy an already-built image again, without rebuilding (seconds instead of minutes). Creates a new deployment that uses the given deployment's image and the repository's canette.yaml it was built with, layered over the app's CURRENT settings, stored canette_config, env vars and secrets, the same way as after a build. Two uses: (1) apply configuration changes — after set_env_var, delete_env_var, a secret change or a runtime-only update_app, pass the app's live deployment (get_app's liveDeployment); (2) roll back — pass an earlier deployment that was live (list_deployments). A rollback restores the earlier image and its repository canette.yaml: the new deployment still uses the current settings, stored canette_config, env vars and secrets, not the ones the earlier deployment had. Only works for deployments that have a built image and are live, stopped, failed or superseded. A deployment still in progress is replaced.",
    inputSchema: {
      type: "object",
      properties: {
        deployment_id: { type: "string", description: "ID of the deployment whose image should be deployed again: the live one (get_app's liveDeployment) to apply configuration changes, an earlier live one to roll back" },
      },
      required: ["deployment_id"],
    },
    handler: async (args, userId) => {
      const deploymentId = arg(args, "deployment_id")
      if (!deploymentId) return err("deployment_id is required")
      const deployment = await redeployDeployment(db, deploymentId, userId)
      if (!deployment) return notFound("Deployment not found or access denied")
      return ok(deployment)
    },
  }),
  defineTool({
    name: "stop_app",
    description:
      "Take an app offline: its live deployment becomes 'stopped', its live URL is cleared and canette removes its running containers. Only the live deployment is stopped; if the latest deploy failed after creating its resources (e.g. crash-looping pods), those are removed too and the deployment stays 'failed'. A build that is still in progress is cancelled and ends 'superseded', and a rollout is stopped. The app, its settings, env vars, secrets and volumes (including persistent data) are kept. To bring it back, call redeploy_deployment on the deployment that was live (returned here as stoppedDeployment, or from list_deployments), which reuses the built image without a rebuild.",
    inputSchema: {
      type: "object",
      properties: {
        app_id: { type: "string", description: "App ID" },
      },
      required: ["app_id"],
    },
    handler: async (args, userId) => {
      const appId = arg(args, "app_id")
      if (!appId) return err("app_id is required")
      const app = await getAppById(db, appId, userId)
      if (!app) return notFound("App not found or access denied")
      const live = await getLiveDeployment(db, appId)
      // false means the app is gone or not in one of the user's teams.
      if (!(await stopApp(db, appId, userId))) return notFound("App not found or access denied")
      return ok({
        stoppedDeployment: live?.id ?? null,
        note: live
          ? `The app is going offline. To bring it back, call redeploy_deployment with deployment_id ${live.id} (no rebuild needed).`
          : "The app had no live deployment. Anything a failed deploy left running is removed, and a build or rollout in progress is cancelled.",
      })
    },
  }),
]

// Build log lines as plain text. When only part of the log is shown, a first
// line says which part and how to read further back.
function buildLogText(items: BuildLog[], total: number, offset: number): string {
  const text = items.map((l) => l.line).join("\n")
  if (items.length === total) return text
  const first = total - offset - items.length + 1
  const older = first > 1 ? ` For the ${first - 1} lines before these, call again with offset ${offset + items.length}.` : ""
  return `[Showing lines ${first}-${first + items.length - 1} of ${total}.${older}]\n${text}`
}
