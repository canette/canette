package main

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"canette.dev/lib/canetteyaml"
	"github.com/invopop/jsonschema"
)

// schemas returns the build and resources nodes of both generated schemas.
func schemas(t *testing.T) map[string]*jsonschema.Schema {
	t.Helper()
	r, err := newReflector("../../packages/golib")
	if err != nil {
		t.Fatal(err)
	}
	app := templateSchema(r).Properties.Value("apps").Items
	return map[string]*jsonschema.Schema{
		"canette.json":          canetteSchema(r),
		"canette-template.json": app,
	}
}

func matches(s *jsonschema.Schema, v string) bool {
	if s.MaxLength != nil && uint64(len(v)) > *s.MaxLength {
		return false
	}
	return s.Pattern == "" || regexp.MustCompile(s.Pattern).MatchString(v)
}

// The schema must accept and reject the same build values as
// BuildSpec.Validate, so a config that passes the schema never fails the build.
func TestBuildConstraintsMatchValidator(t *testing.T) {
	keys := []struct {
		key  string
		want bool
	}{
		{"NODE_ENV", true},
		{"_PRIVATE", true},
		{strings.Repeat("A", canetteyaml.MaxArgKeyLen), true},
		{"MY-ARG", false},
		{"1FOO", false},
		{"FOO=BAR", false},
		{"", false},
		{strings.Repeat("A", canetteyaml.MaxArgKeyLen+1), false},
	}
	values := []struct {
		value string
		want  bool
	}{
		{strings.Repeat("v", canetteyaml.MaxBuildValueLen), true},
		{strings.Repeat("v", canetteyaml.MaxBuildValueLen+1), false},
	}
	paths := []struct {
		path string
		want bool
	}{
		{"./src", true},
		{"docker/App.dockerfile", true},
		{"$(ls)", false},
		{"./app;rm -rf /", false},
		{".\nEVIL=1", false},
		{strings.Repeat("a", canetteyaml.MaxBuildValueLen+1), false},
	}

	for name, s := range schemas(t) {
		build := s.Properties.Value("build")
		args := build.Properties.Value("args")

		for _, tc := range keys {
			schemaOK := matches(args.PropertyNames, tc.key)
			validatorOK := canetteyaml.BuildSpec{Args: map[string]string{tc.key: "v"}}.Validate() == nil
			if schemaOK != tc.want || validatorOK != tc.want {
				t.Errorf("%s: args key %q: schema=%v validator=%v, want %v", name, tc.key, schemaOK, validatorOK, tc.want)
			}
		}

		str := args.AdditionalProperties.AnyOf[0]
		for _, tc := range values {
			schemaOK := matches(str, tc.value)
			validatorOK := canetteyaml.BuildSpec{Args: map[string]string{"KEY": tc.value}}.Validate() == nil
			if schemaOK != tc.want || validatorOK != tc.want {
				t.Errorf("%s: args value of length %d: schema=%v validator=%v, want %v", name, len(tc.value), schemaOK, validatorOK, tc.want)
			}
		}

		for _, n := range []int{canetteyaml.MaxArgCount, canetteyaml.MaxArgCount + 1} {
			many := make(map[string]string, n)
			for i := range n {
				many[fmt.Sprintf("ARG_%d", i)] = "v"
			}
			schemaOK := uint64(n) <= *args.MaxProperties
			validatorOK := canetteyaml.BuildSpec{Args: many}.Validate() == nil
			if schemaOK != validatorOK {
				t.Errorf("%s: %d args: schema=%v validator=%v", name, n, schemaOK, validatorOK)
			}
		}

		for _, field := range []string{"context", "dockerfile"} {
			p := build.Properties.Value(field)
			for _, tc := range paths {
				spec := canetteyaml.BuildSpec{Context: tc.path}
				if field == "dockerfile" {
					spec = canetteyaml.BuildSpec{Dockerfile: tc.path}
				}
				schemaOK := matches(p, tc.path)
				validatorOK := spec.Validate() == nil
				if schemaOK != tc.want || validatorOK != tc.want {
					t.Errorf("%s: build.%s %q: schema=%v validator=%v, want %v", name, field, tc.path, schemaOK, validatorOK, tc.want)
				}
			}
		}
	}
}

// cpu and memory accept bare numbers (YAML decodes them to strings) and
// strings in the Kubernetes quantity format, and the schema agrees with
// ResourceConfig.Validate. One rule is validator-only and not checked here: the
// schema accepts the string "0", and the deploy fails with a clear message.
func TestResourceQuantities(t *testing.T) {
	cases := []struct {
		value string
		want  bool
	}{
		{"100m", true},
		{"1", true},
		{"0.5", true},
		{"128Mi", true},
		{"1Gi", true},
		{"1G", true},
		{"1e3", true},
		{"512MB", false},
		{"1GB", false},
		{"1e+09", true},
		{"1..2", false},
		{"5Kii", false},
		{"-1", false},
		{"lots", false},
		{"", false},
	}
	for name, s := range schemas(t) {
		res := s.Properties.Value("resources")
		for _, kind := range []string{"requests", "limits"} {
			for _, field := range []string{"cpu", "memory"} {
				q := res.Properties.Value(kind).Properties.Value(field)
				if len(q.AnyOf) != 2 || q.AnyOf[0].Type != "string" || q.AnyOf[1].Type != "number" {
					t.Fatalf("%s: resources.%s.%s should accept a string or a number, got %+v", name, kind, field, q)
				}
				for _, tc := range cases {
					if got := matches(q.AnyOf[0], tc.value); got != tc.want {
						t.Errorf("%s: resources.%s.%s %q: schema=%v, want %v", name, kind, field, tc.value, got, tc.want)
					}
					if tc.value == "" {
						continue // the validator reads an empty value as absent
					}
					var v canetteyaml.ResourceValues
					if field == "cpu" {
						v.CPU = canetteyaml.Quantity(tc.value)
					} else {
						v.Memory = canetteyaml.Quantity(tc.value)
					}
					cfg := canetteyaml.ResourceConfig{Requests: v}
					if kind == "limits" {
						cfg = canetteyaml.ResourceConfig{Limits: v}
					}
					if got := cfg.Validate() == nil; got != tc.want {
						t.Errorf("%s: resources.%s.%s %q: validator=%v, want %v", name, kind, field, tc.value, got, tc.want)
					}
				}
			}
		}
	}
}

