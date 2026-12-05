package legacyini

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"subfusion/internal/domain"
)

// rulesetEntry is the conversion result of one ruleset= value: either a
// ruleset reference or the terminal FINAL pseudo rule.
type rulesetEntry struct {
	ruleset domain.Ruleset
	final   bool
}

// parseRuleset converts one ruleset/surge_ruleset value.
//
// The documented grammar is "group,target[,interval]". The target is a URL, a
// "type:URL" reference with a surge/quanx/clash-domain/clash-ipcidr/
// clash-classic prefix, or a "[]RULE" pseudo rule. Only GEOSITE, GEOIP and FINAL
// pseudo rules are supported; other pseudo rules are rejected rather than
// silently re-interpreted. URLs are stored as metadata and never fetched here.
func parseRuleset(value string, origin Origin, baseURL *url.URL) (rulesetEntry, domain.Diagnostics) {
	location := originLocation(origin, "custom")
	fail := func(code domain.DiagnosticCode, message string) (rulesetEntry, domain.Diagnostics) {
		return rulesetEntry{}, domain.Diagnostics{withLocation(errorDiag(code, message), location)}
	}
	group, target, ok := strings.Cut(value, ",")
	group = strings.TrimSpace(group)
	target = strings.TrimSpace(target)
	if !ok || group == "" {
		return fail(CodeSyntax, fmt.Sprintf("ruleset %q needs the form group,target", value))
	}
	if target == "" {
		return fail(CodeSyntax, fmt.Sprintf("ruleset %q has no target", value))
	}
	// A trailing numeric segment is the interval metadata.
	interval := 0
	if comma := strings.LastIndexByte(target, ','); comma >= 0 {
		tail := strings.TrimSpace(target[comma+1:])
		if parsed, err := strconv.Atoi(tail); err == nil && parsed >= 0 {
			interval = parsed
			target = strings.TrimSpace(target[:comma])
		}
	}
	if target == "" {
		return fail(CodeSyntax, "ruleset %q has no target after the interval")
	}
	if strings.HasPrefix(target, "[]") {
		pseudo := strings.TrimSpace(target[2:])
		if pseudo == "" {
			return fail(CodeSyntax, "ruleset %q has an empty pseudo rule")
		}
		fields := splitRuleFields(pseudo)
		kind := strings.ToUpper(strings.TrimSpace(fields[0]))
		ruleset := domain.Ruleset{Group: group, Interval: interval}
		switch kind {
		case "GEOSITE":
			if len(fields) != 2 || strings.TrimSpace(fields[1]) == "" {
				return fail(CodeSyntax, "ruleset pseudo rule needs the form []GEOSITE,code")
			}
			ruleset.Geosite = strings.TrimSpace(fields[1])
			return rulesetEntry{ruleset: ruleset}, nil
		case "GEOIP":
			if len(fields) != 2 || strings.TrimSpace(fields[1]) == "" {
				return fail(CodeSyntax, "ruleset pseudo rule needs the form []GEOIP,code")
			}
			ruleset.Geoip = strings.TrimSpace(fields[1])
			return rulesetEntry{ruleset: ruleset}, nil
		case "FINAL":
			if len(fields) != 1 {
				return fail(CodeSyntax, "ruleset pseudo rule []FINAL must not carry a payload")
			}
			return rulesetEntry{final: true, ruleset: domain.Ruleset{Group: group}}, nil
		default:
			return fail(CodeSyntax,
				fmt.Sprintf("unsupported ruleset pseudo rule %q; only []GEOSITE, []GEOIP and []FINAL are supported", kind))
		}
	}

	format := domain.RulesetFormatAuto
	if colon := strings.IndexByte(target, ':'); colon > 0 {
		prefix := strings.ToLower(target[:colon])
		switch prefix {
		case "clash-domain":
			format = domain.RulesetFormatDomain
			target = strings.TrimSpace(target[colon+1:])
		case "clash-ipcidr":
			format = domain.RulesetFormatIPCIDR
			target = strings.TrimSpace(target[colon+1:])
		case "clash-classic":
			format = domain.RulesetFormatClassical
			target = strings.TrimSpace(target[colon+1:])
		case "surge", "quanx":
			// Surge and Quantumult X rule lists are classical rule-type lists in
			// their base form; unsupported types are reported when the approved
			// content is inlined at generation time.
			format = domain.RulesetFormatClassical
			target = strings.TrimSpace(target[colon+1:])
		}
	}
	if target == "" {
		return fail(CodeSyntax, "ruleset %q has an empty URL")
	}
	resolvedURL, err := resolveRulesetURL(target, baseURL)
	if err != nil {
		return fail(CodeSyntax, err.Error())
	}
	ruleset := domain.Ruleset{Group: group, URL: resolvedURL, Format: format, Interval: interval}
	if err := ruleset.Validate(); err != nil {
		return fail(CodeSyntax, fmt.Sprintf("ruleset %q is invalid: %v", value, err))
	}
	return rulesetEntry{ruleset: ruleset}, nil
}

