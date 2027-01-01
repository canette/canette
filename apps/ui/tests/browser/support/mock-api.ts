// A mock of the canette API that answers in the browser, so the UI runs
// without an API server or a database. It imitates response shapes only:
// validation and business rules are tested in apps/api/tests.

import { test as base, expect, type BrowserContext, type Route } from "@playwright/test"
import type { App, AppMetricsTimeseries, AppMetricsUsage, AppSecret, AppVolume, Deployment, EnvVar, PaginatedResponse, WebhookConfig } from "@canette/types"
import { makeApp, makeDeployment, makeEnvVar, makeSecret, makeVolume, makeWebhook, project, team, user } from "./fixtures"

type Method = "GET" | "POST" | "PUT" | "PATCH" | "DELETE"
type ApiRequest = { params: Record<string, string>; body: unknown }
type Reply = { status: number; body?: unknown }
type Handler = (req: ApiRequest) => Reply | Promise<Reply>

export const ok = (body: unknown): Reply => ({ status: 200, body })
export const noContent = (): Reply => ({ status: 204 })
export const apiError = (status: number, error: string, code = "ERROR"): Reply => ({ status, body: { error, code } })

function page<T>(items: T[]): PaginatedResponse<T> {
  return { items, total: items.length, page: 1, pageSize: 50 }
}

export class MockApi {
  // What the API "has stored". Tests set it up directly.
  app: App = makeApp()
  deployments: Deployment[] = []
  envVars: EnvVar[] = []
  secrets: AppSecret[] = []
  volumes: AppVolume[] = []
  webhook: WebhookConfig | null = null

  /** Requests no handler matched. The `api` fixture fails the test on any. */
  readonly unhandled: string[] = []

  private handlers: { method: Method; pattern: RegExp; handler: Handler }[] = []
  private requests: { method: string; path: string; body: unknown }[] = []

  constructor() {
    this.addDefaults()
  }

  /** Answers a request. `:name` matches one path segment. The handler added last wins. */
  on(method: Method, path: string, handler: Handler) {
    const pattern = new RegExp(`^${path.replace(/:(\w+)/g, "(?<$1>[^/]+)")}$`)
    this.handlers.unshift({ method, pattern, handler })
  }

  /** The bodies sent to one endpoint, oldest first. */
  sent(method: Method, path: string): unknown[] {
    return this.requests.filter((r) => r.method === method && r.path === path).map((r) => r.body)
  }

  async install(context: BrowserContext) {
    await context.route((url) => url.pathname.startsWith("/api/"), (route) => this.handle(route))
  }

  private async handle(route: Route) {
    const request = route.request()
    const method = request.method()
    const path = new URL(request.url()).pathname
    const body: unknown = request.postData() ? request.postDataJSON() : undefined
    this.requests.push({ method, path, body })

    for (const h of this.handlers) {
      const match = h.method === method ? h.pattern.exec(path) : null
      if (!match) continue
      const params = Object.fromEntries(
        Object.entries(match.groups ?? {}).map(([k, v]) => [k, decodeURIComponent(v)]),
      )
      const reply = await h.handler({ params, body })
      await route.fulfill(reply.body === undefined ? { status: reply.status } : { status: reply.status, json: reply.body })
      return
    }

    this.unhandled.push(`${method} ${path}`)
    await route.fulfill({ status: 501, json: { error: `No mock for ${method} ${path}`, code: "NO_MOCK" } })
  }

