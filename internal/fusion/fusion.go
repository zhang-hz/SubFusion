// Package fusion assembles the final mihomo configuration of one profile.
//
// It is the composition layer of the generation pipeline: it runs the node
// pipeline, derives the DNS scope plan, compiles the routing model and merges
// everything into the built-in modern mihomo template plus the profile base
// override. Airport sources contribute only proxies, DNS resolver context and
// hosts; every general/runtime section comes from the base configuration.
//
// The package is pure with respect to storage and the network: it consumes
// parsed source snapshots and approved ruleset bodies, returns the candidate
// configuration bytes and never validates, publishes or writes current state.
// Validation and publication belong to internal/validate and internal/app.
package fusion

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"

	"subfusion/internal/dnsfusion"
	"subfusion/internal/domain"
	"subfusion/internal/nodes"
	"subfusion/internal/routing"
)

// Diagnostic codes emitted by the generator. CFG_* codes cover the base merge
// and output assembly; the stage-owned codes of the node, DNS and routing
// packages are passed through unchanged.
const (
	// codeYAML marks invalid base YAML.
	codeYAML domain.DiagnosticCode = "CFG_YAML"
	// codeDupKey marks a duplicated YAML mapping key.
	codeDupKey domain.DiagnosticCode = "CFG_DUP_KEY"
	// codeType marks a section or value of the wrong YAML type.
	codeType domain.DiagnosticCode = "CFG_TYPE"
	// codeLegacyKey marks a legacy capitalised Proxy / Proxy Group / Rule key.
	codeLegacyKey domain.DiagnosticCode = "CFG_LEGACY_KEY"
	// codeManagedDNSIgnored marks a legacy base entry for the system-generated
	// proxy-server DNS that was stripped before planning.
	codeManagedDNSIgnored domain.DiagnosticCode = "CFG_MANAGED_DNS_IGNORED"
	// codeSource marks an unusable ordered source snapshot set.
	codeSource domain.DiagnosticCode = "CFG_SOURCE"
	// codeProviderConfig marks an inconsistent provider-mode build input.
	codeProviderConfig domain.DiagnosticCode = "CFG_PROVIDER"
	// codeGroupConflict marks a group name contributed by both routing and base.
	codeGroupConflict domain.DiagnosticCode = "REF_GROUP"
)

// Exported failure classes let callers classify a failed build while still
// reporting the detailed diagnostics.
var (
	// ErrInvalidInput means the build input violates a documented invariant.
	ErrInvalidInput = errors.New("fusion: invalid build input")
	// ErrInvalidBase means the base configuration cannot be merged.
	ErrInvalidBase = errors.New("fusion: invalid base configuration")
	// ErrOutput means the merged configuration cannot be assembled.
	ErrOutput = errors.New("fusion: output configuration cannot be generated")
)

// Error carries blocking diagnostics while remaining a regular error value. It
// implements the diagnostic-carrier contract shared by the generation seams.
type Error struct {
	Diagnostics domain.Diagnostics
	Err         error
}

// Error implements error.
func (e *Error) Error() string {
	if e.Err != nil {
		return e.Err.Error()
	}
	return "fusion: generation failed"
}

// Unwrap exposes the underlying failure class for errors.Is/As.
func (e *Error) Unwrap() error { return e.Err }

// DiagnosticsList returns the blocking diagnostics of the failed build. It is
// the carrier method used by the use-case layer to render generation failures.
func (e *Error) DiagnosticsList() domain.Diagnostics { return e.Diagnostics }

