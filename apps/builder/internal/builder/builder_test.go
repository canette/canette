package builder

import (
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"

	k8sjobs "canette.dev/builder/internal/k8s"
	"canette.dev/builder/internal/scanner"
	"canette.dev/builder/internal/store"
)

func newTestBuilder(imageRepo, registryAuthType string) *Builder {
	return New(
		nil, // store — not used during construction
		nil, // k8s   — not used during construction
		k8sjobs.BuildConfig{
			ImageRepo:        imageRepo,
			RegistryAuthType: registryAuthType,
		},
		nil, // cryptoKey
		zap.NewNop(),
		time.Second,
		1,
		scanner.Config{}, // empty → NoneProvider
	)
}

func TestRegistryAuthTypeResolution(t *testing.T) {
	ecrRepo := "123456789012.dkr.ecr.us-east-1.amazonaws.com/canette/"
	genericRepo := "registry.example.com/canette/"

	tests := []struct {
		name             string
		imageRepo        string
		registryAuthType string // empty = auto-detect
		wantAuthType     string
	}{
		{
			name:         "ECR URL auto-detects irsa",
			imageRepo:    ecrRepo,
			wantAuthType: "irsa",
		},
		{
			name:         "non-ECR URL auto-detects static",
			imageRepo:    genericRepo,
			wantAuthType: "static",
		},
		{
			name:             "explicit irsa overrides ECR auto-detect",
			imageRepo:        ecrRepo,
			registryAuthType: "irsa",
			wantAuthType:     "irsa",
		},
		{
			name:             "explicit static overrides ECR auto-detect",
			imageRepo:        ecrRepo,
			registryAuthType: "static",
			wantAuthType:     "static",
		},
		{
			name:             "explicit irsa overrides non-ECR auto-detect",
			imageRepo:        genericRepo,
			registryAuthType: "irsa",
			wantAuthType:     "irsa",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			b := newTestBuilder(tc.imageRepo, tc.registryAuthType)

			if got := b.cfg.RegistryAuthType; got != tc.wantAuthType {
				t.Errorf("cfg.RegistryAuthType = %q, want %q", got, tc.wantAuthType)
			}
			if got := b.registryConfig.AuthType; got != tc.wantAuthType {
				t.Errorf("registryConfig.AuthType = %q, want %q", got, tc.wantAuthType)
			}
		})
	}
}

func TestPinnedRef(t *testing.T) {
	const digest = "sha256:abc"
	for in, want := range map[string]string{
		"registry.example.com/p/app:git-1234567":            "registry.example.com/p/app@sha256:abc",
		"registry.example.com:5000/p/app:git-1234567":       "registry.example.com:5000/p/app@sha256:abc",
		"registry.example.com:5000/p/app":                   "registry.example.com:5000/p/app@sha256:abc",
		"registry.example.com/p/app:git-1234567@sha256:old": "registry.example.com/p/app@sha256:abc",
	} {
		if got := pinnedRef(in, digest); got != want {
			t.Errorf("pinnedRef(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestEffectiveCanetteConfig(t *testing.T) {
	newDep := func(stored string) store.PendingDeployment {
		return store.PendingDeployment{ID: "dep-1", CanetteConfig: stored}
	}

	t.Run("keeps the stored security block", func(t *testing.T) {
		got, err := effectiveCanetteConfig(newDep("security:\n  hardened: true\n"), "build:\n  dockerfile: Dockerfile\n")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(got, "hardened: true") || !strings.Contains(got, "dockerfile: Dockerfile") {
			t.Errorf("merged config lost a layer:\n%s", got)
		}
	})

	t.Run("a non-string key in the repo file doesn't drop hardening", func(t *testing.T) {
		got, err := effectiveCanetteConfig(newDep("security:\n  hardened: true\n"), "1: x\nbuild:\n  dockerfile: Dockerfile\n")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(got, "hardened: true") {
			t.Errorf("merged config lost hardened mode:\n%s", got)
		}
	})

	t.Run("fails when the repo file turns hardened mode off", func(t *testing.T) {
		_, err := effectiveCanetteConfig(newDep("security:\n  hardened: true\n"), "security:\n  hardened: false\n")
		if err == nil || !strings.Contains(err.Error(), "security.hardened: false") {
			t.Fatalf("err = %v, want the hardened mismatch", err)
		}
	})

	t.Run("fails closed when the two can't be combined", func(t *testing.T) {
		for _, tc := range []struct{ stored, repo string }{
			{"- not a mapping\n", "replicas: 2\n"},
			{"security:\n  hardened: true\n", "- not a mapping\n"},
		} {
			if _, err := effectiveCanetteConfig(newDep(tc.stored), tc.repo); err == nil {
				t.Errorf("stored %q, repo %q: no error, want the deployment to fail", tc.stored, tc.repo)
			}
		}
	})
}
