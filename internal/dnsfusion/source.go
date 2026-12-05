package dnsfusion

import (
	"fmt"
	"sort"
	"strings"

	"subfusion/internal/domain"
)

// maxDerefDepth bounds the self-listen dereference chain. A chain longer than
// this is a configuration mistake (a policy value that points back at the
// listener) and is reported instead of followed further.
const maxDerefDepth = 4

// sourceDNS is the explicit DNS context of one source. Only fields that are
// really present in the source mapping are kept: mihomo defaults are never
// filled in for airports, because a missing field means the airport did not
// configure that behaviour.
type sourceDNS struct {
	sourceID         string
	enabled          bool
	listen           listenAddress
	nameserver       []string
	nameserverPolicy []policyEntry
	psn              []string
	psnPolicy        []policyEntry

	// unsupportedPolicyKeys lists geosite:/rule-set: keys found in the source
	// policy mappings. They cannot be evaluated here and never match a domain.
	unsupportedPolicyKeys []string
}

func newSourceDNS(src domain.SourceSnapshot) *sourceDNS {
	dns := asObject(src.DNS)
	sd := &sourceDNS{
		sourceID:   src.SourceID,
		enabled:    asBool(dns["enable"]),
		listen:     parseListen(asString(dns["listen"])),
		nameserver: cleanServers(asStrings(dns["nameserver"])),
		psn:        cleanServers(asStrings(dns["proxy-server-nameserver"])),
	}
	sd.nameserverPolicy, _ = parsePolicyMap(dns["nameserver-policy"])
	sd.psnPolicy, _ = parsePolicyMap(dns["proxy-server-nameserver-policy"])
	sd.collectUnsupportedKeys(dns["nameserver-policy"], dns["proxy-server-nameserver-policy"])
	return sd
}

// cleanServers trims entries and drops empty ones; order and duplicates are
// preserved so later union steps decide about deduplication.
func cleanServers(entries []string) []string {
	out := make([]string, 0, len(entries))
	for _, entry := range entries {
		entry = strings.TrimSpace(entry)
		if entry != "" {
			out = append(out, entry)
		}
	}
	return out
}

func (s *sourceDNS) collectUnsupportedKeys(raw ...any) {
	for _, value := range raw {
		_, unsupported := parsePolicyMap(value)
		for _, key := range unsupported {
			if !containsString(s.unsupportedPolicyKeys, key) {
				s.unsupportedPolicyKeys = append(s.unsupportedPolicyKeys, key)
			}
		}
	}
}

// rewriteServers applies the DNS server "#name" rewrite to every server list of
// this source context, including the values of both policy mappings.
func (s *sourceDNS) rewriteServers(rewrite func([]string) []string) {
	s.nameserver = rewrite(s.nameserver)
	s.psn = rewrite(s.psn)
	for i := range s.nameserverPolicy {
		s.nameserverPolicy[i].servers = rewrite(s.nameserverPolicy[i].servers)
	}
	for i := range s.psnPolicy {
		s.psnPolicy[i].servers = rewrite(s.psnPolicy[i].servers)
	}
}

// setupWarnings reports unusable policy keys and an ineffective
// proxy-server-nameserver-policy once per source.
func (s *sourceDNS) setupWarnings() domain.Diagnostics {
	var diags domain.Diagnostics
	if len(s.unsupportedPolicyKeys) > 0 {
		diags = append(diags, warning(CodePolicyKeyIgnored, fmt.Sprintf(
			"source %q DNS policy keys %s are geosite:/rule-set: keys; they cannot be evaluated during resolver derivation and never match a node domain",
			s.sourceID, strings.Join(s.unsupportedPolicyKeys, ", "))))
	}
	if len(s.psnPolicy) > 0 && len(s.psn) == 0 {
		diags = append(diags, warning(CodePolicyPrecond, fmt.Sprintf(
			"source %q sets proxy-server-nameserver-policy without proxy-server-nameserver; mihomo ignores the policy and it is skipped",
			s.sourceID)))
	}
	return diags
}

// resolveWarning is one non-fatal derivation problem of a single domain.
type resolveWarning struct {
	code    domain.DiagnosticCode
	message string
}

// policyMissReason identifies the derivation step whose nameserver-policy
// lookup matched none of the source node domains.
type policyMissReason string

