package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"subfusion/internal/dnsfusion"
	"subfusion/internal/domain"
	"subfusion/internal/fusion"
	"subfusion/internal/nodes"
	"subfusion/internal/routing"
)

// This file adapts the generation side (fusion.Builder) and the group-match
// trial (node pipeline + routing compiler) to the app seams. Both adapters are
// pure: they never read storage and never publish.

// NewFusionGenerator returns the production generator backed by fusion.Builder.
func NewFusionGenerator() Generator { return fusionGenerator{} }

// fusionGenerator adapts fusion.Builder to the Generator seam.
type fusionGenerator struct{}

// Generate runs the fused build and maps the build result into the documented
// preview fields: DNS matrix, reference rewrites, provider documents and
// diagnostics. Provider URLs come from the request's ProviderURL closure (which
// carries the global subscription token) with the generation token as fallback.
func (fusionGenerator) Generate(ctx context.Context, req GenerateRequest) (GenerateResult, error) {
	result, err := (fusion.Builder{}).Build(ctx, fusion.BuildInput{
		Generation:        req.Generation,
		Profile:           req.Profile,
		Sources:           req.Sources,
		SourceDefinitions: req.SourceDefinitions,
		Routing:           req.Routing,
		Rulesets:          req.Rulesets,
		BaseYAML:          req.BaseYAML,
		OutputMode:        req.OutputMode,
		ProviderOptions:   req.ProviderOptions,
		PublicBaseURL:     req.PublicBaseURL,
		ProviderURL:       req.ProviderURL,
		SubscriptionToken: req.SubscriptionToken,
	})
	if err != nil {
		// fusion.Error implements the DiagnosticsList carrier contract, so app
		// extracts the blocking diagnostics without unwrapping the package types.
		return GenerateResult{}, err
	}
	return GenerateResult{
		Config:      result.Config,
		Providers:   result.Providers,
		DNSMatrix:   dnsMatrixEntries(result.DNSMatrix),
		References:  referenceEntries(result.References),
		Diagnostics: result.Diagnostics,
	}, nil
}

// dnsMatrixEntries maps the planner matrix rows onto the preview contract.
// Conflict rows carry the resolvers of the other sources that disagree.
func dnsMatrixEntries(rows []dnsfusion.MatrixRow) []DNSMatrixEntry {
	entries := make([]DNSMatrixEntry, 0, len(rows))
	for _, row := range rows {
		servers := append([]string{}, row.Servers...)
		entry := DNSMatrixEntry{
			Source:  row.SourceID,
			Domain:  row.Domain,
			Servers: servers,
			Origin:  string(row.Origin),
		}
		if row.Conflict {
			entry.Conflicts = dnsConflictLabels(rows, row)
		} else {
			entry.Conflicts = []string{}
		}
		entries = append(entries, entry)
	}
	return entries
}

// dnsConflictLabels lists the disagreeing resolver choices of one conflicting
// node domain, ordered by source id.
func dnsConflictLabels(rows []dnsfusion.MatrixRow, row dnsfusion.MatrixRow) []string {
	labels := make([]string, 0)
	seen := make(map[string]struct{})
	for _, other := range rows {
		if other.Domain != row.Domain || other.Fallback || equalServerLists(other.Servers, row.Servers) {
			continue
		}
		label := other.SourceID + ": " + strings.Join(other.Servers, ",")
		if _, duplicate := seen[label]; duplicate {
			continue
		}
		seen[label] = struct{}{}
		labels = append(labels, label)
	}
	if labels == nil {
		labels = []string{}
	}
	return labels
}

