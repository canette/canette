package config

import (
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/api/resource"

	"canette.dev/lib/canetteyaml"
)

func resources(cpuReq, memReq, cpuLim, memLim canetteyaml.Quantity) canetteyaml.ResourceConfig {
	return canetteyaml.ResourceConfig{
		Requests: canetteyaml.ResourceValues{CPU: cpuReq, Memory: memReq},
		Limits:   canetteyaml.ResourceValues{CPU: cpuLim, Memory: memLim},
	}
}

func TestCheckResources(t *testing.T) {
	max, err := ParseMaxResources("2", "4Gi", "5")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name     string
		res      canetteyaml.ResourceConfig
		replicas int
		max      MaxResources
		want     string // empty for no error
	}{
		{"defaults", resources("100m", "128Mi", "500m", "512Mi"), 1, max, ""},
		{"at the max", resources("2", "4Gi", "2000m", "4096Mi"), 5, max, ""},
		{"request equals limit in other units", resources("1000m", "1Gi", "1", "1024Mi"), 1, max, ""},
		{"bad format", resources("100m", "128Mi", "500m", "2GB"), 1, max, `resources.limits.memory: "2GB" is not a valid quantity`},
		{"request above limit", resources("100m", "1Gi", "500m", "512Mi"), 1, max, "resources.requests.memory (1Gi) is greater than resources.limits.memory (512Mi)"},
		{"cpu above max", resources("100m", "128Mi", "2500m", "512Mi"), 1, max, "resources.limits.cpu: 2500m is above the maximum of 2 "},
		{"memory above max", resources("100m", "128Mi", "500m", "8Gi"), 1, max, "resources.limits.memory: 8Gi is above the maximum of 4Gi "},
		{"request above max, no limit", resources("3", "", "", ""), 1, max, "resources.requests.cpu: 3 is above the maximum of 2 "},
		{"replicas above max", resources("100m", "128Mi", "500m", "512Mi"), 6, max, "replicas: 6 is above the maximum of 5 "},
		{"no max", resources("64", "256Gi", "64", "256Gi"), 100, MaxResources{}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := CheckResources(tc.res, tc.replicas, tc.max)
			if tc.want == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestParseMaxResources(t *testing.T) {
	for _, none := range []string{"", "0"} {
		m, err := ParseMaxResources(none, none, none)
		if err != nil || m != (MaxResources{}) {
			t.Errorf("%q: got %+v, %v, want no caps", none, m, err)
		}
	}
	for _, bad := range [][3]string{{"two", "", ""}, {"", "4GB", ""}, {"-1", "", ""}, {"", "", "many"}, {"", "", "-1"}} {
		if _, err := ParseMaxResources(bad[0], bad[1], bad[2]); err == nil {
			t.Errorf("%v: no error", bad)
		}
	}
}

// The format is checked by pattern in canetteyaml, which doesn't depend on
// Kubernetes. Every suffix it accepts must be one Kubernetes parses.
func TestValidQuantitiesParse(t *testing.T) {
	for _, number := range []string{"1", "+1", "1.", ".5", "1.5", "007"} {
		for _, suffix := range []string{"", "n", "u", "m", "k", "M", "G", "T", "P", "E", "Ki", "Mi", "Gi", "Ti", "Pi", "Ei", "e3", "E3", "e+3", "e-3"} {
			q := number + suffix
			if err := resources("", "", "", canetteyaml.Quantity(q)).Validate(); err != nil {
				t.Errorf("Validate: %v", err)
			}
			if _, err := resource.ParseQuantity(q); err != nil {
				t.Errorf("ParseQuantity(%q): %v", q, err)
			}
		}
	}
}
