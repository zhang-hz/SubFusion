package validate

import (
	"fmt"
	"net/netip"
	"sort"
	"strconv"
	"strings"

	"subfusion/internal/domain"
)

// legacyKeys are the Clash-style capitalised section names rejected by mihomo's
// modern schema. mihomo silently ignores them, which would generate an empty
// route table, so the validator rejects them explicitly.
var legacyKeys = []string{"Proxy", "Proxy Group", "Rule"}

// knownRuleTypes is the mihomo v1.19.34 rule type set.
var knownRuleTypes = map[string]bool{
	"DOMAIN": true, "DOMAIN-SUFFIX": true, "DOMAIN-KEYWORD": true,
	"DOMAIN-REGEX": true, "DOMAIN-WILDCARD": true,
	"GEOSITE": true, "GEOIP": true, "SRC-GEOIP": true,
	"IP-CIDR": true, "IP-CIDR6": true, "IP-SUFFIX": true,
	"SRC-IP-CIDR": true, "SRC-IP-SUFFIX": true, "IP-ASN": true, "SRC-IP-ASN": true,
	"DST-PORT": true, "SRC-PORT": true, "NETWORK": true, "DSCP": true, "UID": true,
	"PROCESS-NAME": true, "PROCESS-NAME-REGEX": true, "PROCESS-NAME-WILDCARD": true,
	"PROCESS-PATH": true, "PROCESS-PATH-REGEX": true, "PROCESS-PATH-WILDCARD": true,
	"IN-NAME": true, "IN-TYPE": true, "IN-USER": true, "IN-PORT": true,
	"RULE-SET": true, "SUB-RULE": true,
	"AND": true, "OR": true, "NOT": true, "MATCH": true, "REMATCH-NAME": true,
}

// groupTypes are the supported mihomo policy-group types ("relay" was removed).
var groupTypes = map[string]bool{
	"select": true, "url-test": true, "fallback": true, "load-balance": true,
}

// builtinProxyTargets are the always-available proxy names.
var builtinProxyTargets = map[string]bool{
	"DIRECT": true, "REJECT": true, "REJECT-DROP": true, "PASS": true, "COMPATIBLE": true,
}

// serverOptionalNodeTypes are proxy types whose runtime does not use a
// server/port pair (the mihomo structure decoder validates the remaining types).
var serverOptionalNodeTypes = map[string]bool{
	"tailscale": true, "zerotier": true,
}

// dnsServerSchemes are the DNS server schemes the generated nameserver entries
// may use.
var dnsServerSchemes = map[string]bool{
	"udp": true, "tcp": true, "tls": true, "https": true, "quic": true,
	"h3": true, "dhcp": true, "system": true, "ts": true, "et": true,
}

// checkConfig runs the internal semantic checks over one decoded document. All
// violations are collected so an administrator sees the whole failure set.
func checkConfig(doc map[string]any) domain.Diagnostics {
	diags := domain.Diagnostics{}
	diags = append(diags, checkLegacyKeys(doc)...)
	diags = append(diags, checkMode(doc)...)
	diags = append(diags, checkSectionTypes(doc)...)

	proxyProviders, providerDiags := checkProxyProviders(doc)
	diags = append(diags, providerDiags...)
	ruleProviders, ruleProviderDiags := checkRuleProviders(doc)
	diags = append(diags, ruleProviderDiags...)
	proxies, proxyDiags := checkProxies(doc)
	diags = append(diags, proxyDiags...)
	groups, groupDiags := checkProxyGroups(doc, proxies, proxyProviders)
	diags = append(diags, groupDiags...)
	subRules, subRuleDiags := checkSubRules(doc)
	diags = append(diags, subRuleDiags...)
	diags = append(diags, checkRules(doc, proxies, groups, subRules, ruleProviders)...)
	diags = append(diags, checkListeners(doc, proxies, groups)...)
	diags = append(diags, checkTunnels(doc, proxies, groups)...)
	diags = append(diags, checkHosts(doc)...)
	diags = append(diags, checkDNS(doc)...)
	return diags
}

// checkLegacyKeys rejects the legacy capitalised sections.
func checkLegacyKeys(doc map[string]any) domain.Diagnostics {
	var diags domain.Diagnostics
	for _, key := range legacyKeys {
		if _, present := doc[key]; !present {
			continue
		}
		diags = append(diags, domain.Diagnostic{
			Severity: domain.SeverityError,
			Code:     codeLegacyKey,
			Scope:    domain.ScopeRender,
			Location: domain.Location{"section": key},
			Message:  fmt.Sprintf("legacy section %q is not a modern mihomo field", key),
			Hint:     "use the lower-case proxies / proxy-groups / rules sections",
		})
	}
	return diags
}

// checkMode validates the mihomo run mode.
func checkMode(doc map[string]any) domain.Diagnostics {
	raw, present := doc["mode"]
	if !present || raw == nil {
		return nil
	}
	mode, ok := raw.(string)
	if !ok {
		return domain.Diagnostics{strictDiag(codeStruct, "mode", "mode must be a string", "")}
	}
	switch mode {
	case "rule", "global", "direct":
		return nil
	default:
		return domain.Diagnostics{strictDiag(codeStruct, "mode", fmt.Sprintf("unsupported mode %q", mode), "use rule, global or direct")}
	}
}

// sectionKinds is the top-level type contract of the generated document.
var sectionKinds = map[string]string{
	"proxies":           "sequence",
	"proxy-groups":      "sequence",
	"rules":             "sequence",
	"listeners":         "sequence",
	"tunnels":           "sequence",
	"dns":               "mapping",
	"tun":               "mapping",
	"sniffer":           "mapping",
	"hosts":             "mapping",
	"proxy-providers":   "mapping",
	"rule-providers":    "mapping",
	"sub-rules":         "mapping",
	"profile":           "mapping",
	"ntp":               "mapping",
	"tls":               "mapping",
	"experimental":      "mapping",
	"geox-url":          "mapping",
	"iptables":          "mapping",
	"tuic-server":       "mapping",
	"clash-for-android": "mapping",
}

