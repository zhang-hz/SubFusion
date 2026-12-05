package nodes

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"subfusion/internal/domain"
)

// Documented pipeline order:
//
//	pseudo filter -> per-source include/exclude -> global include/exclude ->
//	remove_old_emoji -> rename -> emoji -> airport prefix -> duplicate naming
//	and fingerprint deduplication -> reference rewriting -> node pool
const (
	// CodeNodeName reports a node without a usable name, a control character in
	// a name, or a base/source name collision.
	CodeNodeName domain.DiagnosticCode = "NODE_NAME"
	// CodeNodeFilter reports an invalid regular expression in node operations.
	CodeNodeFilter domain.DiagnosticCode = "NODE_FILTER"
	// CodeRefProxy reports a dialer-proxy reference without an existing target.
	CodeRefProxy domain.DiagnosticCode = "REF_PROXY"
	// CodeRefGroup reports a DNS "#name" fragment without an existing target.
	CodeRefGroup domain.DiagnosticCode = "REF_GROUP"
)

var (
	// ErrInvalidNode reports a node naming violation.
	ErrInvalidNode = errors.New("node name is invalid")
	// ErrInvalidConfig reports invalid node-operation configuration.
	ErrInvalidConfig = errors.New("node pipeline configuration is invalid")
	// ErrReferencesMissing reports references whose targets do not exist in the
	// assembled pool or in the supplied routing group names.
	ErrReferencesMissing = errors.New("node reference targets are missing")
)

// SourceOptions is the per-source pipeline configuration taken from the Source
// definition: the source-level include/exclude regular expressions, extra
// pseudo-node patterns and the built-in pseudo-filter switch.
type SourceOptions struct {
	Include             string
	Exclude             string
	PseudoFilter        []string
	DisablePseudoFilter bool
}

// NodeInput is the complete input of one node-pipeline run. Sources must be in
// profile source-selection order: it defines node order and the source indexes
// used by !!GROUPID expansion.
type NodeInput struct {
	Sources       []domain.SourceSnapshot
	NodeOps       domain.NodeOps
	Prefixes      map[string]string
	Pseudo        []*regexp.Regexp
	SourceOptions map[string]SourceOptions
	// BaseNodes are the static proxies contributed by the base configuration.
	// They form the independent BaseNodes section, use SourceIndex -1 and never
	// receive airport filters, rename rules, emoji or prefixes.
	BaseNodes []domain.Node
	// GroupNames are the final routing group names. Node references may target
	// a routing group; supplying the names keeps such references valid.
	GroupNames []string
}

// Pipeline applies the documented fixed-order node pipeline.
type Pipeline struct{}

