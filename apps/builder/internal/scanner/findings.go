package scanner

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// MaxStoredFindings caps how many findings are stored per deployment. The
// summary counts always cover every finding; only the stored list is cut, and
// it is sorted first so the most severe, fixable findings are the ones kept.
const MaxStoredFindings = 500

// Finding classes: where in the image a vulnerable package comes from. They
// tell the user what to do: an OS package is fixed by a newer base image, a
// language package by bumping the dependency.
const (
	ClassOS   = "os-pkgs"
	ClassLang = "lang-pkgs"
)

// Finding is one vulnerable package in a scanned image, in a shape shared by
// every provider.
type Finding struct {
	ID        string `json:"id"`                  // CVE / GHSA / ALAS id
	Pkg       string `json:"pkg"`                 // package name
	Installed string `json:"installed,omitempty"` // installed version
	Fixed     string `json:"fixed,omitempty"`     // first fixed version; empty when there is none (or the provider doesn't say)
	Severity  string `json:"severity"`            // critical | high | medium | low | unknown
	Title     string `json:"title,omitempty"`
	URL       string `json:"url,omitempty"`
	Target    string `json:"target,omitempty"` // OS name, lockfile or binary the package was found in
	Class     string `json:"class"`            // ClassOS | ClassLang
}

// SeverityCounts counts findings per severity.
type SeverityCounts struct {
	Critical int `json:"critical"`
	High     int `json:"high"`
	Medium   int `json:"medium"`
	Low      int `json:"low"`
	Unknown  int `json:"unknown"`
}

func (c *SeverityCounts) add(severity string) {
	switch severity {
	case "critical":
		c.Critical++
	case "high":
		c.High++
	case "medium":
		c.Medium++
	case "low":
		c.Low++
	default:
		c.Unknown++
	}
}

func (c SeverityCounts) get(severity string) int {
	switch severity {
	case "critical":
		return c.Critical
	case "high":
		return c.High
	case "medium":
		return c.Medium
	case "low":
		return c.Low
	default:
		return c.Unknown
	}
}

// Summary is stored as deployments.scan_summary. The severity counts are
// flattened into the top level, so summaries written before Fixable existed
// still read the same.
type Summary struct {
	SeverityCounts
	// Fixable counts the findings that have a fixed version. Nil when the
	// provider reports no fix data (ECR basic scanning).
	Fixable *SeverityCounts `json:"fixable,omitempty"`
	// FixInfo tells whether the provider reports fixed versions at all.
	FixInfo bool `json:"fixInfo"`
	// FixableOnly tells whether the verdict counted only fixable findings.
	FixableOnly bool `json:"fixableOnly"`
	// Threshold is the lowest severity that fails the scan.
	Threshold string `json:"threshold,omitempty"`
	// Blocked tells whether the result stopped the deployment.
	Blocked bool `json:"blocked"`
}

// StoredFindings is the JSON document stored in scan_findings.
type StoredFindings struct {
	Findings  []Finding `json:"findings"`
	Total     int       `json:"total"`
	Truncated bool      `json:"truncated"`
	FixInfo   bool      `json:"fixInfo"`
}

// Policy decides whether a scan passes.
type Policy struct {
	FailSeverity  string // CRITICAL | HIGH | MEDIUM | LOW
	Mandatory     bool
	IgnoreUnfixed bool // judge only findings with a fixed version, when the provider reports them
}

var severityOrder = []string{"critical", "high", "medium", "low"}

func severityRank(s string) int {
	for i, sev := range severityOrder {
		if s == sev {
			return i
		}
	}
	return len(severityOrder)
}

// normalizeSeverity maps a provider's severity onto critical/high/medium/low/unknown.
func normalizeSeverity(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	switch s {
	case "critical", "high", "medium", "low":
		return s
	default: // informational, negligible, undefined, untriaged, unknown
		return "unknown"
	}
}

// prepareFindings dedupes findings on (id, package, installed version) — one
// package can show up in several targets — and sorts them by severity,
// fixable first.
func prepareFindings(in []Finding) []Finding {
	seen := make(map[string]bool, len(in))
	out := make([]Finding, 0, len(in))
	for _, f := range in {
		f.Severity = normalizeSeverity(f.Severity)
		if f.Class != ClassOS {
			f.Class = ClassLang
		}
		key := f.ID + "\x00" + f.Pkg + "\x00" + f.Installed
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, f)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if ra, rb := severityRank(a.Severity), severityRank(b.Severity); ra != rb {
			return ra < rb
		}
		if (a.Fixed != "") != (b.Fixed != "") {
			return a.Fixed != ""
		}
		if a.Pkg != b.Pkg {
			return a.Pkg < b.Pkg
		}
		return a.ID < b.ID
	})
	return out
}