// resolveRulesetURL turns one ruleset target into an absolute http(s) URL.
// Relative references resolve against the containing URL layer when available.
func resolveRulesetURL(target string, baseURL *url.URL) (string, error) {
	parsed, err := url.Parse(target)
	if err != nil {
		return "", fmt.Errorf("ruleset URL %q is not a valid URL: %v", target, err)
	}
	if !parsed.IsAbs() {
		if baseURL == nil {
			return "", fmt.Errorf("ruleset URL %q must be absolute", target)
		}
		parsed = baseURL.ResolveReference(parsed)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", fmt.Errorf("ruleset URL %q must use http or https", target)
	}
	if parsed.Host == "" {
		return "", fmt.Errorf("ruleset URL %q has no host", target)
	}
	parsed.Fragment = ""
	return parsed.String(), nil
}

// rulesetKey is the merge/deduplication key of one ruleset: the target group
// plus the normalized URL or pseudo rule.
func rulesetKey(ruleset domain.Ruleset) string {
	return ruleset.Group + "\x00" + normalizedRulesetTarget(ruleset)
}

// normalizedRulesetTarget canonicalizes a ruleset target for deduplication.
func normalizedRulesetTarget(ruleset domain.Ruleset) string {
	switch {
	case ruleset.Geosite != "":
		return "[]GEOSITE:" + strings.ToLower(strings.TrimSpace(ruleset.Geosite))
	case ruleset.Geoip != "":
		return "[]GEOIP:" + strings.ToLower(strings.TrimSpace(ruleset.Geoip))
	case len(ruleset.Inline) > 0:
		return "[]INLINE:" + strings.Join(ruleset.Inline, "\x00")
	case ruleset.URL != "":
		return "url:" + normalizeURL(ruleset.URL)
	default:
		return ""
	}
}

// normalizeURL canonicalizes a ruleset URL for deduplication: scheme and host
// are lower-cased, the default port and fragment are dropped.
func normalizeURL(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return strings.TrimSpace(raw)
	}
	parsed.Scheme = strings.ToLower(parsed.Scheme)
	parsed.Host = strings.ToLower(parsed.Host)
	parsed.Fragment = ""
	if (parsed.Scheme == "http" && parsed.Port() == "80") || (parsed.Scheme == "https" && parsed.Port() == "443") {
		parsed.Host = parsed.Hostname()
	}
	return parsed.String()
}

// splitRuleFields splits a comma-separated rule on top-level commas, keeping
// parenthesized logical groups intact.
func splitRuleFields(text string) []string {
	var (
		fields []string
		start  int
		depth  int
	)
	for index := 0; index < len(text); index++ {
		switch text[index] {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				fields = append(fields, text[start:index])
				start = index + 1
			}
		}
	}
	fields = append(fields, text[start:])
	return fields
}