// Apply applies the pipeline. A reference failure returns no partial pool: the
// caller fails generation instead of silently dropping nodes.
func (p Pipeline) Apply(ctx context.Context, in NodeInput) (domain.NodePool, []domain.Diagnostic, error) {
	if err := ctx.Err(); err != nil {
		return domain.NodePool{}, nil, err
	}
	compiled, compileDiags, err := compileNodeOps(in)
	if err != nil {
		return domain.NodePool{}, compileDiags, err
	}

	pool := domain.NodePool{Nodes: make([]domain.Node, 0)}
	usedNames := make(map[string]struct{})
	// seenFingerprints maps a fingerprint to the final name of the kept node so
	// references to a deduplicated duplicate resolve to the kept node.
	seenFingerprints := make(map[string]string)
	bySource := make([]map[string]string, len(in.Sources))
	var nameDiags domain.Diagnostics

	for sourceIndex, snapshot := range in.Sources {
		if err := ctx.Err(); err != nil {
			return domain.NodePool{}, nil, err
		}
		source := compiled.sources[snapshot.SourceID]
		oldToFinal := make(map[string]string, len(snapshot.Nodes))
		bySource[sourceIndex] = oldToFinal
		prefix := in.Prefixes[snapshot.SourceID]

		for nodeIndex := range snapshot.Nodes {
			sourceNode := snapshot.Nodes[nodeIndex]
			raw := cloneRaw(sourceNode.Raw)
			originalName, ok := raw["name"].(string)
			if !ok || strings.TrimSpace(originalName) == "" {
				nameDiags = append(nameDiags, nodeNameDiag(
					fmt.Sprintf("source %q node[%d] has no non-empty string name", snapshot.SourceID, nodeIndex),
					snapshot.SourceID, nodeIndex, ""))
				continue
			}
			if containsControlRune(originalName) {
				nameDiags = append(nameDiags, nodeNameDiag(
					fmt.Sprintf("source %q node[%d] name contains control characters", snapshot.SourceID, nodeIndex),
					snapshot.SourceID, nodeIndex, originalName))
				continue
			}

			if compiled.ops.isPseudo(originalName, source) {
				continue
			}
			if !sourceFilterKeep(source, originalName) || !compiled.globalFilterKeep(originalName) {
				continue
			}

			name := originalName
			if in.NodeOps.Emoji.RemoveOld {
				name = removeOldEmoji(name, compiled.ops.emoji)
			}
			name = renameName(name, compiled.ops.renames)
			if in.NodeOps.Emoji.Add {
				name = addEmoji(name, compiled.ops.emoji)
			}
			if prefix != "" {
				name = prefix + name
			}
			if strings.TrimSpace(name) == "" {
				nameDiags = append(nameDiags, nodeNameDiag(
					fmt.Sprintf("source %q node[%d] final name is empty after node operations", snapshot.SourceID, nodeIndex),
					snapshot.SourceID, nodeIndex, originalName))
				continue
			}
			if containsControlRune(name) {
				nameDiags = append(nameDiags, nodeNameDiag(
					fmt.Sprintf("source %q node[%d] final name contains control characters", snapshot.SourceID, nodeIndex),
					snapshot.SourceID, nodeIndex, name))
				continue
			}

			fingerprint := Fingerprint(raw)
			if keptName, duplicate := seenFingerprints[fingerprint]; duplicate {
				oldToFinal[originalName] = keptName
				continue
			}
			name = uniqueName(name, usedNames)
			usedNames[name] = struct{}{}
			seenFingerprints[fingerprint] = name
			oldToFinal[originalName] = name
			// Only name and reference fields are rewritten; every other raw
			// field keeps the source value.
			raw["name"] = name

			domains := sourceNode.Domains
			if len(domains) == 0 {
				domains = nodeDomains(raw)
			}
			pool.Nodes = append(pool.Nodes, domain.Node{
				Raw:         raw,
				SourceID:    snapshot.SourceID,
				SourceIndex: sourceIndex,
				FinalName:   name,
				Fingerprint: fingerprint,
				Domains:     append([]string(nil), domains...),
			})
		}
	}
	if nameDiags.HasErrors() {
		return domain.NodePool{}, nameDiags, fmt.Errorf("%w: %d node name violation(s)", ErrInvalidNode, len(nameDiags))
	}

	if baseDiags := assembleBaseNodes(&pool, in.BaseNodes, usedNames); baseDiags.HasErrors() {
		return domain.NodePool{}, baseDiags, fmt.Errorf("%w: %d base node violation(s)", ErrInvalidNode, len(baseDiags))
	}

	table := newReferenceTable(bySource, &pool, in.GroupNames)
	missing, ambiguous := rewriteNodeReferences(&pool, table)
	if len(missing) > 0 || len(ambiguous) > 0 {
		diag := referenceDiag(missing, ambiguous)
		return domain.NodePool{}, domain.Diagnostics{diag}, fmt.Errorf(
			"%w: %d missing, %d ambiguous", ErrReferencesMissing, len(missing), len(ambiguous))
	}
	return pool, nil, nil
}

