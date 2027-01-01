import { describe, expect, it } from "bun:test"
import { readdirSync, readFileSync } from "node:fs"
import { join } from "node:path"
import { load } from "js-yaml"
import { parseTemplate } from "../../src/services/templates"
import { validateCanetteConfigYaml } from "../../src/services/canette-config"

// The example templates in examples/templates/ are linked from the docs for
// people to paste into the wizard, so they must keep parsing.
// apps/controller/internal/config/examples_test.go checks their security blocks.
const EXAMPLES_DIR = join(import.meta.dir, "../../../../examples/templates")
const files = readdirSync(EXAMPLES_DIR).filter((f) => f.endsWith(".yaml"))

describe("examples/templates", () => {
  it("has examples", () => {
    expect(files.length).toBeGreaterThan(0)
  })

  it("matches the copy of postgres.yaml in the docs", () => {
    const docs = readFileSync(join(import.meta.dir, "../../../docs/content/docs/configuration/templates.mdx"), "utf8")
    const block = [...docs.matchAll(/```yaml\n([\s\S]*?)```/g)]
      .map((m) => m[1]!)
      .find((yaml) => yaml.includes('name: "PostgreSQL (hardened)"'))
    expect(block).toBeDefined()
    expect(load(block!)).toEqual(load(readFileSync(join(EXAMPLES_DIR, "postgres.yaml"), "utf8")))
  })

  for (const file of files) {
    describe(file, () => {
      const yaml = readFileSync(join(EXAMPLES_DIR, file), "utf8")

      it("parses as a template, with a valid canette config per app", async () => {
        const template = await parseTemplate({ yaml })
        for (const app of template.apps) {
          if (app.canetteConfig) expect(() => validateCanetteConfigYaml(app.canetteConfig!)).not.toThrow()
        }
      })

      it("only references apps in the template", async () => {
        const template = await parseTemplate({ yaml })
        const slugs = new Set(template.apps.map((a) => a.slug))
        for (const app of template.apps) {
          for (const value of Object.values(app.env ?? {})) {
            for (const [, ref] of String(value).matchAll(/\{\{apps\.([^.}]+)\.slug\}\}/g)) {
              expect(slugs.has(ref!)).toBe(true)
            }
          }
        }
      })

      it("gives every database a persistent volume at /data", async () => {
        const template = await parseTemplate({ yaml })
        for (const app of template.apps.filter((a) => a.sourceType === "image")) {
          expect(app.volumes).toContainEqual(expect.objectContaining({ type: "pvc", mountPath: "/data" }))
        }
      })

      it("builds connection strings from the database's secret", async () => {
        const template = await parseTemplate({ yaml })
        for (const secret of template.apps.flatMap((a) => a.secrets ?? [])) {
          if (secret.name === "DATABASE_URL") expect(secret.valueFrom).toBeDefined()
        }
      })

      it("runs every app in hardened mode", async () => {
        const template = await parseTemplate({ yaml })
        for (const app of template.apps) {
          const config = load(app.canetteConfig ?? "") as { security?: { hardened?: boolean } } | undefined
          expect(config?.security?.hardened).toBe(true)
        }
      })
    })
  }
})
