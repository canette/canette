package canetteyaml

import (
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func mustDecode(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := yaml.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("decode %q: %v", s, err)
	}
	return m
}

func TestMergeConfig(t *testing.T) {
	tests := []struct {
		name, stored, repo, want string
	}{
		{
			name:   "a repo file with only build keeps every stored runtime field",
			stored: "security:\n  hardened: true\nreplicas: 2\nresources:\n  limits:\n    memory: 1Gi\n",
			repo:   "build:\n  dockerfile: Dockerfile.prod\n",
			want:   "build:\n  dockerfile: Dockerfile.prod\nsecurity:\n  hardened: true\nreplicas: 2\nresources:\n  limits:\n    memory: 1Gi\n",
		},
		{
			name:   "mappings merge key by key and the repo wins on conflicts",
			stored: "env:\n  A: stored\n  B: stored\nresources:\n  requests:\n    cpu: 100m\n  limits:\n    cpu: 500m\n",
			repo:   "env:\n  B: repo\n  C: repo\nresources:\n  limits:\n    cpu: \"1\"\n",
			want:   "env:\n  A: stored\n  B: repo\n  C: repo\nresources:\n  requests:\n    cpu: 100m\n  limits:\n    cpu: \"1\"\n",
		},
		{
			name:   "lists are replaced, not appended",
			stored: "runtime:\n  command: [node, a.js]\nsecurity:\n  hardened: true\n  writable_paths: [/tmp, /cache]\n",
			repo:   "runtime:\n  command: [node, b.js]\nsecurity:\n  writable_paths: []\n",
			want:   "runtime:\n  command: [node, b.js]\nsecurity:\n  hardened: true\n  writable_paths: []\n",
		},
		{
			name:   "a null in the repo file keeps the stored value",
			stored: "security:\n  hardened: true\nreplicas: 2\n",
			repo:   "security:\nreplicas: ~\n",
			want:   "security:\n  hardened: true\nreplicas: 2\n",
		},
		{
			name:   "the repo can turn hardened mode on",
			stored: "replicas: 2\n",
			repo:   "security:\n  hardened: true\n",
			want:   "replicas: 2\nsecurity:\n  hardened: true\n",
		},
		{
			name:   "aliases and merge keys are resolved before merging",
			stored: "base: &b\n  memory: 256Mi\nresources:\n  limits: *b\n",
			repo:   "resources:\n  limits:\n    <<: {cpu: 250m}\n",
			want:   "base:\n  memory: 256Mi\nresources:\n  limits:\n    memory: 256Mi\n    cpu: 250m\n",
		},
		{
			name:   "non-string keys merge as strings",
			stored: "security:\n  hardened: true\n",
			repo:   "1: x\nenv:\n  2: y\n",
			want:   "\"1\": x\nenv:\n  \"2\": y\nsecurity:\n  hardened: true\n",
		},
		{
			name:   "unknown fields survive",
			stored: "future_field: 1\n",
			repo:   "other_future: {x: y}\n",
			want:   "future_field: 1\nother_future: {x: y}\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := MergeConfig(tt.stored, tt.repo)
			if err != nil {
				t.Fatalf("MergeConfig: %v", err)
			}
			if g, w := mustDecode(t, got), mustDecode(t, tt.want); !reflect.DeepEqual(g, w) {
				t.Errorf("merged:\n%s\nwant (as data):\n%s", got, tt.want)
			}
		})
	}
}

func TestMergeConfig_OneSideEmptyIsReturnedVerbatim(t *testing.T) {
	repo := "# comment kept\nbuild:\n  dockerfile: Dockerfile\n"
	for _, stored := range []string{"", "  \n", "~\n", "# only a comment\n"} {
		got, err := MergeConfig(stored, repo)
		if err != nil || got != repo {
			t.Errorf("stored %q: got %q, %v; want the repo file unchanged", stored, got, err)
		}
	}
	stored := "# stored\nreplicas: 2\n"
	for _, r := range []string{"", "~\n", "# nothing\n"} {
		got, err := MergeConfig(stored, r)
		if err != nil || got != stored {
			t.Errorf("repo %q: got %q, %v; want the stored config unchanged", r, got, err)
		}
	}
}

func TestMergeConfig_RejectsNonMappings(t *testing.T) {
	for _, tc := range []struct{ stored, repo, side string }{
		{"- a\n- b\n", "replicas: 1\n", "stored"},
		{"replicas: [\n", "replicas: 1\n", "stored"},
		{"replicas: 1\n", "just a string\n", "canette.yaml"},
		{"replicas: 1\n", "- a\n", "canette.yaml"},
	} {
		_, err := MergeConfig(tc.stored, tc.repo)
		if err == nil || !strings.Contains(err.Error(), tc.side) {
			t.Errorf("MergeConfig(%q, %q) = %v, want an error naming %q", tc.stored, tc.repo, err, tc.side)
		}
	}
}