// compileNodeOps compiles every regular expression and per-source option.
func compileNodeOps(in NodeInput) (*compiledPipeline, domain.Diagnostics, error) {
	compiled := &compiledPipeline{sources: make(map[string]*compiledSource, len(in.Sources))}
	var diags domain.Diagnostics

	compileOne := func(field, pattern string) (*regexp.Regexp, bool) {
		if pattern == "" {
			return nil, true
		}
		re, err := regexp.Compile(pattern)
		if err != nil {
			diags = append(diags, filterDiag(field, pattern, err))
			return nil, false
		}
		return re, true
	}
	compileList := func(fieldPrefix string, patterns []string) []*regexp.Regexp {
		out := make([]*regexp.Regexp, 0, len(patterns))
		for index, pattern := range patterns {
			re, ok := compileOne(fmt.Sprintf("%s[%d]", fieldPrefix, index), pattern)
			if ok && re != nil {
				out = append(out, re)
			}
		}
		return out
	}

	compiled.ops.include = compileList("node_ops.include", in.NodeOps.Include)
	compiled.ops.exclude = compileList("node_ops.exclude", in.NodeOps.Exclude)
	for index, rule := range in.NodeOps.Rename {
		if rule.Match == "" {
			continue
		}
		re, ok := compileOne(fmt.Sprintf("node_ops.rename[%d].match", index), rule.Match)
		if !ok {
			continue
		}
		compiled.ops.renames = append(compiled.ops.renames, renameRule{pattern: rule.Match, re: re, replacement: rule.Replace})
	}
	for index, rule := range in.NodeOps.Emoji.Rules {
		if rule.Emoji == "" {
			continue
		}
		re, ok := compileOne(fmt.Sprintf("node_ops.emoji.rules[%d].match", index), rule.Match)
		if !ok {
			continue
		}
		compiled.ops.emoji = append(compiled.ops.emoji, emojiRule{pattern: rule.Match, re: re, emoji: rule.Emoji})
	}
	compiled.ops.customPseudo = append(compiled.ops.customPseudo, in.Pseudo...)

	for _, snapshot := range in.Sources {
		options := in.SourceOptions[snapshot.SourceID]
		source := &compiledSource{disableBuilt: options.DisablePseudoFilter}
		if re, ok := compileOne(fmt.Sprintf("source %q include", snapshot.SourceID), options.Include); ok && re != nil {
			source.include = append(source.include, re)
		}
		if re, ok := compileOne(fmt.Sprintf("source %q exclude", snapshot.SourceID), options.Exclude); ok && re != nil {
			source.exclude = append(source.exclude, re)
		}
		for index, pattern := range options.PseudoFilter {
			re, ok := compileOne(fmt.Sprintf("source %q pseudo_filter[%d]", snapshot.SourceID, index), pattern)
			if ok && re != nil {
				source.pseudo = append(source.pseudo, re)
			}
		}
		compiled.sources[snapshot.SourceID] = source
	}

	if diags.HasErrors() {
		return nil, diags, fmt.Errorf("%w: %d invalid pattern(s)", ErrInvalidConfig, len(diags))
	}
	return compiled, nil, nil
}

// compiledPipeline is the compiled node-operation configuration.
type compiledPipeline struct {
	ops     compiledNodeOps
	sources map[string]*compiledSource
}

// sourceFilterKeep applies the per-source include/exclude regular expressions.
func sourceFilterKeep(source *compiledSource, name string) bool {
	if source == nil {
		return true
	}
	if len(source.include) > 0 && !matchesAny(source.include, name) {
		return false
	}
	return !matchesAny(source.exclude, name)
}

// globalFilterKeep applies the routing-level include/exclude regular expressions.
func (c *compiledPipeline) globalFilterKeep(name string) bool {
	if len(c.ops.include) > 0 && !matchesAny(c.ops.include, name) {
		return false
	}
	return !matchesAny(c.ops.exclude, name)
}