// checkSectionTypes validates the documented top-level section types.
func checkSectionTypes(doc map[string]any) domain.Diagnostics {
	var diags domain.Diagnostics
	keys := make([]string, 0, len(sectionKinds))
	for key := range sectionKinds {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		raw, present := doc[key]
		if !present || raw == nil {
			continue
		}
		kind := sectionKinds[key]
		switch kind {
		case "sequence":
			if _, ok := raw.([]any); !ok {
				diags = append(diags, strictDiag(codeStruct, key, fmt.Sprintf("%s must be a sequence", key), "use a YAML sequence"))
			}
		case "mapping":
			if _, ok := raw.(map[string]any); !ok {
				diags = append(diags, strictDiag(codeStruct, key, fmt.Sprintf("%s must be a mapping", key), "use a YAML mapping"))
			}
		}
	}
	return diags
}

// strictDiag builds a structural error diagnostic for one section.
func strictDiag(code domain.DiagnosticCode, section, message, hint string) domain.Diagnostic {
	return domain.Diagnostic{
		Severity: domain.SeverityError,
		Code:     code,
		Scope:    domain.ScopeRender,
		Location: domain.Location{"section": section},
		Message:  message,
		Hint:     hint,
	}
}

// checkProxies validates node identity/required fields and returns the node name
// set. Unknown/Alpha node fields are passed through and never rejected.
func checkProxies(doc map[string]any) (map[string]struct{}, domain.Diagnostics) {
	names := map[string]struct{}{}
	items, ok := sequenceOf(doc["proxies"])
	if !ok {
		return names, nil
	}
	var diags domain.Diagnostics
	for index, item := range items {
		mapping, ok := item.(map[string]any)
		if !ok {
			diags = append(diags, strictDiag(codeStruct, "proxies",
				fmt.Sprintf("proxies[%d] must be a mapping", index), ""))
			continue
		}
		name, _ := mapping["name"].(string)
		if strings.TrimSpace(name) == "" {
			diags = append(diags, strictDiag(codeNodeName,
				"proxies", fmt.Sprintf("proxies[%d] has no non-empty name", index), "every node needs a unique name"))
		} else if hasControlRune(name) {
			diags = append(diags, strictDiag(codeNodeName,
				"proxies", fmt.Sprintf("proxies[%d] name contains control characters", index), ""))
		} else if _, duplicate := names[name]; duplicate {
			diags = append(diags, strictDiag(codeNodeName,
				"proxies", fmt.Sprintf("node name %q is defined more than once", name), "node names must be unique"))
		} else {
			names[name] = struct{}{}
		}
		nodeType, _ := mapping["type"].(string)
		if strings.TrimSpace(nodeType) == "" {
			diags = append(diags, strictDiag(codeStruct,
				"proxies", fmt.Sprintf("proxies[%d] has no non-empty type", index), ""))
			continue
		}
		if serverOptionalNodeTypes[strings.ToLower(strings.TrimSpace(nodeType))] {
			continue
		}
		server, _ := mapping["server"].(string)
		if strings.TrimSpace(server) == "" {
			diags = append(diags, strictDiag(codeNodeServer,
				"proxies", fmt.Sprintf("node %q has no non-empty server", nodeName(mapping, index)), "every node except tailscale/zerotier needs a server"))
		}
		if port, ok := mapping["port"]; !ok || !validPort(port) {
			diags = append(diags, strictDiag(codeNodePort,
				"proxies", fmt.Sprintf("node %q has an invalid port", nodeName(mapping, index)), "the port must be an integer in 1..65535"))
		}
	}
	return names, diags
}

// nodeName returns the printable node name for diagnostics.
func nodeName(mapping map[string]any, index int) string {
	if name, ok := mapping["name"].(string); ok && name != "" {
		return name
	}
	return fmt.Sprintf("#%d", index)
}

// validPort reports whether a decoded port value is a valid TCP/UDP port.
func validPort(raw any) bool {
	port := 0
	switch value := raw.(type) {
	case int:
		port = value
	case int64:
		port = int(value)
	case uint64:
		port = int(value)
	case float64:
		port = int(value)
		if float64(port) != value {
			return false
		}
	case string:
		parsed, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil {
			return false
		}
		port = parsed
	default:
		return false
	}
	return port > 0 && port <= 65535
}

// checkProxyProviders validates proxy-provider structure and returns the names.
func checkProxyProviders(doc map[string]any) (map[string]struct{}, domain.Diagnostics) {
	names := map[string]struct{}{}
	providers, ok := mappingOf(doc["proxy-providers"])
	if !ok {
		return names, nil
	}
	var diags domain.Diagnostics
	for _, name := range sortedKeys(providers) {
		names[name] = struct{}{}
		entry, ok := providers[name].(map[string]any)
		if !ok {
			diags = append(diags, providerDiag(codeProviderStruct,
				fmt.Sprintf("proxy-providers[%q] must be a mapping", name)))
			continue
		}
		providerType, _ := entry["type"].(string)
		switch providerType {
		case "http":
			if url, _ := entry["url"].(string); strings.TrimSpace(url) == "" {
				diags = append(diags, providerDiag(codeProviderStruct,
					fmt.Sprintf("proxy-provider %q of type http needs a url", name)))
			}
		case "file":
			if path, _ := entry["path"].(string); strings.TrimSpace(path) == "" {
				diags = append(diags, providerDiag(codeProviderStruct,
					fmt.Sprintf("proxy-provider %q of type file needs a path", name)))
			}
		case "inline":
			if _, ok := sequenceOf(entry["payload"]); !ok {
				diags = append(diags, providerDiag(codeProviderStruct,
					fmt.Sprintf("proxy-provider %q of type inline needs a payload sequence", name)))
			}
		default:
			diags = append(diags, providerDiag(codeProviderStruct,
				fmt.Sprintf("proxy-provider %q has unsupported type %q", name, providerType)))
		}
	}
	return names, diags
}

