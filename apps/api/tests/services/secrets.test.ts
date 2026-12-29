import { beforeAll, describe, expect, it } from "bun:test"
import { join } from "path"
import { runMigrations } from "../../src/db/migrations"
import { createTestDb } from "../utils/sqlite"
import { createApp } from "../../src/services/apps"
import { listEnvVars, upsertEnvVar } from "../../src/services/env-vars"
import { composeSecret, generateSecret, listSecrets, upsertSecret } from "../../src/services/secrets"
import { decrypt } from "../../src/utils/crypto"
import { ServiceError } from "../../src/services/errors"

const db = createTestDb()

describe("services/secrets", () => {
  let appId: string

  beforeAll(async () => {
    await runMigrations(db, join(import.meta.dir, "../../migrations"))
    const now = new Date().toISOString()
    await db.insertInto("user").values({
      id: "userId", name: "Test User", email: "test@example.com",
      emailVerified: false, image: null, role: "developer", createdAt: now, updatedAt: now,
    }).execute()
    await db.insertInto("teams").values({
      id: "teamId", name: "Test Team", is_personal: true, owner_id: "userId", created_at: now, updated_at: now,
    }).execute()
    await db.insertInto("team_members").values({
      id: "memberId", team_id: "teamId", user_id: "userId", created_at: now,
    }).execute()
    await db.insertInto("projects").values({
      id: "11111111-2222-3333-4444-555555555555", team_id: "teamId", name: "Test Project",
      slug: "test-project", description: null, created_by: "userId", created_at: now, updated_at: now,
    }).execute()
    const app = await createApp(db, "11111111-2222-3333-4444-555555555555", "userId", {
      name: "web", slug: "web", sourceType: "git", gitUrl: "https://github.com/example/repo",
    })
    appId = app.id
  })

  it("creates and replaces a secret without exposing its value", async () => {
    const created = await upsertSecret(db, appId, "API_KEY", "first")
    const replaced = await upsertSecret(db, appId, "API_KEY", "second")
    expect(replaced.id).toBe(created.id)
    expect(replaced).not.toHaveProperty("encryptedValue")

    const row = await db.selectFrom("secrets").select("encrypted_value").where("id", "=", created.id).executeTakeFirstOrThrow()
    expect(row.encrypted_value).not.toContain("second")
  })

  it("rejects invalid and reserved keys", async () => {
    for (const key of ["lower", "1ABC", "PORT"]) {
      await expect(upsertSecret(db, appId, key, "x")).rejects.toBeInstanceOf(ServiceError)
    }
  })

  it("refuses to shadow a plain env var unless asked to convert it", async () => {
    await upsertEnvVar(db, appId, "DATABASE_URL", "postgres://plain")

    const refused = upsertSecret(db, appId, "DATABASE_URL", "postgres://secret")
    await expect(refused).rejects.toMatchObject({ status: 409, code: "CONFLICT" })
    expect((await listSecrets(db, appId)).map((s) => s.key)).not.toContain("DATABASE_URL")

    await upsertSecret(db, appId, "DATABASE_URL", "postgres://secret", { replaceEnvVar: true })
    expect((await listSecrets(db, appId)).map((s) => s.key)).toContain("DATABASE_URL")
    expect((await listEnvVars(db, appId)).map((v) => v.key)).not.toContain("DATABASE_URL")
  })

  async function stored(app: string, key: string) {
    const row = await db.selectFrom("secrets").select("encrypted_value").where("app_id", "=", app).where("key", "=", key).executeTakeFirstOrThrow()
    return decrypt(row.encrypted_value)
  }

  it("generates a random secret and never replaces an existing value", async () => {
    await generateSecret(db, appId, "SESSION_KEY")
    const value = await stored(appId, "SESSION_KEY")
    expect(value).toMatch(/^[0-9a-f]{48}$/)

    await expect(generateSecret(db, appId, "SESSION_KEY")).rejects.toMatchObject({ status: 409, code: "CONFLICT" })
    expect(await stored(appId, "SESSION_KEY")).toBe(value)

    await upsertEnvVar(db, appId, "PLAIN", "kept")
    await expect(generateSecret(db, appId, "PLAIN")).rejects.toMatchObject({ code: "CONFLICT" })
    expect((await listEnvVars(db, appId)).find((v) => v.key === "PLAIN")?.value).toBe("kept")
  })

  describe("composeSecret", () => {
    const projectId = "11111111-2222-3333-4444-555555555555"
    const otherProjectId = "99999999-2222-3333-4444-555555555555"
    const app = () => ({ id: appId, projectId })
    let dbAppId: string

    beforeAll(async () => {
      const now = new Date().toISOString()
      await db.insertInto("projects").values({
        id: otherProjectId, team_id: "teamId", name: "Other", slug: "other-project",
        description: null, created_by: "userId", created_at: now, updated_at: now,
      }).execute()
      const input = { sourceType: "git" as const, gitUrl: "https://github.com/example/repo" }
      dbAppId = (await createApp(db, projectId, "userId", { ...input, name: "db", slug: "db" })).id
      await upsertSecret(db, dbAppId, "PW", "p@ss:/w")
      await upsertSecret(db, dbAppId, "EMPTY", "")
      await upsertEnvVar(db, dbAppId, "PLAIN_PW", "visible")
      const foreign = await createApp(db, otherProjectId, "userId", { ...input, name: "foreign", slug: "foreign" })
      await upsertSecret(db, foreign.id, "PW", "foreign-value")
    })

    it("stores a copy that doesn't follow the source", async () => {
      const secret = await composeSecret(db, app(), "DB_URL", "pg://app:{{apps.db.secrets.PW | urlencode}}@{{apps.db.slug}}/app")
      expect(JSON.stringify(secret)).not.toContain("p%40ss")
      expect(await stored(appId, "DB_URL")).toBe("pg://app:p%40ss%3A%2Fw@db/app")

      await upsertSecret(db, dbAppId, "PW", "changed")
      expect(await stored(appId, "DB_URL")).toBe("pg://app:p%40ss%3A%2Fw@db/app")
    })

    it("names the reference that can't be resolved, and stores nothing", async () => {
      for (const [expr, message] of [
        ["{{apps.nope.secrets.PW}}", "no app 'nope'"],
        ["{{apps.db.secrets.NOPE}}", "no secret named NOPE"],
        ["{{apps.db.secrets.PLAIN_PW}}", "no secret named PLAIN_PW"],
        ["{{apps.db.secrets.EMPTY}}", "is empty"],
        ["{{apps.nope.slug}}{{apps.db.secrets.PW}}", "no app 'nope'"],
      ] as const) {
        await expect(composeSecret(db, app(), "BROKEN", expr)).rejects.toThrow(message)
      }
      expect((await listSecrets(db, appId)).map((s) => s.key)).not.toContain("BROKEN")
    })

    it("can't reach an app in another project", async () => {
      await expect(composeSecret(db, app(), "FOREIGN", "{{apps.foreign.secrets.PW}}")).rejects.toThrow("no app 'foreign'")
    })

    it("rejects a result over the size limit", async () => {
      await upsertSecret(db, dbAppId, "BIG", "x".repeat(6000))
      await expect(composeSecret(db, app(), "HUGE", "{{apps.db.secrets.BIG}}{{apps.db.secrets.BIG}}")).rejects.toMatchObject({
        code: "VALUE_TOO_LARGE",
      })
    })
  })
})