// BuildInput is the complete, read-only input of one build. Sources must already
// be parsed and ordered by the profile source selection. SourceDefinitions is
// optional per-source metadata (prefix, filters, hosts policy); a missing entry
// falls back to documented defaults so a caller that only has snapshots still
// gets a deterministic build.
type BuildInput struct {
	// Generation identifies the build; it is embedded in provider URLs.
	Generation domain.Generation
	// Profile is the reference context: source order, routing id and base.
	Profile domain.Profile
	// Sources are the parsed snapshots in profile source order.
	Sources []domain.SourceSnapshot
	// SourceDefinitions carries the stored source metadata keyed by source ID.
	SourceDefinitions map[string]domain.Source
	// Routing is the native routing model of the profile.
	Routing domain.Routing
	// Rulesets maps an approved ruleset body to its URL or Domain.RulesetID key.
	Rulesets map[string][]byte
	// BaseYAML is the profile base override; it is merged over the built-in
	// template.
	BaseYAML string
	// Base is an optional already-merged base mapping; it is applied after
	// BaseYAML and exists for callers that carry the base as a value.
	Base domain.BaseConfig
	// OutputMode overrides Profile.OutputMode when set.
	OutputMode domain.OutputMode
	// ProviderOptions carries provider interval/health-check settings.
	ProviderOptions domain.ProviderOptions
	// PublicBaseURL is the public deployment origin used to build provider URLs.
	PublicBaseURL string
	// ProviderURL overrides the generated provider URL of one source. It is the
	// wiring seam for the HTTP layer, which also carries the subscription token.
	ProviderURL func(sourceID string) string
	// SubscriptionToken is appended to generated provider URLs when non-empty.
	SubscriptionToken domain.SubscriptionToken
}

// Candidate is one generated configuration together with its provider documents.
// It has not been validated yet.
type Candidate struct {
	Config     []byte
	Providers  []domain.ProviderFile
	OutputMode domain.OutputMode
}

// Reference is one rewritten node reference, reported for previews.
type Reference struct {
	From   string
	To     string
	Field  string
	Status string
}

// BuildResult is one successful or failed assembly. Diagnostics carries
// blocking errors and non-blocking warnings. DNSMatrix is the resolver
// derivation matrix of the generation.
type BuildResult struct {
	Candidate
	Diagnostics domain.Diagnostics
	DNSMatrix   []dnsfusion.MatrixRow
	References  []Reference
	Pool        domain.NodePool
	DNS         dnsfusion.Plan
}

// Builder assembles one candidate configuration. It has no mutable state.
type Builder struct{}