const (
	// policyMissSelfDeref is a proxy-server-nameserver entry pointing at the
	// source's own listener that had to fall back to nameserver because
	// nameserver-policy has no matching key.
	policyMissSelfDeref policyMissReason = "self-listen dereference"
	// policyMissNameserverFallback is the direct nameserver-policy lookup that
	// found no matching key and fell through to nameserver.
	policyMissNameserverFallback policyMissReason = "nameserver-policy lookup"
)

// policyMiss is one node domain that did not match the source nameserver-policy
// during one derivation step. Misses are recorded instead of emitted so the
// planner can aggregate them per source into one warning instead of one
// warning per node domain. servers is the fallback resolver actually derived
// for that domain, which may be a filtered subset of the source nameserver.
type policyMiss struct {
	domain  string
	reason  policyMissReason
	servers []string
}

// resolveResult is the effective resolver of one node domain in one source.
type resolveResult struct {
	servers   []string
	origin    domain.ResolverOrigin
	policyKey string
	fallback  bool
	warnings  []resolveWarning
	misses    []policyMiss
}

// derefResult is the expansion of one resolver entry list: self-listen entries
// are replaced by their nameserver-policy hit or by nameserver.
type derefResult struct {
	servers   []string
	usedSelf  bool
	policyKey string
	warnings  []resolveWarning
	misses    []policyMiss
}

// resolve derives the effective resolver of one node domain following the
// documented priority: proxy-server-nameserver-policy -> proxy-server-nameserver
// (self-listen deref) -> nameserver-policy -> nameserver. A source DNS that is
// not enabled contributes no resolver at all.
func (s *sourceDNS) resolve(domainName string) resolveResult {
	if !s.enabled {
		return resolveResult{fallback: true}
	}

	// 1. proxy-server-nameserver-policy (only effective with a non-empty list).
	if len(s.psnPolicy) > 0 && len(s.psn) > 0 {
		if hit, ok := matchPolicy(domainName, s.psnPolicy); ok {
			deref := s.deref(domainName, hit.servers, 0)
			if len(deref.servers) > 0 {
				origin := domain.ResolverOriginProxyServerNameserver
				if deref.usedSelf {
					origin = domain.ResolverOriginSelfDeref
				}
				policyKey := deref.policyKey
				if policyKey == "" {
					policyKey = hit.key
				}
				return resolveResult{servers: deref.servers, origin: origin, policyKey: policyKey,
					warnings: deref.warnings, misses: deref.misses}
			}
		}
	}

	// 2. proxy-server-nameserver, dereferencing entries that point at the
	// source's own DNS listener.
	if len(s.psn) > 0 {
		deref := s.deref(domainName, s.psn, 0)
		if len(deref.servers) > 0 {
			origin := domain.ResolverOriginProxyServerNameserver
			if deref.usedSelf {
				origin = domain.ResolverOriginSelfDeref
			}
			return resolveResult{servers: deref.servers, origin: origin, policyKey: deref.policyKey,
				warnings: deref.warnings, misses: deref.misses}
		}
	}

	// 3. nameserver-policy.
	if len(s.nameserverPolicy) > 0 {
		if hit, ok := matchPolicy(domainName, s.nameserverPolicy); ok {
			deref := s.deref(domainName, hit.servers, 0)
			if len(deref.servers) > 0 {
				origin := domain.ResolverOriginNameserverPolicy
				if deref.usedSelf {
					origin = domain.ResolverOriginSelfDeref
				}
				return resolveResult{servers: deref.servers, origin: origin, policyKey: hit.key,
					warnings: deref.warnings, misses: deref.misses}
			}
		} else if len(s.nameserver) > 0 {
			// The policy exists but none of its exact/suffix keys matched; the
			// documented fallback is nameserver. The miss is aggregated later
			// instead of warning per node domain.
			deref := s.deref(domainName, s.nameserver, 0)
			if len(deref.servers) > 0 {
				// The outer fallback is the effective derivation step, so its
				// miss is recorded before any nested dereference misses.
				misses := append([]policyMiss{{
					domain: domainName, reason: policyMissNameserverFallback, servers: deref.servers,
				}}, deref.misses...)
				return resolveResult{servers: deref.servers, origin: domain.ResolverOriginNameserver,
					warnings: deref.warnings, misses: misses}
			}
		}
	}

	// 4. nameserver.
	if len(s.nameserver) > 0 {
		deref := s.deref(domainName, s.nameserver, 0)
		if len(deref.servers) > 0 {
			return resolveResult{servers: deref.servers, origin: domain.ResolverOriginNameserver,
				warnings: deref.warnings, misses: deref.misses}
		}
	}

	return resolveResult{fallback: true}
}

