package store

import (
	"context"
	"strings"
	"testing"
)

// GetAppConfig reads only the deployment row, so these need no database.
func TestGetAppConfigHealthcheck(t *testing.T) {
	tests := []struct {
		name     string
		yaml     string
		want     *Healthcheck
		wantWarn string
	}{
		{"absent", "replicas: 1\n", nil, ""},
		{"empty block defaults to http", "healthcheck: {}\n",
			&Healthcheck{Type: "http", Path: "/", Port: 3000, InitialDelaySeconds: 5, PeriodSeconds: 10}, ""},
		{"http", "healthcheck:\n  path: /healthz\n  port: 4000\n  initial_delay: 0\n  period: 15\n",
			&Healthcheck{Type: "http", Path: "/healthz", Port: 4000, InitialDelaySeconds: 0, PeriodSeconds: 15}, ""},
		{"tcp uses the app port", "runtime:\n  port: 5432\nhealthcheck:\n  type: tcp\n",
			&Healthcheck{Type: "tcp", Port: 5432, InitialDelaySeconds: 5, PeriodSeconds: 10}, ""},
		{"tcp with own port", "healthcheck:\n  type: tcp\n  port: 6379\n  period: 5\n",
			&Healthcheck{Type: "tcp", Port: 6379, InitialDelaySeconds: 5, PeriodSeconds: 5}, ""},
		{"tcp with path warns", "healthcheck:\n  type: tcp\n  path: /healthz\n", nil, "healthcheck.path is only used by an http check"},
		{"unknown type warns", "healthcheck:\n  type: exec\n", nil, `healthcheck.type "exec" is not supported`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := (&Store{}).GetAppConfig(context.Background(), DeployingDeployment{CanetteConfig: tc.yaml})
			if err != nil {
				t.Fatalf("GetAppConfig: %v", err)
			}
			switch {
			case tc.want == nil && cfg.Healthcheck != nil:
				t.Errorf("healthcheck = %+v, want none", *cfg.Healthcheck)
			case tc.want != nil && (cfg.Healthcheck == nil || *cfg.Healthcheck != *tc.want):
				t.Errorf("healthcheck = %+v, want %+v", cfg.Healthcheck, *tc.want)
			}
			warnings := strings.Join(cfg.ConfigWarnings, "\n")
			if tc.wantWarn == "" && warnings != "" {
				t.Errorf("unexpected warnings: %s", warnings)
			}
			if tc.wantWarn != "" && !strings.Contains(warnings, tc.wantWarn) {
				t.Errorf("warnings = %q, want one containing %q", warnings, tc.wantWarn)
			}
		})
	}
}
