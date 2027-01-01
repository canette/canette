import type { Page } from "@playwright/test"
import { makeEnvVar, makeSecret, makeVolume, makeWebhook } from "./support/fixtures"
import { apiError, expect, test } from "./support/mock-api"

const SETTINGS = "/dashboard/projects/shop/apps/storefront/settings"
const API = "/api/v1/apps/app-1"

const environment = (page: Page) => page.locator("#environment")
const volumes = (page: Page) => page.locator("#volumes")
const webhook = (page: Page) => page.locator("#webhook")

test.describe("environment variables", () => {
  test("adds a variable", async ({ page, api }) => {
    await page.goto(SETTINGS)
    const env = environment(page)
    await env.getByPlaceholder("KEY").fill("log-level")
    await env.getByPlaceholder("value").fill("debug")
    await env.getByRole("button", { name: "Add", exact: true }).click()

    await expect(env.getByText("LOG_LEVEL")).toBeVisible()
    await expect(env.getByText("debug")).toBeVisible()
    await expect(env.getByPlaceholder("KEY")).toHaveValue("")
    expect(api.sent("PUT", `${API}/env/LOG_LEVEL`)).toEqual([{ value: "debug" }])
  })

  test("edits a variable", async ({ page, api }) => {
    api.envVars = [makeEnvVar("LOG_LEVEL", "debug")]
    await page.goto(SETTINGS)
    const env = environment(page)
    await env.getByRole("button", { name: "Edit LOG_LEVEL" }).click()
    await env.getByLabel("Value of LOG_LEVEL").fill("info")
    await env.getByRole("button", { name: "Save" }).click()

    await expect(env.getByText("info", { exact: true })).toBeVisible()
    expect(api.sent("PUT", `${API}/env/LOG_LEVEL`)).toEqual([{ value: "info" }])
  })

  test("deletes a variable", async ({ page, api }) => {
    api.envVars = [makeEnvVar("LOG_LEVEL", "debug"), makeEnvVar("REGION", "north")]
    await page.goto(SETTINGS)
    const env = environment(page)
    await env.getByRole("button", { name: "Delete LOG_LEVEL" }).click()

    await expect(env.getByText("LOG_LEVEL")).toHaveCount(0)
    await expect(env.getByText("REGION")).toBeVisible()
  })

  test("shows an API error and keeps the input", async ({ page, api }) => {
    api.on("PUT", `${API}/env/:key`, () => apiError(400, "PORT is reserved"))
    await page.goto(SETTINGS)
    const env = environment(page)
    await env.getByPlaceholder("KEY").fill("PORT")
    await env.getByPlaceholder("value").fill("80")
    await env.getByRole("button", { name: "Add", exact: true }).click()

    await expect(env.getByText("PORT is reserved")).toBeVisible()
    await expect(env.getByPlaceholder("KEY")).toHaveValue("PORT")
  })
})

test.describe("secrets", () => {
  test("adds a secret without showing its value afterwards", async ({ page, api }) => {
    await page.goto(SETTINGS)
    const env = environment(page)
    await env.getByPlaceholder("KEY").fill("API_TOKEN")
    await env.getByRole("button", { name: "Secret", exact: true }).click()
    await expect(env.getByPlaceholder("value")).toHaveAttribute("type", "password")
    await env.getByPlaceholder("value").fill("hunter2")
    await env.getByRole("button", { name: "Add", exact: true }).click()

    await expect(env.getByText("API_TOKEN")).toBeVisible()
    await expect(env.getByText("••••••••")).toBeVisible()
    await expect(env.getByPlaceholder("value")).toHaveValue("")
    await expect(page.getByText("hunter2")).toHaveCount(0)
    expect(api.sent("PUT", `${API}/secrets/API_TOKEN`)).toEqual([{ value: "hunter2" }])
  })

  test("switches to multi-line for a private key", async ({ page, api }) => {
    const key = "-----BEGIN PRIVATE KEY-----\nbm90IGEga2V5\n-----END PRIVATE KEY-----"
    await page.goto(SETTINGS)
    const env = environment(page)
    await env.getByPlaceholder("KEY").fill("SIGNING_KEY")
    await env.getByRole("button", { name: "Secret", exact: true }).click()
    await env.getByRole("button", { name: "Switch to multi-line" }).click()
    await env.getByPlaceholder("value").fill(key)
    await env.getByRole("button", { name: "Add", exact: true }).click()

    await expect(env.getByText("SIGNING_KEY")).toBeVisible()
    expect(api.sent("PUT", `${API}/secrets/SIGNING_KEY`)).toEqual([{ value: key }])
  })

  test("builds a secret from other secrets", async ({ page, api }) => {
    const expression = "postgres://app:{{apps.db.secrets.PASSWORD | urlencode}}@{{apps.db.slug}}/app"
    await page.goto(SETTINGS)
    const env = environment(page)
    await env.getByPlaceholder("KEY").fill("DATABASE_URL")
    await env.getByRole("button", { name: "Secret", exact: true }).click()
    await env.getByRole("button", { name: "Build from other secrets" }).click()
    await env.getByRole("textbox", { name: "Build from other secrets" }).fill(expression)
    await env.getByRole("button", { name: "Add", exact: true }).click()

    await expect(env.getByText("DATABASE_URL")).toBeVisible()
    expect(api.sent("PUT", `${API}/secrets/DATABASE_URL`)).toEqual([{ valueFrom: expression }])
  })

  test("updates and deletes a secret", async ({ page, api }) => {
    api.secrets = [makeSecret("API_TOKEN")]
    await page.goto(SETTINGS)
    const env = environment(page)
    await env.getByRole("button", { name: "Update API_TOKEN" }).click()
    await expect(env.getByLabel("Value of API_TOKEN")).toHaveValue("")
    await env.getByLabel("Value of API_TOKEN").fill("rotated")
    await env.getByRole("button", { name: "Save" }).click()
    await expect(env.getByLabel("Value of API_TOKEN")).toHaveCount(0)
    expect(api.sent("PUT", `${API}/secrets/API_TOKEN`)).toEqual([{ value: "rotated" }])

    await env.getByRole("button", { name: "Delete API_TOKEN" }).click()
    await expect(env.getByText("API_TOKEN")).toHaveCount(0)
  })
})

