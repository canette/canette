import { makeApp } from "./support/fixtures"
import { apiError, expect, test } from "./support/mock-api"

const OVERVIEW = "/dashboard/projects/shop/apps/storefront"
const POLL_MS = 3000

test("a deployment goes from building to live without a reload", async ({ page, api }) => {
  await page.clock.install()
  await page.goto(OVERVIEW)
  await expect(page.getByText("Not deployed yet")).toBeVisible()
  await page.getByRole("button", { name: "Deploy", exact: true }).click()
  await expect(page.getByRole("button", { name: "Queued…" })).toBeDisabled()

  api.deployments[0].status = "building"
  await page.clock.runFor(POLL_MS)
  await expect(page.getByRole("button", { name: "Building…" })).toBeDisabled()

  Object.assign(api.deployments[0], { status: "live", imageDigest: "sha256:abc" })
  api.app = makeApp({ lifecycleStatus: "live", latestDeploymentStatus: "live", liveUrl: "https://storefront-shop.apps.example.com" })
  await page.clock.runFor(POLL_MS)
  await expect(page.getByRole("button", { name: "Rebuild", exact: true })).toBeEnabled()
  await expect(page.getByRole("link", { name: /apps\.example\.com/ })).toBeVisible()
  expect(api.sent("POST", "/api/v1/apps/app-1/deployments")).toHaveLength(1)
})

test("shows why a deployment could not start", async ({ page, api }) => {
  api.on("POST", "/api/v1/apps/:app/deployments", () => apiError(409, "The app is being deleted"))
  await page.goto(OVERVIEW)
  await page.getByRole("button", { name: "Deploy", exact: true }).click()

  await expect(page.getByText("The app is being deleted")).toBeVisible()
  await expect(page.getByRole("button", { name: "Deploy", exact: true })).toBeEnabled()
})
