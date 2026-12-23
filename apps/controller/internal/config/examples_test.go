package config

import (
	"os"
	"path/filepath"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestExampleTemplates checks that every app in examples/templates resolves
// to hardened mode the way the controller reads it at deploy time, with a
// valid healthcheck where it sets one. Each app
// entry is passed as a whole: ResolveSecurity reads only the security block,
// and ParseRuntimeConfig ignores the template's own fields. The API test
// apps/api/tests/examples/templates.test.ts checks the template format.
func TestExampleTemplates(t *testing.T) {
	dir := filepath.Join("..", "..", "..", "..", "examples", "templates")
	files, err := filepath.Glob(filepath.Join(dir, "*.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatalf("no example templates in %s", dir)
	}
	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			var tmpl struct {
				Apps []yaml.Node `yaml:"apps"`
			}
			if err := yaml.Unmarshal(data, &tmpl); err != nil {
				t.Fatal(err)
			}
			if len(tmpl.Apps) == 0 {
				t.Fatal("template has no apps")
			}
			for i := range tmpl.Apps {
				out, err := yaml.Marshal(&tmpl.Apps[i])
				if err != nil {
					t.Fatal(err)
				}
				cfg, err := ParseRuntimeConfig(string(out))
				if err != nil {
					t.Errorf("app %d: runtime config: %v", i+1, err)
				}
				if cfg.Healthcheck != nil {
					if err := cfg.Healthcheck.Validate(); err != nil {
						t.Errorf("app %d: %v", i+1, err)
					}
				}
				h, warnings, err := ResolveSecurity(string(out))
				if err != nil {
					t.Errorf("app %d: security: %v", i+1, err)
					continue
				}
				if h == nil {
					t.Errorf("app %d: not hardened", i+1)
				}
				if len(warnings) > 0 {
					t.Errorf("app %d: warnings: %v", i+1, warnings)
				}
			}
		})
	}
}
