package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"subfusion/internal/domain"
	"subfusion/internal/store"
)

// ImportDiffOperation is the kind of change of one re-import diff row.
type ImportDiffOperation string

const (
	ImportDiffAdded    ImportDiffOperation = "add"
	ImportDiffRemoved  ImportDiffOperation = "remove"
	ImportDiffModified ImportDiffOperation = "modify"
)

// Routing collection names used by ImportDiffEntry.Kind.
const (
	diffKindGroups         = "groups"
	diffKindRulesets       = "rulesets"
	diffKindRules          = "rules"
	diffKindCompileOptions = "compile_options"
	diffKindNodeOps        = "node_ops"
)

// ImportDiffCounts counts the changes of one routing collection. Reordered
// reports an order-only change: the same items remain, but their sequence
// differs from the stored routing.
type ImportDiffCounts struct {
	Added     int  `json:"added"`
	Removed   int  `json:"removed"`
	Modified  int  `json:"modified"`
	Reordered bool `json:"reordered"`
}

// ImportDiffSummary carries one counts block per routing collection plus the
// sum of every collection.
type ImportDiffSummary struct {
	Groups         ImportDiffCounts `json:"groups"`
	Rulesets       ImportDiffCounts `json:"rulesets"`
	Rules          ImportDiffCounts `json:"rules"`
	CompileOptions ImportDiffCounts `json:"compile_options"`
	NodeOps        ImportDiffCounts `json:"node_ops"`
	Total          ImportDiffCounts `json:"total"`
}

// ImportDiffEntry is one stable change row of a re-import diff. Kind names the
// routing collection, Name is the identity within that collection, and
// Before/After carry the compact JSON form of modifications.
type ImportDiffEntry struct {
	Kind   string              `json:"kind"`
	Op     ImportDiffOperation `json:"op"`
	Name   string              `json:"name"`
	Before string              `json:"before,omitempty"`
	After  string              `json:"after,omitempty"`
}

// ImportDiff describes how replacing the target routing with the imported model
// changes it. Changes is always present and ordered by collection and then by
// the target model, so the payload is stable and JSON serializable.
type ImportDiff struct {
	TargetRoutingID string            `json:"target_routing_id"`
	Changed         bool              `json:"changed"`
	Summary         ImportDiffSummary `json:"summary"`
	Changes         []ImportDiffEntry `json:"changes"`
}

// importPreviewDiff loads the target routing of a re-import and computes the
// model diff. An empty target id means new-routing mode and yields no diff; a
// missing target is an explicit not-found failure, never a silent new-mode
// fallback.
func (s *Service) importPreviewDiff(ctx context.Context, targetRoutingID string, imported domain.Routing) (*ImportDiff, error) {
	targetID := strings.TrimSpace(targetRoutingID)
	if targetID == "" {
		return nil, nil
	}
	record, err := s.Store.GetRouting(ctx, targetID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, notFound("ROUTING_NOT_FOUND", "target routing "+targetID+" does not exist")
	}
	if err != nil {
		return nil, err
	}
	target, err := s.parseRouting(ctx, record.ModelYAML)
	if err != nil {
		diags := diagnosticsFromError(err)
		if len(diags) == 0 {
			diags = domain.Diagnostics{errDiagnostic("RTE_INVALID", domain.ScopeRouting, err.Error())}
		}
		return nil, invalid("ROUTING_INVALID", "target routing model is invalid", diags...)
	}
	diff := diffRoutingModels(target, imported)
	diff.TargetRoutingID = targetID
	return diff, nil
}

