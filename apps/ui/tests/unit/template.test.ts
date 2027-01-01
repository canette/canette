import { describe, expect, test } from "bun:test"
import { buildSlugMap, hasTemplateVars, previewValueFrom, resolveTemplateVars, rewriteValueFromSlugs, VALUE_FROM_EXAMPLE, valueFromSecrets } from "@/lib/template"

const slugs = buildSlugMap([{ originalSlug: "db", chosenSlug: "shop-db" }])

describe("resolveTemplateVars", () => {
  test("uses the chosen slug, and the original for an unknown app", () => {
    expect(resolveTemplateVars("{{apps.db.slug}}:5432 {{apps.cache.slug}}", slugs)).toBe("shop-db:5432 cache")
  })

  test("leaves nothing that hasTemplateVars finds", () => {
    expect(hasTemplateVars("{{apps.db.slug}}")).toBe(true)
    expect(hasTemplateVars(resolveTemplateVars("{{apps.db.slug}}", slugs))).toBe(false)
  })
})

describe("value_from", () => {
  test("rewrites the slugs and keeps the filters", () => {
    expect(rewriteValueFromSlugs(VALUE_FROM_EXAMPLE, slugs)).toBe(
      "postgres://app:{{apps.shop-db.secrets.POSTGRES_PASSWORD | urlencode}}@{{apps.shop-db.slug}}:5432/app",
    )
  })

  test("masks secrets in the preview", () => {
    expect(previewValueFrom(VALUE_FROM_EXAMPLE, slugs)).toBe("postgres://app:••••••••@shop-db:5432/app")
  })

  test("lists the secrets by their original slug", () => {
    expect(valueFromSecrets(VALUE_FROM_EXAMPLE)).toEqual([{ slug: "db", key: "POSTGRES_PASSWORD" }])
  })
})