// deref expands one resolver list. Entries pointing at the source's own DNS
// listener are replaced by the nameserver-policy hit of the domain, or by the
// source nameserver when the policy misses. The listener address itself is
// never returned.
//
// A nameserver-policy miss is only recorded when the source actually configures
// a nameserver-policy: without one, falling back to nameserver is the normal
// documented derivation and produces no warning.
func (s *sourceDNS) deref(domainName string, entries []string, depth int) derefResult {
	var result derefResult
	for _, entry := range entries {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if !s.isSelfListen(entry) {
			result.servers = appendUnique(result.servers, entry)
			continue
		}
		result.usedSelf = true
		if depth >= maxDerefDepth {
			result.warnings = append(result.warnings, resolveWarning{
				code:    CodeSelfDerefLoop,
				message: fmt.Sprintf("source %q self-listen dereference for node domain %q exceeds %d levels", s.sourceID, domainName, maxDerefDepth),
			})
			continue
		}
		hit, matched := matchPolicy(domainName, s.nameserverPolicy)
		fallback := s.withoutSelfListen(s.nameserver)
		if matched {
			if result.policyKey == "" {
				result.policyKey = hit.key
			}
			inner := s.deref(domainName, hit.servers, depth+1)
			result.usedSelf = result.usedSelf || inner.usedSelf
			if result.policyKey == "" {
				result.policyKey = inner.policyKey
			}
			result.warnings = append(result.warnings, inner.warnings...)
			result.misses = append(result.misses, inner.misses...)
			if len(inner.servers) > 0 {
				result.servers = appendUnique(result.servers, inner.servers...)
				continue
			}
		}
		if len(fallback) == 0 {
			result.warnings = append(result.warnings, resolveWarning{
				code:    CodeSelfDerefLoop,
				message: fmt.Sprintf("source %q self-listen entry for node domain %q has no nameserver fallback", s.sourceID, domainName),
			})
			continue
		}
		if !matched && len(s.nameserverPolicy) > 0 {
			result.misses = append(result.misses, policyMiss{
				domain: domainName, reason: policyMissSelfDeref, servers: fallback,
			})
		}
		result.servers = appendUnique(result.servers, fallback...)
	}
	return result
}

// withoutSelfListen drops entries that would loop back into the listener.
func (s *sourceDNS) withoutSelfListen(entries []string) []string {
	out := make([]string, 0, len(entries))
	for _, entry := range entries {
		if s.isSelfListen(entry) {
			continue
		}
		out = append(out, strings.TrimSpace(entry))
	}
	return out
}

// domainCandidate is one hostname that must resolve inside a source scope,
// together with the node whose resolution needs it.
type domainCandidate struct {
	node   string
	domain string
}

// candidateWarning is one non-blocking problem found while collecting the node
// domains of a source.
type candidateWarning struct {
	code    domain.DiagnosticCode
	message string
}

// sourceCandidates returns the ordered, deduplicated hostname candidates of one
// source: every node server domain (and ECH query server name), extended with
// the hosts alias chain reachable from them. Hosts aliases are followed only
// when the source actually contributes hosts. The returned warnings report
// hosts chain cycles and self references.
func sourceCandidates(src domain.SourceSnapshot, followHosts bool) ([]domainCandidate, []candidateWarning) {
	var (
		seeds    []domainCandidate
		warnings []candidateWarning
	)
	for i, node := range src.Nodes {
		name := node.FinalName
		if name == "" {
			name = asString(node.Raw["name"])
		}
		if name == "" {
			name = fmt.Sprintf("#%d", i)
		}
		domains := node.Domains
		if len(domains) == 0 {
			domains = nodeDomains(node.Raw)
		}
		for _, domainName := range domains {
			normalized, ok := normalizeDomain(domainName)
			if !ok {
				trimmed := strings.TrimSpace(domainName)
				if trimmed != "" && !isIP(trimmed) {
					warnings = append(warnings, candidateWarning{
						code:    CodeDomainInvalid,
						message: fmt.Sprintf("source %q node domain %q cannot be used as an exact policy key", src.SourceID, trimmed),
					})
				}
				continue
			}
			seeds = append(seeds, domainCandidate{node: name, domain: normalized})
		}
	}
	seeds = dedupeCandidates(seeds)
	if !followHosts || len(seeds) == 0 {
		return seeds, warnings
	}
	aliases, aliasWarnings := appendHostsAliases(seeds, src.Hosts)
	for _, message := range aliasWarnings {
		warnings = append(warnings, candidateWarning{code: CodeHostsCycle, message: message})
	}
	return aliases, warnings
}

