package scanner

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/ecr"
	ecrtypes "github.com/aws/aws-sdk-go-v2/service/ecr/types"
	"github.com/aws/smithy-go"
)

// ECRProvider triggers and polls ECR basic on-push scanning.
// No K8s Job is created — results come from the ECR API.
type ECRProvider struct {
	client ecrAPI
	policy Policy
}

// ecrAPI is the part of the ECR client the provider uses.
type ecrAPI interface {
	StartImageScan(ctx context.Context, in *ecr.StartImageScanInput, opts ...func(*ecr.Options)) (*ecr.StartImageScanOutput, error)
	DescribeImageScanFindings(ctx context.Context, in *ecr.DescribeImageScanFindingsInput, opts ...func(*ecr.Options)) (*ecr.DescribeImageScanFindingsOutput, error)
}

// maxECRFindingPages bounds how many pages of findings are read (1000 each).
const maxECRFindingPages = 50

func newECRProvider(cfg Config) (*ECRProvider, error) {
	region, err := parseECRRegion(cfg.ImageRepo)
	if err != nil {
		return nil, fmt.Errorf("parse ECR region for scanner: %w", err)
	}
	awsCfg, err := awsconfig.LoadDefaultConfig(context.Background(), awsconfig.WithRegion(region))
	if err != nil {
		return nil, fmt.Errorf("load AWS config for ECR scanner: %w", err)
	}
	return &ECRProvider{
		client: ecr.NewFromConfig(awsCfg),
		policy: cfg.policy(),
	}, nil
}

func (p *ECRProvider) HasScan() bool { return true }

// Scan triggers an ECR image scan and polls until complete (up to 10 min).
func (p *ECRProvider) Scan(ctx context.Context, _ string, imageRef string) (*ScanResult, error) {
	registryID, repoName, imageID, err := parseImageRef(imageRef)
	if err != nil {
		return &ScanResult{Status: "error"}, fmt.Errorf("parse image ref for ECR scan: %w", err)
	}

	// Trigger the scan explicitly (works even without ScanOnPush).
	_, err = p.client.StartImageScan(ctx, &ecr.StartImageScanInput{
		RegistryId:     aws.String(registryID),
		RepositoryName: aws.String(repoName),
		ImageId:        &imageID,
	})
	if err != nil && !startErrIgnorable(err) {
		return &ScanResult{Status: "error"}, fmt.Errorf("start ECR scan: %w", err)
	}

	// Poll until scan completes or context expires.
	started := time.Now()
	deadline := time.Now().Add(10 * time.Minute)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return &ScanResult{Status: "error"}, ctx.Err()
		default:
		}

		out, err := p.client.DescribeImageScanFindings(ctx, &ecr.DescribeImageScanFindingsInput{
			RegistryId:     aws.String(registryID),
			RepositoryName: aws.String(repoName),
			ImageId:        &imageID,
			MaxResults:     aws.Int32(1000),
		})
		if err != nil {
			// Enhanced scanning can take a moment to register a pushed image.
			if apiErrorCode(err) == "ScanNotFoundException" && time.Since(started) < 2*time.Minute {
				time.Sleep(5 * time.Second)
				continue
			}
			return &ScanResult{Status: "error"}, fmt.Errorf("describe ECR scan findings: %w", err)
		}

		status := ""
		if out.ImageScanStatus != nil {
			status = string(out.ImageScanStatus.Status)
		}

		switch ecrtypes.ScanStatus(status) {
		case ecrtypes.ScanStatusComplete, ecrtypes.ScanStatusActive:
			// ACTIVE: enhanced scanning has scanned the image and keeps
			// monitoring it.
			findings, err := p.collectFindings(ctx, registryID, repoName, imageID, out)
			if err != nil {
				return &ScanResult{Status: "error"}, err
			}
			return p.buildResult(findings)
		case ecrtypes.ScanStatusFailed, ecrtypes.ScanStatusUnsupportedImage, ecrtypes.ScanStatusFindingsUnavailable,
			ecrtypes.ScanStatusScanEligibilityExpired, ecrtypes.ScanStatusLimitExceeded, ecrtypes.ScanStatusImageSizeExceeded,
			ecrtypes.ScanStatusImageArchived:
			return &ScanResult{Status: "error"}, fmt.Errorf("ECR scan %s: %s", strings.ToLower(status), safeStatusDesc(out.ImageScanStatus))
		}

		time.Sleep(5 * time.Second)
	}

	return &ScanResult{Status: "error"}, fmt.Errorf("ECR scan timed out after 10 minutes")
}

