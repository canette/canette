import { load, dump } from "js-yaml"
import { ServiceError } from "./errors"
import { validateVolumeInput } from "./volumes"
import { getReplicasFromCanetteConfig } from "./canette-config"
import { parseSecretRefs } from "./secret-refs"
import type { AppDeploymentType, AppTemplate, AppSourceType, TemplateApp, TemplateVolume, VolumeType } from "@canette/types"

const MAX_TEMPLATE_SIZE = 50 * 1024

// Each YAML alias (*name) repeats its anchor's whole content in the response,
// so without a limit a small template can expand to hundreds of megabytes.
// Nested aliases multiply, so values that are returned as they are must also
// be scalars (env values, secret descriptions).
const MAX_TEMPLATE_ALIASES = 20

// Fields consumed directly into the App row or as separate API calls.
// Everything else is serialised back to YAML and stored as canetteConfig.
// The template JSON Schema (tools/canette-schema/template.go) must describe
// each of these; tests/schema/schema.test.ts checks it.
export const APP_ROW_FIELDS = new Set([
  "name", "slug", "source_type", "deployment_type", "git_url", "git_branch",
  "git_credential_id", "app_path", "image_url", "image_tag",
  "port", "schedule", "env", "secrets", "volumes",
])

function isMapping(v: unknown): v is Record<string, unknown> {
  return typeof v === "object" && v !== null && !Array.isArray(v)
}

// Runs the same checks as creating the volume does, so a problem shows up when
// the template is parsed and not halfway through creating the apps.
function parseTemplateVolumes(raw: unknown, appName: string, appSlug: string): TemplateVolume[] {
  if (!Array.isArray(raw)) {
    throw new ServiceError(`App '${appName}': volumes must be an array`, "INVALID_TEMPLATE", 400)
  }
  const pathByName = new Map<string, string>()
  return raw.map((v: unknown, i) => {
    const fail = (message: string, label = `volume ${i + 1}`) =>
      new ServiceError(`App '${appName}', ${label}: ${message}`, "INVALID_TEMPLATE", 400)

    if (!isMapping(v)) throw fail("must be an object with 'type' and 'mount_path'")
    if (typeof v.type !== "string") throw fail("'type' is required: pvc, emptyDir or configmap")
    const mountPath = v.mount_path
    if (typeof mountPath !== "string" || !mountPath) throw fail("'mount_path' is required")
    const label = `volume '${mountPath}'`

    const rawConfig = v.config ?? {}
    if (!isMapping(rawConfig)) throw fail("config must be a key-value map", label)
    const size = rawConfig.size ?? undefined
    if (size !== undefined && typeof size !== "string") throw fail("config.size must be a string, e.g. 5Gi", label)
    const content = rawConfig.content ?? undefined
    if (content !== undefined && typeof content !== "string") throw fail("config.content must be a string", label)

    const type = v.type as VolumeType
    let checked: ReturnType<typeof validateVolumeInput>
    try {
      checked = validateVolumeInput({ type, mountPath, config: { size, content } }, appSlug)
    } catch (e) {
      if (e instanceof ServiceError) throw fail(e.message, label)
      throw e
    }

    // The same path always derives the same name, so this covers both of the
    // table's unique constraints.
    const other = pathByName.get(checked.name)
    if (other !== undefined) {
      throw fail(
        other === mountPath
          ? "another volume is mounted at the same path"
          : `derives the same volume name ('${checked.name}') as '${other}'. Choose a more distinct path`,
        label,
      )
    }
    pathByName.set(checked.name, mountPath)
    return { type, mountPath, config: checked.config }
  })
}