// diffRoutingModels compares the stored target model with the imported model and
// returns the stable per-collection diff.
func diffRoutingModels(target, imported domain.Routing) *ImportDiff {
	builder := &routingDiffBuilder{changes: []ImportDiffEntry{}}
	builder.diffGroups(target.Groups, imported.Groups)
	builder.diffRulesets(target.Rulesets, imported.Rulesets)
	builder.diffRules(target.Rules, imported.Rules)
	builder.diffCompileOptions(target.CompileOptions, imported.CompileOptions)
	builder.diffNodeOps(target.NodeOps, imported.NodeOps)

	summary := builder.summary
	summary.Total = ImportDiffCounts{
		Added:     summary.Groups.Added + summary.Rulesets.Added + summary.Rules.Added + summary.CompileOptions.Added + summary.NodeOps.Added,
		Removed:   summary.Groups.Removed + summary.Rulesets.Removed + summary.Rules.Removed + summary.CompileOptions.Removed + summary.NodeOps.Removed,
		Modified:  summary.Groups.Modified + summary.Rulesets.Modified + summary.Rules.Modified + summary.CompileOptions.Modified + summary.NodeOps.Modified,
		Reordered: summary.Groups.Reordered || summary.Rulesets.Reordered || summary.Rules.Reordered,
	}
	return &ImportDiff{
		Changed: len(builder.changes) > 0 || summary.Total.Reordered,
		Summary: summary,
		Changes: builder.changes,
	}
}

// routingDiffBuilder accumulates the summary and the ordered change rows.
type routingDiffBuilder struct {
	summary ImportDiffSummary
	changes []ImportDiffEntry
}

// diffGroups matches groups by name; a same-name group with different content is
// a modification.
func (b *routingDiffBuilder) diffGroups(target, imported []domain.Group) {
	counts, changes := diffOrdered(
		diffKindGroups,
		target,
		imported,
		func(group domain.Group) string { return group.Name },
		func(group domain.Group) string { return group.Name },
		func(a, b domain.Group) bool { return compactJSON(a) == compactJSON(b) },
		func(group domain.Group) string { return compactJSON(group) },
	)
	b.summary.Groups = counts
	b.changes = append(b.changes, changes...)
}

// diffRulesets matches rulesets by target group and source; the ruleset model
// has no separate name.
func (b *routingDiffBuilder) diffRulesets(target, imported []domain.Ruleset) {
	counts, changes := diffOrdered(
		diffKindRulesets,
		target,
		imported,
		rulesetDiffKey,
		rulesetDiffName,
		func(a, b domain.Ruleset) bool { return compactJSON(a) == compactJSON(b) },
		rulesetDiffName,
	)
	b.summary.Rulesets = counts
	b.changes = append(b.changes, changes...)
}

// diffRules matches rules by text. Rule text is the identity, so a changed rule
// is reported as one removal plus one addition.
func (b *routingDiffBuilder) diffRules(target, imported []domain.Rule) {
	counts, changes := diffOrdered(
		diffKindRules,
		target,
		imported,
		func(rule domain.Rule) string { return string(rule) },
		func(rule domain.Rule) string { return string(rule) },
		func(a, b domain.Rule) bool { return a == b },
		func(rule domain.Rule) string { return string(rule) },
	)
	b.summary.Rules = counts
	b.changes = append(b.changes, changes...)
}

// diffCompileOptions reports every changed compile switch.
func (b *routingDiffBuilder) diffCompileOptions(target, imported domain.CompileOptions) {
	counts := ImportDiffCounts{}
	options := []struct {
		name          string
		before, after bool
	}{
		{"enable_rules", target.EnableRules, imported.EnableRules},
		{"overwrite_base_rules", target.OverwriteBaseRules, imported.OverwriteBaseRules},
	}
	for _, option := range options {
		if option.before == option.after {
			continue
		}
		counts.Modified++
		b.changes = append(b.changes, ImportDiffEntry{
			Kind:   diffKindCompileOptions,
			Op:     ImportDiffModified,
			Name:   option.name,
			Before: strconv.FormatBool(option.before),
			After:  strconv.FormatBool(option.after),
		})
	}
	b.summary.CompileOptions = counts
}

