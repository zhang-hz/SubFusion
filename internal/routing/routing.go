// Package routing parses the strict native routing model and compiles it into
// the routing sections of a mihomo configuration.
//
// The native model is SubFusion's intermediate representation: groups declare
// member selectors instead of concrete node lists, rulesets reference remote or
// synthetic rule sources, and rules are mihomo rule strings. The compiler
// expands selectors against the final node pool, inlines every ruleset, merges
// the base fallback rules and emits a stable, directly serializable group/rule
// structure for the fusion stage. No rule-providers are generated: every rule
// ends up inline in "rules".
package routing

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"subfusion/internal/domain"
)

// Diagnostic codes emitted by parsing and compilation. RTE_* codes are part of
// the documented routing diagnostic contract.
const (
	// CodeSchema marks an invalid routing document (strict YAML schema, model
	// invariant or unsupported version).
	CodeSchema domain.DiagnosticCode = "RTE_SCHEMA"
	// CodeGroupType marks an unsupported or option-incompatible group type.
	CodeGroupType domain.DiagnosticCode = "RTE_GROUP_TYPE"
	// CodeGroupOption marks a group option that does not fit the group type.
	CodeGroupOption domain.DiagnosticCode = "RTE_GROUP_OPTION"
	// CodeMember marks an invalid group member selector.
	CodeMember domain.DiagnosticCode = "RTE_MEMBER"
	// CodeCycle marks a group dependency cycle.
	CodeCycle domain.DiagnosticCode = "RTE_CYCLE"
	// CodeGroupEmpty is a warning for a group whose expansion is empty; the
	// compiler falls back to DIRECT.
	CodeGroupEmpty domain.DiagnosticCode = "RTE_EMPTY_GROUP"
	// CodeRef marks a reference to a missing group or built-in proxy.
	CodeRef domain.DiagnosticCode = "RTE_REF"
	// CodeMatch marks a missing, duplicated or misplaced MATCH rule.
	CodeMatch domain.DiagnosticCode = "RTE_MATCH"
	// CodeRuleType marks an unsupported rule type.
	CodeRuleType domain.DiagnosticCode = "RTE_RULE_TYPE"
	// CodeRuleTarget marks a rule whose target does not exist.
	CodeRuleTarget domain.DiagnosticCode = "RTE_RULE_TARGET"
	// CodeRuleset marks a ruleset that cannot be resolved or inlined.
	CodeRuleset domain.DiagnosticCode = "RTE_RULESET"
	// CodeRulesetParse marks malformed ruleset content.
	CodeRulesetParse domain.DiagnosticCode = "RTE_RULESET_PARSE"
	// CodeBaseRule marks invalid base fallback rules.
	CodeBaseRule domain.DiagnosticCode = "RTE_BASE_RULE"
	// CodeProvider marks an inconsistent provider-mode compile input.
	CodeProvider domain.DiagnosticCode = "RTE_PROVIDER"
)

// ValidationError carries the stable diagnostics of a failed parse or compile
// while remaining a regular error value.
type ValidationError struct {
	Diagnostics domain.Diagnostics
}

// Error renders every diagnostic message on its own line.
func (e *ValidationError) Error() string {
	if len(e.Diagnostics) == 0 {
		return "routing validation failed"
	}
	messages := make([]string, 0, len(e.Diagnostics))
	for _, diag := range e.Diagnostics {
		messages = append(messages, string(diag.Code)+": "+diag.Message)
	}
	return strings.Join(messages, "; ")
}

// diagnosticsOf returns the diagnostics carried by err, if any.
func diagnosticsOf(err error) domain.Diagnostics {
	if validation, ok := err.(*ValidationError); ok {
		return validation.Diagnostics
	}
	return nil
}

func errorDiag(code domain.DiagnosticCode, message string) domain.Diagnostic {
	return domain.Diagnostic{Severity: domain.SeverityError, Code: code, Scope: domain.ScopeRouting, Message: message}
}

func warningDiag(code domain.DiagnosticCode, message string) domain.Diagnostic {
	return domain.Diagnostic{Severity: domain.SeverityWarning, Code: code, Scope: domain.ScopeRouting, Message: message}
}

