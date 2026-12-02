"use client"

import { useState, type ReactNode } from "react"
import { ShieldAlert, ShieldCheck } from "lucide-react"
import { Badge } from "@/components/ui/badge"
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "@/components/ui/tooltip"
import { ScanFindingsDialog } from "@/components/scan-findings-dialog"
import { failingCount, formatSeverityCounts } from "@/lib/scan"
import type { Deployment } from "@canette/types"

export function ScanBadge({ deployment }: { deployment: Deployment }) {
  const [open, setOpen] = useState(false)
  const summary = deployment.scanSummary
  if (!deployment.scanStatus || deployment.scanStatus === "skipped") return null

  if (deployment.scanStatus === "error")
    return (
      <WithTooltip text="The image scan couldn't run. The build log has the scanner's output.">
        <Badge variant="muted" className="gap-1"><ShieldAlert className="h-3 w-3" />Scan error</Badge>
      </WithTooltip>
    )

  // Scans recorded before findings were stored have only counts.
  const hasDetails = summary?.fixInfo !== undefined
  let badge: ReactNode
  let tooltip: string | undefined

  if (deployment.scanStatus === "fail") {
    const failing = summary ? failingCount(summary) : 0
    const fixableOnly = !!summary?.fixableOnly
    if (summary?.blocked) {
      badge = <Badge variant="failed" className="gap-1"><ShieldAlert className="h-3 w-3" />Scan blocked</Badge>
      tooltip = `The scan stopped this deployment: ${failing} ${fixableOnly ? "fixable " : ""}${plural(failing, "vulnerability", "vulnerabilities")} at or above ${summary.threshold ?? "the threshold"}.`
    } else if (hasDetails && summary) {
      badge = (
        <Badge variant="warning" className="gap-1">
          <ShieldAlert className="h-3 w-3" />
          {failing} {fixableOnly ? "fixable" : plural(failing, "vuln", "vulns")}
        </Badge>
      )
      tooltip = fixableOnly
        ? `${failing} ${plural(failing, "vulnerability", "vulnerabilities")} at or above ${summary.threshold} ${failing === 1 ? "has" : "have"} a fix. Click to see which packages to update.`
        : `${failing} ${plural(failing, "vulnerability", "vulnerabilities")} at or above ${summary.threshold}. Click for details.`
    } else {
      badge = <Badge variant="warning" className="gap-1"><ShieldAlert className="h-3 w-3" />Vulnerabilities</Badge>
      tooltip = summary ? formatSeverityCounts(summary) : undefined
    }
  } else {
    badge = <Badge variant="live" className="gap-1"><ShieldCheck className="h-3 w-3" />Scan clean</Badge>
    if (hasDetails && summary && summary.critical + summary.high + summary.medium + summary.low > 0)
      tooltip = `Nothing ${summary.fixableOnly ? "fixable " : ""}at or above ${summary.threshold}. Click to see the ${formatSeverityCounts(summary)} found.`
  }

  if (!hasDetails) return tooltip ? <WithTooltip text={tooltip}>{badge}</WithTooltip> : badge

  return (
    <>
      <WithTooltip text={tooltip ?? "Click to see the scan results."}>
        <button
          type="button"
          onClick={() => setOpen(true)}
          className="rounded-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent-ring cursor-pointer"
        >
          {badge}
        </button>
      </WithTooltip>
      {open && <ScanFindingsDialog deployment={deployment} open={open} onOpenChange={setOpen} />}
    </>
  )
}

function WithTooltip({ text, children }: { text: string; children: ReactNode }) {
  return (
    <TooltipProvider delayDuration={200}>
      <Tooltip>
        <TooltipTrigger asChild><span className="inline-flex">{children}</span></TooltipTrigger>
        <TooltipContent className="max-w-xs">{text}</TooltipContent>
      </Tooltip>
    </TooltipProvider>
  )
}

function plural(n: number, one: string, many: string) {
  return n === 1 ? one : many
}