// diffNodeOps reports every changed node-operation block.
func (b *routingDiffBuilder) diffNodeOps(target, imported domain.NodeOps) {
	counts := ImportDiffCounts{}
	fields := []struct {
		name          string
		before, after any
	}{
		{"include", target.Include, imported.Include},
		{"exclude", target.Exclude, imported.Exclude},
		{"rename", target.Rename, imported.Rename},
		{"emoji", target.Emoji, imported.Emoji},
	}
	for _, field := range fields {
		before, after := compactJSONField(field.before), compactJSONField(field.after)
		if before == after {
			continue
		}
		counts.Modified++
		b.changes = append(b.changes, ImportDiffEntry{
			Kind:   diffKindNodeOps,
			Op:     ImportDiffModified,
			Name:   field.name,
			Before: before,
			After:  after,
		})
	}
	b.summary.NodeOps = counts
}

// diffOrdered compares two ordered collections identified by key and named by
// name. When both sequences contain the same identities it matches by identity,
// reports content changes as modifications and an order-only change as
// reordered; otherwise it computes the common subsequence and reports
// removed/added/modified rows.
func diffOrdered[T any](
	kind string,
	target, imported []T,
	key func(T) string,
	name func(T) string,
	equals func(T, T) bool,
	render func(T) string,
) (ImportDiffCounts, []ImportDiffEntry) {
	counts := ImportDiffCounts{}
	changes := []ImportDiffEntry{}
	oldKeys := make([]string, len(target))
	for i, item := range target {
		oldKeys[i] = key(item)
	}
	newKeys := make([]string, len(imported))
	for i, item := range imported {
		newKeys[i] = key(item)
	}
	if sameMultiset(oldKeys, newKeys) {
		queues := make(map[string][]int, len(oldKeys))
		for i, itemKey := range oldKeys {
			queues[itemKey] = append(queues[itemKey], i)
		}
		for j, itemKey := range newKeys {
			queue := queues[itemKey]
			i := queue[0]
			queues[itemKey] = queue[1:]
			if equals(target[i], imported[j]) {
				continue
			}
			counts.Modified++
			changes = append(changes, ImportDiffEntry{
				Kind:   kind,
				Op:     ImportDiffModified,
				Name:   name(imported[j]),
				Before: render(target[i]),
				After:  render(imported[j]),
			})
		}
		counts.Reordered = !sameOrder(oldKeys, newKeys)
		return counts, changes
	}

	matchedNew := make(map[int]int, len(target))
	matchedOld := make(map[int]struct{}, len(imported))
	for _, pair := range sequenceMatches(oldKeys, newKeys) {
		matchedNew[pair[0]] = pair[1]
		matchedOld[pair[1]] = struct{}{}
	}
	for i := range target {
		j, ok := matchedNew[i]
		if ok {
			if equals(target[i], imported[j]) {
				continue
			}
			counts.Modified++
			changes = append(changes, ImportDiffEntry{
				Kind:   kind,
				Op:     ImportDiffModified,
				Name:   name(target[i]),
				Before: render(target[i]),
				After:  render(imported[j]),
			})
			continue
		}
		counts.Removed++
		changes = append(changes, ImportDiffEntry{Kind: kind, Op: ImportDiffRemoved, Name: name(target[i])})
	}
	for j := range imported {
		if _, ok := matchedOld[j]; ok {
			continue
		}
		counts.Added++
		changes = append(changes, ImportDiffEntry{Kind: kind, Op: ImportDiffAdded, Name: name(imported[j])})
	}
	return counts, changes
}

// sameMultiset reports whether both sequences contain the same identity counts.
func sameMultiset(oldKeys, newKeys []string) bool {
	if len(oldKeys) != len(newKeys) {
		return false
	}
	counts := make(map[string]int, len(oldKeys))
	for _, key := range oldKeys {
		counts[key]++
	}
	for _, key := range newKeys {
		counts[key]--
		if counts[key] < 0 {
			return false
		}
	}
	return true
}