  private addDefaults() {
    // Session and layout
    this.on("GET", "/api/auth/get-session", () => ok({
      session: { id: "session-1", userId: user.id, token: "test", expiresAt: "2099-01-01T00:00:00.000Z", createdAt: user.createdAt, updatedAt: user.createdAt },
      user: { ...user, emailVerified: true, updatedAt: user.createdAt },
    }))
    this.on("GET", "/api/v1/config", () => ok({ domain: "apps.example.com" }))
    this.on("GET", "/api/v1/teams", () => ok([team]))
    this.on("GET", "/api/v1/projects", () => ok(page([project])))
    this.on("GET", "/api/v1/projects/:project", () => ok(project))
    this.on("GET", "/api/v1/projects/:project/credentials", () => ok([]))
    this.on("GET", "/api/v1/projects/:project/apps", () => ok(page([this.app])))
    this.on("GET", "/api/v1/projects/:project/apps/:app", () => ok(this.app))

    // App
    this.on("GET", "/api/v1/apps/:app/hostnames", () => ok({ items: [] }))
    this.on("GET", "/api/v1/apps/:app/password-gate", () => ok({ enabled: false }))
    this.on("GET", "/api/v1/apps/:app/metrics/usage", () => ok({ usageAvailable: false, pods: [] } satisfies AppMetricsUsage))
    this.on("GET", "/api/v1/apps/:app/metrics/timeseries", () => ok({ available: false } satisfies AppMetricsTimeseries))

    // Deployments
    this.on("GET", "/api/v1/apps/:app/deployments", () => ok(page(this.deployments)))
    this.on("POST", "/api/v1/apps/:app/deployments", () => {
      const deployment = makeDeployment()
      this.deployments.unshift(deployment)
      this.app = { ...this.app, lifecycleStatus: "building", latestDeploymentStatus: deployment.status }
      return ok(deployment)
    })

    // Environment variables and secrets
    this.on("GET", "/api/v1/apps/:app/env", () => ok({ envVars: this.envVars, secrets: this.secrets }))
    this.on("PUT", "/api/v1/apps/:app/env/:key", ({ params, body }) => {
      const { value } = body as { value: string }
      const existing = this.envVars.find((v) => v.key === params.key)
      if (existing) {
        existing.value = value
        return ok(existing)
      }
      const created = makeEnvVar(params.key, value)
      this.envVars.push(created)
      return ok(created)
    })
    this.on("DELETE", "/api/v1/apps/:app/env/:key", ({ params }) => {
      this.envVars = this.envVars.filter((v) => v.key !== params.key)
      return noContent()
    })
    this.on("PUT", "/api/v1/apps/:app/secrets/:key", ({ params }) => {
      const existing = this.secrets.find((s) => s.key === params.key)
      if (existing) return ok(existing)
      const created = makeSecret(params.key)
      this.secrets.push(created)
      return ok(created)
    })
    this.on("DELETE", "/api/v1/apps/:app/secrets/:key", ({ params }) => {
      this.secrets = this.secrets.filter((s) => s.key !== params.key)
      return noContent()
    })

    // Volumes
    this.on("GET", "/api/v1/apps/:app/volumes", () => ok({ items: this.volumes }))
    this.on("POST", "/api/v1/apps/:app/volumes", ({ body }) => {
      const created = makeVolume(body as Pick<AppVolume, "type" | "mountPath" | "config">)
      this.volumes.push(created)
      return ok(created)
    })
    this.on("PATCH", "/api/v1/apps/:app/volumes/:volume", ({ params, body }) => {
      const volume = this.volumes.find((v) => v.id === params.volume)
      if (!volume) return apiError(404, "Volume not found", "NOT_FOUND")
      Object.assign(volume, body)
      return ok(volume)
    })
    this.on("DELETE", "/api/v1/apps/:app/volumes/:volume", ({ params }) => {
      this.volumes = this.volumes.filter((v) => v.id !== params.volume)
      return noContent()
    })

    // Webhook
    this.on("GET", "/api/v1/apps/:app/webhook", () =>
      this.webhook ? ok(this.webhook) : apiError(404, "Webhook not found", "NOT_FOUND"))
    this.on("POST", "/api/v1/apps/:app/webhook", ({ body }) => {
      this.webhook = makeWebhook(body as Pick<WebhookConfig, "watchPath">)
      return ok({ config: this.webhook, webhookUrl: this.webhook.webhookUrl, webhookSecret: "test-webhook-secret", autoRegistered: true })
    })
    this.on("DELETE", "/api/v1/apps/:app/webhook", () => {
      this.webhook = null
      return noContent()
    })
  }
}

/**
 * `api` is installed in every test, also those that don't ask for it, so no
 * test can reach a real API. `signedIn` sets the session cookie, which
 * src/proxy.ts only checks for existence.
 */
export const test = base.extend<{ signedIn: boolean; api: MockApi }>({
  signedIn: [true, { option: true }],
  api: [async ({ context, baseURL, signedIn }, use) => {
    const api = new MockApi()
    await api.install(context)
    if (signedIn) {
      await context.addCookies([{ name: "better-auth.session_token", value: "test", url: baseURL }])
    }
    await use(api)
    await context.unrouteAll({ behavior: "ignoreErrors" })
    expect(api.unhandled, "API requests without a mock: add a handler in mock-api.ts or in the test").toEqual([])
  }, { auto: true }],
})

export { expect }
