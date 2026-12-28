package fusion

import (
	"fmt"
	"strings"

	"subfusion/internal/dnsfusion"
	"subfusion/internal/domain"
)

// codeModelDNSIgnored marks a Base DNS field that is owned by the profile DNS
// model and was overridden by the compiled model. The API rejects such a Base
// on save; the warning keeps a hand-edited or legacy Base visible.
const codeModelDNSIgnored domain.DiagnosticCode = "CFG_MODEL_DNS_IGNORED"

// applyDNSModel compiles the profile DNS model over the merged Base DNS
// section. The model owns nameserver, fallback, default-nameserver,
// direct-nameserver and nameserver-policy: Base values for those keys are
// removed (with a warning if present) and replaced by the compiled fields; an
// omitted optional role stays absent. Advanced DNS fields and every other Base
// section are untouched. proxy-server-* fields are not generated here; the DNS
// planner keeps owning them.
func applyDNSModel(merged map[string]any, rawModel string, baseModelKeys []string) (domain.Diagnostics, error) {
	if strings.TrimSpace(rawModel) == "" {
		return nil, nil
	}
	model, err := domain.DecodeDNSProfile(rawModel)
	if err != nil {
		diag := domain.Diagnostic{
			Severity: domain.SeverityError,
			Code:     domain.CodeDNSModelInvalid,
			Scope:    domain.ScopeDNS,
			Location: domain.Location{"field": "dns_config"},
			Message:  "profile DNS model cannot be decoded: " + err.Error(),
			Hint:     "save the DNS model through the profile DNS API (PUT /api/profiles/{id}/dns)",
		}
		return domain.Diagnostics{diag}, fmt.Errorf("fusion: profile DNS model cannot be decoded: %w", err)
	}
	compiled, diags, err := dnsfusion.CompileModel(model, dnsfusion.RuleProviderNames(merged))
	if err != nil {
		return diags, err
	}

	dns, ok := merged["dns"].(map[string]any)
	if !ok {
		dns = map[string]any{}
		merged["dns"] = dns
	}
	for _, key := range domain.DNSModelOwnedKeys {
		delete(dns, key)
	}
	for _, key := range baseModelKeys {
		diags = append(diags, domain.Diagnostic{
			Severity: domain.SeverityWarning,
			Code:     codeModelDNSIgnored,
			Scope:    domain.ScopeRender,
			Location: domain.Location{"section": "dns", "field": key},
			Message:  fmt.Sprintf("base dns.%s is owned by the profile DNS model and was ignored", key),
			Hint:     fmt.Sprintf("remove dns.%s from the profile base; the DNS model is the single source of truth", key),
		})
	}

	if len(compiled.Nameserver) > 0 {
		dns[domain.DNSNameserver] = append([]string(nil), compiled.Nameserver...)
	}
	if len(compiled.Fallback) > 0 {
		dns[domain.DNSFallback] = append([]string(nil), compiled.Fallback...)
	}
	if len(compiled.DefaultNameserver) > 0 {
		dns[domain.DNSDefaultNameserver] = append([]string(nil), compiled.DefaultNameserver...)
	}
	if len(compiled.DirectNameserver) > 0 {
		dns[domain.DNSDirectNameserver] = append([]string(nil), compiled.DirectNameserver...)
	}
	if len(compiled.Policy) > 0 {
		policy := make(orderedEntries, 0, len(compiled.Policy))
		for _, entry := range compiled.Policy {
			policy = append(policy, orderedEntry{key: entry.Domain, value: append([]string(nil), entry.Servers...)})
		}
		dns[domain.DNSNameserverPolicy] = policy
	}
	return diags, nil
}