// CompileInput is the compiler input. Pool is the final, stable node pool;
// BaseRules are the base fallback rules; SourceOrder is the profile source
// order used to number group_id selectors; SourceNames maps source IDs to their
// display names for source_group matching; BaseGroups lists the extra base
// groups whose names rules may target; Rulesets maps a ruleset URL to the
// approved content the compiler must inline.
//
// ProviderIDs lists the provider identifiers in source order and is used to
// validate provider-mode inputs; the generated provider documents themselves
// belong to fusion.
type CompileInput struct {
	Pool        domain.NodePool
	BaseRules   []domain.Rule
	OutputMode  domain.OutputMode
	SourceOrder []string
	SourceNames map[string]string
	ProviderIDs []string
	BaseGroups  []string
	Rulesets    map[string][]byte
}

// CompiledGroup is one fully expanded mihomo policy group. For inline output
// Proxies contains every expanded member in order; for provider output
// Proxies keeps the explicit group/built-in/base-node entries,
// IncludeAllProviders pulls provider nodes in and Filter limits them.
type CompiledGroup struct {
	Name                string
	Type                domain.GroupType
	Proxies             []string
	IncludeAllProviders bool
	Filter              string
	URL                 string
	Interval            int
	Timeout             int
	Tolerance           int
	Strategy            string
	HashKey             string
}

// Map renders the group as the mihomo YAML shape. It is the serialization
// contract of the compiler and is deterministic for a given CompiledGroup.
func (g CompiledGroup) Map() map[string]any {
	m := map[string]any{
		"name": g.Name,
		"type": string(g.Type),
	}
	if len(g.Proxies) > 0 {
		m["proxies"] = append([]string(nil), g.Proxies...)
	}
	if g.IncludeAllProviders {
		m["include-all-providers"] = true
	}
	if g.Filter != "" {
		m["filter"] = g.Filter
	}
	if g.URL != "" {
		m["url"] = g.URL
		interval := g.Interval
		if interval == 0 {
			interval = 300
		}
		m["interval"] = interval
	}
	if g.Timeout > 0 {
		m["timeout"] = g.Timeout
	}
	if g.Tolerance > 0 {
		m["tolerance"] = g.Tolerance
	}
	if g.Strategy != "" {
		m["strategy"] = g.Strategy
	}
	if g.HashKey != "" {
		m["hash-key"] = g.HashKey
	}
	return m
}

// MarshalYAML makes CompiledGroup directly serializable by the fusion stage.
func (g CompiledGroup) MarshalYAML() (any, error) {
	return g.Map(), nil
}

// CompiledRouting is the stable compiled routing result. Rules are final
// mihomo rule strings with one terminal MATCH when rules are enabled.
// Diagnostics carries non-blocking warnings; fatal diagnostics accompany the
// returned error.
type CompiledRouting struct {
	Groups      []CompiledGroup
	Rules       []domain.Rule
	Diagnostics domain.Diagnostics
}

// Compiler compiles a native routing model against a node pool. It has no I/O
// and no mutable state.
type Compiler struct{}

// Compile validates the model and compiles it. A fatal problem returns a
// *ValidationError whose diagnostics are also reflected in
// CompiledRouting.Diagnostics.
func (c Compiler) Compile(ctx context.Context, model domain.Routing, in CompileInput) (CompiledRouting, error) {
	if err := ctx.Err(); err != nil {
		return CompiledRouting{}, err
	}
	result := CompiledRouting{}

	if err := model.Validate(); err != nil {
		result.Diagnostics = append(result.Diagnostics, modelDiagnostic(err))
		return result, &ValidationError{Diagnostics: result.Diagnostics}
	}
	if !in.OutputMode.Valid() {
		result.Diagnostics = append(result.Diagnostics, errorDiag(CodeSchema,
			fmt.Sprintf("unsupported output mode %q", in.OutputMode)))
		return result, &ValidationError{Diagnostics: result.Diagnostics}
	}
	if in.OutputMode == domain.OutputModeProviders && len(in.ProviderIDs) > 0 && len(in.SourceOrder) > 0 && len(in.ProviderIDs) != len(in.SourceOrder) {
		result.Diagnostics = append(result.Diagnostics, errorDiag(CodeProvider,
			fmt.Sprintf("provider mode needs one provider per source: %d provider(s) for %d source(s)", len(in.ProviderIDs), len(in.SourceOrder))))
		return result, &ValidationError{Diagnostics: result.Diagnostics}
	}

	compileCtx := newCompileContext(in)
	groups, groupDiags := compileGroups(model, compileCtx)
	result.Diagnostics = append(result.Diagnostics, groupDiags...)
	if result.Diagnostics.HasErrors() {
		return result, &ValidationError{Diagnostics: result.Diagnostics}
	}

	targets := newRuleTargets(groups, compileCtx, in.BaseGroups)
	rules, ruleDiags := compileRules(model, compileCtx)
	result.Diagnostics = append(result.Diagnostics, ruleDiags...)
	rules, validateDiags := validateRules(rules, targets)
	result.Diagnostics = append(result.Diagnostics, validateDiags...)
	if result.Diagnostics.HasErrors() {
		return result, &ValidationError{Diagnostics: result.Diagnostics}
	}
	result.Groups = groups
	result.Rules = rules
	return result, nil
}