// assembleBaseNodes appends the independent base static node section. Base
// names are user-owned: they never receive filters or prefixes, but a collision
// with a source node name (or another base node) is a generation error because
// the merged proxies list must keep names unique.
func assembleBaseNodes(pool *domain.NodePool, baseNodes []domain.Node, usedNames map[string]struct{}) domain.Diagnostics {
	if len(baseNodes) == 0 {
		return nil
	}
	var diags domain.Diagnostics
	for index, baseNode := range baseNodes {
		raw := cloneRaw(baseNode.Raw)
		name := ""
		if value, ok := raw["name"].(string); ok {
			name = value
		} else if baseNode.FinalName != "" {
			name = baseNode.FinalName
		}
		if strings.TrimSpace(name) == "" {
			diags = append(diags, nodeNameDiag(
				fmt.Sprintf("base static node[%d] has no non-empty name", index), "", index, ""))
			continue
		}
		if containsControlRune(name) {
			diags = append(diags, nodeNameDiag(
				fmt.Sprintf("base static node[%d] name contains control characters", index), "", index, name))
			continue
		}
		if _, conflict := usedNames[name]; conflict {
			diags = append(diags, domain.Diagnostic{
				Severity: domain.SeverityError,
				Code:     CodeNodeName,
				Scope:    domain.ScopeRender,
				Location: domain.Location{"node": name, "section": "base_nodes"},
				Message:  fmt.Sprintf("base static node name %q conflicts with another node", name),
				Hint:     "rename the base static node or the airport prefix so merged proxies names stay unique",
			})
			continue
		}
		usedNames[name] = struct{}{}
		raw["name"] = name
		domains := baseNode.Domains
		if len(domains) == 0 {
			domains = nodeDomains(raw)
		}
		pool.BaseNodes = append(pool.BaseNodes, domain.Node{
			Raw:         raw,
			SourceIndex: -1,
			FinalName:   name,
			Fingerprint: Fingerprint(raw),
			Domains:     append([]string(nil), domains...),
		})
	}
	return diags
}

// nodeNameDiag builds a NODE_NAME error for one invalid node.
func nodeNameDiag(message, sourceID string, index int, name string) domain.Diagnostic {
	location := domain.Location{"node_index": index}
	if sourceID != "" {
		location["source"] = sourceID
	}
	if name != "" {
		location["node"] = name
	}
	return domain.Diagnostic{
		Severity: domain.SeverityError,
		Code:     CodeNodeName,
		Scope:    domain.ScopeRender,
		Location: location,
		Message:  message,
	}
}

// filterDiag builds a NODE_FILTER error for an invalid regular expression.
func filterDiag(field, pattern string, err error) domain.Diagnostic {
	return domain.Diagnostic{
		Severity: domain.SeverityError,
		Code:     CodeNodeFilter,
		Scope:    domain.ScopeRouting,
		Location: domain.Location{"field": field, "pattern": pattern},
		Message:  fmt.Sprintf("invalid regular expression in %s", field),
		Hint:     err.Error(),
	}
}

// referenceDiag folds every missing/ambiguous reference into one REF_PROXY
// error that lists the offending references.
func referenceDiag(missing, ambiguous []string) domain.Diagnostic {
	const limit = 20
	parts := make([]string, 0, len(missing)+len(ambiguous))
	parts = append(parts, missing...)
	parts = append(parts, ambiguous...)
	shown := parts
	if len(shown) > limit {
		shown = shown[:limit]
	}
	message := "node references have no target: " + strings.Join(shown, "; ")
	if len(parts) > limit {
		message += fmt.Sprintf(" (+%d more)", len(parts)-limit)
	}
	return domain.Diagnostic{
		Severity: domain.SeverityError,
		Code:     CodeRefProxy,
		Scope:    domain.ScopeRender,
		Location: domain.Location{"missing": parts},
		Message:  message,
		Hint:     "keep the reference target in the node pool or point the reference at an existing node/group",
	}
}