// checkRuleProviders validates rule-provider structure and returns the names.
func checkRuleProviders(doc map[string]any) (map[string]struct{}, domain.Diagnostics) {
	names := map[string]struct{}{}
	providers, ok := mappingOf(doc["rule-providers"])
	if !ok {
		return names, nil
	}
	var diags domain.Diagnostics
	for _, name := range sortedKeys(providers) {
		names[name] = struct{}{}
		entry, ok := providers[name].(map[string]any)
		if !ok {
			diags = append(diags, providerDiag(codeProviderStruct,
				fmt.Sprintf("rule-providers[%q] must be a mapping", name)))
			continue
		}
		providerType, _ := entry["type"].(string)
		switch providerType {
		case "http":
			if url, _ := entry["url"].(string); strings.TrimSpace(url) == "" {
				diags = append(diags, providerDiag(codeProviderStruct,
					fmt.Sprintf("rule-provider %q of type http needs a url", name)))
			}
		case "file":
			if path, _ := entry["path"].(string); strings.TrimSpace(path) == "" {
				diags = append(diags, providerDiag(codeProviderStruct,
					fmt.Sprintf("rule-provider %q of type file needs a path", name)))
			}
		case "inline":
			if _, ok := sequenceOf(entry["payload"]); !ok {
				diags = append(diags, providerDiag(codeProviderStruct,
					fmt.Sprintf("rule-provider %q of type inline needs a payload sequence", name)))
			}
		default:
			diags = append(diags, providerDiag(codeProviderStruct,
				fmt.Sprintf("rule-provider %q has unsupported type %q", name, providerType)))
		}
		if behavior, _ := entry["behavior"].(string); behavior != "" && behavior != "domain" && behavior != "ipcidr" && behavior != "classical" {
			diags = append(diags, providerDiag(codeProviderStruct,
				fmt.Sprintf("rule-provider %q has unsupported behavior %q", name, behavior)))
		}
		if format, _ := entry["format"].(string); format != "" && format != "yaml" && format != "text" && format != "mrs" {
			diags = append(diags, providerDiag(codeProviderStruct,
				fmt.Sprintf("rule-provider %q has unsupported format %q", name, format)))
		}
	}
	return names, diags
}

// checkProxyGroups validates group structure, member references and the group
// dependency graph. It returns the final group name set.
func checkProxyGroups(doc map[string]any, proxies, proxyProviders map[string]struct{}) (map[string]struct{}, domain.Diagnostics) {
	names := map[string]struct{}{}
	items, ok := sequenceOf(doc["proxy-groups"])
	if !ok {
		return names, nil
	}
	var diags domain.Diagnostics
	mappings := make([]map[string]any, 0, len(items))
	for index, item := range items {
		mapping, ok := item.(map[string]any)
		if !ok {
			diags = append(diags, strictDiag(codeStruct, "proxy-groups",
				fmt.Sprintf("proxy-groups[%d] must be a mapping", index), ""))
			continue
		}
		mappings = append(mappings, mapping)
		name, _ := mapping["name"].(string)
		if strings.TrimSpace(name) == "" {
			diags = append(diags, strictDiag(codeRefGroup, "proxy-groups",
				fmt.Sprintf("proxy-groups[%d] has no non-empty name", index), ""))
			continue
		}
		if _, duplicate := names[name]; duplicate {
			diags = append(diags, strictDiag(codeRefGroup, "proxy-groups",
				fmt.Sprintf("proxy group %q is defined more than once", name), "group names must be unique"))
			continue
		}
		names[name] = struct{}{}
		diags = append(diags, checkGroupOptions(name, mapping)...)
	}

	cycleDiags := checkGroupCycles(mappings, names)
	diags = append(diags, cycleDiags...)

	for index, mapping := range mappings {
		name, _ := mapping["name"].(string)
		if name == "" {
			continue
		}
		location := domain.Location{"group": name, "group_index": index}
		if raw, present := mapping["proxies"]; present && raw != nil {
			members, ok := sequenceOf(raw)
			if !ok {
				diags = append(diags, strictDiag(codeStruct, "proxy-groups",
					fmt.Sprintf("group %q proxies must be a sequence", name), ""))
			}
			for _, member := range members {
				target, _ := member.(string)
				target = strings.TrimSpace(target)
				if target == "" {
					diags = append(diags, strictDiag(codeStruct, "proxy-groups",
						fmt.Sprintf("group %q has an empty proxies entry", name), ""))
					continue
				}
				if _, ok := proxies[target]; ok {
					continue
				}
				if _, ok := names[target]; ok {
					continue
				}
				if builtinProxyTargets[target] {
					continue
				}
				diags = append(diags, domain.Diagnostic{
					Severity: domain.SeverityError,
					Code:     codeRefProxy,
					Scope:    domain.ScopeRender,
					Location: location,
					Message:  fmt.Sprintf("group %q references unknown proxy or group %q", name, target),
					Hint:     "add the target to proxies/proxy-groups or remove the group member",
				})
			}
		}
		if raw, present := mapping["use"]; present && raw != nil {
			used, ok := sequenceOf(raw)
			if !ok {
				diags = append(diags, strictDiag(codeStruct, "proxy-groups",
					fmt.Sprintf("group %q use must be a sequence", name), ""))
			}
			for _, item := range used {
				provider, _ := item.(string)
				provider = strings.TrimSpace(provider)
				if _, ok := proxyProviders[provider]; !ok {
					diags = append(diags, domain.Diagnostic{
						Severity: domain.SeverityError,
						Code:     codeProviderStruct,
						Scope:    domain.ScopeRender,
						Location: location,
						Message:  fmt.Sprintf("group %q uses unknown proxy-provider %q", name, provider),
						Hint:     "add the proxy-provider or remove it from the group",
					})
				}
			}
		}
	}
	return names, diags
}

