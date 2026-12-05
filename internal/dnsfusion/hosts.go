package dnsfusion

import (
	"fmt"
	"sort"

	"subfusion/internal/domain"
)

// mergeHosts merges base hosts with source hosts. Base entries are written
// first and win on equal values; the same key mapping to a different value is a
// generation failure listing every conflicting key. A source whose hosts policy
// is "ignore" contributes nothing.
func mergeHosts(base map[string]any, sources []domain.SourceSnapshot, policies map[string]domain.HostsPolicy) (domain.Hosts, domain.Diagnostics, error) {
	out := domain.Hosts{}
	var diags domain.Diagnostics

	for _, key := range sortedKeys(base) {
		out[key] = base[key]
	}
	for _, src := range sources {
		if hostsPolicy(policies, src.SourceID) == domain.HostsPolicyIgnore {
			continue
		}
		keys := make([]string, 0, len(src.Hosts))
		for key := range src.Hosts {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			value := src.Hosts[key]
			existing, exists := out[key]
			if !exists {
				out[key] = value
				continue
			}
			if hostsEqual(existing, value) {
				// Base priority: keep the value already written (base form).
				continue
			}
			diags = append(diags, errorDiag(CodeHostsConflict,
				fmt.Sprintf("hosts key %q is mapped to different values by the base configuration and source %q", key, src.SourceID),
				"keep one value for the key in the base configuration or the source"))
		}
	}
	if len(diags) > 0 {
		return out, diags, fmt.Errorf("%w: %d hosts key(s) conflict", ErrHostsConflict, len(diags))
	}
	return out, nil, nil
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// hostsEqual compares two hosts values after normalizing scalars to a one
// element list. The compared representation is the semantic value mihomo sees.
func hostsEqual(a, b any) bool {
	return equalStrings(hostValues(a), hostValues(b))
}

func hostValues(value any) []string {
	switch v := value.(type) {
	case string:
		return []string{v}
	case []string:
		return append([]string(nil), v...)
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			text, ok := item.(string)
			if !ok {
				continue
			}
			out = append(out, text)
		}
		return out
	}
	return nil
}