// ecrFindings is everything read from a completed scan.
type ecrFindings struct {
	counts   map[string]int32 // FindingSeverityCounts, for the whole image
	basic    []ecrtypes.ImageScanFinding
	enhanced []ecrtypes.EnhancedImageScanFinding
	complete bool // false when the page limit cut the list short
}

// collectFindings reads every page of findings, starting from first.
func (p *ECRProvider) collectFindings(ctx context.Context, registryID, repoName string, imageID ecrtypes.ImageIdentifier, first *ecr.DescribeImageScanFindingsOutput) (*ecrFindings, error) {
	f := &ecrFindings{complete: true}
	out := first
	for page := 1; ; page++ {
		if out.ImageScanFindings != nil {
			if f.counts == nil {
				f.counts = out.ImageScanFindings.FindingSeverityCounts
			}
			f.basic = append(f.basic, out.ImageScanFindings.Findings...)
			f.enhanced = append(f.enhanced, out.ImageScanFindings.EnhancedFindings...)
		}
		if out.NextToken == nil || *out.NextToken == "" {
			return f, nil
		}
		if page >= maxECRFindingPages {
			f.complete = false
			return f, nil
		}
		var err error
		out, err = p.client.DescribeImageScanFindings(ctx, &ecr.DescribeImageScanFindingsInput{
			RegistryId:     aws.String(registryID),
			RepositoryName: aws.String(repoName),
			ImageId:        &imageID,
			MaxResults:     aws.Int32(1000),
			NextToken:      out.NextToken,
		})
		if err != nil {
			return nil, fmt.Errorf("describe ECR scan findings (page %d): %w", page+1, err)
		}
	}
}

func (p *ECRProvider) buildResult(f *ecrFindings) (*ScanResult, error) {
	var findings []Finding
	// Enhanced scanning (Amazon Inspector) reports fixed versions and
	// language packages; basic scanning reports OS packages without fixes.
	fixInfo := len(f.enhanced) > 0
	for _, e := range f.enhanced {
		findings = append(findings, enhancedFindings(e)...)
	}
	for _, b := range f.basic {
		findings = append(findings, basicFinding(b))
	}

	if !f.complete || (len(findings) == 0 && len(f.counts) > 0) {
		// The list doesn't cover the image: take the counts ECR reports.
		// They can't say what is fixable.
		var counts SeverityCounts
		for sev, n := range f.counts {
			for i := int32(0); i < n; i++ {
				counts.add(normalizeSeverity(sev))
			}
		}
		listed := prepareFindings(findings)
		return p.policy.resultFrom(Summary{SeverityCounts: counts}, listed, false, "")
	}
	return p.policy.result(findings, fixInfo, "")
}

func basicFinding(b ecrtypes.ImageScanFinding) Finding {
	f := Finding{
		ID:       aws.ToString(b.Name),
		Severity: string(b.Severity),
		URL:      aws.ToString(b.Uri),
		Class:    ClassOS, // basic scanning covers OS packages only
	}
	for _, a := range b.Attributes {
		switch aws.ToString(a.Key) {
		case "package_name":
			f.Pkg = aws.ToString(a.Value)
		case "package_version":
			f.Installed = aws.ToString(a.Value)
		}
	}
	return f
}

