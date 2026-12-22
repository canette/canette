import { db } from "../../../db/db"
import { getAppById, getAppByRef } from "../../apps"
import { getDeploymentById, getLiveDeployment, listDeployments } from "../../deployments"
import { listHostnames } from "../../hostnames"
import { listVolumes } from "../../volumes"
import { getPasswordGateStatus } from "../../password-gate"
import { getAppPodTarget } from "../../app-logs"
import { fetchFromLogstreamer } from "../../logstreamer"
import { arg, argBool, argNum } from "../args"
import { defineTool, err, notFound, ok } from "../tool"
import type { AppMetricsSeriesPoint, AppMetricsTimeseries, AppMetricsUsage, AppRuntimeLogs } from "@canette/types"

const DEFAULT_LOG_LINES = 100
const MAX_LOG_LINES = 1000

export const statusTools = [
  defineTool({
    name: "get_app",
    description:
      "Get an app's configuration and current state: lifecycleStatus (the app's state: building, deploying, live, failed, stopping or stopped, following what it should run rather than its newest deployment; absent if never deployed), lifecycleError (why canette's last change for the app failed, e.g. a re-sync of the live deployment, while it may keep serving), live URL, custom hostnames, mounted volumes, whether password protection is on, the live deployment (the last one canette rolled out successfully, null when the app is stopped or has never gone live) and the latest deployment (status and error; it may be a newer rollout that is still in progress or failed), runtimeHealth (the verdict on the running pods) and kubernetesStatus (Kubernetes readiness: available vs. desired replicas and serving, the deployments whose pods are ready, which during a rollout can be both the old and the new one; or for a cronjob whether it is suspended or missing and the outcome of its latest Job; absent when not read in the last 10 minutes). Start here when checking whether an app is up. Identify the app by app_id, or by project_id together with app_slug (e.g. from a URL like /projects/<project>/apps/<app>), not both.",
    inputSchema: {
      type: "object",
      properties: {
        app_id: { type: "string", description: "App ID" },
        project_id: { type: "string", description: "Project ID or slug — with app_slug, instead of app_id" },
        app_slug: { type: "string", description: "App slug within the project — with project_id, instead of app_id" },
      },
    },
    handler: async (args, userId) => {
      const app = await resolveApp(args, userId)
      if (!("id" in app)) return app
      const appId = app.id
      const [hostnames, volumes, passwordProtection, liveDeployment, { items }] = await Promise.all([
        listHostnames(db, appId),
        listVolumes(db, appId),
        getPasswordGateStatus(db, appId, userId),
        getLiveDeployment(db, appId),
        listDeployments(db, appId, 1),
      ])
      return ok({
        ...app,
        hostnames: hostnames.map((h) => h.hostname),
        // A summary only: configmap content can be up to 1 MiB, list_volumes has it.
        volumes: volumes.map((v) => ({ id: v.id, name: v.name, type: v.type, mountPath: v.mountPath, size: v.config.size })),
        passwordProtection,
        liveDeployment,
        latestDeployment: items[0] ?? null,
      })
    },
  }),
  defineTool({
    name: "get_runtime_logs",
    description:
      "Get recent logs from the app's running container (not the build). Returns the newest pod's status (phase, ready, restarts, waiting reason such as CrashLoopBackOff, last exit code) plus its last log lines. If the container is crash-looping, logs from the previous crashed instance are returned automatically. Use this when a deployment built fine but the app fails to start or misbehaves. For cronjob apps, returns the most recent run.",
    inputSchema: {
      type: "object",
      properties: {
        app_id: { type: "string", description: "App ID" },
        lines: { type: "number", description: `Number of log lines to return (default ${DEFAULT_LOG_LINES}, max ${MAX_LOG_LINES})` },
        previous: { type: "boolean", description: "Force logs from the previous (crashed) container instance" },
        deployment_id: {
          type: "string",
          description: "Only look at pods of this deployment (default: the app's newest pod, whichever deployment it belongs to)",
        },
      },
      required: ["app_id"],
    },
    handler: async (args, userId) => {
      const appId = arg(args, "app_id")
      if (!appId) return err("app_id is required")
      const podTarget = await getAppPodTarget(db, appId, userId)
      if (!podTarget) return notFound("App not found or access denied")

      const lines = argNum(args, "lines") ?? DEFAULT_LOG_LINES
      if (!Number.isInteger(lines) || lines < 1) return err("lines must be a positive integer")
      const params: Record<string, string> = { lines: String(Math.min(lines, MAX_LOG_LINES)) }
      if (argBool(args, "previous")) params.previous = "true"

      const deploymentId = arg(args, "deployment_id")
      if (deploymentId) {
        const deployment = await getDeploymentById(db, deploymentId, userId)
        if (!deployment || deployment.appId !== appId) return notFound("Deployment not found for this app")
        params.deployment_id = deploymentId
      }

      // Not scoped to the live deployment: a rollout that crash-loops never
      // becomes live, and its pod is exactly the one worth looking at.
      const result = await fetchFromLogstreamer<AppRuntimeLogs>("/logs/tail", podTarget, params, {
        scopeToLiveDeployment: false,
      })
      if (!result) return err("Could not reach the log service — try again shortly", "UNAVAILABLE")
      if (!result.found) {
        return ok({
          message: "No pods found for this app — it may not be deployed yet, be stopped, or (for cronjobs) not have run yet",
        })
      }
      const { logs, ...status } = result
      return {
        content: [
          { type: "text", text: JSON.stringify(status, null, 2) },
          { type: "text", text: logs || "(no log output)" },
        ],
      }
    },
  }),
  defineTool({
    name: "get_app_metrics",
    description:
      "Get current runtime metrics for the app's live deployment: per-pod ready state, restart count, last termination reason (e.g. OOMKilled) and CPU/memory usage against requests/limits. CPU/memory usage requires metrics-server on the cluster; usageAvailable is false when it is missing. Pass history: true to also get CPU and memory over the last hour, one point per minute, summed over all the app's pods (during a rollout the old and the new ones), with min/avg/max/last per series: use it to find a spike or to size requests and limits. History needs Prometheus on the cluster; history.available is false when it isn't configured or can't be queried.",
    inputSchema: {
      type: "object",
      properties: {
        app_id: { type: "string", description: "App ID" },
        history: { type: "boolean", description: "Also return CPU and memory over the last hour (default false)" },
      },
      required: ["app_id"],
    },
    handler: async (args, userId) => {
      const appId = arg(args, "app_id")
      if (!appId) return err("app_id is required")
      const history = argBool(args, "history")
      if (args.history !== undefined && history === undefined) return err("history must be true or false")
      const podTarget = await getAppPodTarget(db, appId, userId)
      if (!podTarget) return notFound("App not found or access denied")
      if (!history) {
        const usage = await fetchFromLogstreamer<AppMetricsUsage>("/metrics/usage", podTarget)
        if (!usage) return err("Could not reach the metrics service — try again shortly", "UNAVAILABLE")
        return ok(usage)
      }
      const [usage, series] = await Promise.all([
        fetchFromLogstreamer<AppMetricsUsage>("/metrics/usage", podTarget),
        fetchFromLogstreamer<AppMetricsTimeseries>("/metrics/timeseries", podTarget),
      ])
      if (!usage && !series) return err("Could not reach the metrics service — try again shortly", "UNAVAILABLE")
      return ok({
        ...(usage ?? { usageError: "Could not read current metrics; try again shortly." }),
        history: metricsHistory(series),
      })
    },
  }),
]

