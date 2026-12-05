package routing

import (
	"bytes"
	"fmt"
	"net"
	"strings"

	"gopkg.in/yaml.v3"

	"subfusion/internal/domain"
)

// knownRuleTypes is the mihomo v1.19.34 rule type set. Rule type names are
// case-insensitive; generated rules keep the upper-case form.
var knownRuleTypes = map[string]bool{
	"DOMAIN":                true,
	"DOMAIN-SUFFIX":         true,
	"DOMAIN-KEYWORD":        true,
	"DOMAIN-REGEX":          true,
	"DOMAIN-WILDCARD":       true,
	"GEOSITE":               true,
	"GEOIP":                 true,
	"SRC-GEOIP":             true,
	"IP-CIDR":               true,
	"IP-CIDR6":              true,
	"IP-SUFFIX":             true,
	"SRC-IP-CIDR":           true,
	"SRC-IP-SUFFIX":         true,
	"IP-ASN":                true,
	"SRC-IP-ASN":            true,
	"DST-PORT":              true,
	"SRC-PORT":              true,
	"NETWORK":               true,
	"DSCP":                  true,
	"UID":                   true,
	"PROCESS-NAME":          true,
	"PROCESS-NAME-REGEX":    true,
	"PROCESS-NAME-WILDCARD": true,
	"PROCESS-PATH":          true,
	"PROCESS-PATH-REGEX":    true,
	"PROCESS-PATH-WILDCARD": true,
	"IN-NAME":               true,
	"IN-TYPE":               true,
	"IN-USER":               true,
	"IN-PORT":               true,
	"RULE-SET":              true,
	"SUB-RULE":              true,
	"AND":                   true,
	"OR":                    true,
	"NOT":                   true,
	"MATCH":                 true,
	"REMATCH-NAME":          true,
}

// ruleTargets is the set of names a rule target may reference.
type ruleTargets struct {
	groups     map[string]bool
	nodes      map[string]bool
	baseGroups map[string]bool
}

func newRuleTargets(groups []CompiledGroup, compileCtx *compileContext, baseGroups []string) *ruleTargets {
	targets := &ruleTargets{
		groups:     map[string]bool{},
		nodes:      map[string]bool{},
		baseGroups: map[string]bool{},
	}
	for _, group := range groups {
		targets.groups[group.Name] = true
	}
	for _, node := range compileCtx.allNodes() {
		targets.nodes[node.name] = true
	}
	for _, name := range baseGroups {
		targets.baseGroups[name] = true
	}
	return targets
}

func (t *ruleTargets) has(name string) bool {
	return t.groups[name] || t.nodes[name] || t.baseGroups[name] || builtinRuleTargets[name]
}

// compileRules assembles the final rule list: rulesets in model order, explicit
// rules, base fallback rules inserted before MATCH, and exactly one terminal
// MATCH. Full rule text deduplication preserves the first occurrence.
func compileRules(model domain.Routing, compileCtx *compileContext) ([]domain.Rule, domain.Diagnostics) {
	var (
		diagnostics domain.Diagnostics
		rules       []domain.Rule
		baseRules   []domain.Rule
	)

	if model.CompileOptions.EnableRules {
		for index, ruleset := range model.Rulesets {
			inlined, diags := inlineRuleset(ruleset, compileCtx.rulesets)
			for i := range diags {
				if diags[i].Location == nil {
					diags[i].Location = domain.Location{"ruleset_index": index, "group": ruleset.Group}
				}
			}
			diagnostics = append(diagnostics, diags...)
			rules = append(rules, inlined...)
		}
		for index, rule := range model.Rules {
			normalized, err := normalizeRuleText(rule)
			if err != nil {
				diagnostics = append(diagnostics, withRuleLocation(errorDiag(CodeRuleTarget, err.Error()), index, rule))
				continue
			}
			rules = append(rules, normalized)
		}
	}

	if !model.CompileOptions.OverwriteBaseRules {
		for index, rule := range compileCtx.baseRules {
			normalized, err := normalizeRuleText(rule)
			if err != nil {
				diagnostics = append(diagnostics, withRuleLocation(errorDiag(CodeBaseRule, err.Error()), index, rule))
				continue
			}
			if normalized == "" {
				continue
			}
			if isMatchRule(normalized) {
				diagnostics = append(diagnostics, withRuleLocation(errorDiag(CodeBaseRule,
					"base rules must not define MATCH; the routing model owns the terminal rule"), index, rule))
				continue
			}
			baseRules = append(baseRules, normalized)
		}
	}

	// Separate the terminal rule; every other rule keeps its input order.
	var (
		nonMatch []domain.Rule
		match    domain.Rule
		hasMatch bool
	)
	for index, rule := range rules {
		if rule == "" {
			continue
		}
		if isMatchRule(rule) {
			if hasMatch && !equalRule(match, rule) {
				diagnostics = append(diagnostics, withRuleLocation(errorDiag(CodeMatch,
					fmt.Sprintf("multiple MATCH rules with different targets: %q and %q", match, rule)), index, rule))
				continue
			}
			if !hasMatch {
				match = rule
				hasMatch = true
			}
			continue
		}
		nonMatch = append(nonMatch, rule)
	}
	if diagnostics.HasErrors() {
		return nil, diagnostics
	}

	seen := map[string]bool{}
	final := make([]domain.Rule, 0, len(nonMatch)+len(baseRules)+1)
	appendUnique := func(rule domain.Rule) {
		text := trimSpace(string(rule))
		if text == "" || seen[text] {
			return
		}
		seen[text] = true
		final = append(final, domain.Rule(text))
	}
	for _, rule := range nonMatch {
		appendUnique(rule)
	}
	for _, rule := range baseRules {
		appendUnique(rule)
	}

	if model.CompileOptions.EnableRules && !hasMatch {
		diagnostics = append(diagnostics, errorDiag(CodeMatch,
			"routing rules are enabled but no MATCH rule was produced (enable_rules=true requires exactly one terminal MATCH)"))
		return nil, diagnostics
	}
	if hasMatch {
		final = append(final, match)
	}
	return final, diagnostics
}