// nodeDomains extracts the hostnames a node needs resolved: its server and, for
// ECH, the query server name. IP servers are skipped because they never need a
// DNS policy.
func nodeDomains(raw map[string]any) []string {
	if raw == nil {
		return nil
	}
	var out []string
	if server := asString(raw["server"]); server != "" && !isIP(server) {
		out = append(out, server)
	}
	if ech := asObject(raw["ech-opts"]); ech != nil {
		if name := asString(ech["query-server-name"]); name != "" && !isIP(name) {
			out = append(out, name)
		}
	}
	return out
}

// appendHostsAliases performs the documented hosts alias BFS: starting from the
// node domains, follow domain -> domain hosts values until an IP, "lan" or the
// end of a chain. Every reachable hostname joins the source policy candidates so
// a hosts rewrite cannot land on another source's resolver. Cycles and self
// references are reported and stop that branch.
func appendHostsAliases(seeds []domainCandidate, hosts domain.Hosts) ([]domainCandidate, []string) {
	out := make([]domainCandidate, 0, len(seeds))
	visited := map[string]bool{}
	aliasIndex := newHostsAliasIndex(hosts)
	queue := append([]domainCandidate(nil), seeds...)
	paths := make([][]string, len(queue))
	for i := range queue {
		paths[i] = []string{queue[i].domain}
	}
	var warnings []string
	warn := func(message string) {
		if !containsString(warnings, message) {
			warnings = append(warnings, message)
		}
	}
	for len(queue) > 0 {
		cand := queue[0]
		queue = queue[1:]
		parentPath := paths[0]
		paths = paths[1:]

		if visited[cand.domain] {
			continue
		}
		visited[cand.domain] = true
		out = append(out, cand)

		target, ok := aliasIndex.lookup(cand.domain)
		if !ok {
			continue
		}
		if target == cand.domain {
			warn(fmt.Sprintf("hosts alias %q references itself", cand.domain))
			continue
		}
		path := append(append([]string(nil), parentPath...), target)
		if containsString(path[:len(path)-1], target) {
			warn(fmt.Sprintf("hosts alias cycle detected at %q (chain %s)", target, strings.Join(path, " -> ")))
			continue
		}
		if visited[target] {
			continue
		}
		queue = append(queue, domainCandidate{node: cand.node, domain: target})
		paths = append(paths, path)
	}
	return out, warnings
}

// hostsAliasIndex indexes domain -> domain hosts values, supporting exact keys
// and mihomo wildcard keys ("*.example.com"). Keys are sorted so wildcard
// matching is deterministic.
type hostsAliasIndex struct {
	exact    map[string]string
	wildcard []wildcardAlias
}

type wildcardAlias struct {
	suffix string
	target string
}

func newHostsAliasIndex(hosts domain.Hosts) *hostsAliasIndex {
	index := &hostsAliasIndex{exact: map[string]string{}}
	keys := make([]string, 0, len(hosts))
	for key := range hosts {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		target, ok := aliasTarget(hosts[key])
		if !ok {
			continue
		}
		normalizedKey, okKey := normalizeDomain(key)
		if !okKey {
			continue
		}
		if strings.HasPrefix(normalizedKey, "*.") {
			index.wildcard = append(index.wildcard, wildcardAlias{suffix: normalizedKey[1:], target: target})
			continue
		}
		if _, exists := index.exact[normalizedKey]; !exists {
			index.exact[normalizedKey] = target
		}
	}
	return index
}

func (i *hostsAliasIndex) lookup(domainName string) (string, bool) {
	if target, ok := i.exact[domainName]; ok {
		return target, true
	}
	for _, wildcard := range i.wildcard {
		if strings.HasSuffix(domainName, wildcard.suffix) && domainName != strings.TrimPrefix(wildcard.suffix, ".") {
			return wildcard.target, true
		}
	}
	return "", false
}

// aliasTarget returns the domain a hosts value points at. Only a single string
// value can be a domain alias; IP lists, "lan" and other special values end the
// chain.
func aliasTarget(value any) (string, bool) {
	text, ok := value.(string)
	if !ok {
		return "", false
	}
	text = strings.TrimSpace(text)
	if text == "" || strings.EqualFold(text, "lan") || isIP(text) {
		return "", false
	}
	target, ok := normalizeDomain(text)
	if !ok {
		return "", false
	}
	return target, true
}