// Build merges the source snapshots, DNS plan, routing compilation and base
// configuration into one stable mihomo YAML document and (in provider mode) one
// provider document per source. It writes no storage and runs no validation.
func (b Builder) Build(ctx context.Context, in BuildInput) (BuildResult, error) {
	result := BuildResult{}
	if err := ctx.Err(); err != nil {
		return result, err
	}

	mode := in.OutputMode
	if mode == "" {
		mode = in.Profile.OutputMode
	}
	if !mode.Valid() {
		diag := errorDiag(codeType, fmt.Sprintf("unsupported output mode %q", mode),
			"use inline or providers")
		return result, newError(ErrInvalidInput, domain.Diagnostics{diag})
	}
	result.OutputMode = mode
	providerOptions := in.ProviderOptions
	if providerOptions.Interval <= 0 {
		providerOptions.Interval = domain.DefaultProviderOptions().Interval
	}

	sources, sourceOrder, prefixDiags := normalizeSources(in)
	if prefixDiags.HasErrors() {
		return result, newError(ErrInvalidInput, prefixDiags)
	}
	if len(sourceOrder) == 0 {
		return result, newError(ErrInvalidInput, domain.Diagnostics{errorDiag(codeSource,
			"generation needs at least one parsed source snapshot",
			"enable at least one source and parse it before generating")})
	}

	diags := domain.Diagnostics{}
	if len(in.Profile.SourceIDs) > 0 && !sameStrings(in.Profile.SourceIDs, sourceOrder) {
		diags = append(diags, warningDiag(codeSource,
			fmt.Sprintf("ordered source snapshots do not match profile source_ids %v", in.Profile.SourceIDs)))
	}

	merged, sections, baseDiags, baseErr := loadBase(domain.BaseConfig(in.Base), in.BaseYAML)
	diags = append(diags, baseDiags...)
	if baseErr != nil {
		return result, newError(baseErr, diags)
	}
	modelDiags, modelErr := applyDNSModel(merged, in.Profile.DNSConfig, sections.modelOwnedDNSKeys)
	diags = append(diags, modelDiags...)
	if modelErr != nil {
		return result, newError(ErrOutput, withFallbackDiag(diags, modelErr))
	}

	groupNames := routingGroupNames(in.Routing, sections)
	pool, nodeDiags, nodeErr := (nodes.Pipeline{}).Apply(ctx, nodes.NodeInput{
		Sources:       sources,
		NodeOps:       in.Routing.NodeOps,
		Prefixes:      prefixesFor(sources, in.SourceDefinitions),
		SourceOptions: sourceOptionsFor(sources, in.SourceDefinitions),
		BaseNodes:     sections.staticNodes,
		GroupNames:    groupNames,
	})
	diags = append(diags, nodeDiags...)
	if nodeErr != nil {
		if isContextError(nodeErr) {
			return result, nodeErr
		}
		return result, newError(ErrOutput, withFallbackDiag(diags, nodeErr))
	}
	result.Pool = pool

	plan, dnsDiags, dnsErr := (dnsfusion.Planner{}).Plan(ctx, dnsfusion.DNSInput{
		Sources:       sources,
		Base:          merged,
		HostsPolicies: hostsPoliciesFor(sources, in.SourceDefinitions),
		Pool:          &pool,
		GroupNames:    groupNames,
	})
	diags = append(diags, dnsDiags...)
	if dnsErr != nil {
		if isContextError(dnsErr) {
			return result, dnsErr
		}
		return result, newError(ErrOutput, withFallbackDiag(diags, dnsErr))
	}
	result.DNS = plan
	result.DNSMatrix = plan.Matrix

	compiled, compileErr := (routing.Compiler{}).Compile(ctx, in.Routing, routing.CompileInput{
		Pool:        pool,
		BaseRules:   sections.rules,
		OutputMode:  mode,
		SourceOrder: sourceOrder,
		SourceNames: sourceNamesFor(sources, in.SourceDefinitions),
		ProviderIDs: providerIDs(mode, sourceOrder),
		BaseGroups:  sections.groupNames,
		Rulesets:    rulesetContents(in.Routing, in.Rulesets),
	})
	diags = append(diags, compiled.Diagnostics...)
	if compileErr != nil {
		if isContextError(compileErr) {
			return result, compileErr
		}
		return result, newError(ErrOutput, withFallbackDiag(diags, compileErr))
	}

	candidate, assembleDiags, assembleErr := assemble(in, mode, providerOptions, merged, sections, &plan, compiled, &pool, sourceOrder)
	diags = append(diags, assembleDiags...)
	if assembleErr != nil {
		return result, newError(ErrOutput, withFallbackDiag(diags, assembleErr))
	}
	candidate.OutputMode = mode
	result.Candidate = candidate
	result.References = nodeReferences(sources, pool)
	result.Diagnostics = diags
	if diags.HasErrors() {
		return result, newError(ErrOutput, diags)
	}
	return result, nil
}

// prefixesFor returns the per-source airport prefix. A stored source definition
// always wins; otherwise the documented default "[<name>] " is used.
func prefixesFor(sources []domain.SourceSnapshot, definitions map[string]domain.Source) map[string]string {
	prefixes := make(map[string]string, len(sources))
	for _, snapshot := range sources {
		definition, ok := definitions[snapshot.SourceID]
		prefix := ""
		if ok {
			prefix = definition.Prefix
		}
		if prefix == "" {
			name := snapshot.SourceID
			if ok && strings.TrimSpace(definition.Name) != "" {
				name = definition.Name
			}
			prefix = "[" + name + "] "
		}
		prefixes[snapshot.SourceID] = prefix
	}
	return prefixes
}