// equalServerLists reports whether two resolver lists are identical in order.
func equalServerLists(a, b []string) bool {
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

// referenceEntries maps the fusion rewrite report onto the preview contract.
func referenceEntries(references []fusion.Reference) []Reference {
	entries := make([]Reference, 0, len(references))
	for _, reference := range references {
		status := reference.Status
		if status == "" {
			status = "rewritten"
		}
		entries = append(entries, Reference{From: reference.From, To: reference.To, Status: status})
	}
	return entries
}

// NewGroupTester returns the production group-match trial.
func NewGroupTester() GroupTester { return groupTester{} }

// groupTester expands one routing group against the profile's node pool with
// the real node pipeline and routing compiler. It compiles the model per member
// so every reported count is an actual expansion result, not a re-implemented
// selector. Provider/base static nodes are not part of the trial input: the
// endpoint receives parsed source snapshots only.
type groupTester struct{}

// groupTestSampleSize bounds the sample names reported per member.
const groupTestSampleSize = 5

// TestGroup expands the requested group and every one of its members.
func (groupTester) TestGroup(ctx context.Context, in GroupTestRequest) (GroupTestResult, error) {
	index, group, ok := findRoutingGroup(in.Routing.Groups, in.Group)
	if !ok {
		return GroupTestResult{}, &DiagnosticError{
			Diagnostics: domain.Diagnostics{errDiagnostic("RTE_REF", domain.ScopeRouting,
				fmt.Sprintf("routing has no group %q", in.Group))},
			Err: errors.New("group test target does not exist"),
		}
	}
	pool, poolDiags, err := groupTestPool(ctx, in)
	if err != nil {
		return GroupTestResult{}, &DiagnosticError{Diagnostics: poolDiags, Err: err}
	}
	if poolDiags.HasErrors() {
		return GroupTestResult{}, &DiagnosticError{Diagnostics: poolDiags, Err: errors.New("node pipeline failed")}
	}

	compiledGroup, compileDiags, err := groupTestCompile(ctx, in, pool, nil)
	if err != nil {
		return GroupTestResult{}, &DiagnosticError{Diagnostics: compileDiags, Err: err}
	}
	nodes := groupExpansionNodes(compiledGroup, compileDiags)
	members := make([]GroupTestMember, 0, len(group.Members))
	for _, member := range group.Members {
		kind, kindOK := member.Kind()
		if !kindOK {
			return GroupTestResult{}, &DiagnosticError{
				Diagnostics: domain.Diagnostics{errDiagnostic("RTE_MEMBER", domain.ScopeRouting,
					fmt.Sprintf("group %q has a member that sets zero or more than one selector", group.Name))},
				Err: errors.New("group member is not a single selector"),
			}
		}
		perMember, diags, err := groupTestCompile(ctx, in, pool, func(groups []domain.Group) {
			groups[index].Members = []domain.Member{member}
		})
		if err != nil {
			return GroupTestResult{}, &DiagnosticError{Diagnostics: diags, Err: err}
		}
		members = append(members, GroupTestMember{
			Kind:   string(kind),
			Value:  member.Value(),
			Count:  groupExpansionCount(perMember, diags),
			Sample: groupSample(perMember.Proxies),
		})
	}
	return GroupTestResult{
		Group:   group.Name,
		Total:   len(nodes),
		Nodes:   nodes,
		Members: members,
	}, nil
}

// findRoutingGroup returns the index and definition of one routing group.
func findRoutingGroup(groups []domain.Group, name string) (int, domain.Group, bool) {
	for index, group := range groups {
		if group.Name == name {
			return index, group, true
		}
	}
	return -1, domain.Group{}, false
}

// groupTestPool applies the node pipeline to the parsed sources, using the
// stored source definitions for prefixes and filters.
func groupTestPool(ctx context.Context, in GroupTestRequest) (domain.NodePool, domain.Diagnostics, error) {
	prefixes := make(map[string]string, len(in.Sources))
	options := make(map[string]nodes.SourceOptions)
	for _, snapshot := range in.Sources {
		definition, defined := in.SourceDefinitions[snapshot.SourceID]
		prefix := ""
		if defined {
			prefix = definition.Prefix
		}
		if prefix == "" {
			name := snapshot.SourceID
			if defined && strings.TrimSpace(definition.Name) != "" {
				name = definition.Name
			}
			prefix = "[" + name + "] "
		}
		prefixes[snapshot.SourceID] = prefix
		if defined {
			options[snapshot.SourceID] = nodes.SourceOptions{
				Include:             definition.Include,
				Exclude:             definition.Exclude,
				PseudoFilter:        definition.PseudoFilter,
				DisablePseudoFilter: definition.DisablePseudoFilter,
			}
		}
	}
	groupNames := make([]string, 0, len(in.Routing.Groups))
	for _, group := range in.Routing.Groups {
		groupNames = append(groupNames, group.Name)
	}
	return (nodes.Pipeline{}).Apply(ctx, nodes.NodeInput{
		Sources:       in.Sources,
		NodeOps:       in.Routing.NodeOps,
		Prefixes:      prefixes,
		SourceOptions: options,
		GroupNames:    groupNames,
	})
}

// groupTestCompile compiles the routing model against the trial pool in inline
// mode so the resulting proxy lists are the matched node names. Rules are
// disabled: the trial only expands groups.
func groupTestCompile(ctx context.Context, in GroupTestRequest, pool domain.NodePool, mutate func([]domain.Group)) (routing.CompiledGroup, domain.Diagnostics, error) {
	groups := make([]domain.Group, len(in.Routing.Groups))
	copy(groups, in.Routing.Groups)
	if mutate != nil {
		mutate(groups)
	}
	model := in.Routing
	model.Groups = groups
	model.CompileOptions.EnableRules = false
	result, err := (routing.Compiler{}).Compile(ctx, model, routing.CompileInput{
		Pool:        pool,
		OutputMode:  domain.OutputModeInline,
		SourceOrder: groupTestSourceOrder(in.Sources),
		SourceNames: groupTestSourceNames(in.Sources, in.SourceDefinitions),
	})
	if err != nil {
		var validationErr *routing.ValidationError
		if errors.As(err, &validationErr) && len(validationErr.Diagnostics) > 0 {
			return routing.CompiledGroup{}, validationErr.Diagnostics, &DiagnosticError{Diagnostics: validationErr.Diagnostics, Err: err}
		}
		return routing.CompiledGroup{}, result.Diagnostics, err
	}
	for _, compiled := range result.Groups {
		if compiled.Name == in.Group {
			return compiled, result.Diagnostics, nil
		}
	}
	return routing.CompiledGroup{}, result.Diagnostics, errors.New("compiled routing lost the tested group")
}

// groupExpansionCount returns the effective member count of one compiled group.
// An empty expansion falls back to DIRECT in the compiler; it is reported as 0
// here because the trial counts matched nodes, not the fallback.
func groupExpansionCount(compiled routing.CompiledGroup, diags domain.Diagnostics) int {
	return len(groupExpansionNodes(compiled, diags))
}

// groupExpansionNodes returns the complete matched node list of one compiled
// group. Like the count, an empty expansion that fell back to DIRECT yields no
// matched nodes.
func groupExpansionNodes(compiled routing.CompiledGroup, diags domain.Diagnostics) []string {
	if groupFellBackToDirect(compiled, diags) {
		return []string{}
	}
	return append([]string{}, compiled.Proxies...)
}

// groupFellBackToDirect reports whether the compiler replaced an empty group
// expansion with the DIRECT sentinel. The compiler emits RTE_EMPTY_GROUP for
// that case and names the group in the warning, but attaches no location, so the
// group name in the message is what attributes the warning.
func groupFellBackToDirect(compiled routing.CompiledGroup, diags domain.Diagnostics) bool {
	if len(compiled.Proxies) != 1 || compiled.Proxies[0] != "DIRECT" {
		return false
	}
	prefix := fmt.Sprintf("group %q", compiled.Name)
	for _, diag := range diags {
		if diag.Code == routing.CodeGroupEmpty && strings.Contains(diag.Message, prefix) {
			return true
		}
	}
	return false
}

// groupSample returns the first few matched names.
func groupSample(proxies []string) []string {
	if len(proxies) > groupTestSampleSize {
		proxies = proxies[:groupTestSampleSize]
	}
	return append([]string{}, proxies...)
}

// groupTestSourceOrder returns the parsed snapshot source ids in profile order.
func groupTestSourceOrder(sources []domain.SourceSnapshot) []string {
	order := make([]string, 0, len(sources))
	for _, snapshot := range sources {
		order = append(order, snapshot.SourceID)
	}
	return order
}

// groupTestSourceNames maps source ids to display names for source_group
// matching.
func groupTestSourceNames(sources []domain.SourceSnapshot, definitions map[string]domain.Source) map[string]string {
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