// normalizeDomain lowercases and validates a hostname used as a policy key.
func normalizeDomain(raw string) (string, bool) {
	text := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(raw), "."))
	if text == "" || isIP(text) {
		return "", false
	}
	if strings.ContainsAny(text, " ,#/:*") || strings.HasPrefix(text, "+") || strings.HasPrefix(text, ".") {
		return "", false
	}
	return text, true
}

func dedupeCandidates(candidates []domainCandidate) []domainCandidate {
	out := make([]domainCandidate, 0, len(candidates))
	seen := map[string]bool{}
	for _, candidate := range candidates {
		if seen[candidate.domain] {
			continue
		}
		seen[candidate.domain] = true
		out = append(out, candidate)
	}
	return out
}

// sourceScope accumulates ResolverScope values for one source, grouped by
// origin. Scopes are emitted in a fixed origin order (the derivation priority)
// so output never depends on map iteration.
type sourceScope struct {
	sourceID string
	order    []domain.ResolverOrigin
	domains  map[domain.ResolverOrigin][]string
	servers  map[domain.ResolverOrigin][]string
	warnings map[domain.ResolverOrigin][]string
}

var scopeOriginOrder = []domain.ResolverOrigin{
	domain.ResolverOriginProxyServerNameserver,
	domain.ResolverOriginSelfDeref,
	domain.ResolverOriginNameserverPolicy,
	domain.ResolverOriginNameserver,
}

func newSourceScope(sourceID string) *sourceScope {
	return &sourceScope{
		sourceID: sourceID,
		domains:  map[domain.ResolverOrigin][]string{},
		servers:  map[domain.ResolverOrigin][]string{},
		warnings: map[domain.ResolverOrigin][]string{},
	}
}

func (s *sourceScope) add(origin domain.ResolverOrigin, domainName string, servers []string, warnings []string) {
	if origin == "" {
		return
	}
	if _, ok := s.domains[origin]; !ok {
		s.order = append(s.order, origin)
	}
	s.domains[origin] = append(s.domains[origin], domainName)
	s.servers[origin] = appendUnique(s.servers[origin], servers...)
	for _, message := range warnings {
		if !containsString(s.warnings[origin], message) {
			s.warnings[origin] = append(s.warnings[origin], message)
		}
	}
}

func (s *sourceScope) scopes() []domain.ResolverScope {
	out := make([]domain.ResolverScope, 0, len(s.order))
	for _, origin := range scopeOriginOrder {
		domains, ok := s.domains[origin]
		if !ok {
			continue
		}
		out = append(out, domain.ResolverScope{
			SourceID: s.sourceID,
			Domains:  domains,
			Servers:  s.servers[origin],
			Origin:   origin,
			Warnings: s.warnings[origin],
		})
	}
	return out
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// appendUnique appends the values that are not present yet, preserving order.
func appendUnique(dst []string, values ...string) []string {
	for _, value := range values {
		if value == "" || containsString(dst, value) {
			continue
		}
		dst = append(dst, value)
	}
	return dst
}

// checkDefaultNameservers validates the base default-nameserver list and, when
// it is absent, derives a pure-IP fallback from the base nameserver entries. The
// derived list is returned as a forced override so fusion can write it.
func checkDefaultNameservers(defaultNS, nameserver []string) (domain.Diagnostics, []string) {
	if len(defaultNS) > 0 {
		var diags domain.Diagnostics
		for _, entry := range defaultNS {
			if isPureIPDefaultNameserver(entry) {
				continue
			}
			diags = append(diags, errorDiag(CodeDefaultNameserver,
				fmt.Sprintf("base dns.default-nameserver entry %q is not a pure IP address", entry),
				"default-nameserver resolves the other DNS servers and must contain IP literals or system"))
		}
		return diags, nil
	}
	fill := make([]string, 0, len(nameserver))
	for _, entry := range nameserver {
		if isPureIPDefaultNameserver(entry) {
			fill = appendUnique(fill, entry)
		}
	}
	if len(fill) == 0 {
		return domain.Diagnostics{errorDiag(CodeDefaultNameserver,
			"base dns.default-nameserver is missing and no pure-IP nameserver entry can be used as a fallback",
			"configure dns.default-nameserver with pure IP addresses")}, nil
	}
	return nil, fill
}
