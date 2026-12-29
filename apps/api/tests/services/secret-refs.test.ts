import { describe, expect, it } from "bun:test"
import { hasLiteralCredential, parseSecretRefs, renderSecretRefs } from "../../src/services/secret-refs"

const render = (expr: string, value: string) =>
  renderSecretRefs(parseSecretRefs(expr), (ref) => (ref.secret === null ? ref.app : value))

describe("services/secret-refs", () => {
  it("renders secrets and slugs, encoding only where asked", () => {
    expect(render("postgres://app:{{apps.my-db.secrets.PW | urlencode}}@{{apps.my-db.slug}}:5432/app", "p@ss:/w")).toBe(
      "postgres://app:p%40ss%3A%2Fw@my-db:5432/app"
    )
    expect(render("{{ apps.db.secrets.PW }}", "p@ss:/w")).toBe("p@ss:/w")
  })

  it("does not interpret references inside a secret's value", () => {
    expect(render("{{apps.db.secrets.PW}}", "{{apps.db.slug}}$&")).toBe("{{apps.db.slug}}$&")
  })

  it("rejects anything it doesn't recognize, without echoing the text", () => {
    for (const expr of [
      "",
      "plain",
      "{{apps.db.slug}}",
      "{{apps.db.secrets.PW",
      "{{apps.db.secrets.pw}}",
      "{{apps.db.secrets.PW | base64}}",
      "{{apps.db.env.PW}}",
      "{{secrets.PW}}",
      "{{}}",
      "hunter2{{apps.db.secrets.PW}}{{hunter2}}",
    ]) {
      let error: unknown
      try {
        parseSecretRefs(expr)
      } catch (e) {
        error = e
      }
      expect(error).toMatchObject({ code: "INVALID_REFERENCE", status: 400 })
      expect(String(error)).not.toContain("hunter2")
    }
  })

  it("recognizes a credential typed next to a reference", () => {
    const ref = "{{apps.db.secrets.PW | urlencode}}"
    for (const expr of [
      `postgres://app:hunter2@{{apps.db.slug}}/app?x=${ref}`,
      `postgres://app:hunter2${ref}@db/app`,
      `redis://:hunter2@db#${ref}`,
      `postgres://app:{{apps.db.slug}}@db/app?x=${ref}`,
      `host=db password=hunter2 x=${ref}`,
      `{"user": "${ref}", "apiKey": "hunter2"}`,
    ]) {
      expect([expr, hasLiteralCredential(parseSecretRefs(expr))]).toEqual([expr, true])
    }
    for (const expr of [
      ref,
      `postgres://app:${ref}@{{apps.db.slug}}:5432/app?sslmode=disable`,
      `redis://:${ref}@db:6379/0`,
      `https://db:8080/path?token=${ref}&user=a@b.c`,
      `host=db port=5432 user=app password=${ref} dbname=app`,
      `{"password": "${ref}", "host": "db"}`,
      `Server=db;Password=${ref};Encrypt=true`,
    ]) {
      expect([expr, hasLiteralCredential(parseSecretRefs(expr))]).toEqual([expr, false])
    }
  })
})
