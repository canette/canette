"use client"

import { useState, useEffect, useRef } from "react"
import { Globe, Lock, Clock, type LucideIcon } from "lucide-react"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { SegmentedControl } from "@/components/ui/segmented-control"
import { Button } from "@/components/ui/button"
import { Textarea } from "@/components/ui/textarea"
import { Collapsible, CollapsibleTrigger, CollapsibleContent } from "@/components/ui/collapsible"
import { HelpTooltip } from "@/components/ui/tooltip"
import { CredentialSelect } from "@/components/credential-select"
import { EnvValueField } from "@/components/env-value-field"
import { cn } from "@/lib/utils"
import { resolveTemplateVars, hasTemplateVars } from "@/lib/template"
import { useDomain } from "@/lib/domain-context"
import { computeAppUrl } from "@/lib/deployment-format"
import type { GitCredential } from "@canette/types"

// ── Types ────────────────────────────────────────────────────────────────────

export type SlugState = "idle" | "checking" | "available" | "taken" | "invalid"

export type AppFormValue = {
  name: string
  slug: string
  slugState: SlugState
  sourceType: "git" | "image"
  deploymentType: "web" | "private" | "cronjob"
  schedule: string
  gitUrl: string
  gitBranch: string
  appPath: string
  imageUrl: string
  imageTag: string
  port: string
  gitCredentialId: string
  // valueFrom (templates only) makes the row a secret built from other secrets.
  envRows: Array<{ key: string; value: string; isSecret: boolean; description?: string; valueFrom?: string }>
  canetteConfig: string
}

export function defaultAppFormValue(): AppFormValue {
  return {
    name: "",
    slug: "",
    slugState: "idle",
    sourceType: "git",
    deploymentType: "web",
    schedule: "",
    gitUrl: "",
    gitBranch: "main",
    appPath: "",
    imageUrl: "",
    imageTag: "latest",
    port: "3000",
    gitCredentialId: "",
    envRows: [],
    canetteConfig: "",
  }
}

export function toSlug(name: string): string {
  return name.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "").slice(0, 63)
}

export function isValidEnvKey(key: string): boolean {
  return /^[A-Z_][A-Z0-9_]*$/.test(key)
}

// ── Deployment type field ───────────────────────────────────────────────────
// Shared by the create form and app settings so the explanation text only
// needs to be updated in one place.

export type DeploymentType = "web" | "private" | "cronjob"

const DEPLOYMENT_TYPE_NOTES: Partial<Record<DeploymentType, { icon: LucideIcon; text: string }>> = {
  web: {
    icon: Globe,
    text: "Gets a public URL, reachable from the internet.",
  },
  private: {
    icon: Lock,
    text: "Reachable only inside the cluster — good for databases, internal APIs, or other services only used by your other apps.",
  },
  cronjob: {
    icon: Clock,
    text: "Runs as a Kubernetes CronJob on the given schedule, then exits. For batch jobs, not long-running services.",
  },
}

export function DeploymentTypeField({
  value,
  onChange,
  options,
  lockedNotice,
}: {
  value: DeploymentType
  onChange: (v: DeploymentType) => void
  options: Array<{ value: DeploymentType; label: string; disabled?: boolean }>
  /** Overrides the default explanation, e.g. "cannot be changed after creation". */
  lockedNotice?: React.ReactNode
}) {
  const note = DEPLOYMENT_TYPE_NOTES[value]
  return (
    <div className="flex flex-col gap-1.5">
      <Label>Type</Label>
      <SegmentedControl options={options} value={value} onChange={onChange} />
      {lockedNotice ? (
        <p className="text-xs text-muted-foreground">{lockedNotice}</p>
      ) : note ? (
        <p className="text-xs text-muted-foreground flex items-start gap-1.5">
          <note.icon className="size-3.5 shrink-0 mt-0.5" aria-hidden="true" />
          <span>{note.text}</span>
        </p>
      ) : null}
    </div>
  )
}