// checkGroupOptions validates the group type and its option compatibility.
func checkGroupOptions(name string, mapping map[string]any) domain.Diagnostics {
	var diags domain.Diagnostics
	groupType, _ := mapping["type"].(string)
	groupType = strings.TrimSpace(groupType)
	if !groupTypes[groupType] {
		diags = append(diags, strictDiag(codeStruct, "proxy-groups",
			fmt.Sprintf("group %q has unsupported type %q", name, groupType), "use select, url-test, fallback or load-balance"))
		return diags
	}
	url := optionalString(mapping, "url")
	if groupType == "select" {
		if url != "" {
			diags = append(diags, strictDiag(codeStruct, "proxy-groups",
				fmt.Sprintf("select group %q must not set url", name), ""))
		}
		for _, key := range []string{"interval", "timeout", "tolerance"} {
			if _, present := mapping[key]; present {
				diags = append(diags, strictDiag(codeStruct, "proxy-groups",
					fmt.Sprintf("select group %q must not set %s", name, key), ""))
			}
		}
		for _, key := range []string{"strategy", "hash-key"} {
			if optionalString(mapping, key) != "" {
				diags = append(diags, strictDiag(codeStruct, "proxy-groups",
					fmt.Sprintf("select group %q must not set %s", name, key), ""))
			}
		}
		return diags
	}
	if url == "" {
		diags = append(diags, strictDiag(codeStruct, "proxy-groups",
			fmt.Sprintf("group %q of type %s requires url", name, groupType), "health-check groups need a url"))
	}
	if groupType != "load-balance" {
		if optionalString(mapping, "strategy") != "" || optionalString(mapping, "hash-key") != "" {
			diags = append(diags, strictDiag(codeStruct, "proxy-groups",
				fmt.Sprintf("group %q of type %s must not set strategy/hash-key", name, groupType), ""))
		}
	}
	return diags
}

// checkGroupCycles rejects cyclic group references.
func checkGroupCycles(groups []map[string]any, names map[string]struct{}) domain.Diagnostics {
	edges := make(map[string][]string, len(groups))
	for _, group := range groups {
		name, _ := group["name"].(string)
		if name == "" {
			continue
		}
		members, _ := sequenceOf(group["proxies"])
		for _, member := range members {
			target, _ := member.(string)
			target = strings.TrimSpace(target)
			if _, ok := names[target]; ok {
				edges[name] = append(edges[name], target)
			}
		}
	}
	var diags domain.Diagnostics
	if cycle := firstCycle(names, edges); cycle != "" {
		diags = append(diags, strictDiag(codeRefCycle, "proxy-groups",
			fmt.Sprintf("proxy group dependency cycle detected at %q", cycle),
			"make group references acyclic"))
	}
	return diags
}

// checkSubRules validates the sub-rules mapping and its reference graph. It
// returns the sub-rule name set.
func checkSubRules(doc map[string]any) (map[string]struct{}, domain.Diagnostics) {
	names := map[string]struct{}{}
	subRules, ok := mappingOf(doc["sub-rules"])
	if !ok {
		return names, nil
	}
	var diags domain.Diagnostics
	edges := make(map[string][]string, len(subRules))
	for _, name := range sortedKeys(subRules) {
		names[name] = struct{}{}
	}
	for _, name := range sortedKeys(subRules) {
		items, ok := sequenceOf(subRules[name])
		if !ok {
			diags = append(diags, strictDiag(codeStruct, "sub-rules",
				fmt.Sprintf("sub-rules[%q] must be a sequence of rule strings", name), ""))
			continue
		}
		for index, item := range items {
			text, ok := item.(string)
			if !ok {
				diags = append(diags, strictDiag(codeStruct, "sub-rules",
					fmt.Sprintf("sub-rules[%q][%d] must be a string", name, index), ""))
				continue
			}
			fields := splitTopLevel(text, ',')
			if len(fields) == 0 {
				continue
			}
			kind := strings.ToUpper(strings.TrimSpace(fields[0]))
			if kind != "SUB-RULE" || len(fields) < 2 {
				continue
			}
			target := strings.TrimSpace(fields[len(fields)-1])
			if _, ok := names[target]; !ok {
				diags = append(diags, domain.Diagnostic{
					Severity: domain.SeverityError,
					Code:     codeRefSubRule,
					Scope:    domain.ScopeRender,
					Location: domain.Location{"sub_rule": name, "rule_index": index},
					Message:  fmt.Sprintf("sub-rule %q references unknown sub-rule %q", name, target),
				})
				continue
			}
			edges[name] = append(edges[name], target)
		}
	}
	if cycle := firstCycle(names, edges); cycle != "" {
		diags = append(diags, strictDiag(codeRefCycle, "sub-rules",
			fmt.Sprintf("sub-rule dependency cycle detected at %q", cycle), "make sub-rule references acyclic"))
	}
	return names, diags
}

