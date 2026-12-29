import type { DB } from "../db/db"
import type { AppSecret } from "@canette/types"
import type { Selectable } from "kysely"
import type { Database } from "../db/types"
import { randomBytes } from "node:crypto"
import { decrypt, encrypt } from "../utils/crypto"
import { MAX_ENV_VALUE_BYTES } from "./env-vars"
import { ServiceError } from "./errors"
import { RESERVED_ENV_KEYS } from "./reserved-env-keys"
import { parseSecretRefs, renderSecretRefs, type SecretRef } from "./secret-refs"

// ── Internal row type (snake_case, never exported) ────────────────────────────

type SecretRow = Selectable<Database["secrets"]>

// mapSecret intentionally omits encrypted_value — the value is write-only.
function mapSecret(row: SecretRow): AppSecret {
  return {
    id: row.id,
    appId: row.app_id,
    key: row.key,
    createdAt: row.created_at,
    updatedAt: row.updated_at,
  }
}

// ── Key validation ────────────────────────────────────────────────────────────

// Throws a ServiceError when key can't be used as a secret name.
export function validateSecretKey(key: string): void {
  if (!/^[A-Z_][A-Z0-9_]*$/.test(key)) {
    throw new ServiceError(
      "Key must be uppercase letters, digits, and underscores, starting with a letter or underscore",
      "VALIDATION_ERROR",
      400
    )
  }
  if (RESERVED_ENV_KEYS.has(key)) {
    throw new ServiceError(
      `${key} is set automatically by canette and can't be overridden — configure the runtime port instead`,
      "RESERVED_KEY",
      400
    )
  }
}

// ── Service functions ─────────────────────────────────────────────────────────
// Callers must verify app access (via getAppById) before calling these.

export async function listSecrets(db: DB, appId: string): Promise<AppSecret[]> {
  const rows = await db
    .selectFrom("secrets")
    .selectAll()
    .where("app_id", "=", appId)
    .orderBy("key", "asc")
    .execute()
  return rows.map(mapSecret)
}

export async function upsertSecret(
  db: DB,
  appId: string,
  key: string,
  value: string,
  // keepExisting refuses to replace a secret that is already set.
  opts: { replaceEnvVar?: boolean; keepExisting?: boolean } = {}
): Promise<AppSecret> {
  validateSecretKey(key)

  const encryptedValue = encrypt(value)
  const id = crypto.randomUUID()
  const now = new Date().toISOString()

  return await db.transaction().execute(async (tx) => {
    // A secret must never shadow a plain env var of the same name (the
    // reverse is checked in upsertEnvVar). Converting one deletes the plain
    // value in the same transaction.
    const envVar = await tx
      .selectFrom("env_vars")
      .select("id")
      .where("app_id", "=", appId)
      .where("key", "=", key)
      .executeTakeFirst()
    if (envVar) {
      if (!opts.replaceEnvVar) {
        throw new ServiceError(
          `${key} is set as a plain environment variable on this app — convert it to a secret to replace it`,
          "CONFLICT",
          409
        )
      }
      await tx.deleteFrom("env_vars").where("id", "=", envVar.id).execute()
    }

    await tx
      .insertInto("secrets")
      .values({ id, app_id: appId, key, encrypted_value: encryptedValue, created_at: now, updated_at: now })
      .onConflict((oc) => {
        const target = oc.columns(["app_id", "key"])
        return opts.keepExisting
          ? target.doNothing()
          : target.doUpdateSet({ encrypted_value: encryptedValue, updated_at: now })
      })
      .execute()

    const row = await tx
      .selectFrom("secrets")
      .selectAll()
      .where("app_id", "=", appId)
      .where("key", "=", key)
      .executeTakeFirstOrThrow()
    // The insert did nothing: the secret existed already, or a concurrent
    // request created it first.
    if (opts.keepExisting && row.id !== id) {
      throw new ServiceError(`${key} is already set as a secret on this app`, "CONFLICT", 409)
    }
    return mapSecret(row)
  })
}

// Stores a new random value (48 hex characters, so it needs no escaping in a
// URL). Never replaces a secret or env var: overwriting a database's password
// would lock its users out of the data.
export async function generateSecret(db: DB, appId: string, key: string): Promise<AppSecret> {
  return upsertSecret(db, appId, key, randomBytes(24).toString("hex"), { keepExisting: true })
}

// Builds a secret from other secrets in the same project (see secret-refs.ts)
// and stores it as an ordinary secret. It is a one-time copy: changing a source
// later doesn't change the result. Errors name the reference, never a value.
export async function composeSecret(
  db: DB,
  app: { id: string; projectId: string },
  key: string,
  valueFrom: string,
  opts: { replaceEnvVar?: boolean; keepExisting?: boolean } = {}
): Promise<AppSecret> {
  validateSecretKey(key)
  if (Buffer.byteLength(valueFrom, "utf8") > MAX_ENV_VALUE_BYTES) {
    throw new ServiceError("value_from exceeds 10 KB limit", "VALUE_TOO_LARGE", 400)
  }
  const parts = parseSecretRefs(valueFrom)
  const refs = parts.filter((p): p is SecretRef => typeof p !== "string")

  // Scoped to the app's own project: apps in other projects look missing.
  const sources = await db
    .selectFrom("apps")
    .leftJoin("secrets", "secrets.app_id", "apps.id")
    .select(["apps.slug", "secrets.key", "secrets.encrypted_value"])
    .where("apps.project_id", "=", app.projectId)
    .where("apps.slug", "in", [...new Set(refs.map((r) => r.app))])
    .execute()

  const value = renderSecretRefs(parts, (ref) => {
    if (!sources.some((s) => s.slug === ref.app)) {
      throw new ServiceError(`There is no app '${ref.app}' in this project`, "INVALID_REFERENCE", 400)
    }
    if (ref.secret === null) return ref.app
    const source = sources.find((s) => s.slug === ref.app && s.key === ref.secret)
    if (!source?.encrypted_value) {
      throw new ServiceError(`App '${ref.app}' has no secret named ${ref.secret}`, "INVALID_REFERENCE", 400)
    }
    const plain = decrypt(source.encrypted_value)
    if (plain === "") {
      throw new ServiceError(`Secret ${ref.secret} on app '${ref.app}' is empty`, "INVALID_REFERENCE", 400)
    }
    return plain
  })
  if (Buffer.byteLength(value, "utf8") > MAX_ENV_VALUE_BYTES) {
    throw new ServiceError("Value exceeds 10 KB limit", "VALUE_TOO_LARGE", 400)
  }
  return upsertSecret(db, app.id, key, value, opts)
}

export async function deleteSecret(
  db: DB,
  appId: string,
  key: string
): Promise<boolean> {
  const existing = await db
    .selectFrom("secrets")
    .select("id")
    .where("app_id", "=", appId)
    .where("key", "=", key)
    .executeTakeFirst()
  if (!existing) return false

  await db
    .deleteFrom("secrets")
    .where("app_id", "=", appId)
    .where("key", "=", key)
    .execute()
  return true
}