// poolNode is one node of the stable pool together with the group selector
// metadata: its final name, the profile source index ("-1" for base static
// nodes) and whether it is a base static node.
type poolNode struct {
	node        domain.Node
	name        string
	sourceIndex int
	base        bool
}

// compileContext holds the immutable input view shared by expansion helpers.
type compileContext struct {
	pool        domain.NodePool
	sourceOrder []string
	sourceNames map[string]string
	nodes       []poolNode
	baseNodes   []poolNode
	outputMode  domain.OutputMode
	baseRules   []domain.Rule
	rulesets    map[string][]byte
}

func newCompileContext(in CompileInput) *compileContext {
	ctx := &compileContext{
		pool:        in.Pool,
		sourceOrder: append([]string(nil), in.SourceOrder...),
		sourceNames: in.SourceNames,
		outputMode:  in.OutputMode,
		baseRules:   in.BaseRules,
		rulesets:    in.Rulesets,
	}
	if len(ctx.sourceOrder) == 0 {
		seen := map[string]bool{}
		for _, node := range in.Pool.Nodes {
			if node.SourceID == "" || seen[node.SourceID] {
				continue
			}
			seen[node.SourceID] = true
			ctx.sourceOrder = append(ctx.sourceOrder, node.SourceID)
		}
	}
	index := make(map[string]int, len(ctx.sourceOrder))
	for i, sourceID := range ctx.sourceOrder {
		index[sourceID] = i
	}
	for _, node := range in.Pool.Nodes {
		name := nodeName(node)
		if name == "" {
			continue
		}
		sourceIndex, ok := index[node.SourceID]
		if !ok {
			sourceIndex = node.SourceIndex
		}
		ctx.nodes = append(ctx.nodes, poolNode{node: node, name: name, sourceIndex: sourceIndex})
	}
	for _, node := range in.Pool.BaseNodes {
		name := nodeName(node)
		if name == "" {
			continue
		}
		ctx.baseNodes = append(ctx.baseNodes, poolNode{node: node, name: name, sourceIndex: -1, base: true})
	}
	return ctx
}

func nodeName(node domain.Node) string {
	if node.FinalName != "" {
		return node.FinalName
	}
	if raw := node.Raw["name"]; raw != nil {
		if name, ok := raw.(string); ok {
			return name
		}
	}
	return ""
}

// allNodes returns the pool in stable order: source nodes first, then base
// static nodes.
func (c *compileContext) allNodes() []poolNode {
	out := make([]poolNode, 0, len(c.nodes)+len(c.baseNodes))
	out = append(out, c.nodes...)
	out = append(out, c.baseNodes...)
	return out
}

// sourceName resolves the display name used by source_group matching.
func (c *compileContext) sourceName(sourceID string) string {
	if name, ok := c.sourceNames[sourceID]; ok && name != "" {
		return name
	}
	return sourceID
}

