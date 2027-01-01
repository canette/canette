import { apiError, expect, test } from "./support/mock-api"

test.describe("signed out", () => {
  test.use({ signedIn: false })

  test("a deep link goes to login and keeps its query string", async ({ page }) => {
    const target = "/dashboard/projects/shop/apps/storefront/request-secrets?keys=API_TOKEN"
    await page.goto(target)

    await expect(page).toHaveURL(/\/login\?/)
    expect(new URL(page.url()).searchParams.get("callbackURL")).toBe(target)
    await expect(page.getByText("Kubernetes Push-to-deploy Platform")).toBeVisible()
  })
})

test("a session that expires while the page is open goes to login", async ({ page, context, api }) => {
  await page.goto("/dashboard/projects/shop/apps/storefront/settings")
  const env = page.locator("#environment")
  await env.getByPlaceholder("KEY").fill("LOG_LEVEL")
  await env.getByPlaceholder("value").fill("debug")

  api.on("PUT", "/api/v1/apps/:app/env/:key", async () => {
    await context.clearCookies() // as the API does for an invalid session
    return apiError(401, "Unauthorized", "UNAUTHORIZED")
  })
  await env.getByRole("button", { name: "Add", exact: true }).click()

  await expect(page).toHaveURL(/\/login$/)
})
