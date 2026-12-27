// Package dnsfusion derives the per-domain DNS resolver of every node hostname
// and assembles the DNS fragments injected into a fused mihomo configuration.
//
// mihomo resolves the hostname of every proxy server through one global
// resolver: "proxy-server-nameserver" provides the global server list and
// "proxy-server-nameserver-policy" is the only per-domain override. Multiple
// airport sources therefore cannot keep their own resolver lists by simple
// concatenation; the planner writes "source node domain -> source effective
// resolver" entries into the generated policy and keeps the global list a
// non-empty ordered union.
//
// The planner owns the DNS sections that are generated from airport sources:
// "proxy-server-nameserver", "proxy-server-nameserver-policy" and the merged
// "hosts" mapping. Every other DNS field comes from the base configuration and
// is only read for precondition checks. Base values for the generated keys are
// never read: fusion strips them (with a warning) before planning, so an old
// profile base can never override the generated policy.
package dnsfusion

import (
	"context"
	"errors"
	"fmt"

	"subfusion/internal/domain"
	"subfusion/internal/nodes"
)

// Diagnostic codes emitted by the planner. DNS_* codes are part of the
// documented diagnostic contract; the remaining codes are planner-specific and
// always carry the DNS scope.
const (
	// CodePolicyConflict marks two or more sources mapping the same node domain
	// to different resolvers. Generation fails and the conflict is listed.
	CodePolicyConflict domain.DiagnosticCode = "DNS_POLICY_CONFLICT"
	// CodePolicyPrecond marks a violated mihomo DNS precondition (policy without
	// proxy-server-nameserver, respect-rules without proxy-server-nameserver).
	CodePolicyPrecond domain.DiagnosticCode = "DNS_POLICY_PRECOND"
	// CodeNameserverEmpty marks a forced DNS enable without a usable nameserver.
	CodeNameserverEmpty domain.DiagnosticCode = "DNS_NAMESERVER_EMPTY"
	// CodeDefaultNameserver marks a missing or non-pure-IP default-nameserver.
	CodeDefaultNameserver domain.DiagnosticCode = "DNS_DEFAULT_NS"
	// CodeHostsConflict marks base and source hosts disagreeing on one key.
	CodeHostsConflict domain.DiagnosticCode = "DNS_HOSTS_CONFLICT"
	// CodeHostsCycle is a warning for a hosts alias self reference or cycle.
	CodeHostsCycle domain.DiagnosticCode = "DNS_HOSTS_CYCLE"
	// CodeSelfDerefLoop is a warning for an unresolvable self-listen chain.
	CodeSelfDerefLoop domain.DiagnosticCode = "DNS_SELF_DEREF_LOOP"
	// CodePolicyKeyIgnored is a warning for geosite:/rule-set: policy keys that
	// cannot be evaluated while deriving a concrete resolver.
	CodePolicyKeyIgnored domain.DiagnosticCode = "DNS_POLICY_KEY_IGNORED"
	// CodePolicyMiss is an aggregated warning: a source that configures a
	// nameserver-policy matched none of its node domains, so those domains fall
	// back to the source nameserver. One warning per source and derivation step
	// carries the domain count, a bounded sample and the source resolver. A
	// source without a nameserver-policy falls back silently because that is the
	// documented normal derivation.
	CodePolicyMiss domain.DiagnosticCode = "DNS_POLICY_MISS"
	// CodeNoResolver is a warning for a source that contributes no dedicated
	// resolver, so its node domains fall back to the generated global
	// proxy-server-nameserver, or to the regular resolver when none exists.
	CodeNoResolver domain.DiagnosticCode = "DNS_NO_RESOLVER"
	// CodeDomainInvalid is a warning for a node domain that cannot be used as an
	// exact policy key.
	CodeDomainInvalid domain.DiagnosticCode = "DNS_DOMAIN_INVALID"
	// CodeEnableForced is a warning stating that base DNS was disabled and the
	// planner had to force it on for the generated resolvers to take effect.
	CodeEnableForced domain.DiagnosticCode = "DNS_ENABLE_FORCED"
)

