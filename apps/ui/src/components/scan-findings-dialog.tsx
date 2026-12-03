"use client"

import { useEffect, useState } from "react"
import { ExternalLink } from "lucide-react"
import { Badge, type BadgeProps } from "@/components/ui/badge"
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { FormError } from "@/components/ui/form-error"
import { shortSha } from "@/lib/deployment-format"
import { advisoryUrl, formatSeverityCounts } from "@/lib/scan"
import * as api from "@/lib/api"
import type { Deployment, ScanFinding, ScanFindings, ScanSeverity } from "@canette/types"

const SEVERITY_VARIANT: Record<ScanSeverity, BadgeProps["variant"]> = {
  critical: "failed",
  high: "failed",
  medium: "warning",
  low: "muted",
  unknown: "pending",
}

type Group = "lang-pkgs" | "os-pkgs"

const FIX_DOCS_URL = "https://canette.dev/docs/security/fixing-vulnerabilities"

const GROUP_DOCS_ANCHOR: Record<Group, string> = {
  "lang-pkgs": "#app-dependencies",
  "os-pkgs": "#base-image",
}

const GROUP_HINT: Record<Group, string> = {
  "lang-pkgs":
    "Dependencies of your app. Bump each package to its fixed version in your lockfile or manifest, then deploy.",
  "os-pkgs":
    "Packages of the base image's operating system. A new build picks up a patched base image once one is published; with a Dockerfile you can also pin a newer base image.",
}

export function ScanFindingsDialog({
  deployment,
  open,
  onOpenChange,
}: {
  deployment: Deployment
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  const [data, setData] = useState<ScanFindings | null>(null)
  const [error, setError] = useState("")

  useEffect(() => {
    let cancelled = false
    api.deployments.scan(deployment.id)
      .then((d) => { if (!cancelled) setData(d) })
      .catch((e: unknown) => { if (!cancelled) setError(e instanceof Error ? e.message : "Could not load scan results") })
    return () => { cancelled = true }
  }, [deployment.id])

  const lang = data?.findings.filter((f) => f.class === "lang-pkgs") ?? []
  const os = data?.findings.filter((f) => f.class === "os-pkgs") ?? []
  const fixable = (list: ScanFinding[]) => list.filter((f) => !!f.fixed).length
  // Open on the group with something to fix, preferring app dependencies.
  const defaultTab: Group = fixable(lang) > 0 || (lang.length > 0 && fixable(os) === 0) ? "lang-pkgs" : "os-pkgs"
  const summary = data?.summary ?? deployment.scanSummary

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-3xl max-h-[85vh] flex flex-col">
        <DialogHeader>
          <DialogTitle>Scan results · <span className="font-mono">{shortSha(deployment.commitSha)}</span></DialogTitle>
          {summary && (
            <DialogDescription>
              Found {formatSeverityCounts(summary)}
              {summary.fixable && <> · with a fix available: {formatSeverityCounts(summary.fixable)}</>}
              {summary.threshold && (
                <>. Scans fail on {summary.fixableOnly ? "fixable " : ""}findings at or above <span className="font-medium">{summary.threshold}</span>{summary.blocked ? ", which blocked this deployment" : ", without blocking the deployment"}.</>
              )}
            </DialogDescription>
          )}
          <DocsLink href={FIX_DOCS_URL}>How to fix vulnerabilities</DocsLink>
        </DialogHeader>

        <div className="flex flex-col gap-3 px-6 pb-6 min-h-0">
          {error && <FormError message={error} />}
          {!data && !error && <p className="text-sm text-muted-foreground">Loading…</p>}
          {data && !data.fixInfo && (
            <p className="text-[12.5px] rounded-md px-3 py-2 bg-warning-soft ring-1 ring-inset ring-warning-line text-warning-text">
              This scanner reports no fixed versions, and covers OS packages only (ECR basic scanning). Enhanced scanning (Amazon Inspector) adds both.
            </p>
          )}
          {data?.truncated && (
            <p className="text-[12.5px] text-tertiary">
              Showing the {data.findings.length} most severe of {data.total} findings.
            </p>
          )}
          {data && data.findings.length === 0 && (
            <p className="text-sm text-muted-foreground">No vulnerabilities found.</p>
          )}
          {data && data.findings.length > 0 && (
            <Tabs defaultValue={defaultTab} className="flex flex-col min-h-0">
              <TabsList className="h-auto bg-transparent p-0 gap-0 rounded-none border-b border-border justify-start shrink-0">
                {(["lang-pkgs", "os-pkgs"] as const).map((g) => {
                  const list = g === "lang-pkgs" ? lang : os
                  if (g === "lang-pkgs" && list.length === 0 && !data.fixInfo) return null
                  return (
                    <TabsTrigger
                      key={g}
                      value={g}
                      className="h-9 px-3 rounded-none bg-transparent border-b-2 border-transparent text-sm font-normal text-muted-foreground data-[state=active]:border-primary data-[state=active]:text-foreground data-[state=active]:shadow-none"
                    >
                      {g === "lang-pkgs" ? "App dependencies" : "Base image"}
                      <span className="ml-1.5 text-xs">
                        ({list.length}{data.fixInfo ? `, ${fixable(list)} fixable` : ""})
                      </span>
                    </TabsTrigger>
                  )
                })}
              </TabsList>
              {(["lang-pkgs", "os-pkgs"] as const).map((g) => (
                <TabsContent key={g} value={g} className="flex flex-col gap-2 pt-3 min-h-0">
                  <p className="text-[12.5px] text-muted-foreground">
                    {GROUP_HINT[g]}{" "}
                    <DocsLink href={FIX_DOCS_URL + GROUP_DOCS_ANCHOR[g]}>How to fix these</DocsLink>
                  </p>
                  <FindingList findings={g === "lang-pkgs" ? lang : os} fixInfo={data.fixInfo} />
                </TabsContent>
              ))}
            </Tabs>
          )}
        </div>
      </DialogContent>
    </Dialog>
  )
}

