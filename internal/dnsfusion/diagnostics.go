package dnsfusion

import (
	"fmt"
	"net/url"
	"strings"

	"subfusion/internal/domain"
)

// Aggregated DNS_POLICY_MISS budget. A source can own hundreds of node
// domains; the diagnostic keeps a bounded sample so it stays readable and the
// persisted diagnostic stays small.
const (
	maxDiagnosticDomains     = 5
	maxDiagnosticServers     = 3
	maxDiagnosticServerRunes = 80
)

// policyMissReasonOrder is the deterministic order of the derivation steps that
// can miss the source nameserver-policy.
var policyMissReasonOrder = []policyMissReason{
	policyMissSelfDeref,
	policyMissNameserverFallback,
}

// aggregatePolicyMisses collapses the nameserver-policy misses of one source
// into one warning per derivation step. A source whose nameserver-policy exists
// but matches none of its node domains gets a single aggregated warning; the
// individual misses keep their row in the DNS matrix.
func aggregatePolicyMisses(sourceID string, misses []policyMiss) domain.Diagnostics {
	if len(misses) == 0 {
		return nil
	}
	domains := map[policyMissReason][]string{}
	resolvers := map[policyMissReason][]string{}
	claimed := map[string]bool{}
	for _, miss := range misses {
		resolvers[miss.reason] = appendUnique(resolvers[miss.reason], miss.servers...)
		if claimed[miss.domain] {
			continue
		}
		// A domain can be recorded by a nested and an outer derivation step; the
		// first miss is the effective one, so it owns the domain.
		claimed[miss.domain] = true
		domains[miss.reason] = append(domains[miss.reason], miss.domain)
	}
	diags := make(domain.Diagnostics, 0, len(domains))
	for _, reason := range policyMissReasonOrder {
		if len(domains[reason]) == 0 {
			continue
		}
		diags = append(diags, policyMissDiag(sourceID, reason, domains[reason], resolvers[reason]))
	}
	return diags
}

// policyMissDiag builds the aggregated warning of one source and derivation
// step: how many node domains missed the policy, a sample, and the target
// resolvers the generated exact policy entries still point at.
func policyMissDiag(sourceID string, reason policyMissReason, domains, resolvers []string) domain.Diagnostic {
	samples, remainingDomains := sampleValues(domains, maxDiagnosticDomains)
	sampleText := strings.Join(samples, ", ")
	if remainingDomains > 0 {
		sampleText += fmt.Sprintf(", and %d more", remainingDomains)
	}
	servers, remainingServers := diagnosticServerList(resolvers)
	serverText := "the source nameserver"
	if len(servers) > 0 {
		serverText += " " + strings.Join(servers, ", ")
		if remainingServers > 0 {
			serverText += fmt.Sprintf(" and %d more", remainingServers)
		}
	}
	return domain.Diagnostic{
		Severity: domain.SeverityWarning,
		Code:     CodePolicyMiss,
		Scope:    domain.ScopeDNS,
		Location: domain.Location{
			"source":       sourceID,
			"origin":       string(policyMissOrigin(reason)),
			"domain_count": len(domains),
			"domains":      samples,
			"resolvers":    servers,
		},
		Message: fmt.Sprintf(
			"source %q: %d node domain(s) miss the source nameserver-policy during %s (samples: %s); each of them still gets an exact proxy-server-nameserver-policy entry pointing at %s, so this is the documented fallback rather than a DNS scope failure",
			sourceID, len(domains), reason, sampleText, serverText),
		Hint: `to resolve these domains through a dedicated resolver, add exact or suffix keys (for example "+.example.com") to the source nameserver-policy; without such a key the nameserver fallback is the expected behaviour`,
	}
}

// policyMissOrigin is the DNS matrix origin of the resolver finally derived for
// a missed domain.
func policyMissOrigin(reason policyMissReason) domain.ResolverOrigin {
	if reason == policyMissSelfDeref {
		return domain.ResolverOriginSelfDeref
	}
	return domain.ResolverOriginNameserver
}

// sampleValues returns at most max leading values and the number of omitted
// values.
func sampleValues(values []string, max int) ([]string, int) {
	if len(values) <= max {
		return values, 0
	}
	return values[:max], len(values) - max
}

// diagnosticServerList renders resolver targets for a persisted diagnostic:
// duplicates are dropped, credentials and URL paths are redacted, long values
// are truncated, and the list is bounded.
func diagnosticServerList(entries []string) ([]string, int) {
	displays := make([]string, 0, len(entries))
	for _, entry := range entries {
		display := diagnosticServer(entry)
		if display == "" || containsString(displays, display) {
			continue
		}
		displays = append(displays, display)
	}
	return sampleValues(displays, maxDiagnosticServers)
}

// diagnosticServer is the diagnostic-safe form of one DNS server entry. DoH
// endpoints commonly carry an account token in the URL path, so only
// scheme://host is kept; the "#group"-style fragment is dropped and overly long
// values are truncated. The raw entry stays untouched in the generated config.
func diagnosticServer(entry string) string {
	entry = strings.TrimSpace(entry)
	if entry == "" {
		return ""
	}
	if i := strings.IndexByte(entry, '#'); i >= 0 {
		entry = strings.TrimSpace(entry[:i])
	}
	if i := strings.Index(entry, "://"); i >= 0 {
		scheme := strings.ToLower(entry[:i])
		switch scheme {
		case "http", "https", "h3":
			if parsed, err := url.Parse(entry); err == nil && parsed.Host != "" {
				return truncateRunes(scheme+"://"+parsed.Host, maxDiagnosticServerRunes)
			}
		}
	}
	return truncateRunes(entry, maxDiagnosticServerRunes)
}

// truncateRunes bounds a string to max runes without splitting a UTF-8
// sequence.
func truncateRunes(value string, max int) string {
	runes := []rune(value)
	if len(runes) <= max {
		return value
	}
	return string(runes[:max]) + "…"
}
