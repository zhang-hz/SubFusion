package fusion

import (
	"fmt"
	"sort"
	"strings"

	"subfusion/internal/domain"
)

// builtinTemplateYAML is the modern mihomo baseline every profile starts from.
// It is deliberately minimal but loadable: general inbound fields, a usable DNS
// block and the profile cache switches. Unknown/Alpha mihomo fields survive the
// merge untouched, and the generated sections (proxies, proxy-groups, rules,
// providers, generated DNS policy, merged hosts) are injected after the merge.
const builtinTemplateYAML = `mixed-port: 7890
mode: rule
log-level: warning
ipv6: false
allow-lan: false
unified-delay: true
tcp-concurrent: true
dns:
  enable: true
  ipv6: false
  use-hosts: true
  enhanced-mode: fake-ip
  fake-ip-range: 198.18.0.1/16
  fake-ip-filter:
    - "+.lan"
    - "*.local"
  default-nameserver:
    - 223.5.5.5
    - 119.29.29.29
  nameserver:
    - https://dns.alidns.com/dns-query
    - https://doh.pub/dns-query
profile:
  store-selected: true
  store-fake-ip: true
`

// legacyKeys are the Clash-style capitalised section names rejected by mihomo's
// modern schema. Accepting them silently would generate an empty route table.
var legacyKeys = []string{"Proxy", "Proxy Group", "Rule"}

// baseSections are the base parts consumed by the generation stages before the
// output document is assembled.
type baseSections struct {
	// staticNodes are the base "proxies" entries; they form the independent
	// BaseNodes pool section with source index -1.
	staticNodes []domain.Node
	// rules are the base fallback rules handed to the routing compiler.
	rules []domain.Rule
	// groups are the extra base proxy groups rendered after routing groups.
	groups []map[string]any
	// groupNames are the names of the extra base groups.
	groupNames []string
	// proxyProviders is the base proxy-providers mapping, or nil.
	proxyProviders map[string]any
	// modelOwnedDNSKeys lists the DNS model-owned keys explicitly present in
	// the profile base layers. The built-in template supplies nameserver and
	// default-nameserver defaults, so the warning for overridden Base values
	// must look at the layers instead of the merged mapping.
	modelOwnedDNSKeys []string
}

// BuiltinTemplate returns a fresh copy of the built-in modern mihomo base
// template. It is the documented starting point of every profile base merge.
func BuiltinTemplate() domain.BaseConfig {
	template, err := decodeStrictYAML([]byte(builtinTemplateYAML))
	if err != nil {
		// The template is a compile-time constant; an error here is a bug.
		panic("fusion: built-in base template is not valid YAML: " + err.Error())
	}
	return domain.BaseConfig(template)
}

// loadBase merges the built-in template, the profile base override and the
// optional pre-merged base mapping. Mapping values merge recursively; scalars and
// sequences are replaced by the later layer. Legacy capitalised keys are rejected
// before merge so the generated sections can never be silently ignored.
func loadBase(extra domain.BaseConfig, profileBaseYAML string) (map[string]any, baseSections, domain.Diagnostics, error) {
	diags := domain.Diagnostics{}
	merged, templateErr := decodeStrictYAML([]byte(builtinTemplateYAML))
	if templateErr != nil {
		diags = append(diags, yamlDiag(templateErr))
		return nil, baseSections{}, diags, newError(ErrInvalidBase, diags)
	}

	layers := make([]map[string]any, 0, 2)
	if strings.TrimSpace(profileBaseYAML) != "" {
		layer, layerErr := decodeStrictYAML([]byte(profileBaseYAML))
		if layerErr != nil {
			diags = append(diags, yamlDiag(layerErr))
			return nil, baseSections{}, diags, newError(ErrInvalidBase, diags)
		}
		layers = append(layers, layer)
	}
	if extra != nil {
		layers = append(layers, cloneMapping(map[string]any(extra)))
	}
	for _, layer := range layers {
		diags = append(diags, legacyKeyDiags(layer)...)
	}
	if diags.HasErrors() {
		return nil, baseSections{}, diags, newError(ErrInvalidBase, diags)
	}
	for _, layer := range layers {
		deepMerge(merged, layer)
	}
	diags = append(diags, legacyKeyDiags(merged)...)
	if diags.HasErrors() {
		return nil, baseSections{}, diags, newError(ErrInvalidBase, diags)
	}
	diags = append(diags, stripManagedDNS(merged)...)

	sections, sectionDiags := extractBaseSections(merged)
	sections.modelOwnedDNSKeys = layerModelOwnedDNSKeys(layers)
	diags = append(diags, sectionDiags...)
	if diags.HasErrors() {
		return merged, sections, diags, newError(ErrInvalidBase, diags)
	}
	return merged, sections, diags, nil
}

