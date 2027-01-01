import { defineConfig, devices } from "@playwright/test"

const PORT = 3100
// Nothing listens here. Tests answer every API call in the browser, so a
// request that gets past them must fail instead of reaching a real API.
const NO_API = "http://127.0.0.1:1"

export default defineConfig({
  testDir: "tests/browser",
  fullyParallel: true,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 1 : 0,
  reporter: process.env.CI ? [["list"], ["html", { open: "never" }]] : "list",
  use: {
    baseURL: `http://localhost:${PORT}`,
    trace: "on-first-retry",
  },
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
  webServer: {
    // CI has built the UI already. Not `next dev`: only one can run per
    // directory, so the tests would clash with a running dev server.
    command: `${process.env.CI ? "" : "bun run build && "}bun run start --port ${PORT}`,
    url: `http://localhost:${PORT}/healthz`,
    reuseExistingServer: false,
    timeout: 180_000,
    env: {
      API_URL: NO_API,
      API_INTERNAL_URL: NO_API,
      EMAIL_LOGIN_ENABLED: "true",
      OIDC_LOGIN_ENABLED: "false",
      OIDC_ENFORCE_ENABLED: "false",
    },
  },
})
