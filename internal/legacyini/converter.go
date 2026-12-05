package legacyini

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"

	"subfusion/internal/domain"
	routingpkg "subfusion/internal/routing"
)

// Converter converts a resolved import into the native routing model.
type Converter struct{}

// Convert merges resolved segments left to right and validates the resulting
// routing against the native schema. It never returns a partial routing: a
// failed import yields a zero routing plus an Error carrying the blocking
// diagnostics.
func (c Converter) Convert(doc Resolved) (domain.Routing, domain.ImportReport, error) {
	state := &conversionState{
		tree:        doc.Tree,
		compile:     domain.DefaultCompileOptions(),
		groupIndex:  map[string]int{},
		rulesetKeys: map[string]struct{}{},
	}
	for _, segment := range doc.Segments {
		state.applySegment(segment)
	}
	return state.finish()
}

// conversionState accumulates the merged model while segments are applied in
// order. Later definitions win where the documented merge rules say so.
type conversionState struct {
	tree        domain.ImportNode
	compile     domain.CompileOptions
	groups      []domain.Group
	groupIndex  map[string]int
	rulesets    []domain.Ruleset
	rulesetKeys map[string]struct{}
	nodeOps     domain.NodeOps
	rules       []domain.Rule
	match       domain.Rule
	hasMatch    bool
	diagnostics domain.Diagnostics
	duplicates  []domain.Duplicate
}

// applySegment applies one resolved segment.
func (s *conversionState) applySegment(segment Segment) {
	if segment.Kind == SegmentNative {
		s.applyNative(segment)
		return
	}
	for _, item := range segment.Items {
		s.applyItem(item)
	}
}

// applyItem dispatches one INI item by canonical section and key.
func (s *conversionState) applyItem(item Item) {
	if strings.HasPrefix(item.Value, importDirectivePrefix) {
		s.addError(CodeSyntax, item, fmt.Sprintf(
			"unresolved item-level import for section [%s] key %q", item.Section, item.Key))
		return
	}
	if item.Key == "" {
		s.addUnsupported(item, "empty key is ignored")
		return
	}
	switch item.Section {
	case "custom":
		s.applyCustom(item)
	case "proxy_groups":
		if item.Key == "custom_proxy_group" {
			s.addGroup(item)
			return
		}
		s.addUnsupported(item, fmt.Sprintf("unsupported key %q in [proxy_groups]", item.Key))
	case "rulesets":
		switch item.Key {
		case "ruleset":
			s.addRuleset(item)
		case "enabled":
			s.setEnable(item)
		case "overwrite_original_rules":
			s.setOverwrite(item)
		default:
			s.addUnsupported(item, fmt.Sprintf("unsupported key %q in [rulesets]", item.Key))
		}
	case "node_pref":
		if item.Key == "rename_node" {
			s.addRename(item)
			return
		}
		s.addUnsupported(item, fmt.Sprintf("unsupported key %q in [node_pref]", item.Key))
	case "emojis":
		switch item.Key {
		case "rule":
			s.addEmoji(item)
		case "add_emoji":
			s.setEmojiAdd(item)
		case "remove_old_emoji":
			s.setEmojiRemove(item)
		default:
			s.addUnsupported(item, fmt.Sprintf("unsupported key %q in [emojis]", item.Key))
		}
	case "profile", "template", "common", "server":
		s.addUnsupported(item, fmt.Sprintf("section [%s] is not supported by the native routing model", item.Section))
	default:
		s.addUnsupported(item, fmt.Sprintf("unsupported section [%s]", item.Section))
	}
}

// applyCustom dispatches one [custom] item.
func (s *conversionState) applyCustom(item Item) {
	switch item.Key {
	case "custom_proxy_group":
		s.addGroup(item)
	case "ruleset", "surge_ruleset":
		s.addRuleset(item)
	case "enable_rule_generator":
		s.setEnable(item)
	case "overwrite_original_rules":
		s.setOverwrite(item)
	case "rename":
		s.addRename(item)
	case "emoji":
		s.addEmoji(item)
	case "add_emoji":
		s.setEmojiAdd(item)
	case "remove_old_emoji":
		s.setEmojiRemove(item)
	case "include_remarks":
		s.addRemarkFilter(item, true)
	case "exclude_remarks":
		s.addRemarkFilter(item, false)
	case "clash_rule_base":
		s.addUnsupported(item, "clash_rule_base is ignored; the profile base provides the base configuration")
	case "import", "include", "imports":
		s.addUnsupported(item, "whole-file imports are resolved before conversion; directive was not applied")
	default:
		s.addUnsupported(item, fmt.Sprintf("unsupported key %q in [custom]", item.Key))
	}
}