// checkRules validates rule types, targets, provider/sub-rule references and the
// MATCH position.
func checkRules(doc map[string]any, proxies, groups, subRules, ruleProviders map[string]struct{}) domain.Diagnostics {
	items, ok := sequenceOf(doc["rules"])
	if !ok {
		return nil
	}
	var diags domain.Diagnostics
	matchIndex := -1
	matchCount := 0
	for index, item := range items {
		text, ok := item.(string)
		if !ok {
			diags = append(diags, strictDiag(codeStruct, "rules",
				fmt.Sprintf("rules[%d] must be a string", index), ""))
			continue
		}
		location := domain.Location{"rule_index": index, "rule": text}
		fields := splitTopLevel(text, ',')
		if len(fields) == 0 || strings.TrimSpace(fields[0]) == "" {
			diags = append(diags, strictDiag(codeStruct, "rules",
				fmt.Sprintf("rules[%d] is empty", index), ""))
			continue
		}
		kind := strings.ToUpper(strings.TrimSpace(fields[0]))
		if !knownRuleTypes[kind] {
			diags = append(diags, strictDiag(codeStruct, "rules",
				fmt.Sprintf("rules[%d] has unsupported type %q", index, kind),
				"use a mihomo v1.19.34 rule type"))
			continue
		}
		if kind == "MATCH" {
			matchCount++
			matchIndex = index
			if len(fields) != 2 || strings.TrimSpace(fields[1]) == "" {
				diags = append(diags, strictDiag(codeMatch, "rules",
					fmt.Sprintf("MATCH rule %q must be \"MATCH,<target>\"", text), ""))
				continue
			}
			diags = append(diags, checkRuleTarget(text, location, strings.TrimSpace(fields[1]), proxies, groups, subRules)...)
			continue
		}
		if len(fields) < 2 {
			diags = append(diags, strictDiag(codeStruct, "rules",
				fmt.Sprintf("rules[%d] %q has no target", index, text), "every non-MATCH rule needs a target field"))
			continue
		}
		targetIndex := len(fields) - 1
		if targetIndex > 1 && strings.EqualFold(strings.TrimSpace(fields[targetIndex]), "no-resolve") {
			targetIndex--
		}
		target := strings.TrimSpace(fields[targetIndex])
		switch kind {
		case "REMATCH-NAME":
			// The payload is a rule name, not a proxy target.
		case "SUB-RULE":
			if _, ok := subRules[target]; !ok {
				diags = append(diags, domain.Diagnostic{
					Severity: domain.SeverityError,
					Code:     codeRefSubRule,
					Scope:    domain.ScopeRender,
					Location: location,
					Message:  fmt.Sprintf("SUB-RULE rule references unknown sub-rule %q", target),
				})
			}
		case "RULE-SET":
			provider := strings.TrimSpace(fields[1])
			if _, ok := ruleProviders[provider]; !ok {
				diags = append(diags, domain.Diagnostic{
					Severity: domain.SeverityError,
					Code:     codeRefRuleProvider,
					Scope:    domain.ScopeRender,
					Location: location,
					Message:  fmt.Sprintf("RULE-SET rule references unknown rule-provider %q", provider),
				})
			}
		default:
			diags = append(diags, checkRuleTarget(text, location, target, proxies, groups, subRules)...)
		}
	}
	if matchCount > 1 {
		diags = append(diags, strictDiag(codeMatch, "rules",
			fmt.Sprintf("configuration has %d MATCH rules, exactly one is allowed", matchCount),
			"keep a single terminal MATCH rule"))
	}
	if matchCount == 1 && matchIndex != len(items)-1 {
		diags = append(diags, strictDiag(codeMatch, "rules",
			fmt.Sprintf("MATCH rule must be the last rule (found at index %d of %d)", matchIndex, len(items)),
			"move MATCH to the end"))
	}
	return diags
}

// checkRuleTarget verifies one rule target against the proxy/group/sub-rule sets.
func checkRuleTarget(rule string, location domain.Location, target string, proxies, groups, subRules map[string]struct{}) domain.Diagnostics {
	if target == "" {
		return domain.Diagnostics{strictDiag(codeStruct, "rules", fmt.Sprintf("rule %q has an empty target", rule), "")}
	}
	if _, ok := proxies[target]; ok {
		return nil
	}
	if _, ok := groups[target]; ok {
		return nil
	}
	if _, ok := subRules[target]; ok {
		return nil
	}
	if builtinProxyTargets[target] {
		return nil
	}
	return domain.Diagnostics{{
		Severity: domain.SeverityError,
		Code:     codeRefRuleTarget,
		Scope:    domain.ScopeRender,
		Location: location,
		Message:  fmt.Sprintf("rule target %q does not exist", target),
		Hint:     "create the target group/proxy or fix the rule",
	}}
}

// checkListeners validates listener identities and proxy references.
func checkListeners(doc map[string]any, proxies, groups map[string]struct{}) domain.Diagnostics {
	items, ok := sequenceOf(doc["listeners"])
	if !ok {
		return nil
	}
	var diags domain.Diagnostics
	seen := map[string]struct{}{}
	for index, item := range items {
		mapping, ok := item.(map[string]any)
		if !ok {
			diags = append(diags, strictDiag(codeStruct, "listeners",
				fmt.Sprintf("listeners[%d] must be a mapping", index), ""))
			continue
		}
		listenerType, _ := mapping["type"].(string)
		if strings.TrimSpace(listenerType) == "" {
			diags = append(diags, strictDiag(codeStruct, "listeners",
				fmt.Sprintf("listeners[%d] has no non-empty type", index), ""))
		}
		if name, _ := mapping["name"].(string); name != "" {
			if _, duplicate := seen[name]; duplicate {
				diags = append(diags, strictDiag(codeStruct, "listeners",
					fmt.Sprintf("listener %q is defined more than once", name), "listener names must be unique"))
			}
			seen[name] = struct{}{}
		}
		if proxy, _ := mapping["proxy"].(string); strings.TrimSpace(proxy) != "" {
			diags = append(diags, checkNamedTarget(proxy, codeRefListener, "listener", proxies, groups)...)
		}
	}
	return diags
}

// checkTunnels validates tunnel proxy references. Tunnels accept both the string
// form "network,listen,target,proxy" and the mapping form.
func checkTunnels(doc map[string]any, proxies, groups map[string]struct{}) domain.Diagnostics {
	items, ok := sequenceOf(doc["tunnels"])
	if !ok {
		return nil
	}
	var diags domain.Diagnostics
	for index, item := range items {
		switch tunnel := item.(type) {
		case string:
			fields := strings.Split(tunnel, ",")
			if len(fields) < 4 {
				diags = append(diags, strictDiag(codeRefTunnel, "tunnels",
					fmt.Sprintf("tunnels[%d] %q must be \"network,listen,target,proxy\"", index, tunnel), ""))
				continue
			}
			proxy := strings.TrimSpace(fields[len(fields)-1])
			diags = append(diags, checkNamedTarget(proxy, codeRefTunnel, "tunnel", proxies, groups)...)
		case map[string]any:
			if raw, present := tunnel["proxy"]; present {
				proxy, _ := raw.(string)
				diags = append(diags, checkNamedTarget(strings.TrimSpace(proxy), codeRefTunnel, "tunnel", proxies, groups)...)
			} else {
				diags = append(diags, strictDiag(codeRefTunnel, "tunnels",
					fmt.Sprintf("tunnels[%d] has no proxy target", index), ""))
			}
			for _, key := range []string{"network", "address", "target"} {
				if raw, present := tunnel[key]; present && raw != nil {
					if _, ok := raw.(string); !ok {
						if _, ok := sequenceOf(raw); !ok {
							diags = append(diags, strictDiag(codeStruct, "tunnels",
								fmt.Sprintf("tunnels[%d].%s must be a string or sequence", index, key), ""))
						}
					}
				}
			}
		default:
			diags = append(diags, strictDiag(codeStruct, "tunnels",
				fmt.Sprintf("tunnels[%d] must be a string or mapping", index), ""))
		}
	}
	return diags
}