function parseGitUrlHelper(raw: string): { gitUrl: string; branch: string; appPath: string } | null {
  const gh = raw.match(/^(https:\/\/github\.com\/[^/]+\/[^/]+)\/tree\/([^/]+)(\/.*)?$/)
  if (gh) return { gitUrl: gh[1], branch: gh[2], appPath: gh[3] ?? "" }
  const gl = raw.match(/^(https:\/\/gitlab\.com\/[^/]+\/[^/]+)\/-\/tree\/([^/]+)(\/.*)?$/)
  if (gl) return { gitUrl: gl[1], branch: gl[2], appPath: gl[3] ?? "" }
  return null
}

// ── Props ────────────────────────────────────────────────────────────────────

type AppFormFieldsProps = {
  value: AppFormValue
  onChange: (patch: Partial<AppFormValue>) => void
  projectId: string
  projectSlug: string
  credentials: GitCredential[]
  teamId?: string
  // Template-only: slugMap for {{apps.X.slug}} resolution display in env values
  slugMap?: Record<string, string>
  // Enables parseGitUrl: detects branch/path from GitHub/GitLab browse URLs
  parseGitUrl?: boolean
  // When true, name changes auto-update slug (until user manually edits slug)
  autoSlug?: boolean
  autoFocus?: boolean
  // When true, hides the in-form Source toggle — for pages where a page-level
  // chooser (e.g. SourceChooser) already owns that decision.
  hideSourceToggle?: boolean
  // Template-only: the app already exists, so only its env can still change
  // (the wizard writes env after creating the app, and may have to retry it).
  created?: boolean
  // Template-only: everything about the app has been written, env included.
  done?: boolean
  // Template-only: how to show a row with valueFrom, and what keeps it from
  // being built, if anything.
  describeValueFrom?: (valueFrom: string) => { preview: string; problem: string | null }
}

// ── Component ────────────────────────────────────────────────────────────────