// sourceOptionsFor returns the per-source node filters.
func sourceOptionsFor(sources []domain.SourceSnapshot, definitions map[string]domain.Source) map[string]nodes.SourceOptions {
	options := make(map[string]nodes.SourceOptions, len(sources))
	for _, snapshot := range sources {
		definition, ok := definitions[snapshot.SourceID]
		if !ok {
			continue
		}
		options[snapshot.SourceID] = nodes.SourceOptions{
			Include:             definition.Include,
			Exclude:             definition.Exclude,
			PseudoFilter:        definition.PseudoFilter,
			DisablePseudoFilter: definition.DisablePseudoFilter,
		}
	}
	return options
}

// hostsPoliciesFor returns the per-source hosts merge policy; a missing
// definition behaves as "merge".
func hostsPoliciesFor(sources []domain.SourceSnapshot, definitions map[string]domain.Source) map[string]domain.HostsPolicy {
	policies := make(map[string]domain.HostsPolicy, len(sources))
	for _, snapshot := range sources {
		policy := domain.HostsPolicyMerge
		if definition, ok := definitions[snapshot.SourceID]; ok && definition.HostsPolicy.Valid() {
			policy = definition.HostsPolicy
		}
		policies[snapshot.SourceID] = policy
	}
	return policies
}

// sourceNamesFor returns the display name used by source_group matching.
func sourceNamesFor(sources []domain.SourceSnapshot, definitions map[string]domain.Source) map[string]string {
	names := make(map[string]string, len(sources))
	for _, snapshot := range sources {
		name := snapshot.SourceID
		if definition, ok := definitions[snapshot.SourceID]; ok && strings.TrimSpace(definition.Name) != "" {
			name = definition.Name
		}
		names[snapshot.SourceID] = name
	}
	return names
}

// normalizeSources validates the ordered snapshot set and returns it in order.
// Duplicate or missing source IDs are generation errors: provider documents and
// !!GROUPID numbering are keyed by them.
func normalizeSources(in BuildInput) ([]domain.SourceSnapshot, []string, domain.Diagnostics) {
	sources := make([]domain.SourceSnapshot, 0, len(in.Sources))
	order := make([]string, 0, len(in.Sources))
	seen := make(map[string]struct{}, len(in.Sources))
	var diags domain.Diagnostics
	for index, snapshot := range in.Sources {
		sourceID := strings.TrimSpace(snapshot.SourceID)
		if sourceID == "" {
			diags = append(diags, errorDiag(codeSource,
				fmt.Sprintf("source snapshot[%d] has no source id", index),
				"the ordered source snapshots must carry the stored source id"))
			continue
		}
		if _, duplicate := seen[sourceID]; duplicate {
			diags = append(diags, errorDiag(codeSource,
				fmt.Sprintf("source %q appears more than once in the ordered source set", sourceID), ""))
			continue
		}
		seen[sourceID] = struct{}{}
		snapshot.SourceID = sourceID
		sources = append(sources, snapshot)
		order = append(order, sourceID)
	}
	return sources, order, diags
}

// routingGroupNames returns every final group name known before routing
// compilation: routing groups plus the extra base groups.
func routingGroupNames(model domain.Routing, sections baseSections) []string {
	names := make([]string, 0, len(model.Groups)+len(sections.groupNames))
	for _, group := range model.Groups {
		names = append(names, group.Name)
	}
	names = append(names, sections.groupNames...)
	return names
}

// providerIDs returns the provider identifier of every source in provider mode.
func providerIDs(mode domain.OutputMode, sourceOrder []string) []string {
	if mode != domain.OutputModeProviders {
		return nil
	}
	return append([]string(nil), sourceOrder...)
}

// rulesetContents normalizes approved ruleset bodies to the compiler lookup key.
// Callers may key content by the raw URL or by domain.RulesetID; both are
// accepted because the use-case layer stores rulesets by their stable ID.
func rulesetContents(model domain.Routing, contents map[string][]byte) map[string][]byte {
	out := make(map[string][]byte)
	for _, ruleset := range model.Rulesets {
		rawURL := strings.TrimSpace(ruleset.URL)
		if rawURL == "" {
			continue
		}
		if content, ok := contents[rawURL]; ok {
			out[routing.RulesetKey(ruleset)] = content
			continue
		}
		if content, ok := contents[domain.RulesetID(rawURL)]; ok {
			out[routing.RulesetKey(ruleset)] = content
		}
	}
	return out
}