func summarize(findings []Finding, fixInfo bool) Summary {
	s := Summary{FixInfo: fixInfo}
	if fixInfo {
		s.Fixable = &SeverityCounts{}
	}
	for _, f := range findings {
		s.add(f.Severity)
		if fixInfo && f.Fixed != "" {
			s.Fixable.add(f.Severity)
		}
	}
	return s
}

// failing returns how many findings at or above the threshold fail the scan,
// per severity, and whether the count is of fixable findings only.
func (p Policy) failing(s Summary) (SeverityCounts, bool) {
	counts, fixableOnly := s.SeverityCounts, false
	if p.IgnoreUnfixed && s.Fixable != nil {
		counts, fixableOnly = *s.Fixable, true
	}
	threshold := strings.ToLower(p.FailSeverity)
	if severityRank(threshold) == len(severityOrder) {
		threshold = "high"
	}
	var out SeverityCounts
	for _, sev := range severityOrder {
		switch sev {
		case "critical":
			out.Critical = counts.Critical
		case "high":
			out.High = counts.High
		case "medium":
			out.Medium = counts.Medium
		case "low":
			out.Low = counts.Low
		}
		if sev == threshold {
			break
		}
	}
	return out, fixableOnly
}

// result applies the policy to a provider's findings and builds the ScanResult.
func (p Policy) result(raw []Finding, fixInfo bool, sbom string) (*ScanResult, error) {
	findings := prepareFindings(raw)
	summary := summarize(findings, fixInfo)
	return p.resultFrom(summary, findings, fixInfo, sbom)
}

// resultFrom is result for a summary built elsewhere (counts a provider
// reports without the findings behind them).
func (p Policy) resultFrom(summary Summary, findings []Finding, fixInfo bool, sbom string) (*ScanResult, error) {
	failing, fixableOnly := p.failing(summary)
	passed := failing.Critical+failing.High+failing.Medium+failing.Low == 0

	summary.FixableOnly = fixableOnly
	summary.Threshold = strings.ToLower(p.FailSeverity)
	summary.Blocked = !passed && p.Mandatory

	status := "pass"
	if !passed {
		status = "fail"
	}

	var notes []string
	if p.IgnoreUnfixed && !fixInfo {
		notes = append(notes, "this scanner reports no fixed versions, so every finding counts toward the result, fixable or not")
	}

	summaryJSON, err := json.Marshal(summary)
	if err != nil {
		return nil, fmt.Errorf("marshal scan summary: %w", err)
	}

	stored := StoredFindings{Findings: findings, Total: len(findings), FixInfo: fixInfo}
	if len(findings) > MaxStoredFindings {
		stored.Findings = findings[:MaxStoredFindings]
		stored.Truncated = true
	}
	if stored.Findings == nil {
		stored.Findings = []Finding{}
	}
	findingsJSON, err := json.Marshal(stored)
	if err != nil {
		return nil, fmt.Errorf("marshal scan findings: %w", err)
	}

	return &ScanResult{
		Status:   status,
		Summary:  string(summaryJSON),
		Findings: string(findingsJSON),
		SBOM:     sbom,
		Blocked:  summary.Blocked,
		Notes:    append(notes, describe(summary, failing, fixableOnly, passed)),
		Reason:   blockReason(failing, fixableOnly, p.FailSeverity),
	}, nil
}

func formatCounts(c SeverityCounts) string {
	var parts []string
	for _, sev := range severityOrder {
		if n := c.get(sev); n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, sev))
		}
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, ", ")
}

// describe is the scan's line in the deployment log.
func describe(s Summary, failing SeverityCounts, fixableOnly, passed bool) string {
	line := fmt.Sprintf("scan found %s", formatCounts(s.SeverityCounts))
	if s.Unknown > 0 {
		line += fmt.Sprintf(" (+%d unrated)", s.Unknown)
	}
	if s.Fixable != nil {
		line += fmt.Sprintf("; with a fix available: %s", formatCounts(*s.Fixable))
	}
	what := "findings"
	if fixableOnly {
		what = "fixable findings"
	}
	if passed {
		return line + fmt.Sprintf(". No %s at or above the threshold.", what)
	}
	return line + fmt.Sprintf(". Over the threshold: %s %s. Open the scan results on the deployment to see which packages to update.", formatCounts(failing), what)
}

func blockReason(failing SeverityCounts, fixableOnly bool, threshold string) string {
	what := "findings"
	if fixableOnly {
		what = "fixable findings"
	}
	return fmt.Sprintf("%s %s at or above %s", formatCounts(failing), what, strings.ToUpper(threshold))
}
