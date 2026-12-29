import { describe, it, expect } from "vitest"
import { load } from "js-yaml"
import { parseTemplate } from "../../src/services/templates"

const VALID_TEMPLATE = `
name: "Full-stack starter"
description: "API + Postgres"
apps:
  - name: API
    slug: api
    source_type: git
    git_url: https://github.com/org/api
    git_branch: main
    port: 3000
    env:
      DB_HOST: "{{apps.db.slug}}"
    secrets:
      - DB_PASSWORD
    resources:
      requests:
        cpu: 100m

  - name: Database
    slug: db
    source_type: image
    image_url: postgres
    image_tag: "16"
    port: 5432
`

describe("services/templates — parseTemplate", () => {
  it("parses a valid two-app template", async () => {
    const result = await parseTemplate({ yaml: VALID_TEMPLATE })

    expect(result.name).toBe("Full-stack starter")
    expect(result.description).toBe("API + Postgres")
    expect(result.apps).toHaveLength(2)

    const [api, db] = result.apps
    expect(api.name).toBe("API")
    expect(api.slug).toBe("api")
    expect(api.sourceType).toBe("git")
    expect(api.gitUrl).toBe("https://github.com/org/api")
    expect(api.gitBranch).toBe("main")
    expect(api.port).toBe(3000)
    expect(api.env).toEqual({ DB_HOST: "{{apps.db.slug}}" })
    expect(api.secrets).toEqual([{ name: "DB_PASSWORD" }])
    // resources go into canetteConfig
    expect(api.canetteConfig).toContain("cpu: 100m")

    expect(db.name).toBe("Database")
    expect(db.slug).toBe("db")
    expect(db.sourceType).toBe("image")
    expect(db.imageUrl).toBe("postgres")
    expect(db.imageTag).toBe("16")
    expect(db.canetteConfig).toBeUndefined()
  })

  it("silently ignores unknown top-level fields", async () => {
    const yaml = `
name: test
unknown_future_field: ignored
apps:
  - name: App
    slug: app
    source_type: git
    git_url: https://github.com/org/repo
`
    const result = await parseTemplate({ yaml })
    expect(result.apps).toHaveLength(1)
  })

  it("silently ignores unknown app-level fields via canetteConfig passthrough", async () => {
    const yaml = `
name: test
apps:
  - name: App
    slug: app
    source_type: git
    git_url: https://github.com/org/repo
    some_future_field: value
`
    const result = await parseTemplate({ yaml })
    expect(result.apps[0].canetteConfig).toContain("some_future_field")
  })

  it("passes a per-app security block through to canetteConfig", async () => {
    const yaml = `
name: test
apps:
  - name: App
    slug: app
    source_type: git
    git_url: https://github.com/org/repo
    security:
      hardened: true
      user: 1000
      writable_paths: [/tmp, /app/.next/cache]
`
    const result = await parseTemplate({ yaml })
    const config = load(result.apps[0].canetteConfig ?? "") as Record<string, unknown>
    expect(config.security).toEqual({
      hardened: true,
      user: 1000,
      writable_paths: ["/tmp", "/app/.next/cache"],
    })
  })

  it("parses a cronjob app with a schedule", async () => {
    const yaml = `
name: test
apps:
  - name: Nightly Report
    slug: nightly-report
    source_type: git
    git_url: https://github.com/org/report
    deployment_type: cronjob
    schedule: "0 2 * * *"
`
    const result = await parseTemplate({ yaml })
    expect(result.apps[0].deploymentType).toBe("cronjob")
    expect(result.apps[0].schedule).toBe("0 2 * * *")
  })

  it("defaults source_type to git when omitted", async () => {
    const yaml = `
name: test
apps:
  - name: App
    slug: app
    git_url: https://github.com/org/repo
`
    const result = await parseTemplate({ yaml })
    expect(result.apps[0].sourceType).toBe("git")
  })

  it("rejects missing template name", async () => {
    const yaml = `
apps:
  - name: App
    slug: app
    source_type: git
    git_url: https://github.com/org/repo
`
    await expect(parseTemplate({ yaml })).rejects.toMatchObject({
      code: "INVALID_TEMPLATE",
    })
  })

  it("rejects empty apps array", async () => {
    const yaml = `name: test\napps: []`
    await expect(parseTemplate({ yaml })).rejects.toMatchObject({
      code: "INVALID_TEMPLATE",
    })
  })

  it("rejects app with missing slug", async () => {
    const yaml = `
name: test
apps:
  - name: App
    source_type: git
`
    await expect(parseTemplate({ yaml })).rejects.toMatchObject({
      code: "INVALID_TEMPLATE",
    })
  })

  it("rejects app with invalid slug format", async () => {
    const yaml = `
name: test
apps:
  - name: App
    slug: Bad_Slug!
    source_type: git
`
    await expect(parseTemplate({ yaml })).rejects.toMatchObject({
      code: "INVALID_TEMPLATE",
    })
  })

  it("rejects duplicate slugs within a template", async () => {
    const yaml = `
name: test
apps:
  - name: App 1
    slug: app
    source_type: git
  - name: App 2
    slug: app
    source_type: image
    image_url: nginx
`
    await expect(parseTemplate({ yaml })).rejects.toMatchObject({
      code: "INVALID_TEMPLATE",
    })
  })

  it("rejects invalid YAML", async () => {
    await expect(parseTemplate({ yaml: "{ unclosed" })).rejects.toMatchObject({
      code: "INVALID_YAML",
    })
  })

  it("rejects empty yaml", async () => {
    await expect(parseTemplate({ yaml: "" })).rejects.toMatchObject({
      code: "INVALID_TEMPLATE",
    })
  })

  describe("volumes", () => {
    const withVolumes = (volumes: string, app = "") => `
name: test
apps:
  - name: DB
    slug: db
    source_type: image
    image_url: postgres
${app}
    volumes: ${volumes}
`

    it("parses each type, and keeps volumes out of canetteConfig", async () => {
      const { apps } = await parseTemplate({
        yaml: withVolumes(
          "[{type: pvc, mount_path: /data, config: {size: 5Gi}}, {type: emptyDir, mount_path: /cache}, {type: configmap, mount_path: /etc/app.conf, config: {content: x}}]",
          "    replicas: 1",
        ),
      })
      expect(apps[0].volumes).toEqual([
        { type: "pvc", mountPath: "/data", config: { size: "5Gi" } },
        { type: "emptyDir", mountPath: "/cache", config: {} },
        { type: "configmap", mountPath: "/etc/app.conf", config: { content: "x" } },
      ])
      expect(apps[0].canetteConfig).toBe("replicas: 1\n")
    })

    it.each([
      ["a mapping", "{type: pvc}", "volumes must be an array"],
      ["a non-object entry", "[data]", "volume 1: must be an object"],
      ["a missing type", "[{mount_path: /data}]", "volume 1: 'type' is required"],
      ["an unknown type", "[{type: nfs, mount_path: /data}]", "volume '/data': type must be"],
      ["a missing mount path", "[{type: emptyDir}]", "volume 1: 'mount_path' is required"],
      ["a system directory", "[{type: emptyDir, mount_path: /var/lib/x}]", "volume '/var/lib/x': Directory mounts under /var"],
      ["a pvc without a size", "[{type: pvc, mount_path: /data}]", "volume '/data': size is required"],
      ["an invalid size", "[{type: pvc, mount_path: /data, config: {size: 5gb}}]", "volume '/data': size must be a valid"],
      ["a size that isn't a string", "[{type: pvc, mount_path: /data, config: {size: 5}}]", "config.size must be a string"],
      ["a configmap without content", "[{type: configmap, mount_path: /etc/a.conf}]", "content is required"],
      ["a duplicate path", "[{type: emptyDir, mount_path: /a}, {type: emptyDir, mount_path: /a}]", "another volume is mounted at the same path"],
      ["paths with the same derived name", "[{type: emptyDir, mount_path: /a/b}, {type: emptyDir, mount_path: /a-b}]", "derives the same volume name ('a-b') as '/a/b'"],
    ])("rejects %s", async (_label, volumes, message) => {
      const error = await parseTemplate({ yaml: withVolumes(volumes) }).catch((e: unknown) => e)
      expect(error).toMatchObject({ code: "INVALID_TEMPLATE" })
      expect((error as Error).message).toContain("App 'DB'")
      expect((error as Error).message).toContain(message)
    })

    it("rejects a pvc on an app with more than one replica", async () => {
      const pvc = "[{type: pvc, mount_path: /data, config: {size: 5Gi}}]"
      await expect(parseTemplate({ yaml: withVolumes(pvc, "    replicas: 2") })).rejects.toMatchObject({
        code: "INVALID_TEMPLATE",
        message: "App 'DB': an app with a pvc volume can't have replicas > 1",
      })
    })
  })

  describe("YAML aliases", () => {
    const app = (rest: string) => `name: t\napps:\n  - name: Web\n    slug: web\n${rest}`

    it("allows a few, for settings that apps share", async () => {
      const result = await parseTemplate({
        yaml: app("    env: &shared {LOG_LEVEL: info, SINCE: 2024-01-01}\n  - name: Worker\n    slug: worker\n    env: *shared\n"),
      })
      expect(result.apps[1]!.env).toEqual(result.apps[0]!.env!)
    })

    it("limits them, so a small template can't expand into a huge response", async () => {
      const volumes = Array.from({ length: 21 }, (_, i) => `      - {type: configmap, mount_path: /etc/${i}.conf, config: *c}\n`)
      const yaml = app(`    volumes:\n      - {type: configmap, mount_path: /etc/x.conf, config: &c {content: x}}\n${volumes.join("")}`)
      await expect(parseTemplate({ yaml })).rejects.toMatchObject({
        code: "INVALID_TEMPLATE",
        message: "Template uses more than 20 YAML aliases (*name)",
      })
    })

    it("rejects nested env values and secret descriptions, which aliases could multiply", async () => {
      for (const rest of ["    env: {A: [1, 2]}\n", "    env: {A: {b: c}}\n", "    secrets: [{name: A, description: [x]}]\n"]) {
        await expect(parseTemplate({ yaml: app(rest) })).rejects.toMatchObject({ code: "INVALID_TEMPLATE" })
      }
    })
  })

  describe("value_from", () => {
    const template = (web: string, dbSecrets = "[PW, {name: CHAINED, value_from: '{{apps.db.secrets.PW}}'}]") =>
      `name: t\napps:\n  - name: Web\n    slug: web\n${web}\n  - name: DB\n    slug: db\n    secrets: ${dbSecrets}\n`
    const withValueFrom = (expr: string) => template(`    secrets:\n      - name: URL\n        value_from: ${JSON.stringify(expr)}`)

    it("returns the expression, also when it references a later app", async () => {
      const expr = "pg://app:{{apps.db.secrets.PW | urlencode}}@{{apps.db.slug}}/app"
      const result = await parseTemplate({ yaml: withValueFrom(expr) })
      expect(result.apps[0]!.secrets).toEqual([{ name: "URL", description: undefined, valueFrom: expr }])
      expect(result.apps[0]!.canetteConfig).toBeUndefined()
    })

    it.each([
      ["an unknown app", "{{apps.nope.secrets.PW}}", "no app with slug 'nope'"],
      ["an unknown app's slug", "{{apps.db.secrets.PW}}@{{apps.nope.slug}}", "no app with slug 'nope'"],
      ["a secret the app doesn't list", "{{apps.db.secrets.NOPE}}", "app 'db' has no secret named NOPE"],
      ["a chain", "{{apps.db.secrets.CHAINED}}", "uses value_from itself"],
      ["no secret reference", "pg://{{apps.db.slug}}", "must reference at least one secret"],
      ["a syntax error", "{{apps.db.secrets.PW | base64}}", "is not valid"],
    ])("rejects %s", async (_label, expr, message) => {
      const error = await parseTemplate({ yaml: withValueFrom(expr) }).catch((e: unknown) => e)
      expect(error).toMatchObject({ code: "INVALID_TEMPLATE" })
      expect((error as Error).message).toContain("App 'Web', secret 'URL'")
      expect((error as Error).message).toContain(message)
    })

    it("rejects a value_from that isn't text, and a secret reference in env", async () => {
      await expect(parseTemplate({ yaml: template("    secrets: [{name: URL, value_from: [x]}]") })).rejects.toThrow("value_from must be text")
      await expect(parseTemplate({ yaml: template("    env: {URL: '{{ apps.db.secrets.PW }}'}") })).rejects.toThrow("with value_from instead")
    })
  })
})