// nodeReferences reports the stale-source-name -> final-name rewrites of the
// node pool for previews. It is deterministic: sorted by source order, stale
// name and field.
func nodeReferences(sources []domain.SourceSnapshot, pool domain.NodePool) []Reference {
	byFingerprint := make(map[string]domain.Node, len(pool.Nodes))
	for _, node := range pool.Nodes {
		if node.Fingerprint != "" {
			byFingerprint[node.Fingerprint] = node
		}
	}
	var references []Reference
	seen := make(map[string]struct{})
	add := func(from, to, field string) {
		if from == "" || from == to {
			return
		}
		key := field + "\x00" + from + "\x00" + to
		if _, duplicate := seen[key]; duplicate {
			return
		}
		seen[key] = struct{}{}
		references = append(references, Reference{From: from, To: to, Field: field, Status: "rewritten"})
	}
	for _, snapshot := range sources {
		for _, node := range snapshot.Nodes {
			stale, _ := node.Raw["name"].(string)
			if stale == "" {
				continue
			}
			final, ok := byFingerprint[nodes.Fingerprint(node.Raw)]
			if !ok {
				continue
			}
			add(stale, final.FinalName, "name")
			staleDialer, _ := node.Raw["dialer-proxy"].(string)
			finalDialer, _ := final.Raw["dialer-proxy"].(string)
			add(staleDialer, finalDialer, "dialer-proxy")
		}
	}
	sort.Slice(references, func(i, j int) bool {
		if references[i].Field != references[j].Field {
			return references[i].Field < references[j].Field
		}
		if references[i].From != references[j].From {
			return references[i].From < references[j].From
		}
		return references[i].To < references[j].To
	})
	return references
}

// providerURL builds the public provider URL of one source.
func providerURL(in BuildInput, sourceID string) (string, bool) {
	if in.ProviderURL != nil {
		value := in.ProviderURL(sourceID)
		return value, value != ""
	}
	base := strings.TrimRight(strings.TrimSpace(in.PublicBaseURL), "/")
	if base == "" || in.Generation == "" || in.Profile.ID == "" {
		return "", false
	}
	value := base + "/p/" + url.PathEscape(in.Profile.ID) + "/" + url.PathEscape(string(in.Generation)) + "/" + url.PathEscape(sourceID) + ".yaml"
	if in.SubscriptionToken != "" {
		value += "?token=" + url.QueryEscape(string(in.SubscriptionToken))
	}
	return value, true
}

// newError wraps diagnostics into the exported Error carrier.
func newError(class error, diags domain.Diagnostics) error {
	return &Error{Diagnostics: diags, Err: class}
}

// withFallbackDiag guarantees that an error build still carries at least one
// blocking diagnostic.
func withFallbackDiag(diags domain.Diagnostics, err error) domain.Diagnostics {
	if diags.HasErrors() {
		return diags
	}
	return append(diags, domain.Diagnostic{
		Severity: domain.SeverityError,
		Code:     codeType,
		Scope:    domain.ScopeRender,
		Message:  err.Error(),
	})
}

// isContextError reports whether err is a context cancellation/deadline.
func isContextError(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// sameStrings reports whether two string slices are identical in order.
func sameStrings(a, b []string) bool {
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

// errorDiag builds an error diagnostic in the render scope.
func errorDiag(code domain.DiagnosticCode, message, hint string) domain.Diagnostic {
	return domain.Diagnostic{
		Severity: domain.SeverityError,
		Code:     code,
		Scope:    domain.ScopeRender,
		Message:  message,
		Hint:     hint,
	}
}

// warningDiag builds a warning diagnostic in the render scope.
func warningDiag(code domain.DiagnosticCode, message string) domain.Diagnostic {
	return domain.Diagnostic{
		Severity: domain.SeverityWarning,
		Code:     code,
		Scope:    domain.ScopeRender,
		Message:  message,
	}
}