// compileGroups expands every model group in declaration order.
func compileGroups(model domain.Routing, compileCtx *compileContext) ([]CompiledGroup, domain.Diagnostics) {
	groupNames := make(map[string]bool, len(model.Groups))
	for _, group := range model.Groups {
		groupNames[group.Name] = true
	}
	var (
		groups      []CompiledGroup
		diagnostics domain.Diagnostics
	)
	for index, group := range model.Groups {
		expanded, diags := expandGroup(group, index, groupNames, compileCtx)
		diagnostics = append(diagnostics, diags...)
		if diagnostics.HasErrors() {
			return nil, diagnostics
		}
		groups = append(groups, expanded)
	}
	return groups, diagnostics
}

// compiledGroupBuilder accumulates both the inline and the provider rendering of
// one group while its members are expanded.
type compiledGroupBuilder struct {
	inline        []string
	inlineSeen    map[string]bool
	proxies       []string // provider mode explicit entries: refs, literals, base nodes
	proxiesSeen   map[string]bool
	matchPatterns []string
	exactNames    []string
	exactSeen     map[string]bool
	allProviders  bool
	semantic      int
}

func newGroupBuilder() *compiledGroupBuilder {
	return &compiledGroupBuilder{
		inlineSeen:  map[string]bool{},
		proxiesSeen: map[string]bool{},
		exactSeen:   map[string]bool{},
	}
}

// addExplicit records a ref/literal/base-node entry.
func (b *compiledGroupBuilder) addExplicit(name string) {
	b.semantic++
	if !b.inlineSeen[name] {
		b.inlineSeen[name] = true
		b.inline = append(b.inline, name)
	}
	if !b.proxiesSeen[name] {
		b.proxiesSeen[name] = true
		b.proxies = append(b.proxies, name)
	}
}

// addMatchPattern records one match member. In provider mode the pattern limits
// the providers with a filter; inline mode does not need it because the matched
// nodes are listed explicitly.
func (b *compiledGroupBuilder) addMatchPattern(pattern string) {
	if !containsString(b.matchPatterns, pattern) {
		b.matchPatterns = append(b.matchPatterns, pattern)
	}
}

// addMatchedNode records one node selected by a match member.
func (b *compiledGroupBuilder) addMatchedNode(node poolNode) {
	b.semantic++
	if !b.inlineSeen[node.name] {
		b.inlineSeen[node.name] = true
		b.inline = append(b.inline, node.name)
	}
	if node.base {
		if !b.proxiesSeen[node.name] {
			b.proxiesSeen[node.name] = true
			b.proxies = append(b.proxies, node.name)
		}
		return
	}
	// Provider nodes are covered by the match filter; nothing explicit needed.
}

// addProviderNode records one provider node selected by a non-match selector.
func (b *compiledGroupBuilder) addProviderNode(name string) {
	b.semantic++
	if !b.inlineSeen[name] {
		b.inlineSeen[name] = true
		b.inline = append(b.inline, name)
	}
	if !b.exactSeen[name] {
		b.exactSeen[name] = true
		b.exactNames = append(b.exactNames, name)
	}
}

// addAll records the "all" member.
func (b *compiledGroupBuilder) addAll(nodes []poolNode) {
	b.allProviders = true
	for _, node := range nodes {
		b.semantic++
		if !b.inlineSeen[node.name] {
			b.inlineSeen[node.name] = true
			b.inline = append(b.inline, node.name)
		}
		if node.base && !b.proxiesSeen[node.name] {
			b.proxiesSeen[node.name] = true
			b.proxies = append(b.proxies, node.name)
		}
	}
}

// providerFilter renders the provider-mode filter. Exact name selectors are
// anchored, so they only match the nodes the compiler expanded.
func (b *compiledGroupBuilder) providerFilter() string {
	if b.allProviders {
		return ""
	}
	parts := append([]string(nil), b.matchPatterns...)
	if len(b.exactNames) > 0 {
		quoted := make([]string, 0, len(b.exactNames))
		for _, name := range b.exactNames {
			quoted = append(quoted, regexp.QuoteMeta(name))
		}
		parts = append(parts, "^(?:"+strings.Join(quoted, "|")+")$")
	}
	return strings.Join(parts, "|")
}