// checkNamedTarget verifies one proxy/group reference.
func checkNamedTarget(target string, code domain.DiagnosticCode, section string, proxies, groups map[string]struct{}) domain.Diagnostics {
	if target == "" {
		return domain.Diagnostics{strictDiag(code, section, section+" has an empty proxy target", "")}
	}
	if _, ok := proxies[target]; ok {
		return nil
	}
	if _, ok := groups[target]; ok {
		return nil
	}
	if builtinProxyTargets[target] {
		return nil
	}
	return domain.Diagnostics{{
		Severity: domain.SeverityError,
		Code:     code,
		Scope:    domain.ScopeRender,
		Location: domain.Location{"target": target, "section": section},
		Message:  fmt.Sprintf("%s references unknown proxy or group %q", section, target),
	}}
}

// checkHosts validates the hosts mapping and rejects alias cycles.
func checkHosts(doc map[string]any) domain.Diagnostics {
	hosts, ok := mappingOf(doc["hosts"])
	if !ok {
		return nil
	}
	var diags domain.Diagnostics
	edges := make(map[string]string, len(hosts))
	names := make(map[string]struct{}, len(hosts))
	for _, key := range sortedKeys(hosts) {
		names[key] = struct{}{}
		switch value := hosts[key].(type) {
		case string:
			if isDomainAlias(value) {
				edges[key] = strings.ToLower(strings.TrimSpace(value))
			}
		case []any:
			for _, item := range value {
				if _, ok := item.(string); !ok {
					diags = append(diags, strictDiag(codeStruct, "hosts",
						fmt.Sprintf("hosts[%q] entries must be strings", key), ""))
					break
				}
			}
		default:
			diags = append(diags, strictDiag(codeStruct, "hosts",
				fmt.Sprintf("hosts[%q] must be a string or a sequence of strings", key), ""))
		}
	}
	for _, name := range sortedKeys(hosts) {
		visited := map[string]bool{}
		current := strings.ToLower(name)
		for {
			next, ok := edges[current]
			if !ok {
				break
			}
			if visited[current] {
				diags = append(diags, strictDiag(codeHosts, "hosts",
					fmt.Sprintf("hosts alias cycle detected at %q", name), "make hosts aliases acyclic"))
				break
			}
			visited[current] = true
			current = next
		}
	}
	return diags
}

// isDomainAlias reports whether a hosts value is a domain alias target rather
// than an IP, "lan" marker or list entry.
func isDomainAlias(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" || strings.EqualFold(value, "lan") {
		return false
	}
	if _, err := netip.ParseAddr(value); err == nil {
		return false
	}
	return strings.Contains(value, ".") || !strings.Contains(value, ":")
}

// checkDNS validates the DNS section preconditions and value syntax.
func checkDNS(doc map[string]any) domain.Diagnostics {
	dns, ok := mappingOf(doc["dns"])
	if !ok {
		return nil
	}
	var diags domain.Diagnostics
	enabled := false
	if raw, present := dns["enable"]; present {
		value, ok := raw.(bool)
		if !ok {
			diags = append(diags, strictDiag(codeStruct, "dns", "dns.enable must be a boolean", ""))
		}
		enabled = value
	}
	nameservers := stringListValue(dns["nameserver"])
	if enabled && len(nameservers) == 0 {
		diags = append(diags, strictDiag(codeDNSNameserverEmpty, "dns",
			"dns.enable is true but dns.nameserver is empty", "configure dns.nameserver"))
	}
	for _, server := range nameservers {
		if !validDNSServer(server) {
			diags = append(diags, strictDiag(codeDNSPolicyValue, "dns",
				fmt.Sprintf("dns.nameserver entry %q is not a supported DNS server", server), ""))
		}
	}

	if raw, present := dns["default-nameserver"]; present && raw != nil {
		defaults, ok := sequenceOf(raw)
		if !ok {
			diags = append(diags, strictDiag(codeStruct, "dns", "dns.default-nameserver must be a sequence", ""))
		} else {
			for _, item := range defaults {
				server, _ := item.(string)
				if !validDefaultNameserver(server) {
					diags = append(diags, strictDiag(codeDNSDefault, "dns",
						fmt.Sprintf("dns.default-nameserver entry %q is not a pure IP (or system/dhcp://)", server), "default-nameserver entries must be pure IPs"))
				}
			}
		}
	}

	proxyNameservers := stringListValue(dns["proxy-server-nameserver"])
	for _, server := range proxyNameservers {
		if !validDNSServer(server) {
			diags = append(diags, strictDiag(codeDNSPolicyValue, "dns",
				fmt.Sprintf("dns.proxy-server-nameserver entry %q is not a supported DNS server", server), ""))
		}
	}
	policyDiags, policyKeys := checkDNSPolicy(dns, "proxy-server-nameserver-policy")
	diags = append(diags, policyDiags...)
	nameserverPolicyDiags, _ := checkDNSPolicy(dns, "nameserver-policy")
	diags = append(diags, nameserverPolicyDiags...)
	if len(policyKeys) > 0 && len(proxyNameservers) == 0 {
		diags = append(diags, strictDiag(codeDNSPolicyPrecond, "dns",
			"dns.proxy-server-nameserver-policy is set but dns.proxy-server-nameserver is empty",
			"configure proxy-server-nameserver entries for the generated policy"))
	}
	if raw, present := dns["respect-rules"]; present {
		respectRules, _ := raw.(bool)
		if respectRules && len(proxyNameservers) == 0 {
			diags = append(diags, strictDiag(codeDNSPolicyPrecond, "dns",
				"dns.respect-rules requires a non-empty dns.proxy-server-nameserver", ""))
		}
	}
	if raw, present := dns["fake-ip-range"]; present && raw != nil {
		value, _ := raw.(string)
		prefix, err := netip.ParsePrefix(value)
		if err != nil || !prefix.Addr().Is4() {
			diags = append(diags, strictDiag(codeDNSFakeIP, "dns",
				fmt.Sprintf("dns.fake-ip-range %q is not an IPv4 prefix", value), ""))
		}
	}
	if raw, present := dns["fake-ip-range6"]; present && raw != nil {
		value, _ := raw.(string)
		prefix, err := netip.ParsePrefix(value)
		if err != nil || !prefix.Addr().Is6() {
			diags = append(diags, strictDiag(codeDNSFakeIP, "dns",
				fmt.Sprintf("dns.fake-ip-range6 %q is not an IPv6 prefix", value), ""))
		}
	}
	if raw, present := dns["enhanced-mode"]; present {
		mode, _ := raw.(string)
		if mode != "redir-host" && mode != "fake-ip" {
			diags = append(diags, strictDiag(codeDNSFakeIP, "dns",
				fmt.Sprintf("dns.enhanced-mode %q is unsupported", mode), "use redir-host or fake-ip"))
		}
	}
	if raw, present := dns["fallback-filter"]; present && raw != nil {
		filter, ok := raw.(map[string]any)
		if !ok {
			diags = append(diags, strictDiag(codeStruct, "dns", "dns.fallback-filter must be a mapping", ""))
		} else {
			if value, present := filter["geoip"]; present {
				if _, ok := value.(bool); !ok {
					diags = append(diags, strictDiag(codeStruct, "dns", "dns.fallback-filter.geoip must be a boolean", ""))
				}
			}
			for _, key := range []string{"geoip-code", "geosite"} {
				if value, present := filter[key]; present {
					if _, ok := value.(string); !ok {
						diags = append(diags, strictDiag(codeStruct, "dns",
							fmt.Sprintf("dns.fallback-filter.%s must be a string", key), ""))
					}
				}
			}
			for _, key := range []string{"ipcidr", "domain"} {
				if value, present := filter[key]; present && value != nil {
					if _, ok := sequenceOf(value); !ok {
						diags = append(diags, strictDiag(codeStruct, "dns",
							fmt.Sprintf("dns.fallback-filter.%s must be a sequence", key), ""))
					}
				}
			}
		}
	}
	return diags
}