func TestCheckSecurityOverride(t *testing.T) {
	tests := []struct {
		name, stored, repo string
		wantField          string // empty: no error
	}{
		{"repo without security", "security: {hardened: true}", "build: {dockerfile: Dockerfile}", ""},
		{"repo turns hardened off", "security: {hardened: true}", "security: {hardened: false}", "security.hardened: false"},
		{"repo makes rootfs writable", "security: {hardened: true}", "security: {read_only_root_filesystem: false}", "security.read_only_root_filesystem: false"},
		{"repo repeats a writable rootfs the stored config allows", "security: {hardened: true, read_only_root_filesystem: false}", "security: {read_only_root_filesystem: false}", ""},
		{"repo tightens", "security: {hardened: true, read_only_root_filesystem: false}", "security: {read_only_root_filesystem: true}", ""},
		{"repo changes user and writable paths", "security: {hardened: true}", "security: {user: 1000, writable_paths: []}", ""},
		{"stored not hardened", "security: {hardened: false}", "security: {hardened: false, read_only_root_filesystem: false}", ""},
		{"no stored config", "", "security: {hardened: true, read_only_root_filesystem: false}", ""},
		{"invalid repo block is left to the controller", "security: {hardened: true}", "security: {hardened: maybe}", ""},
		{"invalid stored YAML", "security: [", "security: {hardened: false}", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CheckSecurityOverride(tt.stored, tt.repo)
			switch {
			case tt.wantField == "" && err != nil:
				t.Errorf("unexpected error: %v", err)
			case tt.wantField != "" && (err == nil || !strings.Contains(err.Error(), tt.wantField)):
				t.Errorf("error = %v, want one naming %q", err, tt.wantField)
			}
		})
	}
}

func TestCheckMergedSecurity(t *testing.T) {
	hardened := "security:\n  hardened: true\n"
	tests := []struct {
		name, stored, merged string
		wantErr              bool
	}{
		{"kept", hardened, "security:\n  hardened: true\nreplicas: 1\n", false},
		{"block dropped", hardened, "replicas: 1\n", true},
		{"turned off", hardened, "security:\n  hardened: false\n", true},
		{"hardened key dropped", hardened, "security:\n  user: 1000\n", true},
		{"rootfs made writable", hardened, "security:\n  hardened: true\n  read_only_root_filesystem: false\n", true},
		{"rootfs writable in both", "security:\n  hardened: true\n  read_only_root_filesystem: false\n", "security:\n  hardened: true\n  read_only_root_filesystem: false\n", false},
		{"invalid block is left to the controller", hardened, "security:\n  hardened: maybe\n", false},
		{"stored not hardened", "replicas: 1\n", "replicas: 1\n", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := CheckMergedSecurity(tt.stored, tt.merged); (err != nil) != tt.wantErr {
				t.Errorf("err = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestLayerRepoConfig(t *testing.T) {
	t.Run("an empty repo file returns the stored config unchanged", func(t *testing.T) {
		stored := "# kept\nreplicas: 2\n"
		for _, repo := range []string{"", "  \n"} {
			got, err := LayerRepoConfig(stored, repo)
			if err != nil || got != stored {
				t.Errorf("LayerRepoConfig(stored, %q) = %q, %v; want stored unchanged", repo, got, err)
			}
		}
	})

	t.Run("a redeploy keeps the repo file and takes the current stored config", func(t *testing.T) {
		// The stored config changed since the build; the repo file is the
		// one the redeployed deployment was built from.
		stored := "replicas: 3\n"
		repo := "healthcheck:\n  path: /healthz\nsecurity:\n  hardened: true\n"
		got, err := LayerRepoConfig(stored, repo)
		if err != nil {
			t.Fatal(err)
		}
		want := "replicas: 3\nhealthcheck:\n  path: /healthz\nsecurity:\n  hardened: true\n"
		if !reflect.DeepEqual(mustDecode(t, got), mustDecode(t, want)) {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	t.Run("a repo file that turns hardened mode off fails", func(t *testing.T) {
		_, err := LayerRepoConfig("security:\n  hardened: true\n", "security:\n  hardened: false\n")
		if err == nil || !strings.Contains(err.Error(), "security.hardened: false") {
			t.Errorf("err = %v, want the hardened-mode override refused", err)
		}
	})

	t.Run("a side that isn't a mapping fails", func(t *testing.T) {
		if _, err := LayerRepoConfig("replicas: 2\n", "- a\n- b\n"); err == nil {
			t.Error("err = nil, want an error for a repo file that is a list")
		}
	})

	// The builder stores the merged result in canette_config, and the
	// controller layers the same repo file over it again.
	t.Run("layering the same repo file twice equals once", func(t *testing.T) {
		for _, c := range []struct{ stored, repo string }{
			{"replicas: 2\n", "build:\n  dockerfile: Dockerfile.prod\n"},
			{"env:\n  A: stored\n  B: stored\n", "env:\n  B: repo\n  C: repo\n"},
			{"runtime:\n  command: [node, a.js]\n", "runtime:\n  command: [node, b.js]\n"},
			{"security:\n  hardened: true\nreplicas: 2\n", "security:\nreplicas: ~\n"},
			{"replicas: 2\n", "security:\n  hardened: true\n  writable_paths: []\n"},
			{"security:\n  hardened: true\n", "security:\n  read_only_root_filesystem: true\n  user: 1000\n"},
			{"", "healthcheck:\n  path: /\n"},
		} {
			once, err := LayerRepoConfig(c.stored, c.repo)
			if err != nil {
				t.Fatalf("LayerRepoConfig(%q, %q): %v", c.stored, c.repo, err)
			}
			twice, err := LayerRepoConfig(once, c.repo)
			if err != nil {
				t.Fatalf("LayerRepoConfig(%q, %q) a second time: %v", once, c.repo, err)
			}
			if !reflect.DeepEqual(mustDecode(t, once), mustDecode(t, twice)) {
				t.Errorf("stored %q, repo %q: once %q, twice %q", c.stored, c.repo, once, twice)
			}
		}
	})
}
