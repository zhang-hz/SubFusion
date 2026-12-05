package dnsfusion

import (
	"net"
	"sort"
	"strings"
)

// policyEntry is one decoded policy mapping from a DNS section. key keeps the
// original mapping key, which may hold a comma separated key list.
type policyEntry struct {
	key     string
	servers []string
}

// policyLookup is one successful policy match. key is the single matched key
// (one element of a comma separated mapping key).
type policyLookup struct {
	key     string
	servers []string
}

// parsePolicyMap decodes a mihomo DNS policy mapping into ordered entries. A Go
// map loses YAML order, so mapping keys are sorted to keep the derivation and
// the generated output deterministic. Keys that mihomo evaluates only at
// runtime (geosite:/rule-set:) are reported separately; they never participate
// in exact matching.
func parsePolicyMap(raw any) ([]policyEntry, []string) {
	m := asObject(raw)
	if len(m) == 0 {
		return nil, nil
	}
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	entries := make([]policyEntry, 0, len(keys))
	var unsupported []string
	for _, key := range keys {
		servers := asStrings(m[key])
		entries = append(entries, policyEntry{key: key, servers: servers})
		for _, part := range splitPolicyKeys(key) {
			if isRuntimePolicyKey(part) && !containsString(unsupported, part) {
				unsupported = append(unsupported, part)
			}
		}
	}
	return entries, unsupported
}

// splitPolicyKeys splits one policy mapping key into its comma separated parts.
// mihomo allows several keys to share one value.
func splitPolicyKeys(key string) []string {
	parts := strings.Split(key, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		part = normalizePolicyKey(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func normalizePolicyKey(key string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(key), "."))
}

// isRuntimePolicyKey reports whether the policy key can only be evaluated at
// mihomo runtime (against geodata or a rule-provider) and therefore cannot be
// resolved while deriving a concrete node-domain resolver.
func isRuntimePolicyKey(key string) bool {
	lower := strings.ToLower(key)
	return strings.HasPrefix(lower, "geosite:") || strings.HasPrefix(lower, "rule-set:")
}

// matchPolicy finds the policy entry that mihomo's trie lookup would use for
// the domain: an exact key wins, otherwise the longest suffix key wins. A
// "+.suffix" and ".suffix" key match subdomains; "+.suffix" also matches the
// suffix domain itself. Runtime-only keys are ignored because their value
// cannot be evaluated here.
func matchPolicy(domainName string, entries []policyEntry) (policyLookup, bool) {
	best := policyLookup{}
	bestLen := -1
	for _, entry := range entries {
		for _, key := range splitPolicyKeys(entry.key) {
			if isRuntimePolicyKey(key) {
				continue
			}
			matched, exact, suffixLen := matchPolicyKey(domainName, key)
			if !matched {
				continue
			}
			if exact {
				return policyLookup{key: key, servers: entry.servers}, true
			}
			if suffixLen > bestLen {
				best = policyLookup{key: key, servers: entry.servers}
				bestLen = suffixLen
			}
		}
	}
	if bestLen >= 0 {
		return best, true
	}
	return policyLookup{}, false
}

// matchPolicyKey reports whether one policy key matches the domain. exact is
// true only for an exact domain key; otherwise suffixLen carries the length of
// the matched suffix (longer wins).
func matchPolicyKey(domainName, key string) (matched, exact bool, suffixLen int) {
	if key == "" {
		return false, false, 0
	}
	if key == domainName {
		return true, true, 0
	}
	if strings.HasPrefix(key, "+.") {
		suffix := key[2:]
		if suffix == "" {
			return false, false, 0
		}
		if domainName == suffix || strings.HasSuffix(domainName, "."+suffix) {
			return true, false, len(suffix)
		}
		return false, false, 0
	}
	if strings.HasPrefix(key, ".") {
		suffix := key[1:]
		if suffix == "" {
			return false, false, 0
		}
		if domainName != suffix && strings.HasSuffix(domainName, "."+suffix) {
			return true, false, len(suffix)
		}
		return false, false, 0
	}
	return false, false, 0
}

// isIP reports whether host is an IP literal (brackets allowed).
func isIP(host string) bool {
	host = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(host), "["), "]")
	return net.ParseIP(host) != nil
}
