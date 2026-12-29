package config

import (
	"testing"

	"gopkg.in/yaml.v3"
)

func TestParseBuildSpec(t *testing.T) {
	input := `
build:
  dockerfile: docker/Prod.dockerfile
  context: ./src
  args:
    NODE_ENV: production
`
	var cfg CanetteConfig
	if err := yaml.Unmarshal([]byte(input), &cfg); err != nil {
		t.Fatalf("unexpected parse error: %v", err)
	}

	if cfg.Build.Dockerfile != "docker/Prod.dockerfile" {
		t.Errorf("Dockerfile = %q, want %q", cfg.Build.Dockerfile, "docker/Prod.dockerfile")
	}
	if cfg.Build.Context != "./src" {
		t.Errorf("Context = %q, want %q", cfg.Build.Context, "./src")
	}
	if cfg.Build.Args["NODE_ENV"] != "production" {
		t.Errorf("Args[NODE_ENV] = %q, want %q", cfg.Build.Args["NODE_ENV"], "production")
	}
}

func TestCheckResources(t *testing.T) {
	cases := []struct {
		name, yaml string
		wantErr    bool
	}{
		{"valid", "resources: {limits: {cpu: 1, memory: 1Gi}}", false},
		{"no resources", "build: {context: .}", false},
		{"invalid quantity", "resources: {limits: {memory: 2GB}}", true},
		// Left to the controller, like every runtime field of the wrong type.
		{"wrong type", "resources: [1, 2]", false},
		{"not YAML", "a: [", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := CheckResources([]byte(tc.yaml)); (err != nil) != tc.wantErr {
				t.Errorf("err = %v, want error: %v", err, tc.wantErr)
			}
		})
	}
}