export function AppFormFields({
  value,
  onChange,
  projectId,
  projectSlug,
  credentials,
  teamId,
  slugMap,
  parseGitUrl = false,
  autoSlug = false,
  autoFocus = false,
  hideSourceToggle = false,
  created = false,
  done = false,
  describeValueFrom,
}: AppFormFieldsProps) {
  const domain = useDomain()
  const slugEdited = useRef(false)
  const [urlParsed, setUrlParsed] = useState(false)
  const [envOpen, setEnvOpen] = useState(() => value.envRows.length > 0)
  const [multilineRows, setMultilineRows] = useState<Record<number, boolean>>({})
  const [advancedOpen, setAdvancedOpen] = useState(() => !!value.canetteConfig)
  const checkTimer = useRef<ReturnType<typeof setTimeout> | null>(null)

  useEffect(() => {
    if (checkTimer.current) clearTimeout(checkTimer.current)
    const slug = value.slug

    if (!slug) {
      onChange({ slugState: "idle" })
      return
    }

    const valid = /^[a-z0-9][a-z0-9-]{0,62}$/.test(slug) && !slug.endsWith("-")
    if (!valid) {
      onChange({ slugState: "invalid" })
      return
    }

    onChange({ slugState: "checking" })
    checkTimer.current = setTimeout(async () => {
      try {
        const res = await fetch(
          `/api/v1/projects/${projectId}/apps/slug-available?slug=${encodeURIComponent(slug)}`,
          { credentials: "include" },
        )
        const data = await res.json()
        onChange({ slugState: data.available ? "available" : "taken" })
      } catch {
        onChange({ slugState: "idle" })
      }
    }, 400)

    return () => { if (checkTimer.current) clearTimeout(checkTimer.current) }
  }, [value.slug, projectId]) // oxlint-disable-line react-hooks/exhaustive-deps

  function handleNameChange(v: string) {
    if (autoSlug && !slugEdited.current) {
      onChange({ name: v, slug: toSlug(v) })
    } else {
      onChange({ name: v })
    }
  }

  function handleSlugChange(v: string) {
    slugEdited.current = true
    onChange({ slug: v })
  }

  function handleGitUrlChange(raw: string) {
    if (parseGitUrl) {
      const parsed = parseGitUrlHelper(raw)
      if (parsed) {
        onChange({ gitUrl: parsed.gitUrl, gitBranch: parsed.branch, appPath: parsed.appPath })
        setUrlParsed(true)
        return
      }
      setUrlParsed(false)
    }
    onChange({ gitUrl: raw })
  }

  const slugHint = {
    idle: null,
    checking: <span className="text-muted-foreground">Checking…</span>,
    available: <span className="text-success-text">Available</span>,
    taken: <span className="text-destructive">Already taken in this project</span>,
    invalid: <span className="text-destructive">Lowercase letters, numbers and hyphens only; cannot start or end with a hyphen</span>,
  }[value.slugState]

  return (
    <div className="flex flex-col gap-5">
      <fieldset disabled={created} className="contents">

      {/* Name */}
      <div className="flex flex-col gap-1.5">
        <Label htmlFor="appName">Name</Label>
        <Input
          id="appName"
          placeholder="My App"
          value={value.name}
          onChange={(e) => handleNameChange(e.target.value)}
          autoFocus={autoFocus}
          required
        />
      </div>

      {/* Slug */}
      <div className="flex flex-col gap-1.5">
        <Label htmlFor="appSlug">
          Slug
          <span className="ml-2 text-xs text-muted-foreground font-normal">(used as container name)</span>
        </Label>
        <Input
          id="appSlug"
          placeholder="my-app"
          value={value.slug}
          onChange={(e) => handleSlugChange(e.target.value)}
          className={cn(
            value.slugState === "taken" || value.slugState === "invalid" ? "border-destructive" : "",
            value.slugState === "available" ? "border-success" : "",
          )}
        />
        <p className="text-xs min-h-[1rem]">{slugHint}</p>
        {value.slug && domain && value.deploymentType === "web" && (
          <p className="text-xs text-muted-foreground pl-1">
            URL: <code className="font-mono">{computeAppUrl(value.slug, projectSlug, domain).replace(/^https?:\/\//, "")}</code>
          </p>
        )}
      </div>

      {/* Source type toggle */}
      {!hideSourceToggle && (
        <div className="flex flex-col gap-1.5">
          <Label>Source</Label>
          <SegmentedControl
            options={[{ value: "git", label: "Git" }, { value: "image", label: "Docker Image" }]}
            value={value.sourceType}
            onChange={(sourceType) => onChange({ sourceType })}
          />
        </div>
      )}

      {/* Deployment type toggle */}
      <DeploymentTypeField
        value={value.deploymentType}
        onChange={(deploymentType) => onChange({ deploymentType })}
        options={[
          { value: "web", label: "Public" },
          { value: "private", label: "Private" },
          { value: "cronjob", label: "Scheduled" },
        ]}
      />

      {/* Cron schedule (only for scheduled type) */}
      {value.deploymentType === "cronjob" && (
        <div className="flex flex-col gap-1.5">
          <Label htmlFor="schedule" className="flex items-center gap-1">
            Schedule
            <HelpTooltip>
              <p className="mb-1.5">Standard cron expression with five fields: minute, hour, day-of-month, month, day-of-week.</p>
              <p className="mb-1 font-medium">Examples:</p>
              <ul className="space-y-0.5 text-muted-foreground font-mono text-xs">
                <li>0 2 * * * — daily at 02:00</li>
                <li>*/15 * * * * — every 15 minutes</li>
                <li>0 9 * * 1 — every Monday at 09:00</li>
                <li>@daily — shorthand for 0 0 * * *</li>
                <li>@hourly — shorthand for 0 * * * *</li>
              </ul>
            </HelpTooltip>
          </Label>
          <Input
            id="schedule"
            placeholder="0 2 * * *"
            value={value.schedule}
            onChange={(e) => onChange({ schedule: e.target.value })}
            className="font-mono w-48"
            required
          />
        </div>
      )}

      {/* Git fields */}
      {value.sourceType === "git" ? (
        <>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="gitUrl">Git URL</Label>
            <Input
              id="gitUrl"
              placeholder="https://github.com/org/repo"
              value={value.gitUrl}
              onChange={(e) => handleGitUrlChange(e.target.value)}
              required
            />
            {urlParsed && (
              <p className="text-xs text-muted-foreground">Branch and app path were detected from the URL.</p>
            )}
          </div>

          <div className="grid grid-cols-2 gap-4">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="gitBranch">Branch</Label>
              <Input
                id="gitBranch"
                placeholder="main"
                value={value.gitBranch}
                onChange={(e) => onChange({ gitBranch: e.target.value })}
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="appPath">
                App path
                <span className="ml-2 text-xs text-muted-foreground font-normal">optional</span>
              </Label>
              <Input
                id="appPath"
                placeholder="/"
                value={value.appPath}
                onChange={(e) => onChange({ appPath: e.target.value })}
              />
            </div>
          </div>

          <CredentialSelect
            credentials={credentials}
            value={value.gitCredentialId}
            onChange={(v) => onChange({ gitCredentialId: v })}
            teamId={teamId}
            gitUrl={value.gitUrl}
          />
        </>
      ) : (
        <div className="grid grid-cols-2 gap-4">
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="imageUrl">Image</Label>
            <Input
              id="imageUrl"
              placeholder="nginx"
              value={value.imageUrl}
              onChange={(e) => onChange({ imageUrl: e.target.value })}
              required
            />
          </div>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="imageTag">Tag</Label>
            <Input
              id="imageTag"
              placeholder="latest"
              value={value.imageTag}
              onChange={(e) => onChange({ imageTag: e.target.value })}
            />
          </div>
        </div>
      )}

      {/* Port — hidden for CronJobs */}
      {value.deploymentType !== "cronjob" && <div className="flex flex-col gap-1.5">
        <Label htmlFor="appPort" className="flex items-center gap-1">
          Port
          <HelpTooltip>
            <p className="mb-1.5">The same port your app uses locally, e.g. <code className="font-mono">http://localhost:3000</code> → port 3000.</p>
            <p className="mb-1 font-medium">Common defaults:</p>
            <ul className="space-y-0.5 text-muted-foreground">
              <li>Next.js / Node / Rails → 3000</li>
              <li>Vite → 5173</li>
              <li>Django / Laravel → 8000</li>
              <li>Flask / FastAPI → 5000</li>
              <li>Spring Boot → 8080</li>
            </ul>
            <p className="mt-1.5 text-muted-foreground">
              For Git apps, <code className="font-mono">PORT</code> is added automatically to the deployment.
            </p>
          </HelpTooltip>
        </Label>
        <Input
          id="appPort"
          type="number"
          min={1}
          max={65535}
          value={value.port}
          onChange={(e) => onChange({ port: e.target.value })}
          className="w-32 [appearance:textfield] [&::-webkit-outer-spin-button]:appearance-none [&::-webkit-inner-spin-button]:appearance-none"
        />
      </div>}

      </fieldset>

      {/* Environment & Secrets (collapsible) */}
      <Collapsible
        open={envOpen}
        onOpenChange={(open) => {
          setEnvOpen(open)
          if (open && value.envRows.length === 0) {
            onChange({ envRows: [{ key: "", value: "", isSecret: false }] })
          }
        }}
      >
        <CollapsibleTrigger className="text-xs text-muted-foreground hover:text-foreground flex items-center gap-1.5">
          <span>{envOpen ? "▾" : "▸"}</span>
          <span>Environment &amp; Secrets</span>
          {value.envRows.filter((r) => r.key).length > 0 && (
            <span className="text-muted-foreground">({value.envRows.filter((r) => r.key).length})</span>
          )}
        </CollapsibleTrigger>
        <CollapsibleContent className="pt-3 flex flex-col gap-2">
          <fieldset disabled={done} className="contents">
          {value.envRows.map((row, ri) => {
            const resolved = !row.isSecret && slugMap && hasTemplateVars(row.value)
              ? resolveTemplateVars(row.value, slugMap)
              : null
            const multiline = !!multilineRows[ri]
            const secretButton = (
              <Button
                type="button"
                size="sm"
                variant={row.isSecret ? "secondary" : "outline"}
                onClick={() => {
                  const rows = value.envRows.map((r, i) => i === ri ? { ...r, isSecret: !r.isSecret } : r)
                  onChange({ envRows: rows })
                }}
                className={cn("h-8 shrink-0 text-xs", row.isSecret && "bg-warning-soft text-warning-text ring-1 ring-inset ring-warning-line")}
              >
                Secret
              </Button>
            )
            const removeButton = (
              <Button
                type="button"
                size="sm"
                variant="ghost"
                onClick={() => onChange({ envRows: value.envRows.filter((_, i) => i !== ri) })}
                className="h-8 shrink-0 text-muted-foreground hover:text-destructive px-2"
                aria-label="Remove"
              >
                ✕
              </Button>
            )
            if (row.valueFrom !== undefined && describeValueFrom) {
              const { preview, problem } = describeValueFrom(row.valueFrom)
              return (
                <div key={ri} className="flex flex-col gap-0.5">
                  <div className="flex items-center gap-2">
                    <Input value={row.key} readOnly aria-label="Key" className="h-8 font-mono text-xs w-48 shrink-0" />
                    <code className="flex-1 min-w-0 truncate font-mono text-xs text-muted-foreground" title={preview}>
                      {preview}
                    </code>
                    <Button
                      type="button"
                      size="sm"
                      variant="outline"
                      onClick={() =>
                        onChange({
                          envRows: value.envRows.map((r, i) => (i === ri ? { ...r, valueFrom: undefined, value: "" } : r)),
                        })
                      }
                      className="h-8 shrink-0 text-xs"
                    >
                      Enter manually
                    </Button>
                    {removeButton}
                  </div>
                  {problem ? (
                    <p className="text-xs text-destructive pl-1">{problem}</p>
                  ) : (
                    <p className="text-xs text-muted-foreground pl-1">Built from other secrets when the apps are created.</p>
                  )}
                </div>
              )
            }
            return (
              <div key={ri} className="flex flex-col gap-0.5">
                <div className={cn("flex gap-2", multiline ? "flex-col items-stretch" : "items-center")}>
                  <div className={cn("flex items-center gap-2", multiline && "justify-between")}>
                    <Input
                      placeholder="KEY"
                      value={row.key}
                      onChange={(e) => {
                        const next = e.target.value.toUpperCase().replace(/[^A-Z0-9_]/g, "_")
                        const rows = value.envRows.map((r, i) => i === ri ? { ...r, key: next } : r)
                        onChange({ envRows: rows })
                      }}
                      className="h-8 font-mono text-xs w-48 shrink-0"
                    />
                    {multiline && (
                      <div className="flex items-center gap-2">
                        {secretButton}
                        {removeButton}
                      </div>
                    )}
                  </div>
                  <EnvValueField
                    value={row.value}
                    onChange={(v) => {
                      const rows = value.envRows.map((r, i) => i === ri ? { ...r, value: v } : r)
                      onChange({ envRows: rows })
                    }}
                    isSecret={row.isSecret}
                    placeholder={row.description ?? "value"}
                    className="h-8"
                    canGenerate
                    onMultilineChange={(m) => setMultilineRows((prev) => ({ ...prev, [ri]: m }))}
                  />
                  {!multiline && (
                    <>
                      {secretButton}
                      {removeButton}
                    </>
                  )}
                </div>
                {resolved !== null && (
                  <p className="text-xs text-muted-foreground pl-1">
                    → <code>{resolved}</code>
                  </p>
                )}
              </div>
            )
          })}
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() => onChange({ envRows: [...value.envRows, { key: "", value: "", isSecret: false }] })}
            className="w-fit"
          >
            + Add
          </Button>
          </fieldset>
        </CollapsibleContent>
      </Collapsible>

      {/* Advanced configuration (collapsible) */}
      <Collapsible open={advancedOpen} onOpenChange={setAdvancedOpen}>
        <CollapsibleTrigger className="text-xs text-muted-foreground hover:text-foreground flex items-center gap-1.5">
          <span>{advancedOpen ? "▾" : "▸"}</span>
          <span>Advanced configuration</span>
        </CollapsibleTrigger>
        <CollapsibleContent className="pt-2 flex flex-col gap-1.5">
          <p className="text-xs text-muted-foreground">
            Runtime, resource, and ingress settings as <code>canette.yaml</code>. Applied at deploy time; a repo&apos;s <code>canette.yaml</code> overrides these.
          </p>
          <Textarea
            value={value.canetteConfig}
            onChange={(e) => onChange({ canetteConfig: e.target.value })}
            className="font-mono text-xs min-h-[120px]"
            disabled={created}
            placeholder="# optional — leave blank to use platform defaults"
          />
        </CollapsibleContent>
      </Collapsible>

    </div>
  )
}