// normalizeRuleText trims one explicit rule string, tolerates the legacy "[]"
// pseudo-rule prefix and maps FINAL to MATCH.
func normalizeRuleText(rule domain.Rule) (domain.Rule, error) {
	text := trimSpace(string(rule))
	if text == "" {
		return "", nil
	}
	if strings.HasPrefix(text, "[]") {
		text = trimSpace(text[2:])
	}
	fields := splitTopLevel(text, ',')
	if len(fields) == 0 {
		return "", nil
	}
	kind := strings.ToUpper(trimSpace(fields[0]))
	if kind == "FINAL" {
		target := ""
		if len(fields) >= 2 {
			target = trimSpace(fields[1])
		}
		if target == "" {
			return "", fmt.Errorf("FINAL rule %q has no target group", string(rule))
		}
		return domain.Rule("MATCH," + target), nil
	}
	return domain.Rule(text), nil
}

func isMatchRule(rule domain.Rule) bool {
	return rule.Type() == "MATCH"
}

func equalRule(a, b domain.Rule) bool {
	return trimSpace(string(a)) == trimSpace(string(b))
}

// inlineRuleset turns one model ruleset into concrete rule strings. Remote
// content must be supplied by the caller through the approved-content map; this
// compiler never fetches.
func inlineRuleset(ruleset domain.Ruleset, contents map[string][]byte) ([]domain.Rule, domain.Diagnostics) {
	group := trimSpace(ruleset.Group)
	switch {
	case ruleset.Geosite != "":
		return []domain.Rule{domain.Rule("GEOSITE," + trimSpace(ruleset.Geosite) + "," + group)}, nil
	case ruleset.Geoip != "":
		return []domain.Rule{domain.Rule("GEOIP," + trimSpace(ruleset.Geoip) + "," + group)}, nil
	case len(ruleset.Inline) > 0:
		var (
			rules []domain.Rule
			diags domain.Diagnostics
		)
		for index, item := range ruleset.Inline {
			rule, err := normalizeRulesetItem(item, domain.RulesetFormatAuto, group)
			if err != nil {
				diags = append(diags, domain.Diagnostic{
					Severity: domain.SeverityError,
					Code:     CodeRulesetParse,
					Scope:    domain.ScopeRuleset,
					Location: domain.Location{"ruleset": RulesetKey(ruleset), "item_index": index, "item": item},
					Message:  err.Error(),
				})
				continue
			}
			if rule != "" {
				rules = append(rules, rule)
			}
		}
		return rules, diags
	default:
		key := RulesetKey(ruleset)
		content, ok := contents[key]
		if !ok {
			return nil, domain.Diagnostics{errorDiag(CodeRuleset,
				fmt.Sprintf("approved content for ruleset %q is missing", ruleset.URL))}
		}
		return parseRulesetContent(ruleset, content)
	}
}

