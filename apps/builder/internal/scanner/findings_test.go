package scanner

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	ecrtypes "github.com/aws/aws-sdk-go-v2/service/ecr/types"
)

const trivyFixture = `{
  "SchemaVersion": 2,
  "Results": [
    {
      "Target": "app (debian 12.5)",
      "Class": "os-pkgs",
      "Type": "debian",
      "Vulnerabilities": [
        {"VulnerabilityID": "CVE-2024-0001", "PkgName": "libssl3", "InstalledVersion": "3.0.11-1", "FixedVersion": "3.0.13-1", "Severity": "CRITICAL", "Title": "openssl: bad", "PrimaryURL": "https://avd.aquasec.com/nvd/cve-2024-0001"},
        {"VulnerabilityID": "CVE-2024-0002", "PkgName": "libc6", "InstalledVersion": "2.36-9", "FixedVersion": "", "Severity": "HIGH", "Title": "glibc: no fix yet"},
        {"VulnerabilityID": "CVE-2024-0003", "PkgName": "zlib1g", "InstalledVersion": "1.2.13", "Severity": "LOW"}
      ]
    },
    {
      "Target": "app/package-lock.json",
      "Class": "lang-pkgs",
      "Type": "npm",
      "Vulnerabilities": [
        {"VulnerabilityID": "GHSA-xxxx", "PkgName": "lodash", "InstalledVersion": "4.17.20", "FixedVersion": "4.17.21", "Severity": "HIGH"}
      ]
    },
    {
      "Target": "app/other/package-lock.json",
      "Class": "lang-pkgs",
      "Type": "npm",
      "Vulnerabilities": [
        {"VulnerabilityID": "GHSA-xxxx", "PkgName": "lodash", "InstalledVersion": "4.17.20", "FixedVersion": "4.17.21", "Severity": "HIGH"}
      ]
    },
    {"Target": "app/requirements.txt", "Class": "lang-pkgs", "Type": "pip"}
  ]
}`