// checkDNSPolicy validates one DNS policy mapping and returns the flattened
// policy keys. Duplicate normalized keys are a conflict.
func checkDNSPolicy(dns map[string]any, section string) (domain.Diagnostics, []string) {
	raw, present := dns[section]
	if !present || raw == nil {
		return nil, nil
	}
	policy, ok := mappingOf(raw)
	if !ok {
		return domain.Diagnostics{strictDiag(codeStruct, "dns",
			fmt.Sprintf("dns.%s must be a mapping", section), "")}, nil
	}
	var diags domain.Diagnostics
	var keys []string
	seen := make(map[string]struct{})
	for _, rawKey := range sortedKeys(policy) {
		for _, key := range strings.Split(rawKey, ",") {
			key = strings.TrimSpace(key)
			if key == "" {
				continue
			}
			normalized := strings.ToLower(strings.TrimSuffix(key, "."))
			if previous, duplicate := seen[normalized]; duplicate {
				diags = append(diags, strictDiag(codeDNSPolicyConflict, "dns",
					fmt.Sprintf("dns.%s maps %q more than once", section, previous), "merge the duplicate policy entries"))
				continue
			}
			if !validPolicyKey(normalized) {
				diags = append(diags, strictDiag(codeDNSPolicyKey, "dns",
					fmt.Sprintf("dns.%s key %q is not a valid domain, +.suffix, geosite: or rule-set: key", section, key), ""))
				continue
			}
			seen[normalized] = struct{}{}
			keys = append(keys, normalized)
		}
		servers, ok := stringListAny(policy[rawKey])
		if !ok {
			diags = append(diags, strictDiag(codeDNSPolicyValue, "dns",
				fmt.Sprintf("dns.%s[%q] must be a string or a sequence of strings", section, rawKey), ""))
			continue
		}
		for _, server := range servers {
			if !validDNSServer(server) {
				diags = append(diags, strictDiag(codeDNSPolicyValue, "dns",
					fmt.Sprintf("dns.%s[%q] value %q is not a supported DNS server", section, rawKey, server), ""))
			}
		}
	}
	return diags, keys
}

// validPolicyKey reports whether one normalized policy key is supported.
func validPolicyKey(key string) bool {
	if key == "" || strings.ContainsAny(key, " \t/") {
		return false
	}
	if strings.HasPrefix(key, "geosite:") || strings.HasPrefix(key, "rule-set:") {
		return len(strings.SplitN(key, ":", 2)[1]) > 0
	}
	suffix := strings.TrimPrefix(key, "+.")
	if suffix == "" {
		return false
	}
	for _, label := range strings.Split(suffix, ".") {
		if label == "" {
			return false
		}
		for _, r := range label {
			switch {
			case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_', r == '*', r > 127:
			default:
				return false
			}
		}
	}
	return true
}

// validDefaultNameserver reports whether one default-nameserver entry is a pure
// IP or one of the documented non-IP forms.
func validDefaultNameserver(server string) bool {
	server = strings.TrimSpace(server)
	if server == "" {
		return false
	}
	if strings.EqualFold(server, "system") {
		return true
	}
	if strings.HasPrefix(strings.ToLower(server), "dhcp://") {
		return true
	}
	_, err := netip.ParseAddr(server)
	return err == nil
}

// validDNSServer reports whether one DNS server entry can be parsed by mihomo.
func validDNSServer(server string) bool {
	server = strings.TrimSpace(server)
	if server == "" {
		return false
	}
	if index := strings.IndexByte(server, '#'); index >= 0 {
		server = strings.TrimSpace(server[:index])
	}
	if server == "" {
		return false
	}
	if strings.EqualFold(server, "system") {
		return true
	}
	if index := strings.Index(server, "://"); index > 0 {
		return dnsServerSchemes[strings.ToLower(server[:index])]
	}
	_, err := netip.ParseAddr(server)
	return err == nil
}