// parseRulesetContent inlines one ruleset body. Both ".list" text and
// "payload:" YAML list content are supported; comments, blank lines, CRLF and a
// missing trailing newline are tolerated.
func parseRulesetContent(ruleset domain.Ruleset, content []byte) ([]domain.Rule, domain.Diagnostics) {
	format := ruleset.Format
	if format == "" {
		format = domain.RulesetFormatAuto
	}
	body := bytes.TrimPrefix(content, []byte("\xef\xbb\xbf"))
	body = bytes.ReplaceAll(body, []byte("\r\n"), []byte("\n"))
	trimmed := strings.TrimSpace(string(body))

	var items []string
	if strings.HasPrefix(trimmed, "payload:") {
		var payload struct {
			Payload []any `yaml:"payload"`
		}
		if err := yaml.Unmarshal(body, &payload); err != nil {
			return nil, domain.Diagnostics{errorDiag(CodeRulesetParse,
				fmt.Sprintf("ruleset %q payload YAML is invalid: %v", ruleset.URL, err))}
		}
		for _, item := range payload.Payload {
			text, ok := item.(string)
			if !ok {
				return nil, domain.Diagnostics{errorDiag(CodeRulesetParse,
					fmt.Sprintf("ruleset %q payload contains a non-string item %T", ruleset.URL, item))}
			}
			items = append(items, text)
		}
	} else {
		for _, line := range strings.Split(trimmed, "\n") {
			line = trimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") {
				continue
			}
			items = append(items, line)
		}
	}

	var (
		rules []domain.Rule
		diags domain.Diagnostics
	)
	for index, item := range items {
		rule, err := normalizeRulesetItem(item, format, ruleset.Group)
		if err != nil {
			diags = append(diags, domain.Diagnostic{
				Severity: domain.SeverityError,
				Code:     CodeRulesetParse,
				Scope:    domain.ScopeRuleset,
				Location: domain.Location{"ruleset": RulesetKey(ruleset), "item_index": index, "item": item},
				Message:  err.Error(),
			})
			continue
		}
		if rule != "" {
			rules = append(rules, rule)
		}
	}
	return rules, diags
}

// normalizeRulesetItem converts one ruleset payload item into a complete mihomo
// rule with the target group appended.
func normalizeRulesetItem(item string, format domain.RulesetFormat, group string) (domain.Rule, error) {
	item = trimSpace(item)
	if item == "" {
		return "", nil
	}
	if strings.HasPrefix(item, "[]") {
		item = trimSpace(item[2:])
	}
	fields := splitTopLevel(item, ',')
	noResolve := false
	if len(fields) > 1 && strings.EqualFold(trimSpace(fields[len(fields)-1]), "no-resolve") {
		noResolve = true
		fields = fields[:len(fields)-1]
	}
	kind := ""
	if len(fields) > 0 {
		kind = strings.ToUpper(trimSpace(fields[0]))
	}
	group = trimSpace(group)

	value := ""
	if len(fields) > 0 {
		value = trimSpace(fields[0])
	}
	if kind == "FINAL" {
		if len(fields) != 1 {
			return "", fmt.Errorf("FINAL ruleset item %q must not carry a target; the ruleset group supplies it", item)
		}
		return domain.Rule("MATCH," + group), nil
	}
	switch format {
	case domain.RulesetFormatClassical:
		if !knownRuleTypes[kind] {
			return "", fmt.Errorf("classical ruleset item %q has unknown rule type %q", item, kind)
		}
		return buildClassicalRule(kind, fields[1:], group, noResolve)
	case domain.RulesetFormatDomain:
		if len(fields) > 1 {
			return "", fmt.Errorf("domain ruleset item %q must be a bare domain", item)
		}
		return buildDomainRule(value, group)
	case domain.RulesetFormatIPCIDR:
		if len(fields) > 1 {
			return "", fmt.Errorf("ipcidr ruleset item %q must be a bare IP/CIDR", item)
		}
		return buildIPRule(value, group, noResolve)
	case domain.RulesetFormatAuto:
		switch {
		case knownRuleTypes[kind] && kind != "MATCH" && len(fields) > 1:
			return buildClassicalRule(kind, fields[1:], group, noResolve)
		case knownRuleTypes[kind] && kind == "MATCH":
			return "", fmt.Errorf("ruleset content item %q must not carry a target; use FINAL", item)
		default:
			if rule, err := buildIPRule(value, group, noResolve); err == nil {
				return rule, nil
			}
			return buildDomainRule(value, group)
		}
	}
	return "", fmt.Errorf("unsupported ruleset format %q", format)
}

func buildClassicalRule(kind string, payloadFields []string, group string, noResolve bool) (domain.Rule, error) {
	payload := make([]string, 0, len(payloadFields))
	for _, field := range payloadFields {
		field = trimSpace(field)
		if field != "" {
			payload = append(payload, field)
		}
	}
	if len(payload) == 0 {
		return "", fmt.Errorf("rule type %q has an empty payload", kind)
	}
	parts := append([]string{kind}, payload...)
	parts = append(parts, group)
	if noResolve {
		parts = append(parts, "no-resolve")
	}
	return domain.Rule(strings.Join(parts, ",")), nil
}