// `command: [sleep, 3600]` is valid: 3600 decodes to the string "3600".
func TestCommandAcceptsScalars(t *testing.T) {
	for name, s := range schemas(t) {
		items := s.Properties.Value("runtime").Properties.Value("command").Items
		types := []string{}
		for _, sub := range items.AnyOf {
			types = append(types, sub.Type)
		}
		if strings.Join(types, ",") != "string,number,boolean" {
			t.Errorf("%s: runtime.command items accept %v, want string, number and boolean", name, types)
		}
	}
}

// The schema must agree with SecuritySpec.Validate on the values it can
// express. Validator-only rules (no "/", clean paths) are not checked here:
// the schema accepts those values and the deploy fails with a clear message.
func TestSecurityConstraintsMatchValidator(t *testing.T) {
	users := []struct {
		uid  int64
		want bool
	}{
		{1, true},
		{10001, true},
		{canetteyaml.MaxID, true},
		{0, false},
		{-1, false},
		{canetteyaml.MaxID + 1, false},
	}
	paths := []struct {
		path string
		want bool
	}{
		{"/tmp", true},
		{"/app/.next/cache", true},
		{"tmp", false},
		{"./tmp", false},
		{"/my dir", false},
		{"/tmp;rm", false},
		{"/" + strings.Repeat("a", canetteyaml.MaxBuildValueLen), false},
	}

	for name, s := range schemas(t) {
		sec := s.Properties.Value("security")
		if sec == nil {
			t.Fatalf("%s: no security property", name)
		}
		user := sec.Properties.Value("user")
		for _, tc := range users {
			lo, _ := user.Minimum.Int64()
			hi, _ := user.Maximum.Int64()
			schemaOK := tc.uid >= lo && tc.uid <= hi
			uid := tc.uid
			validatorOK := canetteyaml.SecuritySpec{User: &uid}.Validate() == nil
			if schemaOK != tc.want || validatorOK != tc.want {
				t.Errorf("%s: user %d: schema=%v validator=%v, want %v", name, tc.uid, schemaOK, validatorOK, tc.want)
			}
		}

		wp := sec.Properties.Value("writable_paths")
		for _, tc := range paths {
			schemaOK := matches(wp.Items, tc.path)
			validatorOK := canetteyaml.SecuritySpec{WritablePaths: []string{tc.path}}.Validate() == nil
			if schemaOK != tc.want || validatorOK != tc.want {
				t.Errorf("%s: writable path %q: schema=%v validator=%v, want %v", name, tc.path, schemaOK, validatorOK, tc.want)
			}
		}
		if !wp.UniqueItems || *wp.MaxItems != uint64(canetteyaml.MaxWritablePaths) {
			t.Errorf("%s: writable_paths uniqueItems=%v maxItems=%v", name, wp.UniqueItems, *wp.MaxItems)
		}
	}
}

// The schema must agree with HealthcheckSpec.Validate: type is http or tcp,
// and a tcp check has no path.
func TestHealthcheckConstraintsMatchValidator(t *testing.T) {
	cases := []struct {
		spec canetteyaml.HealthcheckSpec
		want bool
	}{
		{canetteyaml.HealthcheckSpec{}, true},
		{canetteyaml.HealthcheckSpec{Path: "/healthz"}, true},
		{canetteyaml.HealthcheckSpec{Type: "http", Path: "/healthz"}, true},
		{canetteyaml.HealthcheckSpec{Type: "tcp"}, true},
		{canetteyaml.HealthcheckSpec{Type: "tcp", Path: "/healthz"}, false},
		{canetteyaml.HealthcheckSpec{Type: "exec"}, false},
	}
	for name, s := range schemas(t) {
		hc := s.Properties.Value("healthcheck")
		if hc == nil || hc.If == nil || hc.Then == nil || hc.Then.Not == nil {
			t.Fatalf("%s: healthcheck has no tcp/path rule", name)
		}
		tcpConst := hc.If.Properties.Value("type").Const
		for _, tc := range cases {
			schemaOK := slices.Contains(hc.Properties.Value("type").Enum, any(tc.spec.Type)) || tc.spec.Type == ""
			if tc.spec.Type == tcpConst && slices.Equal(hc.Then.Not.Required, []string{"path"}) && tc.spec.Path != "" {
				schemaOK = false
			}
			validatorOK := tc.spec.Validate() == nil
			if schemaOK != tc.want || validatorOK != tc.want {
				t.Errorf("%s: %+v: schema=%v validator=%v, want %v", name, tc.spec, schemaOK, validatorOK, tc.want)
			}
		}
	}
}
