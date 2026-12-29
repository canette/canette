"use client"

import { useState, useEffect } from "react"
import { useParams, useRouter } from "next/navigation"
import { ClipboardPaste } from "lucide-react"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Textarea } from "@/components/ui/textarea"
import { Card, CardContent, CardHeader, CardDescription } from "@/components/ui/card"
import { FormError } from "@/components/ui/form-error"
import { AppFormFields, toSlug, isValidEnvKey } from "@/components/app-form-fields"
import type { AppFormValue } from "@/components/app-form-fields"
import { SourceChooser } from "@/components/source-chooser"
import * as api from "@/lib/api"
import {
  buildSlugMap,
  previewValueFrom,
  resolveTemplateVars,
  rewriteValueFromSlugs,
  valueFromSecrets,
} from "@/lib/template"
import { VOLUME_TYPE_LABELS } from "@/lib/volumes"
import type { AppTemplate, GitCredential, Project, TemplateVolume } from "@canette/types"

// ── Types ────────────────────────────────────────────────────────────────────

type CreationStatus = "pending" | "creating" | "done" | "error"

// What already exists for an app, so that retrying after a failure continues
// at the step that failed instead of creating the app again.
type Progress = {
  appId: string | null
  /** Volumes created so far, always the first ones in the list. */
  volumesCreated: number
  /** Env keys written so far, and whether each was written as a secret. */
  savedEnv: Record<string, boolean>
}

const NO_PROGRESS: Progress = { appId: null, volumesCreated: 0, savedEnv: {} }

// ── Helpers ──────────────────────────────────────────────────────────────────

function formValueFromTemplate(app: AppTemplate["apps"][number]): AppFormValue {
  const envRows = [
    ...Object.entries(app.env ?? {}).map(([key, value]) => ({ key, value, isSecret: false })),
    ...(app.secrets ?? []).map((s) => ({ key: s.name, value: "", isSecret: true, description: s.description, valueFrom: s.valueFrom })),
  ]
  return {
    name: app.name,
    slug: app.slug,
    slugState: "idle",
    sourceType: app.sourceType,
    deploymentType: app.deploymentType ?? "web",
    schedule: app.schedule ?? "",
    gitUrl: app.gitUrl ?? "",
    gitBranch: app.gitBranch ?? "main",
    appPath: app.appPath ?? "",
    imageUrl: app.imageUrl ?? "",
    imageTag: app.imageTag ?? "latest",
    port: app.port?.toString() ?? "3000",
    gitCredentialId: app.gitCredentialId ?? "",
    envRows,
    canetteConfig: app.canetteConfig ?? "",
  }
}

function VolumeFields({
  volumes,
  createdCount,
  onSizeChange,
}: {
  volumes: TemplateVolume[]
  createdCount: number
  onSizeChange: (index: number, size: string) => void
}) {
  return (
    <div className="flex flex-col gap-2">
      <Label>Volumes</Label>
      {volumes.map((vol, vi) => (
        <div key={vol.mountPath} className="flex flex-col gap-1.5">
          <div className="flex items-center gap-2">
            <span className="font-mono text-xs flex-1 min-w-0 truncate">{vol.mountPath}</span>
            <Badge variant="outline" className="text-xs py-0 shrink-0">{VOLUME_TYPE_LABELS[vol.type]}</Badge>
            {vol.type !== "configmap" && (
              <Input
                value={vol.config.size ?? ""}
                onChange={(e) => onSizeChange(vi, e.target.value)}
                placeholder={vol.type === "pvc" ? "5Gi" : "No limit"}
                aria-label={`Size of ${vol.mountPath}`}
                disabled={vi < createdCount}
                className="h-8 w-28 shrink-0 font-mono text-xs"
              />
            )}
          </div>
          {vol.type === "configmap" && (
            <Textarea
              value={vol.config.content ?? ""}
              readOnly
              aria-label={`Content of ${vol.mountPath}`}
              className="font-mono text-xs min-h-[80px]"
            />
          )}
        </div>
      ))}
      {volumes.some((v) => v.type === "pvc") && (
        <p className="text-xs text-muted-foreground">
          The size of a persistent volume can&apos;t be changed after it is created.
        </p>
      )}
    </div>
  )
}