test.describe("volumes", () => {
  test("adds a persistent volume", async ({ page, api }) => {
    await page.goto(SETTINGS)
    await volumes(page).getByRole("button", { name: "Add volume" }).click()
    const dialog = page.getByRole("dialog", { name: "Add volume" })
    await dialog.getByLabel("Mount path").fill("/data")
    await expect(dialog.getByRole("button", { name: "Add volume" })).toBeDisabled()
    await dialog.getByLabel("Size").fill("5Gi")
    await dialog.getByRole("button", { name: "Add volume" }).click()

    await expect(dialog).toBeHidden()
    await expect(volumes(page).getByText("/data")).toBeVisible()
    await expect(volumes(page).getByText("Replicas are locked to 1")).toBeVisible()
    expect(api.sent("POST", `${API}/volumes`)).toEqual([{ type: "pvc", mountPath: "/data", config: { size: "5Gi" } }])
  })

  test("edits a config file", async ({ page, api }) => {
    const volume = makeVolume({ type: "configmap", mountPath: "/etc/app.conf", config: { content: "a=1" } })
    api.volumes = [volume]
    await page.goto(SETTINGS)
    await volumes(page).getByRole("button", { name: "Edit" }).click()
    const dialog = page.getByRole("dialog", { name: "Edit file content" })
    await expect(dialog.getByLabel("File content")).toHaveValue("a=1")
    await dialog.getByLabel("File content").fill("a=2")
    await dialog.getByRole("button", { name: "Save" }).click()

    await expect(dialog).toBeHidden()
    expect(api.sent("PATCH", `${API}/volumes/${volume.id}`)).toEqual([{ config: { content: "a=2" } }])
  })

  test("warns about data loss before deleting a persistent volume", async ({ page, api }) => {
    api.volumes = [makeVolume()]
    await page.goto(SETTINGS)
    await volumes(page).getByRole("button", { name: "Delete volume at /data" }).click()
    const dialog = page.getByRole("dialog", { name: "Delete volume" })
    await expect(dialog.getByText("This cannot be undone")).toBeVisible()
    await dialog.getByRole("button", { name: "Delete PVC and data" }).click()

    await expect(dialog).toBeHidden()
    await expect(volumes(page).getByText("No volumes configured.")).toBeVisible()
  })
})

test.describe("webhook", () => {
  test("enables a webhook and shows the secret once", async ({ page, api }) => {
    await page.goto(SETTINGS)
    await webhook(page).getByLabel("Watch path").fill("packages/web")
    await webhook(page).getByRole("button", { name: "Enable webhook" }).click()
    const dialog = page.getByRole("dialog", { name: "Webhook enabled" })
    await dialog.getByRole("button", { name: "Show payload URL and secret" }).click()
    await expect(dialog.getByText("test-webhook-secret")).toBeVisible()
    await dialog.getByRole("button", { name: "Done" }).click()

    await expect(webhook(page).getByText("Auto-registered")).toBeVisible()
    await expect(page.getByText("test-webhook-secret")).toHaveCount(0)
    expect(api.sent("POST", `${API}/webhook`)).toEqual([{ watchPath: "packages/web" }])
  })

  test("disables a webhook", async ({ page, api }) => {
    api.webhook = makeWebhook()
    await page.goto(SETTINGS)
    await webhook(page).getByRole("button", { name: "Disable webhook" }).click()

    await expect(webhook(page).getByRole("button", { name: "Enable webhook" })).toBeVisible()
    expect(api.sent("DELETE", `${API}/webhook`)).toHaveLength(1)
  })
})