func buildDomainRule(item, group string) (domain.Rule, error) {
	item = trimSpace(item)
	if item == "" {
		return "", fmt.Errorf("empty domain ruleset item")
	}
	if strings.ContainsAny(item, " \t") {
		return "", fmt.Errorf("domain ruleset item %q contains whitespace", item)
	}
	if strings.HasPrefix(item, "*.") {
		return domain.Rule("DOMAIN-WILDCARD," + item + "," + group), nil
	}
	item = strings.TrimPrefix(item, "+.")
	item = strings.TrimPrefix(item, ".")
	if item == "" {
		return "", fmt.Errorf("domain ruleset item is empty after removing the suffix marker")
	}
	return domain.Rule("DOMAIN-SUFFIX," + item + "," + group), nil
}

// buildIPRule converts an IP/CIDR item into IP-CIDR or IP-CIDR6. A plain IP
// becomes a host prefix.
func buildIPRule(item, group string, noResolve bool) (domain.Rule, error) {
	item = trimSpace(item)
	if item == "" {
		return "", fmt.Errorf("empty ipcidr ruleset item")
	}
	if strings.ContainsAny(item, " \t") {
		return "", fmt.Errorf("ipcidr ruleset item %q contains whitespace", item)
	}
	ruleType := ""
	if _, network, err := net.ParseCIDR(item); err == nil {
		if network.IP.To4() != nil {
			ruleType = "IP-CIDR"
		} else {
			ruleType = "IP-CIDR6"
		}
	} else if ip := net.ParseIP(item); ip != nil {
		if ip.To4() != nil {
			item += "/32"
			ruleType = "IP-CIDR"
		} else {
			item += "/128"
			ruleType = "IP-CIDR6"
		}
	} else {
		return "", fmt.Errorf("ruleset item %q is not an IP or CIDR", item)
	}
	text := ruleType + "," + item + "," + group
	if noResolve {
		text += ",no-resolve"
	}
	return domain.Rule(text), nil
}

// validateRules checks rule types and targets of the final rule list.
func validateRules(rules []domain.Rule, targets *ruleTargets) ([]domain.Rule, domain.Diagnostics) {
	var diagnostics domain.Diagnostics
	validated := make([]domain.Rule, 0, len(rules))
	for index, rule := range rules {
		text := trimSpace(string(rule))
		if text == "" {
			continue
		}
		fields := splitTopLevel(text, ',')
		kind := strings.ToUpper(trimSpace(fields[0]))
		if !knownRuleTypes[kind] {
			diagnostics = append(diagnostics, withRuleLocation(errorDiag(CodeRuleType,
				fmt.Sprintf("unsupported rule type %q (rule %q)", kind, text)), index, rule))
			continue
		}
		if kind == "MATCH" {
			if len(fields) != 2 || trimSpace(fields[1]) == "" {
				diagnostics = append(diagnostics, withRuleLocation(errorDiag(CodeMatch,
					fmt.Sprintf("MATCH rule %q must be \"MATCH,<target>\"", text)), index, rule))
				continue
			}
			target := trimSpace(fields[1])
			if !targets.has(target) {
				diagnostics = append(diagnostics, withRuleLocation(errorDiag(CodeRuleTarget,
					fmt.Sprintf("MATCH target %q does not exist", target)), index, rule))
				continue
			}
			validated = append(validated, rule)
			continue
		}
		if kind == "REMATCH-NAME" && len(fields) == 2 {
			// REMATCH-NAME carries a rule name rather than a proxy target.
			validated = append(validated, rule)
			continue
		}
		targetIndex := len(fields) - 1
		if targetIndex >= 2 && strings.EqualFold(trimSpace(fields[targetIndex]), "no-resolve") {
			targetIndex--
		}
		if targetIndex < 2 {
			diagnostics = append(diagnostics, withRuleLocation(errorDiag(CodeRuleTarget,
				fmt.Sprintf("rule %q has no target", text)), index, rule))
			continue
		}
		target := trimSpace(fields[targetIndex])
		if kind != "SUB-RULE" && !targets.has(target) {
			// SUB-RULE targets name base sub-rules, which are outside the
			// compiler's view; every other target must be resolvable here.
			diagnostics = append(diagnostics, withRuleLocation(errorDiag(CodeRuleTarget,
				fmt.Sprintf("rule target %q does not exist (rule %q)", target, text)), index, rule))
			continue
		}
		validated = append(validated, domain.Rule(text))
	}
	return validated, diagnostics
}

func withRuleLocation(diag domain.Diagnostic, index int, rule domain.Rule) domain.Diagnostic {
	diag.Location = domain.Location{"rule_index": index, "rule": string(rule)}
	return diag
}

// splitTopLevel splits on sep while keeping parenthesized groups (used by
// logical rules) intact.
func splitTopLevel(text string, sep byte) []string {
	var (
		parts []string
		start int
		depth int
	)
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case sep:
			if depth == 0 {
				parts = append(parts, text[start:i])
				start = i + 1
			}
		}
	}
	parts = append(parts, text[start:])
	return parts
}