function DocsLink({ href, children }: { href: string; children: React.ReactNode }) {
  return (
    <a href={href} target="_blank" rel="noopener noreferrer" className="text-[12.5px] text-accent-text hover:underline inline-flex items-center gap-0.5 w-fit">
      {children}<ExternalLink className="h-3 w-3" />
    </a>
  )
}

function FindingList({ findings, fixInfo }: { findings: ScanFinding[]; fixInfo: boolean }) {
  if (findings.length === 0) return <p className="text-sm text-muted-foreground py-2">None found.</p>
  return (
    <div className="overflow-y-auto max-h-[50vh] ring-1 ring-border ring-inset rounded-md divide-y divide-border">
      {findings.map((f) => {
        const url = advisoryUrl(f)
        return (
          <div key={`${f.id}|${f.pkg}|${f.installed ?? ""}`} className="flex items-start gap-3 px-3 py-2 bg-panel-soft">
            <Badge variant={SEVERITY_VARIANT[f.severity] ?? "pending"} className="w-[68px] justify-center shrink-0 capitalize">
              {f.severity}
            </Badge>
            <div className="flex-1 min-w-0">
              <div className="flex items-center gap-2 flex-wrap text-[13px]">
                <span className="font-mono font-medium">{f.pkg || "—"}</span>
                <span className="font-mono text-tertiary">
                  {f.installed}
                  {fixInfo && (f.fixed
                    ? <> → <span className="text-success-text">{f.fixed}</span></>
                    : <span className="font-sans"> · no fix yet</span>)}
                </span>
              </div>
              <div className="flex items-center gap-1.5 text-[11.5px] text-tertiary min-w-0">
                {url ? (
                  <a href={url} target="_blank" rel="noopener noreferrer" className="font-mono text-accent-text hover:underline inline-flex items-center gap-0.5 shrink-0">
                    {f.id}<ExternalLink className="h-3 w-3" />
                  </a>
                ) : (
                  <span className="font-mono shrink-0">{f.id}</span>
                )}
                {f.title && <span className="truncate" title={f.title}>· {f.title}</span>}
              </div>
              {f.target && <div className="text-[11px] text-tertiary font-mono truncate" title={f.target}>{f.target}</div>}
            </div>
          </div>
        )
      })}
    </div>
  )
}