// expandGroup expands every member of one group and renders the group in the
// configured output mode.
func expandGroup(group domain.Group, index int, groupNames map[string]bool, compileCtx *compileContext) (CompiledGroup, domain.Diagnostics) {
	builder := newGroupBuilder()
	var diagnostics domain.Diagnostics
	location := func(memberIndex int) domain.Location {
		return domain.Location{"group": group.Name, "group_index": index, "member_index": memberIndex}
	}
	addDiagnostic := func(diag domain.Diagnostic, memberIndex int) {
		if diag.Location == nil {
			diag.Location = location(memberIndex)
		}
		diagnostics = append(diagnostics, diag)
	}

	for memberIndex, member := range group.Members {
		kind, kindOK := member.Kind()
		if !kindOK {
			addDiagnostic(errorDiag(CodeMember, fmt.Sprintf("group %q member %d sets zero or more than one selector", group.Name, memberIndex)), memberIndex)
			continue
		}
		value := member.Value()
		switch kind {
		case domain.MemberAll:
			if value != "true" {
				addDiagnostic(errorDiag(CodeMember, fmt.Sprintf("group %q member %d: all=false is not a selector", group.Name, memberIndex)), memberIndex)
				continue
			}
			builder.addAll(compileCtx.allNodes())
		case domain.MemberMatch:
			pattern, err := regexp.Compile(value)
			if err != nil {
				addDiagnostic(errorDiag(CodeMember, fmt.Sprintf("group %q member %d: invalid match regexp %q: %v", group.Name, memberIndex, value, err)), memberIndex)
				continue
			}
			builder.addMatchPattern(value)
			for _, node := range compileCtx.allNodes() {
				if pattern.MatchString(node.name) {
					builder.addMatchedNode(node)
				}
			}
		case domain.MemberRef:
			target := strings.TrimSpace(value)
			if !isBuiltinProxy(target) && !groupNames[target] {
				addDiagnostic(errorDiag(CodeRef, fmt.Sprintf("group %q member %d references unknown group or proxy %q", group.Name, memberIndex, target)), memberIndex)
				continue
			}
			builder.addExplicit(target)
		case domain.MemberLiteral:
			target := strings.TrimSpace(value)
			if !isBuiltinProxy(target) {
				addDiagnostic(errorDiag(CodeMember, fmt.Sprintf("group %q member %d literal %q is not a built-in proxy", group.Name, memberIndex, target)), memberIndex)
				continue
			}
			builder.addExplicit(target)
		case domain.MemberGroupID:
			selected, err := parseGroupIDSpec(value, len(compileCtx.sourceOrder))
			if err != nil {
				addDiagnostic(errorDiag(CodeMember, fmt.Sprintf("group %q member %d: %v", group.Name, memberIndex, err)), memberIndex)
				continue
			}
			for _, node := range compileCtx.allNodes() {
				if selected[node.sourceIndex] {
					addNodeSelector(builder, node)
				}
			}
		case domain.MemberInsertGroupID:
			selected, err := parseInsertGroupIDSpec(value)
			if err != nil {
				addDiagnostic(errorDiag(CodeMember, fmt.Sprintf("group %q member %d: %v", group.Name, memberIndex, err)), memberIndex)
				continue
			}
			for _, node := range compileCtx.baseNodes {
				if selected[node.sourceIndex] {
					builder.addExplicit(node.name)
				}
			}
		case domain.MemberSourceGroup:
			pattern, err := regexp.Compile(value)
			if err != nil {
				addDiagnostic(errorDiag(CodeMember, fmt.Sprintf("group %q member %d: invalid source_group regexp %q: %v", group.Name, memberIndex, value, err)), memberIndex)
				continue
			}
			for _, node := range compileCtx.allNodes() {
				if node.base {
					continue
				}
				if pattern.MatchString(compileCtx.sourceName(node.node.SourceID)) {
					addNodeSelector(builder, node)
				}
			}
		case domain.MemberNodeType:
			wanted := upperSet(value)
			if len(wanted) == 0 {
				addDiagnostic(errorDiag(CodeMember, fmt.Sprintf("group %q member %d: empty node_type selector", group.Name, memberIndex)), memberIndex)
				continue
			}
			for _, node := range compileCtx.allNodes() {
				nodeType := strings.ToUpper(strings.TrimSpace(asString(node.node.Raw["type"])))
				if wanted[nodeType] {
					addNodeSelector(builder, node)
				}
			}
		case domain.MemberPort:
			spec, err := parsePortSpec(value)
			if err != nil {
				addDiagnostic(errorDiag(CodeMember, fmt.Sprintf("group %q member %d: %v", group.Name, memberIndex, err)), memberIndex)
				continue
			}
			for _, node := range compileCtx.allNodes() {
				port, ok := nodePort(node.node.Raw)
				if ok && spec[port] {
					addNodeSelector(builder, node)
				}
			}
		case domain.MemberServer:
			pattern, err := regexp.Compile(value)
			if err != nil {
				addDiagnostic(errorDiag(CodeMember, fmt.Sprintf("group %q member %d: invalid server regexp %q: %v", group.Name, memberIndex, value, err)), memberIndex)
				continue
			}
			for _, node := range compileCtx.allNodes() {
				if pattern.MatchString(asString(node.node.Raw["server"])) {
					addNodeSelector(builder, node)
				}
			}
		default:
			addDiagnostic(errorDiag(CodeMember, fmt.Sprintf("group %q member %d has unsupported selector kind %q", group.Name, memberIndex, kind)), memberIndex)
		}
	}
	if diagnostics.HasErrors() {
		return CompiledGroup{}, diagnostics
	}

	compiled := CompiledGroup{
		Name:      group.Name,
		Type:      group.Type,
		URL:       group.URL,
		Interval:  group.Interval,
		Timeout:   group.Timeout,
		Tolerance: group.Tolerance,
		Strategy:  group.Strategy,
		HashKey:   group.HashKey,
	}
	if builder.semantic == 0 {
		diagnostics = append(diagnostics, warningDiag(CodeGroupEmpty,
			fmt.Sprintf("group %q expands to no member; falling back to DIRECT", group.Name)))
		compiled.Proxies = []string{"DIRECT"}
		return compiled, diagnostics
	}
	if compileCtx.outputMode == domain.OutputModeProviders {
		compiled.IncludeAllProviders = builder.allProviders
		filter := builder.providerFilter()
		compiled.Filter = filter
		if filter != "" {
			compiled.IncludeAllProviders = true
		}
		compiled.Proxies = builder.proxies
		return compiled, diagnostics
	}
	compiled.Proxies = builder.inline
	return compiled, diagnostics
}

