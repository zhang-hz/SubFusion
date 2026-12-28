package dnsfusion

import (
	"errors"
	"fmt"
	"strings"

	"subfusion/internal/domain"
)

// ErrDNSModel means the profile DNS model cannot be compiled. The blocking
// diagnostics carry the exact field paths.
var ErrDNSModel = errors.New("dnsfusion: dns model cannot be compiled")

// CompiledModel is the mihomo DNS fragment produced by one profile DNS model.
// Empty optional roles stay nil so the caller omits the corresponding key;
// Policy preserves rule order.
type CompiledModel struct {
	Nameserver        []string
	Fallback          []string
	DefaultNameserver []string
	DirectNameserver  []string
	Policy            []domain.PolicyEntry
}

// RuleProviderNames returns the Base rule-providers keys visible to rule-set
// nameserver-policy rules. A missing or malformed section yields an empty set.
func RuleProviderNames(base map[string]any) map[string]bool {
	names := map[string]bool{}
	providers, ok := base["rule-providers"].(map[string]any)
	if !ok {
		return names
	}
	for name := range providers {
		names[name] = true
	}
	return names
}

// CompileModel validates the DNS model and compiles it into mihomo DNS fields.
//
// Group sources expand in group order. Role groups map to nameserver, fallback,
// default-nameserver and direct-nameserver; an empty optional role is omitted.
// Rules compile to ordered nameserver-policy entries using the documented key
// forms. A rule-set rule requires a Base rule-providers entry of the same name,
// and default-nameserver entries must be pure IPs because mihomo resolves the
// other DNS servers through them. Every failure is reported as
// DNS_MODEL_INVALID diagnostics with field paths.
func CompileModel(model domain.DNSProfile, ruleProviders map[string]bool) (CompiledModel, domain.Diagnostics, error) {
	normalized := domain.NormalizeDNSProfile(model)
	diags := normalized.Validate()
	for index, rule := range normalized.Policy.Rules {
		if rule.Kind != domain.DNSRuleKindRuleSet {
			continue
		}
		name := strings.TrimSpace(rule.Value)
		if name == "" {
			continue
		}
		if !ruleProviders[name] {
			diags = append(diags, modelError(
				fmt.Sprintf("model.policy.rules[%d].value", index),
				fmt.Sprintf("rule-set:%s references an unknown Base rule-provider %q", name, name),
				fmt.Sprintf("define rule-providers.%s in the profile base or choose another rule kind", name)))
		}
	}
	if diags.HasErrors() {
		return CompiledModel{}, diags, modelFailure(diags)
	}

	servers := make(map[string]string, len(normalized.Sources))
	for _, source := range normalized.Sources {
		servers[source.ID] = strings.TrimSpace(source.Server)
	}
	groups := make(map[string][]string, len(normalized.Groups))
	for _, group := range normalized.Groups {
		groups[group.ID] = group.Sources
	}
	expand := func(groupID string) []string {
		sourceIDs := groups[groupID]
		out := make([]string, 0, len(sourceIDs))
		for _, sourceID := range sourceIDs {
			out = append(out, servers[sourceID])
		}
		return out
	}

	compiled := CompiledModel{}
	compiled.Nameserver = expand(normalized.Policy.NameserverGroup)
	if len(compiled.Nameserver) == 0 {
		diags = append(diags, modelError("model.policy.nameserver_group",
			"the nameserver group expands to no DNS server", "assign at least one source to the nameserver group"))
	}
	if normalized.Policy.FallbackGroup != "" {
		compiled.Fallback = expand(normalized.Policy.FallbackGroup)
	}
	if normalized.Policy.DefaultNameserverGroup != "" {
		compiled.DefaultNameserver = expand(normalized.Policy.DefaultNameserverGroup)
		for _, entry := range compiled.DefaultNameserver {
			if domain.ValidDefaultNameserverEntry(entry) {
				continue
			}
			diags = append(diags, modelError("model.policy.default_nameserver_group",
				fmt.Sprintf("default-nameserver entry %q must be a pure IP address or system", entry),
				"default-nameserver resolves the other DNS servers; move non-IP resolvers to the nameserver or fallback group"))
		}
	}
	if normalized.Policy.DirectNameserverGroup != "" {
		compiled.DirectNameserver = expand(normalized.Policy.DirectNameserverGroup)
	}
	for index, rule := range normalized.Policy.Rules {
		key, ok := rule.PolicyKey()
		if !ok {
			// Validate already reported this; keep the diagnostic stream alive
			// defensively in case Validate and PolicyKey ever diverge.
			diags = append(diags, modelError(
				fmt.Sprintf("model.policy.rules[%d].value", index),
				fmt.Sprintf("DNS rule value %q cannot be compiled", rule.Value), ""))
			continue
		}
		compiled.Policy = append(compiled.Policy, domain.PolicyEntry{
			Domain:  key,
			Servers: expand(rule.Group),
		})
	}
	if diags.HasErrors() {
		return CompiledModel{}, diags, modelFailure(diags)
	}
	return compiled, diags, nil
}

// modelError builds one DNS_MODEL_INVALID diagnostic.
func modelError(field, message, hint string) domain.Diagnostic {
	return domain.Diagnostic{
		Severity: domain.SeverityError,
		Code:     domain.CodeDNSModelInvalid,
		Scope:    domain.ScopeDNS,
		Location: domain.Location{"field": field},
		Message:  message,
		Hint:     hint,
	}
}

// modelFailure wraps the blocking diagnostics into the exported error class.
func modelFailure(diags domain.Diagnostics) error {
	return fmt.Errorf("%w: %d DNS model validation error(s)", ErrDNSModel, len(diags))
}