// layerModelOwnedDNSKeys returns the DNS model-owned keys explicitly present in
// the supplied base layers, in documented ownership order.
func layerModelOwnedDNSKeys(layers []map[string]any) []string {
	present := map[string]bool{}
	for _, layer := range layers {
		dns, ok := layer["dns"].(map[string]any)
		if !ok {
			continue
		}
		for key := range dns {
			present[key] = true
		}
	}
	var keys []string
	for _, key := range domain.DNSModelOwnedKeys {
		if present[key] {
			keys = append(keys, key)
		}
	}
	return keys
}

// stripManagedDNS removes the system-generated proxy-server DNS fields from the
// merged base. They belong to the DNS planner: a legacy base may still carry
// them, but they must never override the generated policy. The removal is
// reported as a warning so a stale base is visible in diagnostics instead of
// silently changing behaviour.
func stripManagedDNS(merged map[string]any) domain.Diagnostics {
	dns, ok := merged["dns"].(map[string]any)
	if !ok {
		return nil
	}
	var diags domain.Diagnostics
	for _, key := range []string{domain.DNSProxyServerNameserver, domain.DNSProxyServerNameserverPolicy} {
		if _, present := dns[key]; !present {
			continue
		}
		delete(dns, key)
		diags = append(diags, domain.Diagnostic{
			Severity: domain.SeverityWarning,
			Code:     codeManagedDNSIgnored,
			Scope:    domain.ScopeRender,
			Location: domain.Location{"section": "dns", "field": key},
			Message:  fmt.Sprintf("base dns.%s is generated from sources and was ignored", key),
			Hint:     fmt.Sprintf("remove dns.%s from the profile base; the generated value always wins", key),
		})
	}
	return diags
}

// yamlDiag converts one strict-YAML violation into a diagnostic.
func yamlDiag(err *yamlError) domain.Diagnostic {
	diag := domain.Diagnostic{
		Severity: domain.SeverityError,
		Code:     err.code,
		Scope:    domain.ScopeRender,
		Message:  err.message,
		Hint:     err.hint,
	}
	if err.line > 0 {
		diag.Location = domain.Location{"line": err.line}
	}
	return diag
}