// ── Main Component ────────────────────────────────────────────────────────────

export default function FromTemplatePage() {
  const { slug: projectSlug } = useParams<{ slug: string }>()
  const router = useRouter()

  const [project, setProject] = useState<Project | null>(null)
  const [credentials, setCredentials] = useState<GitCredential[]>([])

  // Template load state
  const [loaded, setLoaded] = useState(false)
  const [template, setTemplate] = useState<AppTemplate | null>(null)
  const [originalSlugs, setOriginalSlugs] = useState<string[]>([])
  const [appForms, setAppForms] = useState<AppFormValue[]>([])
  const [appVolumes, setAppVolumes] = useState<TemplateVolume[][]>([])

  // Load form state
  const [yamlText, setYamlText] = useState("")
  const [loadError, setLoadError] = useState("")
  const [loading, setLoading] = useState(false)

  // Creation state
  const [creationStatuses, setCreationStatuses] = useState<CreationStatus[]>([])
  const [creationErrors, setCreationErrors] = useState<string[]>([])
  const [creating, setCreating] = useState(false)
  const [progress, setProgress] = useState<Progress[]>([])

  useEffect(() => {
    api.projects.get(projectSlug).then(setProject).catch(() => {})
    api.projects.listCredentials(projectSlug).then(setCredentials).catch(() => {})
  }, [projectSlug])

  // ── Helpers ─────────────────────────────────────────────────────────────────

  function updateApp(index: number, patch: Partial<AppFormValue>) {
    setAppForms((prev) => prev.map((f, i) => (i === index ? { ...f, ...patch } : f)))
  }

  function updateVolumeSize(index: number, volumeIndex: number, size: string) {
    setAppVolumes((prev) =>
      prev.map((vols, i) =>
        i !== index ? vols : vols.map((v, vi) => (vi === volumeIndex ? { ...v, config: { ...v.config, size } } : v)),
      ),
    )
  }

  function currentSlugMap(): Record<string, string> {
    return buildSlugMap(
      appForms.map((f, i) => ({ originalSlug: originalSlugs[i] ?? f.slug, chosenSlug: f.slug })),
    )
  }

  // ── Load template ────────────────────────────────────────────────────────────

  async function handlePasteFromClipboard() {
    try {
      const text = await navigator.clipboard.readText()
      setYamlText(text)
      setLoadError("")
    } catch {
      // Clipboard access denied — user can paste manually
    }
  }

  async function handleLoad() {
    setLoadError("")
    if (!yamlText.trim()) {
      setLoadError("Paste a template first")
      return
    }
    setLoading(true)
    try {
      const parsed = await api.templates.parse({ yaml: yamlText.trim() })
      setTemplate(parsed)
      setOriginalSlugs(parsed.apps.map((a) => a.slug))
      setAppForms(parsed.apps.map(formValueFromTemplate))
      setAppVolumes(parsed.apps.map((a) => a.volumes ?? []))
      setProgress(parsed.apps.map(() => NO_PROGRESS))
      setCreationStatuses(parsed.apps.map(() => "pending"))
      setCreationErrors(parsed.apps.map(() => ""))
      setLoaded(true)
    } catch (e) {
      setLoadError(e instanceof Error ? e.message : "Failed to load template")
    } finally {
      setLoading(false)
    }
  }

  // ── Per-app name change (mirrors name → slug auto-gen from template slug) ───

  function handleNameChange(index: number, value: string) {
    const form = appForms[index]
    const wasAutoSlug = toSlug(form.name) === form.slug
    updateApp(index, { name: value, ...(wasAutoSlug ? { slug: toSlug(value) } : {}) })
  }

  // ── Secrets built from other secrets ────────────────────────────────────────

  // What keeps a value_from from being built: a source that was emptied,
  // removed, renamed or turned into a plain variable in the wizard.
  function valueFromProblem(valueFrom: string): string | null {
    for (const { slug, key } of valueFromSecrets(valueFrom)) {
      const source = appForms[originalSlugs.indexOf(slug)]
      const appName = source?.name.trim() || slug
      const row = source?.envRows.find((r) => r.key.trim() === key && r.isSecret && r.valueFrom === undefined)
      if (!row) return `Needs a secret named ${key} on ${appName}`
      if (!row.value) return `Fill in ${key} on ${appName} first`
    }
    return null
  }

  // ── Validation ────────────────────────────────────────────────────────────────

  function allAppsValid(): boolean {
    if (appVolumes.some((vols) => vols.some((v) => v.type === "pvc" && !v.config.size?.trim()))) return false
    return appForms.every((form) => {
      if (!form.name.trim()) return false
      if (form.slugState !== "available") return false
      if (form.sourceType === "git" && !form.gitUrl.trim()) return false
      if (form.sourceType === "image" && !form.imageUrl.trim()) return false
      if (form.deploymentType === "cronjob" && !form.schedule.trim()) return false
      if (form.deploymentType !== "cronjob") {
        const port = parseInt(form.port, 10)
        if (isNaN(port) || port < 1 || port > 65535) return false
      }
      if (form.envRows.some((r) => r.key.trim() && !isValidEnvKey(r.key.trim()))) return false
      if (form.envRows.some((r) => r.valueFrom !== undefined && valueFromProblem(r.valueFrom))) return false
      return true
    })
  }

  // ── Create all apps ───────────────────────────────────────────────────────────

  async function handleCreate() {
    if (!project) return
    setCreating(true)

    const slugMap = buildSlugMap(
      appForms.map((f, i) => ({ originalSlug: originalSlugs[i] ?? f.slug, chosenSlug: f.slug })),
    )

    const latest = appForms.map((_, i) => progress[i] ?? NO_PROGRESS)
    const record = (i: number, patch: Partial<Progress>) => {
      const next = { ...latest[i], ...patch }
      latest[i] = next
      setProgress((prev) => prev.map((p, idx) => (idx === i ? next : p)))
    }
    const setStatus = (i: number, status: CreationStatus) =>
      setCreationStatuses((prev) => prev.map((s, idx) => (idx === i ? status : s)))

    // Runs one app's step. Returns false when it failed, which stops the
    // creation: the user can fix the problem and retry.
    const attempt = async (i: number, step: () => Promise<CreationStatus>): Promise<boolean> => {
      setStatus(i, "creating")
      setCreationErrors((prev) => prev.map((s, idx) => (idx === i ? "" : s)))
      try {
        setStatus(i, await step())
        return true
      } catch (e) {
        const msg = e instanceof Error ? e.message : "Failed to create app"
        setStatus(i, "error")
        setCreationErrors((prev) => prev.map((s, idx) => (idx === i ? msg : s)))
        setCreating(false)
        return false
      }
    }

    const open = appForms.map((_, i) => i).filter((i) => creationStatuses[i] !== "done")
    const composed = (i: number) =>
      appForms[i].envRows.flatMap((r) =>
        r.valueFrom !== undefined && r.key.trim() ? [{ key: r.key.trim(), valueFrom: r.valueFrom }] : [],
      )

    // First every app with the values that were entered.
    for (const i of open) {
      const form = appForms[i]
      const ok = await attempt(i, async () => {
        const port = parseInt(form.port, 10)
        const appBody =
          form.sourceType === "git"
            ? {
                name: form.name.trim(),
                slug: form.slug,
                sourceType: "git" as const,
                deploymentType: form.deploymentType,
                schedule: form.deploymentType === "cronjob" ? form.schedule.trim() : undefined,
                gitUrl: form.gitUrl.trim(),
                gitBranch: form.gitBranch.trim() || "main",
                appPath: form.appPath.trim() || undefined,
                gitCredentialId: form.gitCredentialId || undefined,
                port: form.deploymentType !== "cronjob" ? port : undefined,
                canetteConfig: form.canetteConfig.trim() || undefined,
              }
            : {
                name: form.name.trim(),
                slug: form.slug,
                sourceType: "image" as const,
                deploymentType: form.deploymentType,
                schedule: form.deploymentType === "cronjob" ? form.schedule.trim() : undefined,
                imageUrl: form.imageUrl.trim(),
                imageTag: form.imageTag.trim() || "latest",
                port: form.deploymentType !== "cronjob" ? port : undefined,
                canetteConfig: form.canetteConfig.trim() || undefined,
              }

        const appId = latest[i].appId ?? (await api.apps.create(project.id, appBody)).id
        record(i, { appId })

        // Before anything can deploy the app: a database that first starts
        // without its volume loses its data on the next restart.
        const volumes = appVolumes[i] ?? []
        for (let vi = latest[i].volumesCreated; vi < volumes.length; vi++) {
          const { type, mountPath, config } = volumes[vi]
          await api.volumes.create(appId, { type, mountPath, config })
          record(i, { volumesCreated: vi + 1 })
        }

        const envRows = form.envRows.map((r) => ({ ...r, key: r.key.trim() })).filter((r) => r.key)

        // Rows written by a failed attempt, and since removed or switched
        // between variable and secret.
        for (const [key, wasSecret] of Object.entries(latest[i].savedEnv)) {
          if (envRows.some((r) => r.key === key && r.isSecret === wasSecret)) continue
          if (wasSecret) await api.env.deleteSecret(appId, key)
          else await api.env.deleteVar(appId, key)
          record(i, { savedEnv: Object.fromEntries(Object.entries(latest[i].savedEnv).filter(([k]) => k !== key)) })
        }

        for (const { key, value, isSecret, valueFrom } of envRows) {
          if (valueFrom !== undefined) continue
          if (isSecret) {
            await api.env.putSecret(appId, key, value)
          } else {
            await api.env.putVar(appId, key, resolveTemplateVars(value, slugMap))
          }
          record(i, { savedEnv: { ...latest[i].savedEnv, [key]: isSecret } })
        }
        return composed(i).length > 0 ? "pending" : "done"
      })
      if (!ok) return
    }

    // Then the secrets built from those, so the order of the apps in the
    // template doesn't matter.
    for (const i of open.filter((idx) => composed(idx).length > 0)) {
      const ok = await attempt(i, async () => {
        for (const { key, valueFrom } of composed(i)) {
          await api.env.composeSecret(latest[i].appId!, key, rewriteValueFromSlugs(valueFrom, slugMap))
          record(i, { savedEnv: { ...latest[i].savedEnv, [key]: true } })
        }
        return "done"
      })
      if (!ok) return
    }

    setCreating(false)
    router.push(`/dashboard/projects/${projectSlug}`)
  }

  // ── Render: Load template ─────────────────────────────────────────────────────

  if (!loaded) {
    return (
      <div className="max-w-3xl flex flex-col gap-6">
        <h1 className="text-xl font-semibold">From template</h1>
        <SourceChooser
          value="template"
          hrefs={{
            git: `/dashboard/projects/${projectSlug}/apps/new`,
            image: `/dashboard/projects/${projectSlug}/apps/new?source=image`,
          }}
        />
        <Card>
          <CardHeader>
            <CardDescription>
              Load a <code className="text-xs">canette-template.yaml</code> file to create one or more apps at once.
            </CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col gap-5">
            <div className="flex flex-col gap-2">
              <div className="flex items-center justify-between">
                <Label>Template YAML</Label>
                <button
                  type="button"
                  onClick={handlePasteFromClipboard}
                  className="flex items-center gap-1.5 text-xs text-muted-foreground hover:text-foreground transition-colors"
                >
                  <ClipboardPaste className="size-3.5" />
                  Paste from clipboard
                </button>
              </div>
              <Textarea
                placeholder={`name: "Full-stack starter"\napps:\n  - name: API\n    slug: api\n    source_type: git\n    git_url: https://github.com/org/repo\n    port: 3000`}
                value={yamlText}
                onChange={(e) => setYamlText(e.target.value)}
                className="font-mono text-xs min-h-[280px]"
              />
            </div>

            {loadError && <FormError message={loadError} />}

            <div className="flex justify-end gap-3">
              <Button variant="ghost" asChild>
                <a href={`/dashboard/projects/${projectSlug}`}>Cancel</a>
              </Button>
              <Button onClick={handleLoad} disabled={loading}>
                {loading ? "Loading…" : "Load template"}
              </Button>
            </div>
          </CardContent>
        </Card>
      </div>
    )
  }

  // ── Render: App configuration ─────────────────────────────────────────────────

  const slugMap = currentSlugMap()
  const allDone = creationStatuses.every((s) => s === "done")
  const anyCreated = progress.some((p) => p.appId !== null)
  const remaining = creationStatuses.filter((s) => s !== "done").length

  return (
    <div>
      <h1 className="text-xl font-semibold mb-1">Configure apps</h1>
      {template && (
        <p className="text-sm text-muted-foreground mb-6">
          {template.name}{template.description ? ` — ${template.description}` : ""}
          {" · "}{appForms.length} app{appForms.length !== 1 ? "s" : ""}
        </p>
      )}

      <div className="flex flex-col gap-6">
        {appForms.map((form, i) => {
          const status = creationStatuses[i]
          return (
            <Card key={i}>
              <CardHeader className="pb-2">
                <div className="flex items-center justify-between gap-3">
                  <div className="min-w-0">
                    <p className="text-sm font-medium">
                      App {i + 1}{form.name ? `: ${form.name}` : ""}
                    </p>

                  </div>
                  <div className="shrink-0 text-sm">
                    {status === "creating" && (
                      <span className="text-muted-foreground animate-pulse">Creating…</span>
                    )}
                    {status === "done" && <span className="text-success-text">Created</span>}
                    {status === "error" && <span className="text-destructive">Failed</span>}
                  </div>
                </div>
              </CardHeader>
              <CardContent className="flex flex-col gap-4 pt-2">
                {project && (
                  <AppFormFields
                    value={form}
                    onChange={(patch) => {
                      // Keep name → slug in sync if slug was auto-generated from the original template slug
                      if (patch.name !== undefined && patch.slug === undefined) {
                        handleNameChange(i, patch.name)
                        return
                      }
                      updateApp(i, patch)
                    }}
                    projectId={project.id}
                    projectSlug={project.slug}
                    credentials={credentials}
                    teamId={project.teamId}
                    slugMap={slugMap}
                    autoFocus={i === 0}
                    created={progress[i]?.appId != null}
                    done={status === "done"}
                    describeValueFrom={(valueFrom) => ({
                      preview: previewValueFrom(valueFrom, slugMap),
                      problem: valueFromProblem(valueFrom),
                    })}
                  />
                )}
                {(appVolumes[i]?.length ?? 0) > 0 && (
                  <VolumeFields
                    volumes={appVolumes[i]}
                    createdCount={progress[i]?.volumesCreated ?? 0}
                    onSizeChange={(vi, size) => updateVolumeSize(i, vi, size)}
                  />
                )}
                {creationErrors[i] && <FormError message={creationErrors[i]} />}
              </CardContent>
            </Card>
          )
        })}

        {!allDone && (
          <Card>
            <CardContent className="flex justify-end gap-3 py-4">
              <Button variant="ghost" onClick={() => setLoaded(false)} disabled={creating || anyCreated}>
                Back
              </Button>
              <Button onClick={handleCreate} disabled={creating || !allAppsValid()}>
                {creating
                  ? "Creating…"
                  : anyCreated
                    ? "Retry"
                    : `Create ${remaining} app${remaining !== 1 ? "s" : ""}`}
              </Button>
            </CardContent>
          </Card>
        )}
      </div>
    </div>
  )
}
