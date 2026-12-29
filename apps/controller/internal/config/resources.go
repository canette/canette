package config

import (
	"fmt"
	"strconv"

	"k8s.io/apimachinery/pkg/api/resource"

	"canette.dev/lib/canetteyaml"
)

// MaxResources caps what one app may ask for (controller.maxResources in the
// Helm values). A nil quantity or 0 replicas means no cap.
type MaxResources struct {
	CPU      *resource.Quantity
	Memory   *resource.Quantity
	Replicas int
}

// ParseMaxResources parses the caps from their Helm values. An empty value or
// 0 means no cap.
func ParseMaxResources(cpu, memory, replicas string) (MaxResources, error) {
	var m MaxResources
	for _, f := range []struct {
		name, value string
		dst         **resource.Quantity
	}{
		{"cpu", cpu, &m.CPU},
		{"memory", memory, &m.Memory},
	} {
		if f.value == "" {
			continue
		}
		q, err := resource.ParseQuantity(f.value)
		if err != nil || q.Sign() < 0 {
			return MaxResources{}, fmt.Errorf("invalid maxResources.%s %q: must be a Kubernetes quantity such as 2 or 4Gi, or empty for no max", f.name, f.value)
		}
		if !q.IsZero() {
			*f.dst = &q
		}
	}
	if replicas != "" {
		n, err := strconv.Atoi(replicas)
		if err != nil || n < 0 {
			return MaxResources{}, fmt.Errorf("invalid maxResources.replicas %q: must be a whole number, or 0 for no max", replicas)
		}
		m.Replicas = n
	}
	return m, nil
}

// CheckResources checks an app's resolved resources (canette.yaml over the
// platform defaults) and replicas: valid quantities, requests within their
// limits, and nothing above max. Messages name the field, since they are shown
// to the user as the reason a deployment failed.
func CheckResources(r canetteyaml.ResourceConfig, replicas int, max MaxResources) error {
	if err := r.Validate(); err != nil {
		return err
	}
	for _, f := range []struct {
		name           string
		request, limit canetteyaml.Quantity
		max            *resource.Quantity
	}{
		{"cpu", r.Requests.CPU, r.Limits.CPU, max.CPU},
		{"memory", r.Requests.Memory, r.Limits.Memory, max.Memory},
	} {
		request, err := parseQuantity("requests."+f.name, f.request)
		if err != nil {
			return err
		}
		limit, err := parseQuantity("limits."+f.name, f.limit)
		if err != nil {
			return err
		}
		if request != nil && limit != nil && request.Cmp(*limit) > 0 {
			return fmt.Errorf("resources.requests.%s (%s) is greater than resources.limits.%s (%s); a value not set in canette.yaml is the platform default",
				f.name, f.request, f.name, f.limit)
		}
		if f.max == nil {
			continue
		}
		if request != nil && request.Cmp(*f.max) > 0 {
			return fmt.Errorf("resources.requests.%s: %s is above the maximum of %s set by the canette admin", f.name, f.request, f.max)
		}
		if limit != nil && limit.Cmp(*f.max) > 0 {
			return fmt.Errorf("resources.limits.%s: %s is above the maximum of %s set by the canette admin", f.name, f.limit, f.max)
		}
	}
	if max.Replicas > 0 && replicas > max.Replicas {
		return fmt.Errorf("replicas: %d is above the maximum of %d set by the canette admin", replicas, max.Replicas)
	}
	return nil
}

// parseQuantity parses a quantity, nil when it isn't set.
func parseQuantity(field string, v canetteyaml.Quantity) (*resource.Quantity, error) {
	if v == "" {
		return nil, nil
	}
	q, err := resource.ParseQuantity(string(v))
	if err != nil {
		return nil, fmt.Errorf("resources.%s: %q is not a valid quantity", field, string(v))
	}
	return &q, nil
}