// sameOrder compares two identity sequences element by element.
func sameOrder(oldKeys, newKeys []string) bool {
	if len(oldKeys) != len(newKeys) {
		return false
	}
	for i := range oldKeys {
		if oldKeys[i] != newKeys[i] {
			return false
		}
	}
	return true
}

// maxImportDiffCells bounds the LCS table; larger models fall back to a
// first-occurrence match so a pathological 10 MiB routing cannot turn a preview
// into quadratic work.
const maxImportDiffCells = 1 << 20

// sequenceMatches returns the index pairs of a longest common subsequence of the
// two identity sequences.
func sequenceMatches(oldKeys, newKeys []string) [][2]int {
	n, m := len(oldKeys), len(newKeys)
	if n == 0 || m == 0 {
		return nil
	}
	if int64(n)*int64(m) > maxImportDiffCells {
		return firstMatchSequence(oldKeys, newKeys)
	}
	width := m + 1
	table := make([]int32, (n+1)*width)
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			switch {
			case oldKeys[i] == newKeys[j]:
				table[i*width+j] = table[(i+1)*width+j+1] + 1
			case table[(i+1)*width+j] >= table[i*width+j+1]:
				table[i*width+j] = table[(i+1)*width+j]
			default:
				table[i*width+j] = table[i*width+j+1]
			}
		}
	}
	pairs := make([][2]int, 0, table[0])
	i, j := 0, 0
	for i < n && j < m {
		switch {
		case oldKeys[i] == newKeys[j]:
			pairs = append(pairs, [2]int{i, j})
			i++
			j++
		case table[(i+1)*width+j] >= table[i*width+j+1]:
			i++
		default:
			j++
		}
	}
	return pairs
}

// firstMatchSequence matches identities by first occurrence. It is the bounded
// fallback of sequenceMatches; pairs are ordered by the old index.
func firstMatchSequence(oldKeys, newKeys []string) [][2]int {
	queues := make(map[string][]int, len(oldKeys))
	for i, key := range oldKeys {
		queues[key] = append(queues[key], i)
	}
	pairs := make([][2]int, 0, len(newKeys))
	for j, key := range newKeys {
		queue := queues[key]
		if len(queue) == 0 {
			continue
		}
		pairs = append(pairs, [2]int{queue[0], j})
		queues[key] = queue[1:]
	}
	sort.Slice(pairs, func(a, b int) bool { return pairs[a][0] < pairs[b][0] })
	return pairs
}

// rulesetDiffKey is the stable ruleset identity used by the import diff: the
// target group plus the ruleset source.
func rulesetDiffKey(ruleset domain.Ruleset) string {
	return ruleset.Group + "\x00" + rulesetSource(ruleset)
}

// rulesetSource names the single ruleset source in a stable display form.
func rulesetSource(ruleset domain.Ruleset) string {
	switch {
	case ruleset.URL != "":
		return ruleset.URL
	case ruleset.Geosite != "":
		return "geosite:" + ruleset.Geosite
	case ruleset.Geoip != "":
		return "geoip:" + ruleset.Geoip
	case len(ruleset.Inline) > 0:
		return fmt.Sprintf("inline:%d", len(ruleset.Inline))
	}
	return ""
}

// rulesetDiffName renders a ruleset change row name as "<group> -> <source>".
func rulesetDiffName(ruleset domain.Ruleset) string {
	return ruleset.Group + " -> " + rulesetSource(ruleset)
}

// compactJSON renders a value as deterministic compact JSON for diff display.
func compactJSON(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprintf("%v", value)
	}
	return string(data)
}

// compactJSONField is compactJSON for optional node-operation slices: an absent
// slice and an empty slice are the same absence, not a change.
func compactJSONField(value any) string {
	rendered := compactJSON(value)
	if rendered == "null" {
		return "[]"
	}
	return rendered
}