// addGroup parses and merges one policy group. A repeated name overrides the
// existing definition in place.
func (s *conversionState) addGroup(item Item) {
	if item.Value == "" {
		s.addNoop(item)
		return
	}
	group, diagnostics := parseGroup(item.Value, item.Origin)
	if len(diagnostics) > 0 {
		s.diagnostics = append(s.diagnostics, diagnostics...)
	}
	if diagnostics.HasErrors() {
		return
	}
	s.mergeGroup(group, originLocation(item.Origin, item.Section))
}

// mergeGroup applies the documented group merge rule: override by name, keep
// the original position, append new groups, warn on every redefinition.
func (s *conversionState) mergeGroup(group domain.Group, location domain.Location) {
	if index, exists := s.groupIndex[group.Name]; exists {
		s.diagnostics = append(s.diagnostics, withLocation(warningDiag(CodeConflict,
			fmt.Sprintf("group %q is redefined; the later definition wins", group.Name)), location))
		s.duplicates = append(s.duplicates, domain.Duplicate{Kind: "group", Name: group.Name, Location: location})
		s.groups[index] = group
		return
	}
	s.groupIndex[group.Name] = len(s.groups)
	s.groups = append(s.groups, group)
}

// addRuleset parses and merges one ruleset definition or FINAL pseudo rule.
func (s *conversionState) addRuleset(item Item) {
	if item.Value == "" {
		s.addNoop(item)
		return
	}
	entry, diagnostics := parseRuleset(item.Value, item.Origin, item.baseURL)
	if len(diagnostics) > 0 {
		s.diagnostics = append(s.diagnostics, diagnostics...)
	}
	if diagnostics.HasErrors() {
		return
	}
	if entry.final {
		s.setMatch(entry.ruleset.Group, originLocation(item.Origin, item.Section))
		return
	}
	s.mergeRuleset(entry.ruleset, originLocation(item.Origin, item.Section))
}

// mergeRuleset applies the documented ruleset merge rule: deduplicate by group
// and normalized target, keeping the first occurrence.
func (s *conversionState) mergeRuleset(ruleset domain.Ruleset, location domain.Location) {
	key := rulesetKey(ruleset)
	if _, duplicate := s.rulesetKeys[key]; duplicate {
		s.diagnostics = append(s.diagnostics, withLocation(warningDiag(CodeConflict,
			fmt.Sprintf("duplicate ruleset %q for group %q is ignored; the first definition wins",
				normalizedRulesetTarget(ruleset), ruleset.Group)), location))
		s.duplicates = append(s.duplicates, domain.Duplicate{
			Kind: "ruleset", Name: ruleset.Group + "," + normalizedRulesetTarget(ruleset), Location: location})
		return
	}
	s.rulesetKeys[key] = struct{}{}
	s.rulesets = append(s.rulesets, ruleset)
}

// setMatch records the terminal MATCH rule. A later FINAL/MATCH overrides the
// earlier one and records a warning.
func (s *conversionState) setMatch(target string, location domain.Location) {
	if strings.TrimSpace(target) == "" {
		s.diagnostics = append(s.diagnostics, withLocation(errorDiag(CodeSyntax,
			"FINAL/MATCH target group must not be empty"), location))
		return
	}
	rule := domain.Rule("MATCH," + strings.TrimSpace(target))
	if s.hasMatch {
		s.diagnostics = append(s.diagnostics, withLocation(warningDiag(CodeConflict,
			fmt.Sprintf("%q overrides the earlier terminal rule %q", rule, s.match)), location))
		if string(s.match) != string(rule) {
			s.duplicates = append(s.duplicates, domain.Duplicate{Kind: "rule", Name: string(rule), Location: location})
		}
	}
	s.match = rule
	s.hasMatch = true
}