// enhancedFindings turns one Inspector finding into one Finding per
// vulnerable package.
func enhancedFindings(e ecrtypes.EnhancedImageScanFinding) []Finding {
	d := e.PackageVulnerabilityDetails
	if d == nil {
		return nil
	}
	base := Finding{
		ID:       aws.ToString(d.VulnerabilityId),
		Severity: aws.ToString(e.Severity),
		Title:    aws.ToString(e.Title),
		URL:      aws.ToString(d.SourceUrl),
	}
	if base.ID == "" {
		base.ID = aws.ToString(e.Title)
	}
	var out []Finding
	for _, vp := range d.VulnerablePackages {
		f := base
		f.Pkg = aws.ToString(vp.Name)
		f.Installed = aws.ToString(vp.Version)
		if r := aws.ToString(vp.Release); r != "" && f.Installed != "" {
			f.Installed += "-" + r
		}
		f.Fixed = aws.ToString(vp.FixedInVersion)
		if f.Fixed == "NotAvailable" {
			f.Fixed = ""
		}
		f.Target = aws.ToString(vp.FilePath)
		if strings.EqualFold(aws.ToString(vp.PackageManager), "OS") {
			f.Class = ClassOS
		} else {
			f.Class = ClassLang
		}
		out = append(out, f)
	}
	if len(out) == 0 {
		out = append(out, base)
	}
	return out
}

// startErrIgnorable tells which StartImageScan errors still leave results to
// poll for: a scan already running, the daily per-image limit, and the
// refusal of registries that use enhanced scanning, which scans on push.
func startErrIgnorable(err error) bool {
	switch apiErrorCode(err) {
	case "ScanAlreadyInProgressException", "LimitExceededException", "ValidationException", "UnsupportedImageTypeException":
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "ScanAlreadyInProgress") || strings.Contains(msg, "LimitExceededException")
}

func apiErrorCode(err error) string {
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		return apiErr.ErrorCode()
	}
	return ""
}

// parseImageRef splits an ECR image ref into (registryID, repositoryName, imageIdentifier).
// Supports both digest (@sha256:...) and tag (:tag) forms.
// Example: "123456789012.dkr.ecr.us-east-1.amazonaws.com/canette/proj/app@sha256:abc"
func parseImageRef(imageRef string) (registryID, repoName string, imgID ecrtypes.ImageIdentifier, err error) {
	// Split off the host
	slashIdx := strings.Index(imageRef, "/")
	if slashIdx < 0 {
		return "", "", imgID, fmt.Errorf("invalid image ref (no /): %s", imageRef)
	}
	host := imageRef[:slashIdx]
	rest := imageRef[slashIdx+1:]

	// Extract 12-digit registry ID from host prefix
	re := regexp.MustCompile(`^(\d{12})\.dkr\.ecr\.`)
	m := re.FindStringSubmatch(host)
	if len(m) < 2 {
		return "", "", imgID, fmt.Errorf("cannot parse ECR registry ID from: %s", host)
	}
	registryID = m[1]

	// Split repository name from digest or tag
	if at := strings.LastIndex(rest, "@"); at >= 0 {
		repoName = rest[:at]
		imgID.ImageDigest = aws.String(rest[at+1:])
	} else if colon := strings.LastIndex(rest, ":"); colon >= 0 {
		repoName = rest[:colon]
		imgID.ImageTag = aws.String(rest[colon+1:])
	} else {
		repoName = rest
	}

	if repoName == "" {
		return "", "", imgID, fmt.Errorf("empty repository name in image ref: %s", imageRef)
	}
	return registryID, repoName, imgID, nil
}

func parseECRRegion(imageRepo string) (string, error) {
	re := regexp.MustCompile(`\.ecr\.([a-z0-9-]+)\.amazonaws\.com`)
	m := re.FindStringSubmatch(imageRepo)
	if len(m) < 2 {
		return "", fmt.Errorf("cannot parse ECR region from: %s", imageRepo)
	}
	return m[1], nil
}

func safeStatusDesc(s *ecrtypes.ImageScanStatus) string {
	if s == nil {
		return "unknown"
	}
	if s.Description != nil {
		return *s.Description
	}
	return string(s.Status)
}
