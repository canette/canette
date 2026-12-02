import type { ScanFinding, ScanSeverity, ScanSeverityCounts, ScanSummary } from "@canette/types"

const SEVERITY_ORDER: ScanSeverity[] = ["critical", "high", "medium", "low"]

// failingCount is how many findings at or above the summary's threshold fail
// the scan: fixable ones only when the verdict counted only those.
export function failingCount(summary: ScanSummary): number {
  const counts: ScanSeverityCounts = summary.fixableOnly && summary.fixable ? summary.fixable : summary
  const threshold = (summary.threshold ?? "high") as ScanSeverity
  let n = 0
  for (const sev of SEVERITY_ORDER) {
    n += counts[sev] ?? 0
    if (sev === threshold) break
  }
  return n
}

export function formatSeverityCounts(counts: ScanSeverityCounts): string {
  const parts = SEVERITY_ORDER.filter((s) => counts[s] > 0).map((s) => `${counts[s]} ${s}`)
  if (counts.unknown > 0) parts.push(`${counts.unknown} unrated`)
  return parts.length ? parts.join(" · ") : "no vulnerabilities"
}

// advisoryUrl links a finding to its advisory: the scanner's own link when it
// gave an http(s) one, else a well-known advisory database by id prefix.
export function advisoryUrl(f: ScanFinding): string | undefined {
  if (f.url && /^https?:\/\//i.test(f.url)) return f.url
  if (/^CVE-\d{4}-\d+$/i.test(f.id)) return `https://avd.aquasec.com/nvd/${f.id.toLowerCase()}`
  if (/^GHSA-[\w-]+$/i.test(f.id)) return `https://github.com/advisories/${f.id}`
  return undefined
}