// setEnable applies enable_rule_generator/[rulesets] enabled.
func (s *conversionState) setEnable(item Item) {
	value, ok := parseBoolValue(item.Value)
	if !ok {
		s.addError(CodeSyntax, item, "enable_rule_generator expects true or false")
		return
	}
	s.compile.EnableRules = value
}

// setOverwrite applies overwrite_original_rules.
func (s *conversionState) setOverwrite(item Item) {
	value, ok := parseBoolValue(item.Value)
	if !ok {
		s.addError(CodeSyntax, item, "overwrite_original_rules expects true or false")
		return
	}
	s.compile.OverwriteBaseRules = value
}

// setEmojiAdd applies add_emoji.
func (s *conversionState) setEmojiAdd(item Item) {
	value, ok := parseBoolValue(item.Value)
	if !ok {
		s.addError(CodeSyntax, item, "add_emoji expects true or false")
		return
	}
	s.nodeOps.Emoji.Add = value
}

// setEmojiRemove applies remove_old_emoji.
func (s *conversionState) setEmojiRemove(item Item) {
	value, ok := parseBoolValue(item.Value)
	if !ok {
		s.addError(CodeSyntax, item, "remove_old_emoji expects true or false")
		return
	}
	s.nodeOps.Emoji.RemoveOld = value
}

// addRename applies one rename=match@replace rule.
func (s *conversionState) addRename(item Item) {
	if item.Value == "" {
		s.addNoop(item)
		return
	}
	match, replace, ok := strings.Cut(item.Value, "@")
	if !ok {
		s.addError(CodeSyntax, item, "rename expects the form match@replace")
		return
	}
	match = strings.TrimSpace(match)
	replace = strings.TrimSpace(replace)
	if diagnostics := validateRE2(match, item.Origin, "rename match"); diagnostics.HasErrors() {
		s.diagnostics = append(s.diagnostics, diagnostics...)
		return
	}
	s.nodeOps.Rename = append(s.nodeOps.Rename, domain.RenameRule{Match: match, Replace: replace})
}

// addEmoji applies one emoji=match,emoji rule.
func (s *conversionState) addEmoji(item Item) {
	if item.Value == "" {
		s.addNoop(item)
		return
	}
	match, emoji, ok := strings.Cut(item.Value, ",")
	if !ok {
		s.addError(CodeSyntax, item, "emoji expects the form match,emoji")
		return
	}
	match = strings.TrimSpace(match)
	if diagnostics := validateRE2(match, item.Origin, "emoji match"); diagnostics.HasErrors() {
		s.diagnostics = append(s.diagnostics, diagnostics...)
		return
	}
	s.nodeOps.Emoji.Rules = append(s.nodeOps.Emoji.Rules, domain.EmojiRule{Match: match, Emoji: strings.TrimSpace(emoji)})
}

// addRemarkFilter applies include_remarks/exclude_remarks.
func (s *conversionState) addRemarkFilter(item Item, include bool) {
	if item.Value == "" {
		s.addNoop(item)
		return
	}
	what := "exclude_remarks"
	if include {
		what = "include_remarks"
	}
	if diagnostics := validateRE2(item.Value, item.Origin, what); diagnostics.HasErrors() {
		s.diagnostics = append(s.diagnostics, diagnostics...)
		return
	}
	if include {
		s.nodeOps.Include = append(s.nodeOps.Include, item.Value)
		return
	}
	s.nodeOps.Exclude = append(s.nodeOps.Exclude, item.Value)
}

