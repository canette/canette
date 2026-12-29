import { describe, expect, it } from "bun:test"
import { parseSecretRefs, renderSecretRefs } from "../../src/services/secret-refs"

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
})