func encodeReport(t *testing.T, report string, compress bool) string {
	t.Helper()
	data := []byte(report)
	if compress {
		var buf bytes.Buffer
		zw := gzip.NewWriter(&buf)
		if _, err := zw.Write(data); err != nil {
			t.Fatal(err)
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		data = buf.Bytes()
	}
	return base64.StdEncoding.EncodeToString(data)
}

func decodeSummary(t *testing.T, r *ScanResult) Summary {
	t.Helper()
	var s Summary
	if err := json.Unmarshal([]byte(r.Summary), &s); err != nil {
		t.Fatalf("summary %q: %v", r.Summary, err)
	}
	return s
}

func decodeStored(t *testing.T, r *ScanResult) StoredFindings {
	t.Helper()
	var s StoredFindings
	if err := json.Unmarshal([]byte(r.Findings), &s); err != nil {
		t.Fatalf("findings %q: %v", r.Findings, err)
	}
	return s
}

func TestParseTrivyReport(t *testing.T) {
	for _, compress := range []bool{true, false} {
		findings, err := parseTrivyReport(encodeReport(t, trivyFixture, compress))
		if err != nil {
			t.Fatalf("compress=%v: %v", compress, err)
		}
		if len(findings) != 5 {
			t.Fatalf("compress=%v: got %d findings, want 5", compress, len(findings))
		}
		if f := findings[3]; f.Pkg != "lodash" || f.Class != ClassLang || f.Target != "app/package-lock.json" || f.Fixed != "4.17.21" {
			t.Errorf("unexpected lang finding %+v", f)
		}
	}
	if _, err := parseTrivyReport("not base64!"); err == nil {
		t.Error("want error for bad payload")
	}
}

func TestTrivyResultDedupesAndJudgesFixableOnly(t *testing.T) {
	findings, err := parseTrivyReport(encodeReport(t, trivyFixture, true))
	if err != nil {
		t.Fatal(err)
	}

	// Fail at HIGH, ignoring unfixed: the critical openssl and lodash are fixable.
	r, err := Policy{FailSeverity: "HIGH", IgnoreUnfixed: true}.result(findings, true, "")
	if err != nil {
		t.Fatal(err)
	}
	s := decodeSummary(t, r)
	if s.Critical != 1 || s.High != 2 || s.Low != 1 {
		t.Errorf("counts = %+v, want lodash counted once", s.SeverityCounts)
	}
	if s.Fixable == nil || s.Fixable.Critical != 1 || s.Fixable.High != 1 {
		t.Errorf("fixable = %+v", s.Fixable)
	}
	if r.Status != "fail" || r.Blocked || !s.FixableOnly || !s.FixInfo {
		t.Errorf("status=%s blocked=%v summary=%+v", r.Status, r.Blocked, s)
	}

	stored := decodeStored(t, r)
	if stored.Total != 4 || len(stored.Findings) != 4 || stored.Truncated {
		t.Fatalf("stored = %+v", stored)
	}
	// Most severe first; within HIGH, the fixable lodash before unfixed glibc.
	order := []string{"CVE-2024-0001", "GHSA-xxxx", "CVE-2024-0002", "CVE-2024-0003"}
	for i, id := range order {
		if stored.Findings[i].ID != id {
			t.Errorf("finding %d = %s, want %s", i, stored.Findings[i].ID, id)
		}
	}
}

func TestPolicyIgnoreUnfixed(t *testing.T) {
	unfixed := []Finding{{ID: "CVE-1", Pkg: "libc6", Severity: "HIGH", Class: ClassOS}}

	r, _ := Policy{FailSeverity: "HIGH", IgnoreUnfixed: true, Mandatory: true}.result(unfixed, true, "")
	if r.Status != "pass" || r.Blocked {
		t.Errorf("unfixed-only finding should pass with ignoreUnfixed: %+v", r)
	}

	r, _ = Policy{FailSeverity: "HIGH", IgnoreUnfixed: false, Mandatory: true}.result(unfixed, true, "")
	if r.Status != "fail" || !r.Blocked || !strings.Contains(r.Reason, "1 high findings at or above HIGH") {
		t.Errorf("unfixed finding should fail without ignoreUnfixed: %+v", r)
	}

	// No fix data: falls back to every finding and says so.
	r, _ = Policy{FailSeverity: "HIGH", IgnoreUnfixed: true}.result(unfixed, false, "")
	if r.Status != "fail" || decodeSummary(t, r).FixableOnly {
		t.Errorf("without fix info every finding should count: %+v", r)
	}
	if len(r.Notes) != 2 || !strings.Contains(r.Notes[0], "no fixed versions") {
		t.Errorf("notes = %q", r.Notes)
	}
}

func TestPolicyThreshold(t *testing.T) {
	medium := []Finding{{ID: "CVE-1", Pkg: "x", Fixed: "2", Severity: "MEDIUM"}}
	for _, tc := range []struct {
		threshold string
		want      string
	}{{"CRITICAL", "pass"}, {"HIGH", "pass"}, {"MEDIUM", "fail"}, {"LOW", "fail"}} {
		r, _ := Policy{FailSeverity: tc.threshold, IgnoreUnfixed: true}.result(medium, true, "")
		if r.Status != tc.want {
			t.Errorf("threshold %s: status %s, want %s", tc.threshold, r.Status, tc.want)
		}
	}
}

func TestStoredFindingsTruncated(t *testing.T) {
	var many []Finding
	for i := 0; i < MaxStoredFindings+10; i++ {
		many = append(many, Finding{ID: "CVE-" + strings.Repeat("9", i%7+1), Pkg: "p" + string(rune('a'+i%26)) + strings.Repeat("x", i), Severity: "LOW"})
	}
	r, _ := Policy{FailSeverity: "HIGH"}.result(many, true, "")
	stored := decodeStored(t, r)
	if !stored.Truncated || len(stored.Findings) != MaxStoredFindings || stored.Total != MaxStoredFindings+10 {
		t.Errorf("truncated=%v len=%d total=%d", stored.Truncated, len(stored.Findings), stored.Total)
	}
	if decodeSummary(t, r).Low != MaxStoredFindings+10 {
		t.Error("summary should count every finding")
	}
}

func TestECRBasicFindings(t *testing.T) {
	p := &ECRProvider{policy: Policy{FailSeverity: "HIGH", IgnoreUnfixed: true}}
	r, err := p.buildResult(&ecrFindings{
		complete: true,
		counts:   map[string]int32{"HIGH": 1, "INFORMATIONAL": 1},
		basic: []ecrtypes.ImageScanFinding{
			{Name: aws.String("CVE-1"), Severity: ecrtypes.FindingSeverityHigh, Attributes: []ecrtypes.Attribute{
				{Key: aws.String("package_name"), Value: aws.String("openssl")},
				{Key: aws.String("package_version"), Value: aws.String("3.0.11")},
			}},
			{Name: aws.String("CVE-2"), Severity: ecrtypes.FindingSeverityInformational},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	s := decodeSummary(t, r)
	if s.FixInfo || s.Fixable != nil || s.High != 1 || s.Unknown != 1 || r.Status != "fail" {
		t.Errorf("basic scan: status=%s summary=%+v", r.Status, s)
	}
	stored := decodeStored(t, r)
	if stored.FixInfo || stored.Findings[0].Pkg != "openssl" || stored.Findings[0].Class != ClassOS {
		t.Errorf("stored = %+v", stored)
	}
}

func TestECREnhancedFindings(t *testing.T) {
	p := &ECRProvider{policy: Policy{FailSeverity: "HIGH", IgnoreUnfixed: true}}
	r, err := p.buildResult(&ecrFindings{
		complete: true,
		enhanced: []ecrtypes.EnhancedImageScanFinding{
			{Severity: aws.String("HIGH"), Title: aws.String("CVE-1 - lodash"), PackageVulnerabilityDetails: &ecrtypes.PackageVulnerabilityDetails{
				VulnerabilityId:    aws.String("CVE-1"),
				VulnerablePackages: []ecrtypes.VulnerablePackage{{Name: aws.String("lodash"), Version: aws.String("4.17.20"), FixedInVersion: aws.String("4.17.21"), PackageManager: aws.String("NODEPKG")}},
			}},
			{Severity: aws.String("CRITICAL"), PackageVulnerabilityDetails: &ecrtypes.PackageVulnerabilityDetails{
				VulnerabilityId:    aws.String("CVE-2"),
				VulnerablePackages: []ecrtypes.VulnerablePackage{{Name: aws.String("libc6"), Version: aws.String("2.36"), Release: aws.String("9"), FixedInVersion: aws.String("NotAvailable"), PackageManager: aws.String("OS")}},
			}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	s := decodeSummary(t, r)
	if !s.FixInfo || s.Fixable == nil || s.Fixable.High != 1 || s.Fixable.Critical != 0 || !s.FixableOnly {
		t.Errorf("enhanced scan summary = %+v", s)
	}
	stored := decodeStored(t, r)
	if f := stored.Findings[0]; f.ID != "CVE-2" || f.Class != ClassOS || f.Fixed != "" || f.Installed != "2.36-9" {
		t.Errorf("os finding = %+v", f)
	}
	if f := stored.Findings[1]; f.Class != ClassLang || f.Fixed != "4.17.21" {
		t.Errorf("lang finding = %+v", f)
	}
}

func TestECRIncompleteListUsesReportedCounts(t *testing.T) {
	p := &ECRProvider{policy: Policy{FailSeverity: "HIGH", IgnoreUnfixed: true}}
	r, err := p.buildResult(&ecrFindings{
		complete: false,
		counts:   map[string]int32{"CRITICAL": 3, "LOW": 2},
		basic:    []ecrtypes.ImageScanFinding{{Name: aws.String("CVE-1"), Severity: ecrtypes.FindingSeverityCritical}},
	})
	if err != nil {
		t.Fatal(err)
	}
	s := decodeSummary(t, r)
	if s.Critical != 3 || s.Low != 2 || s.FixInfo || r.Status != "fail" {
		t.Errorf("summary = %+v status=%s", s, r.Status)
	}
}