// Exported failure classes so callers can classify a failed plan with
// errors.Is while still reporting the detailed diagnostics.
var (
	// ErrConflict means the same node domain resolved to different servers.
	ErrConflict = errors.New("dnsfusion: node domain resolver conflict")
	// ErrPrecondition means the generated DNS section could not satisfy the
	// mihomo preconditions (documented under DNS_* diagnostics).
	ErrPrecondition = errors.New("dnsfusion: dns precondition not satisfied")
	// ErrHostsConflict means base and source hosts disagree on one key.
	ErrHostsConflict = errors.New("dnsfusion: hosts conflict")
	// ErrServerTag means a DNS server "#name" fragment references no known
	// proxy, node or group.
	ErrServerTag = errors.New("dnsfusion: dns server tag not resolvable")
)

// DNSInput is the planner input: the parsed source snapshots in profile order,
// the merged base configuration and the per-source hosts policy. BaseConfig
// carries the complete merged mihomo base mapping; the planner reads its "dns"
// section for regular DNS preconditions and its "hosts" section, and ignores
// any base "proxy-server-nameserver*" keys.
//
// HostsPolicy is keyed by source ID because a source snapshot does not carry
// its definition; a source marked "ignore" contributes neither hosts entries nor
// hosts alias candidates. Missing entries behave as "merge".
//
// Pool and GroupNames enable rewriting of DNS server "#name" fragments: the
// stale source-internal names are mapped to final node/proxy names through the
// node reference table, and the final routing/base group names are kept as-is.
// Every generated resolver value (source policy and source fallback nameserver)
// is rewritten. When both tables are empty the planner preserves fragments
// untouched, so a fused configuration with stale tags fails internal validation
// instead of silently pointing at a wrong target.
type DNSInput struct {
	Sources       []domain.SourceSnapshot
	Base          domain.BaseConfig
	HostsPolicies map[string]domain.HostsPolicy
	Pool          *domain.NodePool
	GroupNames    []string
}

// Plan is the generated DNS fragment of one profile. It only contains data
// derived by the planner; fusion writes the fields into the base DNS section
// and must not drop base fields it does not touch.
//
// NameServers is the ordered union of all policy resolvers; Policy holds the
// source-derived exact domains. ForceEnable and ForceDefaultNameservers are
// exceptional overrides: fusion sets "dns.enable: true" /
// "dns.default-nameserver" when they are set, because the base configuration
// alone would not satisfy the generated fields.
type Plan struct {
	ForceEnable             bool
	ForceDefaultNameservers []string
	NameServers             []string
	Policy                  []domain.PolicyEntry
	Hosts                   domain.Hosts
	Scopes                  []domain.ResolverScope
	Matrix                  []MatrixRow
}

// MatrixRow is one "source + node + domain -> resolver" derivation row of the
// DNS matrix. It is the diagnostic view of one derived domain: PolicyKey is the
// source policy key that matched, Servers and Origin show the effective
// resolver, Fallback marks a domain without a dedicated resolver and Conflict
// marks a cross-source conflict.
type MatrixRow struct {
	SourceID  string                `json:"source_id"`
	Node      string                `json:"node,omitempty"`
	Domain    string                `json:"domain"`
	PolicyKey string                `json:"policy_key,omitempty"`
	Servers   []string              `json:"servers,omitempty"`
	Origin    domain.ResolverOrigin `json:"origin,omitempty"`
	Fallback  bool                  `json:"fallback,omitempty"`
	Conflict  bool                  `json:"conflict,omitempty"`
	Warnings  []string              `json:"warnings,omitempty"`
}

// Planner derives resolver scopes, generated policy and merged hosts. It has no
// I/O and no mutable state.
type Planner struct{}