// checkProviderContent validates provider-mode structure: one provider document
// per selected source, top-level "proxies" sequences and globally unique node
// names. The synthesized mihomo check runs after this phase.
func checkProviderContent(candidate Candidate, doc map[string]any) domain.Diagnostics {
	switch candidate.OutputMode {
	case domain.OutputModeInline:
		// Documented semantics: inline mode ignores provider content.
		return nil
	case domain.OutputModeProviders:
	default:
		return domain.Diagnostics{strictDiag(codeStruct, "output_mode",
			fmt.Sprintf("unsupported output mode %q", candidate.OutputMode), "use inline or providers")}
	}
	if len(candidate.Providers) == 0 {
		return domain.Diagnostics{providerDiag(codeProviderStruct,
			"provider output mode requires one provider document per source")}
	}
	declared, _ := mappingOf(doc["proxy-providers"])
	var diags domain.Diagnostics
	seen := make(map[string]struct{}, len(candidate.Providers))
	nodeNames := make(map[string]string)
	for index, provider := range candidate.Providers {
		sourceID := strings.TrimSpace(provider.SourceID)
		if sourceID == "" {
			diags = append(diags, providerDiag(codeProviderStruct,
				fmt.Sprintf("provider[%d] has no source id", index)))
			continue
		}
		if _, duplicate := seen[sourceID]; duplicate {
			diags = append(diags, providerDiag(codeProviderStruct,
				fmt.Sprintf("provider %q is generated more than once", sourceID)))
			continue
		}
		seen[sourceID] = struct{}{}
		if _, declared := declared[sourceID]; !declared {
			diags = append(diags, providerDiag(codeProviderStruct,
				fmt.Sprintf("provider %q is not declared in proxy-providers", sourceID)))
		}
		providerDoc, yamlErr := decodeStrictYAML(provider.YAML)
		if yamlErr != nil {
			inside := yamlErr.diag()
			inside.Message = fmt.Sprintf("provider %q: %s", sourceID, inside.Message)
			diags = append(diags, inside)
			continue
		}
		rawProxies, present := providerDoc["proxies"]
		if !present || rawProxies == nil {
			diags = append(diags, providerDiag(codeProviderStruct,
				fmt.Sprintf("provider %q has no proxies section", sourceID)))
			continue
		}
		items, ok := rawProxies.([]any)
		if !ok {
			diags = append(diags, providerDiag(codeProviderStruct,
				fmt.Sprintf("provider %q proxies must be a sequence", sourceID)))
			continue
		}
		for nodeIndex, item := range items {
			mapping, ok := item.(map[string]any)
			if !ok {
				diags = append(diags, providerDiag(codeProviderStruct,
					fmt.Sprintf("provider %q proxies[%d] must be a mapping", sourceID, nodeIndex)))
				continue
			}
			name, _ := mapping["name"].(string)
			if strings.TrimSpace(name) == "" {
				diags = append(diags, providerDiag(codeProviderStruct,
					fmt.Sprintf("provider %q proxies[%d] has no non-empty name", sourceID, nodeIndex)))
				continue
			}
			if previous, duplicate := nodeNames[name]; duplicate {
				diags = append(diags, providerDiag(codeProviderDup,
					fmt.Sprintf("node name %q is defined by both %q and %q", name, previous, sourceID)))
				continue
			}
			nodeNames[name] = sourceID
		}
	}
	return diags
}

// firstCycle returns the first node of a dependency cycle, or "".
func firstCycle(nodes map[string]struct{}, edges map[string][]string) string {
	const (
		unvisited = 0
		visiting  = 1
		done      = 2
	)
	state := make(map[string]int, len(nodes))
	var visit func(name string) string
	visit = func(name string) string {
		switch state[name] {
		case visiting:
			return name
		case done:
			return ""
		}
		state[name] = visiting
		for _, target := range edges[name] {
			if cycle := visit(target); cycle != "" {
				return cycle
			}
		}
		state[name] = done
		return ""
	}
	keys := make([]string, 0, len(nodes))
	for name := range nodes {
		keys = append(keys, name)
	}
	sort.Strings(keys)
	for _, name := range keys {
		if cycle := visit(name); cycle != "" {
			return cycle
		}
	}
	return ""
}

// splitTopLevel splits text by sep, ignoring separators inside parentheses.
func splitTopLevel(text string, sep byte) []string {
	var fields []string
	depth := 0
	start := 0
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
				fields = append(fields, text[start:i])
				start = i + 1
			}
		}
	}
	fields = append(fields, text[start:])
	return fields
}

// hasControlRune reports whether a name contains a control character.
func hasControlRune(value string) bool {
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

// sequenceOf decodes an optional YAML sequence; ok is false for a wrong type.
func sequenceOf(raw any) ([]any, bool) {
	if raw == nil {
		return nil, true
	}
	items, ok := raw.([]any)
	return items, ok
}

// mappingOf decodes an optional YAML mapping; ok is false for a wrong type.
func mappingOf(raw any) (map[string]any, bool) {
	if raw == nil {
		return map[string]any{}, true
	}
	mapping, ok := raw.(map[string]any)
	return mapping, ok
}

// stringListValue returns the decoded string entries of an optional sequence,
// ignoring other types (reported by callers separately).
func stringListValue(raw any) []string {
	items, ok := raw.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		if text, ok := item.(string); ok {
			out = append(out, text)
		}
	}
	return out
}

// stringListAny accepts a single string or a sequence of strings.
func stringListAny(raw any) ([]string, bool) {
	switch value := raw.(type) {
	case string:
		return []string{value}, true
	case []any:
		out := make([]string, 0, len(value))
		for _, item := range value {
			text, ok := item.(string)
			if !ok {
				return nil, false
			}
			out = append(out, text)
		}
		return out, true
	default:
		return nil, false
	}
}

// optionalString returns a string field value or "".
func optionalString(mapping map[string]any, key string) string {
	value, _ := mapping[key].(string)
	return strings.TrimSpace(value)
}

// sortedKeys returns mapping keys sorted.
func sortedKeys(mapping map[string]any) []string {
	keys := make([]string, 0, len(mapping))
	for key := range mapping {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