// applyNative merges one validated native routing document.
func (s *conversionState) applyNative(segment Segment) {
	model := segment.Native
	if model == nil {
		return
	}
	location := domain.Location{}
	if segment.Source == sourceURL {
		location["url"] = segment.Ref
	} else {
		location["file"] = segment.Ref
	}
	if segment.meta.enableSet {
		s.compile.EnableRules = model.CompileOptions.EnableRules
	}
	if segment.meta.overwriteSet {
		s.compile.OverwriteBaseRules = model.CompileOptions.OverwriteBaseRules
	}
	for _, pattern := range model.NodeOps.Include {
		if strings.TrimSpace(pattern) == "" {
			continue
		}
		s.nodeOps.Include = append(s.nodeOps.Include, pattern)
	}
	for _, pattern := range model.NodeOps.Exclude {
		if strings.TrimSpace(pattern) == "" {
			continue
		}
		s.nodeOps.Exclude = append(s.nodeOps.Exclude, pattern)
	}
	s.nodeOps.Rename = append(s.nodeOps.Rename, model.NodeOps.Rename...)
	s.nodeOps.Emoji.Rules = append(s.nodeOps.Emoji.Rules, model.NodeOps.Emoji.Rules...)
	if segment.meta.emojiAddSet {
		s.nodeOps.Emoji.Add = model.NodeOps.Emoji.Add
	}
	if segment.meta.emojiRemoveSet {
		s.nodeOps.Emoji.RemoveOld = model.NodeOps.Emoji.RemoveOld
	}
	for _, group := range model.Groups {
		s.mergeGroup(group, location)
	}
	for _, ruleset := range model.Rulesets {
		s.mergeRuleset(ruleset, location)
	}
	for _, rule := range model.Rules {
		if rule.IsMatch() {
			target, ok := ruleTarget(rule)
			if !ok {
				s.diagnostics = append(s.diagnostics, withLocation(errorDiag(CodeSyntax,
					fmt.Sprintf("native routing MATCH rule %q has no target", string(rule))), location))
				continue
			}
			s.setMatch(target, location)
			continue
		}
		s.rules = append(s.rules, rule)
	}
}

// finish builds the routing model, validates it and renders the import report.
func (s *conversionState) finish() (domain.Routing, domain.ImportReport, error) {
	diagnostics := append(domain.Diagnostics{}, s.diagnostics...)
	routing := domain.Routing{
		Version:        1,
		NodeOps:        s.nodeOps,
		CompileOptions: s.compile,
		Groups:         s.groups,
		Rulesets:       s.rulesets,
		Rules:          s.finalRules(),
	}
	diagnostics = append(diagnostics, s.validateModel(routing)...)
	report := domain.ImportReport{
		Tree:        s.tree,
		Groups:      len(routing.Groups),
		Rulesets:    len(routing.Rulesets),
		Rules:       len(routing.Rules),
		Duplicates:  s.duplicates,
		Unsupported: unsupportedDiagnostics(diagnostics),
		Diagnostics: diagnostics,
	}
	if diagnostics.HasErrors() {
		return domain.Routing{}, report, newError(diagnostics...)
	}
	return routing, report, nil
}

// finalRules assembles explicit rules in merge order, deduplicates them and
// appends the single terminal MATCH last.
func (s *conversionState) finalRules() []domain.Rule {
	rules := make([]domain.Rule, 0, len(s.rules)+1)
	seen := make(map[string]struct{}, len(s.rules)+1)
	for _, rule := range s.rules {
		text := strings.TrimSpace(string(rule))
		if text == "" {
			continue
		}
		if _, duplicate := seen[text]; duplicate {
			continue
		}
		seen[text] = struct{}{}
		rules = append(rules, domain.Rule(text))
	}
	if s.hasMatch {
		text := strings.TrimSpace(string(s.match))
		if _, duplicate := seen[text]; !duplicate {
			rules = append(rules, domain.Rule(text))
		}
	}
	return rules
}