// Plan derives the DNS plan. Warnings are returned as diagnostics; conflicts,
// hosts conflicts and unsatisfiable preconditions are returned as diagnostics
// plus an error wrapping one of the exported failure classes.
func (p Planner) Plan(ctx context.Context, in DNSInput) (Plan, domain.Diagnostics, error) {
	if err := ctx.Err(); err != nil {
		return Plan{}, nil, err
	}

	plan := Plan{}
	diags := domain.Diagnostics{}

	baseDNS := asObject(in.Base["dns"])
	baseHosts := asObject(in.Base["hosts"])
	baseEnabled := asBool(baseDNS["enable"])
	baseNameserver := asStrings(baseDNS["nameserver"])
	baseDefaultNS := asStrings(baseDNS["default-nameserver"])
	respectRules := asBool(baseDNS["respect-rules"])

	serverNames := rewriteNames(in)
	rewriteDiags := domain.Diagnostics{}
	rewrite := func(servers []string) []string {
		if serverNames == nil || len(servers) == 0 {
			return servers
		}
		rewritten, diags := nodes.RewriteDNSServers(servers, serverNames)
		rewriteDiags = append(rewriteDiags, diags...)
		return rewritten
	}
	hosts, hostsDiags, hostsErr := mergeHosts(baseHosts, in.Sources, in.HostsPolicies)
	plan.Hosts = hosts
	diags = append(diags, hostsDiags...)

	type domainUse struct {
		sources []string
		servers [][]string
	}
	var useOrder []string
	uses := map[string]*domainUse{}
	type sourceScopes struct {
		order    []domain.ResolverOrigin
		byOrigin map[domain.ResolverOrigin]*domain.ResolverScope
	}
	var scopes []domain.ResolverScope

	for _, src := range in.Sources {
		sd := newSourceDNS(src)
		sd.rewriteServers(rewrite)
		diags = append(diags, sd.setupWarnings()...)

		candidates, candidateWarnings := sourceCandidates(src, hostsPolicy(in.HostsPolicies, src.SourceID) != domain.HostsPolicyIgnore)
		for _, candidateWarning := range candidateWarnings {
			diags = append(diags, warning(candidateWarning.code, candidateWarning.message))
		}
		if len(candidates) == 0 {
			continue
		}

		scopeAcc := newSourceScope(src.SourceID)
		fallbacks := 0
		var misses []policyMiss
		for _, cand := range candidates {
			res := sd.resolve(cand.domain)
			misses = append(misses, res.misses...)
			row := MatrixRow{
				SourceID:  src.SourceID,
				Node:      cand.node,
				Domain:    cand.domain,
				PolicyKey: res.policyKey,
				Servers:   res.servers,
				Origin:    res.origin,
				Fallback:  res.fallback,
			}
			for _, w := range res.warnings {
				row.Warnings = append(row.Warnings, w.message)
				diags = append(diags, warning(w.code, w.message))
			}
			if res.fallback {
				fallbacks++
				plan.Matrix = append(plan.Matrix, row)
				continue
			}
			plan.Matrix = append(plan.Matrix, row)
			scopeAcc.add(res.origin, cand.domain, res.servers, row.Warnings)

			u, ok := uses[cand.domain]
			if !ok {
				u = &domainUse{}
				uses[cand.domain] = u
				useOrder = append(useOrder, cand.domain)
			}
			if !containsString(u.sources, src.SourceID) {
				u.sources = append(u.sources, src.SourceID)
				u.servers = append(u.servers, res.servers)
			}
		}
		diags = append(diags, aggregatePolicyMisses(src.SourceID, misses)...)
		if fallbacks > 0 {
			diags = append(diags, warning(CodeNoResolver,
				fmt.Sprintf("source %q contributes no dedicated DNS resolver for %d node domain(s); they fall back to the generated proxy-server-nameserver, or to the regular resolver when none is generated", src.SourceID, fallbacks)))
		}
		scopes = append(scopes, scopeAcc.scopes()...)
	}
	plan.Scopes = scopes

	// Policy generation: source order, domain order. Cross-source conflicts are
	// collected before any further assembly so every disagreement is reported.
	conflictDiags := domain.Diagnostics{}
	conflicts := map[string]bool{}
	generated := make([]domain.PolicyEntry, 0, len(useOrder))
	for _, domainName := range useOrder {
		u := uses[domainName]
		servers := u.servers[0]
		if len(u.servers) > 1 {
			equal := true
			for _, other := range u.servers[1:] {
				if !equalStrings(servers, other) {
					equal = false
					break
				}
			}
			if !equal {
				conflicts[domainName] = true
				conflictDiags = append(conflictDiags, domain.Diagnostic{
					Severity: domain.SeverityError,
					Code:     CodePolicyConflict,
					Scope:    domain.ScopeDNS,
					Location: domain.Location{
						"domain":    domainName,
						"sources":   u.sources,
						"resolvers": u.servers,
					},
					Message: fmt.Sprintf("node domain %q is mapped to different resolvers by multiple sources", domainName),
					Hint:    "make the sources agree on one resolver for this domain",
				})
				continue
			}
		}
		generated = append(generated, domain.PolicyEntry{Domain: domainName, Servers: servers})
	}
	plan.Matrix = markConflicts(plan.Matrix, conflicts)

	plan.Policy = generated

	nameServers := make([]string, 0, len(generated))
	for _, entry := range generated {
		nameServers = appendUnique(nameServers, entry.Servers...)
	}
	plan.NameServers = nameServers

	// Preconditions. mihomo rejects a policy without a non-empty proxy-server
	// list even when DNS is disabled, so this check is unconditional.
	precondDiags := domain.Diagnostics{}
	if len(plan.Policy) > 0 && len(plan.NameServers) == 0 {
		precondDiags = append(precondDiags, errorDiag(CodePolicyPrecond,
			"proxy-server-nameserver-policy requires a non-empty proxy-server-nameserver",
			"ensure at least one source has DNS enabled and derives node resolvers"))
	}
	sourceDerived := len(generated) > 0 || len(conflicts) > 0
	if !baseEnabled && sourceDerived {
		plan.ForceEnable = true
		diags = append(diags, warning(CodeEnableForced,
			"base DNS is disabled but source node domains require dedicated resolvers; dns.enable is forced to true"))
	}
	effectiveEnabled := baseEnabled || plan.ForceEnable
	if effectiveEnabled && respectRules && len(plan.NameServers) == 0 {
		precondDiags = append(precondDiags, errorDiag(CodePolicyPrecond,
			"dns.respect-rules is enabled and requires a non-empty proxy-server-nameserver",
			"enable source DNS so a proxy-server-nameserver is generated, or disable dns.respect-rules"))
	}
	if plan.ForceEnable && len(baseNameserver) == 0 {
		precondDiags = append(precondDiags, errorDiag(CodeNameserverEmpty,
			"base DNS is disabled and has no nameserver, so it cannot be force-enabled for the generated resolvers",
			"configure base dns.nameserver or enable DNS in the base configuration"))
	}
	if effectiveEnabled && sourceDerived {
		defaultDiags, forceDefault := checkDefaultNameservers(baseDefaultNS, baseNameserver)
		precondDiags = append(precondDiags, defaultDiags...)
		plan.ForceDefaultNameservers = forceDefault
	}
	diags = append(diags, precondDiags...)
	tagErr := false
	if len(rewriteDiags) > 0 {
		diags = append(diags, rewriteDiags...)
		tagErr = rewriteDiags.HasErrors()
	}

	var err error
	switch {
	case tagErr:
		err = fmt.Errorf("%w: %d DNS server tag reference(s) are unresolvable", ErrServerTag, len(rewriteDiags))
	case hostsErr != nil:
		err = hostsErr
	case len(conflictDiags) > 0:
		diags = append(diags, conflictDiags...)
		err = fmt.Errorf("%w: %d node domain(s) resolve to conflicting servers", ErrConflict, len(conflictDiags))
	case len(precondDiags) > 0:
		err = fmt.Errorf("%w: %d DNS precondition violation(s)", ErrPrecondition, len(precondDiags))
	}
	return plan, diags, err
}