// get_app takes either app_id or project_id + app_slug. Returns the app, or an
// error result for a bad combination or an app the user can't see.
async function resolveApp(args: Record<string, unknown>, userId: string) {
  const appId = arg(args, "app_id")
  const projectId = arg(args, "project_id")
  const appSlug = arg(args, "app_slug")
  if (appId && (projectId || appSlug)) return err("Pass either app_id, or project_id and app_slug, not both")
  if (!appId && !projectId && !appSlug) return err("app_id is required (or project_id and app_slug)")
  if (!appId && !(projectId && appSlug)) return err("project_id and app_slug must be passed together")
  const app = appId ? await getAppById(db, appId, userId) : await getAppByRef(db, projectId!, appSlug!, userId)
  return app ?? notFound("App not found or access denied")
}

const HISTORY_WINDOW = { window: "1h", stepSeconds: 60 }

// metricsHistory shapes the logstreamer's timeseries for an agent: the window,
// the units, and min/avg/max/last per series next to the points.
function metricsHistory(series: AppMetricsTimeseries | null) {
  if (!series) return { available: false, unavailableReason: "Could not reach the metrics service; try again shortly." }
  if (!series.available) {
    return { available: false, ...(series.unavailableReason ? { unavailableReason: series.unavailableReason } : {}) }
  }
  return {
    available: true,
    ...HISTORY_WINDOW,
    note: "t is unix seconds. Values are summed over the app's pods, so during a rollout they include the old and the new pods.",
    cpu: seriesWithSummary("millicores", series.cpuMilli ?? [], 1),
    memory: seriesWithSummary("bytes", series.memoryBytes ?? [], 0),
  }
}

function seriesWithSummary(unit: string, points: AppMetricsSeriesPoint[], decimals: number) {
  const round = (v: number) => Number(v.toFixed(decimals))
  const values = points.map((p) => p.v)
  return {
    unit,
    ...(values.length
      ? {
          min: round(Math.min(...values)),
          avg: round(values.reduce((a, b) => a + b, 0) / values.length),
          max: round(Math.max(...values)),
          last: round(values[values.length - 1]!),
        }
      : {}),
    points: points.map((p) => ({ t: p.t, v: round(p.v) })),
  }
}
