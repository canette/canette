import { beforeAll, describe, expect, it, mock } from "bun:test"
import { join } from "path"
import { runMigrations } from "../../src/db/migrations"
import { createTestDb } from "../utils/sqlite"

process.env.ENCRYPTION_KEY ??= "00".repeat(32)

const db = createTestDb()
mock.module("../../src/db/db", () => ({ db }))
// requireAuth: the x-test-user header stands in for a session cookie.
mock.module("../../src/auth/auth", () => ({
  auth: {
    api: {
      getSession: async ({ headers }: { headers: Headers }) => {
        const id = headers.get("x-test-user")
        return id ? { user: { id }, session: { id: `session-${id}` } } : null
      },
    },
  },
}))
const { envRouter } = await import("../../src/routes/env")
const { createApp } = await import("../../src/services/apps")
const { decrypt } = await import("../../src/utils/crypto")

const PROJECT = "11111111-2222-3333-4444-555555555555"

describe("PUT /apps/:id/secrets/:key", () => {
  let appId: string

  beforeAll(async () => {
    await runMigrations(db, join(import.meta.dir, "../../migrations"))
    const now = new Date().toISOString()
    await db.insertInto("user").values({
      id: "userId", name: "User", email: "user@example.com", emailVerified: false,
      image: null, role: "developer", createdAt: now, updatedAt: now,
    }).execute()
    await db.insertInto("teams").values({
      id: "teamId", name: "Team", is_personal: true, owner_id: "userId", created_at: now, updated_at: now,
    }).execute()
    await db.insertInto("team_members").values({ id: "m", team_id: "teamId", user_id: "userId", created_at: now }).execute()
    await db.insertInto("projects").values({
      id: PROJECT, team_id: "teamId", name: "P", slug: "p", description: null,
      created_by: "userId", created_at: now, updated_at: now,
    }).execute()
    appId = (await createApp(db, PROJECT, "userId", {
      name: "web", slug: "web", sourceType: "git", gitUrl: "https://github.com/example/repo",
    })).id
  })

  const put = (key: string, body: unknown) =>
    envRouter.request(`/apps/${appId}/secrets/${key}`, {
      method: "PUT",
      headers: { "Content-Type": "application/json", "x-test-user": "userId" },
      body: JSON.stringify(body),
    })
  const stored = async (key: string) =>
    decrypt((await db.selectFrom("secrets").select("encrypted_value").where("key", "=", key).executeTakeFirstOrThrow()).encrypted_value)

  it("stores a value literally and composes valueFrom, returning neither", async () => {
    const literal = "s3cr3t{{apps.web.slug}}"
    expect((await put("PW", { value: literal })).status).toBe(200)
    expect(await stored("PW")).toBe(literal)

    const res = await put("URL", { valueFrom: "x://{{apps.web.secrets.PW}}" })
    expect(res.status).toBe(200)
    expect(await res.text()).not.toContain("s3cr3t")
    expect(await stored("URL")).toBe(`x://${literal}`)
  })

  it("rejects value together with valueFrom, and a bad reference", async () => {
    for (const body of [
      { value: "a", valueFrom: "{{apps.web.secrets.PW}}" },
      { valueFrom: 42 },
      { valueFrom: "" },
      { valueFrom: "{{apps.nope.secrets.PW}}" },
    ]) {
      expect((await put("BAD", body)).status).toBe(400)
    }
  })
})