// rewriteNames builds the stale-name -> final-name table for DNS "#name"
// fragments. It returns nil when the caller did not provide pool/group data.
func rewriteNames(in DNSInput) map[string]string {
	if in.Pool == nil && len(in.GroupNames) == 0 {
		return nil
	}
	names := map[string]string{}
	if in.Pool != nil {
		names = nodes.NameTable(in.Sources, *in.Pool)
	}
	for _, group := range in.GroupNames {
		if group != "" {
			names[group] = group
		}
	}
	return names
}

func hostsPolicy(policies map[string]domain.HostsPolicy, sourceID string) domain.HostsPolicy {
	if policies == nil {
		return domain.HostsPolicyMerge
	}
	if policy, ok := policies[sourceID]; ok {
		return policy
	}
	return domain.HostsPolicyMerge
}

func warning(code domain.DiagnosticCode, message string) domain.Diagnostic {
	return domain.Diagnostic{Severity: domain.SeverityWarning, Code: code, Scope: domain.ScopeDNS, Message: message}
}

func errorDiag(code domain.DiagnosticCode, message, hint string) domain.Diagnostic {
	return domain.Diagnostic{Severity: domain.SeverityError, Code: code, Scope: domain.ScopeDNS, Message: message, Hint: hint}
}

func markConflicts(rows []MatrixRow, conflicts map[string]bool) []MatrixRow {
	if len(conflicts) == 0 {
		return rows
	}
	for i := range rows {
		if conflicts[rows[i].Domain] && !rows[i].Fallback {
			rows[i].Conflict = true
		}
	}
	return rows
}