// addNodeSelector records one node selected by an advanced selector.
func addNodeSelector(builder *compiledGroupBuilder, node poolNode) {
	if node.base {
		builder.addExplicit(node.name)
		return
	}
	builder.addProviderNode(node.name)
}

func upperSet(value string) map[string]bool {
	out := map[string]bool{}
	for _, part := range strings.Split(value, ",") {
		part = strings.ToUpper(strings.TrimSpace(part))
		if part != "" {
			out[part] = true
		}
	}
	return out
}

// isBuiltinProxy reports whether name is a mihomo built-in always available to
// groups and rules.
func isBuiltinProxy(name string) bool {
	switch strings.TrimSpace(name) {
	case "DIRECT", "REJECT", "PASS":
		return true
	}
	return false
}

// builtinRuleTargets are the built-in proxy names accepted as rule targets.
var builtinRuleTargets = map[string]bool{
	"DIRECT":      true,
	"REJECT":      true,
	"REJECT-DROP": true,
	"PASS":        true,
	"COMPATIBLE":  true,
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

// trimSpace is the single normalization used before comparing routing strings.
func trimSpace(value string) string {
	return strings.TrimSpace(value)
}

// modelDiagnostic maps the model invariant messages to the routing diagnostic
// codes owned by this package.
func modelDiagnostic(err error) domain.Diagnostic {
	message := err.Error()
	code := CodeSchema
	switch {
	case strings.Contains(message, "cycle"):
		code = CodeCycle
	case strings.Contains(message, "MATCH"):
		code = CodeMatch
	case strings.Contains(message, "unknown group") || strings.Contains(message, "references unknown"):
		code = CodeRef
	case strings.Contains(message, "unsupported type"):
		code = CodeGroupType
	case strings.Contains(message, "must not set"), strings.Contains(message, "requires url"),
		strings.Contains(message, "strategy"), strings.Contains(message, "hash_key"),
		strings.Contains(message, "no members"):
		code = CodeGroupOption
	}
	return errorDiag(code, message)
}