// validateModel enforces the invariants the domain validator does not cover
// (rule targets) and then runs the native routing schema validation.
func (s *conversionState) validateModel(model domain.Routing) domain.Diagnostics {
	var diagnostics domain.Diagnostics
	groups := make(map[string]struct{}, len(model.Groups))
	for _, group := range model.Groups {
		groups[group.Name] = struct{}{}
	}
	for _, group := range model.Groups {
		for index, member := range group.Members {
			if member.Ref == nil {
				continue
			}
			referenced := strings.TrimSpace(*member.Ref)
			if referenced == "" || isBuiltinProxyName(referenced) {
				continue
			}
			if _, exists := groups[referenced]; !exists {
				diagnostics = append(diagnostics, errorDiag(CodeMember, fmt.Sprintf(
					"group %q member[%d] references unknown group %q", group.Name, index, referenced)))
			}
		}
	}
	for index, ruleset := range model.Rulesets {
		if _, exists := groups[ruleset.Group]; !exists {
			diagnostics = append(diagnostics, errorDiag(CodeSyntax, fmt.Sprintf(
				"ruleset[%d] targets unknown group %q", index, ruleset.Group)))
		}
	}
	for index, rule := range model.Rules {
		text := strings.TrimSpace(string(rule))
		if text == "" {
			diagnostics = append(diagnostics, errorDiag(CodeSyntax,
				fmt.Sprintf("rule[%d] is empty", index)))
			continue
		}
		switch rule.Type() {
		case "REMATCH-NAME", "SUB-RULE":
			continue
		}
		target, ok := ruleTarget(rule)
		if !ok {
			diagnostics = append(diagnostics, errorDiag(CodeSyntax,
				fmt.Sprintf("rule %q has no target", text)))
			continue
		}
		if isBuiltinProxyName(target) {
			continue
		}
		if _, exists := groups[target]; !exists {
			diagnostics = append(diagnostics, withHint(errorDiag(CodeSyntax,
				fmt.Sprintf("rule %q targets unknown group %q", text, target)),
				"declare the target group in the imported routing"))
		}
	}
	if err := model.Validate(); err != nil {
		code := CodeSyntax
		if strings.Contains(err.Error(), "cycle") {
			code = CodeConflict
		}
		diagnostics = append(diagnostics, errorDiag(code,
			"routing model is invalid: "+err.Error()))
		return diagnostics
	}
	encoded, err := yaml.Marshal(model)
	if err != nil {
		diagnostics = append(diagnostics, errorDiag(CodeSyntax,
			"encode routing model: "+err.Error()))
		return diagnostics
	}
	if _, err := routingpkg.Parse(encoded); err != nil {
		diagnostics = append(diagnostics, errorDiag(CodeSyntax,
			"routing model does not pass native schema validation: "+err.Error()))
	}
	return diagnostics
}

// ruleTarget renders the target field of one explicit rule.
func ruleTarget(rule domain.Rule) (string, bool) {
	text := strings.TrimSpace(string(rule))
	if text == "" {
		return "", false
	}
	fields := splitRuleFields(text)
	kind := strings.ToUpper(strings.TrimSpace(fields[0]))
	if kind == "MATCH" {
		if len(fields) != 2 || strings.TrimSpace(fields[1]) == "" {
			return "", false
		}
		return strings.TrimSpace(fields[1]), true
	}
	targetIndex := len(fields) - 1
	if targetIndex >= 2 && strings.EqualFold(strings.TrimSpace(fields[targetIndex]), "no-resolve") {
		targetIndex--
	}
	if targetIndex < 2 {
		return "", false
	}
	return strings.TrimSpace(fields[targetIndex]), true
}

// parseBoolValue parses the documented boolean INI values.
func parseBoolValue(value string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "true", "1", "yes":
		return true, true
	case "false", "0", "no":
		return false, true
	}
	return false, false
}

// isBuiltinProxyName reports whether name is a mihomo built-in proxy target.
func isBuiltinProxyName(name string) bool {
	switch strings.TrimSpace(name) {
	case "DIRECT", "REJECT", "PASS":
		return true
	}
	return false
}

// unsupportedDiagnostics filters the INI013 warnings of a diagnostic list.
func unsupportedDiagnostics(diagnostics domain.Diagnostics) domain.Diagnostics {
	var unsupported domain.Diagnostics
	for _, diag := range diagnostics {
		if diag.Code == CodeUnsupported {
			unsupported = append(unsupported, diag)
		}
	}
	return unsupported
}

// addError records one error diagnostic for an item.
func (s *conversionState) addError(code domain.DiagnosticCode, item Item, message string) {
	s.diagnostics = append(s.diagnostics,
		withLocation(errorDiag(code, message), originLocation(item.Origin, item.Section)))
}

// addUnsupported records one ignored section/key warning.
func (s *conversionState) addUnsupported(item Item, message string) {
	s.diagnostics = append(s.diagnostics,
		withLocation(warningDiag(CodeUnsupported, message), originLocation(item.Origin, item.Section)))
}

// addNoop records an empty multi-value item as a warning.
func (s *conversionState) addNoop(item Item) {
	location := originLocation(item.Origin, item.Section)
	location["key"] = item.Key
	s.diagnostics = append(s.diagnostics,
		withLocation(warningDiag(CodeUnsupported,
			fmt.Sprintf("empty value for key %q is a no-op", item.Key)), location))
}