// legacyKeyDiags reports legacy Clash-style top-level keys.
func legacyKeyDiags(mapping map[string]any) domain.Diagnostics {
	var diags domain.Diagnostics
	for _, key := range legacyKeys {
		if _, present := mapping[key]; !present {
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

// extractBaseSections validates the base section types and converts the sections
// owned by the generation stages.
func extractBaseSections(merged map[string]any) (baseSections, domain.Diagnostics) {
	sections := baseSections{}
	var diags domain.Diagnostics

	if raw, present := merged["proxies"]; present {
		items, itemDiags := asSequenceOfMappings(raw, "proxies")
		diags = append(diags, itemDiags...)
		for _, item := range items {
			sections.staticNodes = append(sections.staticNodes, domain.Node{Raw: item, SourceIndex: -1})
		}
	}

	if raw, present := merged["rules"]; present {
		rules, ruleDiags := asStringSequence(raw, "rules")
		diags = append(diags, ruleDiags...)
		for _, rule := range rules {
			sections.rules = append(sections.rules, domain.Rule(rule))
		}
	}

	if raw, present := merged["proxy-groups"]; present {
		items, itemDiags := asSequenceOfMappings(raw, "proxy-groups")
		diags = append(diags, itemDiags...)
		seen := make(map[string]struct{}, len(items))
		for index, item := range items {
			name, ok := item["name"].(string)
			if !ok || strings.TrimSpace(name) == "" {
				diags = append(diags, errorDiag(codeType,
					fmt.Sprintf("base proxy-groups[%d] has no non-empty name", index),
					"every base proxy group needs a name"))
				continue
			}
			if _, duplicate := seen[name]; duplicate {
				diags = append(diags, errorDiag(codeGroupConflict,
					fmt.Sprintf("base proxy group %q is defined more than once", name), ""))
				continue
			}
			seen[name] = struct{}{}
			sections.groupNames = append(sections.groupNames, name)
			sections.groups = append(sections.groups, item)
		}
	}

	if raw, present := merged["proxy-providers"]; present {
		providers, ok := raw.(map[string]any)
		if !ok {
			diags = append(diags, errorDiag(codeType,
				"base proxy-providers must be a mapping", "remove the malformed base proxy-providers section"))
		} else {
			sections.proxyProviders = providers
		}
	}

	if raw, present := merged["dns"]; present {
		if _, ok := raw.(map[string]any); !ok {
			diags = append(diags, errorDiag(codeType, "base dns must be a mapping", "remove or fix the base dns section"))
		}
	}
	if raw, present := merged["hosts"]; present {
		if _, ok := raw.(map[string]any); !ok {
			diags = append(diags, errorDiag(codeType, "base hosts must be a mapping", "remove or fix the base hosts section"))
		}
	}
	return sections, diags
}

// asSequenceOfMappings accepts a decoded YAML sequence of mappings.
func asSequenceOfMappings(raw any, section string) ([]map[string]any, domain.Diagnostics) {
	items, ok := raw.([]any)
	if !ok {
		return nil, domain.Diagnostics{errorDiag(codeType,
			fmt.Sprintf("base %s must be a sequence", section),
			"use a YAML sequence")}
	}
	out := make([]map[string]any, 0, len(items))
	var diags domain.Diagnostics
	for index, item := range items {
		mapping, ok := item.(map[string]any)
		if !ok {
			diags = append(diags, errorDiag(codeType,
				fmt.Sprintf("base %s[%d] must be a mapping", section, index),
				"every entry of this section is a mapping"))
			continue
		}
		out = append(out, cloneMapping(mapping))
	}
	return out, diags
}

// asStringSequence accepts a decoded YAML sequence of strings.
func asStringSequence(raw any, section string) ([]string, domain.Diagnostics) {
	items, ok := raw.([]any)
	if !ok {
		return nil, domain.Diagnostics{errorDiag(codeType,
			fmt.Sprintf("base %s must be a sequence of strings", section),
			"use a YAML sequence of rule strings")}
	}
	out := make([]string, 0, len(items))
	var diags domain.Diagnostics
	for index, item := range items {
		text, ok := item.(string)
		if !ok {
			diags = append(diags, errorDiag(codeType,
				fmt.Sprintf("base %s[%d] must be a string", section, index),
				"every rule is one mihomo rule string"))
			continue
		}
		out = append(out, text)
	}
	return out, diags
}

// deepMerge merges src into dst: mappings recurse, every other value replaces.
func deepMerge(dst, src map[string]any) {
	for key, value := range src {
		if sourceMapping, ok := value.(map[string]any); ok {
			if targetMapping, ok := dst[key].(map[string]any); ok {
				deepMerge(targetMapping, sourceMapping)
				continue
			}
		}
		dst[key] = cloneValue(value)
	}
}

// cloneMapping returns a deep copy of a decoded mapping.
func cloneMapping(mapping map[string]any) map[string]any {
	out := make(map[string]any, len(mapping))
	for key, value := range mapping {
		out[key] = cloneValue(value)
	}
	return out
}

// cloneValue returns a deep copy of one decoded YAML value.
func cloneValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		return cloneMapping(typed)
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = cloneValue(item)
		}
		return out
	default:
		return value
	}
}

// sortedMappingKeys returns the keys of a mapping sorted lexicographically.
func sortedMappingKeys(mapping map[string]any) []string {
	keys := make([]string, 0, len(mapping))
	for key := range mapping {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
