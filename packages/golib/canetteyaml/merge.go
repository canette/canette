package canetteyaml

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// MergeConfig layers a repository's canette.yaml (repo) over the app's stored
// canette config (stored) and returns the effective file, which is what the
// controller reads at deploy time.
//
// Mappings merge key by key, recursively, so a field missing from the repo
// file keeps its stored value. Any other repo value (a scalar or a list)
// replaces the stored one. A null in the repo file counts as missing: it never
// deletes a stored value.
//
// When one side is empty the other is returned unchanged, comments included.
// Otherwise the result is re-encoded and loses comments and key order. An
// error means a side isn't a YAML mapping. Callers must not fall back to one
// side alone, which would drop what the other sets.
func MergeConfig(stored, repo string) (string, error) {
	base, err := decodeMapping(stored)
	if err != nil {
		return "", fmt.Errorf("stored canette config: %w", err)
	}
	override, err := decodeMapping(repo)
	if err != nil {
		return "", fmt.Errorf("canette.yaml: %w", err)
	}
	switch {
	case override == nil:
		return stored, nil
	case base == nil:
		return repo, nil
	}
	out, err := yaml.Marshal(mergeMaps(base, override))
	if err != nil {
		return "", fmt.Errorf("encode merged canette config: %w", err)
	}
	return string(out), nil
}

// decodeMapping decodes a YAML document into a map. An empty or null
// document is nil, not an error. Aliases and merge keys (<<) are resolved by
// the decoder, so the result has none left to dangle after merging.
func decodeMapping(s string) (map[string]any, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	var v any
	if err := yaml.Unmarshal([]byte(s), &v); err != nil {
		return nil, fmt.Errorf("not valid YAML: %w", err)
	}
	if v == nil {
		return nil, nil
	}
	m, ok := normalizeKeys(v).(map[string]any)
	if !ok {
		return nil, fmt.Errorf("must be a mapping of settings")
	}
	return m, nil
}

// normalizeKeys turns the map[any]any that yaml.v3 decodes a mapping with a
// non-string key into (such as `1: x`) into a map[string]any, recursively, so
// every mapping merges the same way. Without it a repo file could make the
// merge fail just by adding such a key.
func normalizeKeys(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, e := range t {
			t[k] = normalizeKeys(e)
		}
		return t
	case map[any]any:
		out := make(map[string]any, len(t))
		for k, e := range t {
			out[fmt.Sprint(k)] = normalizeKeys(e)
		}
		return out
	case []any:
		for i, e := range t {
			t[i] = normalizeKeys(e)
		}
		return t
	}
	return v
}

func mergeMaps(base, override map[string]any) map[string]any {
	out := make(map[string]any, len(base)+len(override))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range override {
		if v == nil {
			continue
		}
		if om, ok := v.(map[string]any); ok {
			if bm, ok := out[k].(map[string]any); ok {
				out[k] = mergeMaps(bm, om)
				continue
			}
		}
		out[k] = v
	}
	return out
}

// LayerRepoConfig returns the effective canette config: the repository's
// canette.yaml (repo) layered over the app's stored canette config (stored)
// with MergeConfig, after checking that the repo file doesn't loosen hardened
// mode the stored config turns on, and that the result keeps it. The builder
// runs it after a build, and the controller again at deploy time, because a
// redeploy runs no build and pairs the repo file of the deployment it
// redeploys with the app's current stored config (#404). An empty repo returns
// stored unchanged.
//
// Layering the same repo file twice gives the same result as once, so the
// controller can layer it over a canette config the builder already merged.
// An error fails the deployment: never fall back to one side alone.
func LayerRepoConfig(stored, repo string) (string, error) {
	if strings.TrimSpace(repo) == "" {
		return stored, nil
	}
	if err := CheckSecurityOverride(stored, repo); err != nil {
		return "", err
	}
	merged, err := MergeConfig(stored, repo)
	if err != nil {
		return "", fmt.Errorf("could not combine the repository's canette.yaml with the app's canette config: %w", err)
	}
	if err := CheckMergedSecurity(stored, merged); err != nil {
		return "", err
	}
	return merged, nil
}

// CheckSecurityOverride returns an error when the repository's canette.yaml
// explicitly loosens hardened mode that the stored canette config turns on.
// Either source can turn hardened mode on, and MergeConfig keeps it on when the
// repo file says nothing, but a repo file can't turn it off, or make the root
// filesystem writable, behind the app owner's back. The deployment fails
// instead, with a message naming the field.
//
// An invalid security block on either side is not reported here: it survives
// the merge, and the controller fails the deployment on it.
func CheckSecurityOverride(stored, repo string) error {
	s := readSecurity(stored)
	if s == nil || s.Hardened == nil || !*s.Hardened {
		return nil
	}
	r := readSecurity(repo)
	if r == nil {
		return nil
	}
	const fix = "Remove it from canette.yaml, or turn hardened mode off in the app's canette config."
	if r.Hardened != nil && !*r.Hardened {
		return fmt.Errorf("hardened mode is on in the app's canette config, but the repository's canette.yaml sets security.hardened: false. %s", fix)
	}
	storedReadOnly := s.ReadOnlyRootFilesystem == nil || *s.ReadOnlyRootFilesystem
	if storedReadOnly && r.ReadOnlyRootFilesystem != nil && !*r.ReadOnlyRootFilesystem {
		return fmt.Errorf("hardened mode is on in the app's canette config, but the repository's canette.yaml sets security.read_only_root_filesystem: false. %s", fix)
	}
	return nil
}

// CheckMergedSecurity is the backstop after MergeConfig: the merged file must
// keep the hardening the stored config turns on, whatever path the merge took.
// An invalid security block in merged is left to the controller, which fails
// the deployment on it.
func CheckMergedSecurity(stored, merged string) error {
	s := readSecurity(stored)
	if s == nil || s.Hardened == nil || !*s.Hardened {
		return nil
	}
	if !hasSecurity(merged) {
		return fmt.Errorf("the merged canette config drops hardened mode set in the app's canette config")
	}
	m := readSecurity(merged)
	if m == nil {
		return nil // invalid block: the controller fails the deployment
	}
	if m.Hardened == nil || !*m.Hardened {
		return fmt.Errorf("the merged canette config drops hardened mode set in the app's canette config")
	}
	storedReadOnly := s.ReadOnlyRootFilesystem == nil || *s.ReadOnlyRootFilesystem
	if storedReadOnly && m.ReadOnlyRootFilesystem != nil && !*m.ReadOnlyRootFilesystem {
		return fmt.Errorf("the merged canette config makes the root filesystem writable, which the app's canette config doesn't allow")
	}
	return nil
}

// hasSecurity reports whether a canette.yaml string has a non-null security
// key at the top level, so readSecurity returning nil can be told apart: an
// absent block versus one the controller will reject.
func hasSecurity(s string) bool {
	m, err := decodeMapping(s)
	return err == nil && m["security"] != nil
}

// readSecurity decodes only the security block of a canette.yaml string. nil
// when the block is absent or the file or block can't be read.
func readSecurity(s string) *SecuritySpec {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	var wrapper struct {
		Security *SecuritySpec `yaml:"security"`
	}
	if err := yaml.Unmarshal([]byte(s), &wrapper); err != nil {
		return nil
	}
	return wrapper.Security
}