function parseTemplateApp(raw: Record<string, unknown>, index: number): TemplateApp {
  const name = raw.name
  const slug = raw.slug

  if (typeof name !== "string" || !name.trim()) {
    throw new ServiceError(`App ${index + 1}: 'name' is required`, "INVALID_TEMPLATE", 400)
  }
  if (typeof slug !== "string" || !slug.trim()) {
    throw new ServiceError(`App '${name}': 'slug' is required`, "INVALID_TEMPLATE", 400)
  }
  if (!/^[a-z0-9][a-z0-9-]{0,62}$/.test(slug) || slug.endsWith("-")) {
    throw new ServiceError(
      `App '${name}': slug '${slug}' is invalid — use lowercase alphanumeric and hyphens`,
      "INVALID_TEMPLATE",
      400,
    )
  }

  const sourceType = raw.source_type
  if (sourceType !== undefined && sourceType !== "git" && sourceType !== "image") {
    throw new ServiceError(`App '${name}': source_type must be 'git' or 'image'`, "INVALID_TEMPLATE", 400)
  }

  const deploymentType = raw.deployment_type
  if (deploymentType !== undefined && deploymentType !== "web" && deploymentType !== "private" && deploymentType !== "cronjob") {
    throw new ServiceError(`App '${name}': deployment_type must be 'web', 'private', or 'cronjob'`, "INVALID_TEMPLATE", 400)
  }

  const env = raw.env
  if (env !== undefined && (typeof env !== "object" || Array.isArray(env) || env === null)) {
    throw new ServiceError(`App '${name}': env must be a key-value map`, "INVALID_TEMPLATE", 400)
  }
  for (const [key, value] of Object.entries(env ?? {})) {
    if (typeof value === "object" && value !== null) {
      throw new ServiceError(`App '${name}': env value '${key}' must be a single value, not a list or map`, "INVALID_TEMPLATE", 400)
    }
    if (/\{\{\s*apps\.[^.}]*\.secrets\b/.test(String(value))) {
      throw new ServiceError(
        `App '${name}': env value '${key}' references a secret, but env is stored in plaintext. List ${key} under secrets with value_from instead`,
        "INVALID_TEMPLATE",
        400,
      )
    }
  }

  const secrets = raw.secrets
  if (secrets !== undefined) {
    if (!Array.isArray(secrets)) {
      throw new ServiceError(`App '${name}': secrets must be an array`, "INVALID_TEMPLATE", 400)
    }
    for (const s of secrets) {
      if (typeof s !== "string" && (typeof s !== "object" || s === null || typeof (s as Record<string, unknown>).name !== "string")) {
        throw new ServiceError(
          `App '${name}': each secret must be a string or an object with a 'name' field`,
          "INVALID_TEMPLATE",
          400,
        )
      }
      const description = typeof s === "string" ? undefined : (s as Record<string, unknown>).description
      if (typeof description === "object" && description !== null) {
        throw new ServiceError(`App '${name}': a secret's description must be text`, "INVALID_TEMPLATE", 400)
      }
      const valueFrom = typeof s === "string" ? undefined : ((s as Record<string, unknown>).value_from ?? undefined)
      if (valueFrom !== undefined && typeof valueFrom !== "string") {
        throw new ServiceError(`App '${name}': a secret's value_from must be text`, "INVALID_TEMPLATE", 400)
      }
    }
  }

  // Any unrecognised fields → serialised as canetteConfig YAML
  const canetteFields: Record<string, unknown> = {}
  for (const [key, val] of Object.entries(raw)) {
    if (!APP_ROW_FIELDS.has(key)) canetteFields[key] = val
  }
  const canetteConfig =
    Object.keys(canetteFields).length > 0 ? dump(canetteFields) : undefined

  const volumes = raw.volumes == null ? undefined : parseTemplateVolumes(raw.volumes, name, slug)
  if (volumes?.some((v) => v.type === "pvc") && getReplicasFromCanetteConfig(canetteConfig) > 1) {
    throw new ServiceError(
      `App '${name}': an app with a pvc volume can't have replicas > 1`,
      "INVALID_TEMPLATE",
      400,
    )
  }

  return {
    name: (name as string).trim(),
    slug: (slug as string).trim(),
    sourceType: ((sourceType as string | undefined) ?? "git") as AppSourceType,
    deploymentType: deploymentType as AppDeploymentType | undefined,
    gitUrl: typeof raw.git_url === "string" ? raw.git_url : undefined,
    gitBranch: typeof raw.git_branch === "string" ? raw.git_branch : undefined,
    gitCredentialId: typeof raw.git_credential_id === "string" ? raw.git_credential_id : undefined,
    appPath: typeof raw.app_path === "string" ? raw.app_path : undefined,
    imageUrl: typeof raw.image_url === "string" ? raw.image_url : undefined,
    imageTag: typeof raw.image_tag === "string" ? raw.image_tag : undefined,
    port: typeof raw.port === "number" ? raw.port : undefined,
    schedule: typeof raw.schedule === "string" ? raw.schedule : undefined,
    env: env as Record<string, string> | undefined,
    secrets: secrets
      ? (secrets as Array<string | { name: string; description?: string; value_from?: string | null }>).map((s) =>
          typeof s === "string"
            ? { name: s }
            : { name: s.name, description: s.description, valueFrom: s.value_from ?? undefined },
        )
      : undefined,
    volumes,
    canetteConfig,
  }
}

// Every value_from must be resolvable once the apps in the template exist, so
// a mistake shows up here and not after they have been created.
function checkValueFrom(apps: TemplateApp[]): void {
  const bySlug = new Map(apps.map((a) => [a.slug, a]))
  for (const app of apps) {
    for (const secret of app.secrets ?? []) {
      if (secret.valueFrom === undefined) continue
      const fail = (message: string) =>
        new ServiceError(`App '${app.name}', secret '${secret.name}': ${message}`, "INVALID_TEMPLATE", 400)

      let refs: ReturnType<typeof parseSecretRefs>
      try {
        refs = parseSecretRefs(secret.valueFrom)
      } catch (e) {
        if (e instanceof ServiceError) throw fail(e.message)
        throw e
      }
      for (const ref of refs) {
        if (typeof ref === "string") continue
        const source = bySlug.get(ref.app)
        if (!source) throw fail(`there is no app with slug '${ref.app}' in this template`)
        if (ref.secret === null) continue
        const sourceSecret = source.secrets?.find((s) => s.name === ref.secret)
        if (!sourceSecret) throw fail(`app '${ref.app}' has no secret named ${ref.secret} in this template`)
        if (sourceSecret.valueFrom !== undefined) {
          throw fail(`${ref.secret} on app '${ref.app}' uses value_from itself. Reference the original secret instead`)
        }
      }
    }
  }
}

export async function parseTemplate(input: { yaml: string }): Promise<AppTemplate> {
  if (input.yaml.length > MAX_TEMPLATE_SIZE) {
    throw new ServiceError("Template exceeds the 50 KB limit", "TOO_LARGE", 400)
  }
  const yamlContent = input.yaml

  if (!yamlContent.trim()) {
    throw new ServiceError("Template must be a YAML object at the top level", "INVALID_TEMPLATE", 400)
  }

  let doc: unknown
  try {
    doc = load(yamlContent, { maxAliases: MAX_TEMPLATE_ALIASES })
  } catch (e) {
    if (e instanceof Error && e.message.includes("maxAliases")) {
      throw new ServiceError(`Template uses more than ${MAX_TEMPLATE_ALIASES} YAML aliases (*name)`, "INVALID_TEMPLATE", 400)
    }
    throw new ServiceError("Invalid YAML: could not parse template", "INVALID_YAML", 400)
  }

  if (typeof doc !== "object" || doc === null || Array.isArray(doc)) {
    throw new ServiceError("Template must be a YAML object at the top level", "INVALID_TEMPLATE", 400)
  }

  const root = doc as Record<string, unknown>

  if (typeof root.name !== "string" || !root.name.trim()) {
    throw new ServiceError("Template 'name' is required", "INVALID_TEMPLATE", 400)
  }

  if (!Array.isArray(root.apps) || root.apps.length === 0) {
    throw new ServiceError("Template must have an 'apps' array with at least one entry", "INVALID_TEMPLATE", 400)
  }

  const apps = root.apps.map((app, i) => {
    if (typeof app !== "object" || app === null || Array.isArray(app)) {
      throw new ServiceError(`App ${i + 1}: must be a YAML object`, "INVALID_TEMPLATE", 400)
    }
    return parseTemplateApp(app as Record<string, unknown>, i)
  })

  const slugsSeen = new Set<string>()
  for (const app of apps) {
    if (slugsSeen.has(app.slug)) {
      throw new ServiceError(`Duplicate slug '${app.slug}' in template`, "INVALID_TEMPLATE", 400)
    }
    slugsSeen.add(app.slug)
  }
  checkValueFrom(apps)

  return {
    name: root.name.trim(),
    description: typeof root.description === "string" ? root.description.trim() : undefined,
    apps,
  }
}
