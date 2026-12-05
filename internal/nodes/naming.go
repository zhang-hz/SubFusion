package nodes

import (
	"encoding/json"
	"fmt"
	"net"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"subfusion/internal/domain"
)

// renameRule is one compiled ordered rename replacement. pattern keeps the
// source text for diagnostics.
type renameRule struct {
	pattern     string
	re          *regexp.Regexp
	replacement string
}

// emojiRule is one compiled ordered emoji mapping.
type emojiRule struct {
	pattern string
	re      *regexp.Regexp
	emoji   string
}

// removeOldEmoji strips the old emoji prefix of an airport node name. The
// configured emoji rules are removed first; any remaining leading emoji run is
// stripped through the Unicode emoji ranges so airport-specific emoji also
// disappear.
func removeOldEmoji(name string, rules []emojiRule) string {
	trimmed := name
	for {
		changed := false
		for _, rule := range rules {
			if rule.emoji != "" && strings.HasPrefix(trimmed, rule.emoji) {
				trimmed = strings.TrimPrefix(trimmed, rule.emoji)
				trimmed = strings.TrimLeft(trimmed, " \t")
				changed = true
			}
		}
		if stripped := stripLeadingEmoji(trimmed); stripped != trimmed {
			trimmed = stripped
			changed = true
		}
		if !changed {
			return trimmed
		}
	}
}

// stripLeadingEmoji removes one leading emoji run (with following spaces).
func stripLeadingEmoji(name string) string {
	rest := name
	stripped := false
	for {
		r, size := utf8.DecodeRuneInString(rest)
		if size == 0 {
			break
		}
		if isEmojiRune(r) {
			rest = rest[size:]
			stripped = true
			continue
		}
		if stripped && (r == ' ' || r == '\t') {
			rest = rest[size:]
			continue
		}
		break
	}
	return rest
}

// isEmojiRune reports whether r belongs to a Unicode emoji block.
func isEmojiRune(r rune) bool {
	switch {
	case r >= 0x1F000 && r <= 0x1FAFF: // pictographs, flags, symbols, supplemental
		return true
	case r >= 0x2600 && r <= 0x27BF: // misc symbols, dingbats
		return true
	case r >= 0x2B00 && r <= 0x2BFF:
		return true
	case r == 0xFE0F || r == 0x200D || r == 0x20E3: // variation selector, ZWJ, keycap
		return true
	case r >= 0xE0020 && r <= 0xE007F: // tag characters
		return true
	case r == 0x3030 || r == 0x303D || r == 0x3297 || r == 0x3299:
		return true
	}
	return false
}

// startsWithEmoji reports whether name begins with an emoji run.
func startsWithEmoji(name string) bool {
	r, _ := utf8.DecodeRuneInString(name)
	return isEmojiRune(r)
}

// addEmoji applies the first matching emoji rule. An existing emoji prefix is
// never stacked.
func addEmoji(name string, rules []emojiRule) string {
	if startsWithEmoji(name) {
		return name
	}
	for _, rule := range rules {
		if rule.emoji == "" || !rule.re.MatchString(name) {
			continue
		}
		return rule.emoji + " " + name
	}
	return name
}

// renameName applies the ordered rename replacements.
func renameName(name string, rules []renameRule) string {
	for _, rule := range rules {
		name = rule.re.ReplaceAllString(name, rule.replacement)
	}
	return name
}

// uniqueName appends " #2", " #3", ... until the name is unused.
func uniqueName(name string, used map[string]struct{}) string {
	if _, exists := used[name]; !exists {
		return name
	}
	for n := 2; ; n++ {
		candidate := fmt.Sprintf("%s #%d", name, n)
		if _, exists := used[candidate]; !exists {
			return candidate
		}
	}
}

// containsControlRune reports whether name contains a control character.
func containsControlRune(name string) bool {
	for _, r := range name {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

// Fingerprint returns the canonical node fingerprint used for deduplication:
// SHA-256 over the canonical JSON of the raw mapping with "name" excluded.
// Canonical JSON sorts mapping keys, so two equivalent mappings always hash
// identically.
func Fingerprint(raw map[string]any) string {
	normalized := make(map[string]any, len(raw))
	for key, value := range raw {
		if key == "name" {
			continue
		}
		normalized[key] = normalizeFingerprintValue(value)
	}
	encoded, err := json.Marshal(normalized)
	if err != nil {
		return ""
	}
	return domain.HashContent(encoded)
}

// normalizeFingerprintValue recursively converts YAML-decoded values into a
// JSON-encodable canonical form.
func normalizeFingerprintValue(value any) any {
	switch v := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, child := range v {
			out[key] = normalizeFingerprintValue(child)
		}
		return out
	case map[any]any:
		out := make(map[string]any, len(v))
		for key, child := range v {
			out[fmt.Sprint(key)] = normalizeFingerprintValue(child)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, child := range v {
			out[i] = normalizeFingerprintValue(child)
		}
		return out
	default:
		return value
	}
}

// nodeDomains returns the DNS names a node needs resolved: a non-IP server and
// the ECH query server name.
func nodeDomains(raw map[string]any) []string {
	domains := make([]string, 0, 2)
	seen := make(map[string]struct{}, 2)
	add := func(value string) {
		value = strings.TrimSpace(value)
		if value == "" || net.ParseIP(value) != nil {
			return
		}
		if _, duplicate := seen[value]; duplicate {
			return
		}
		seen[value] = struct{}{}
		domains = append(domains, value)
	}
	if server, ok := raw["server"].(string); ok {
		add(server)
	}
	if ech, ok := raw["ech-opts"].(map[string]any); ok {
		if queryServerName, ok := ech["query-server-name"].(string); ok {
			add(queryServerName)
		}
	}
	return domains
}

// cloneRaw returns a shallow copy of a node mapping; nested values are shared
// but never mutated by the pipeline.
func cloneRaw(raw map[string]any) map[string]any {
	clone := make(map[string]any, len(raw))
	for key, value := range raw {
		clone[key] = value
	}
	return clone
}
