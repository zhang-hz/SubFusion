package domain

import (
	"fmt"
	"strings"
)

// NodeOps is the ordered set of name/node transformations applied globally to
// every source selected by the profile. The airport prefix is appended after
// all of them.
type NodeOps struct {
	Include []string     `json:"include,omitempty" yaml:"include,omitempty"`
	Exclude []string     `json:"exclude,omitempty" yaml:"exclude,omitempty"`
	Rename  []RenameRule `json:"rename,omitempty" yaml:"rename,omitempty"`
	Emoji   EmojiOptions `json:"emoji,omitempty" yaml:"emoji,omitempty"`
}

// RenameRule is one ordered RE2 search/replace applied to final node names.
type RenameRule struct {
	Match   string `json:"match" yaml:"match"`
	Replace string `json:"replace" yaml:"replace"`
}

// EmojiOptions controls emoji decoration of final node names.
type EmojiOptions struct {
	Add       bool        `json:"add,omitempty" yaml:"add,omitempty"`
	RemoveOld bool        `json:"remove_old,omitempty" yaml:"remove_old,omitempty"`
	Rules     []EmojiRule `json:"rules,omitempty" yaml:"rules,omitempty"`
}

// EmojiRule is one ordered emoji mapping; the first matching rule wins.
type EmojiRule struct {
	Match string `json:"match" yaml:"match"`
	Emoji string `json:"emoji" yaml:"emoji"`
}

// CompileOptions controls rule output during routing compilation.
type CompileOptions struct {
	// EnableRules false suppresses rulesets and rules; a MATCH rule is then no
	// longer required.
	EnableRules bool `json:"enable_rules" yaml:"enable_rules"`
	// OverwriteBaseRules true ignores base rules; false inserts base rules after
	// the routing non-MATCH rules and before MATCH.
	OverwriteBaseRules bool `json:"overwrite_base_rules" yaml:"overwrite_base_rules"`
}

// DefaultCompileOptions returns the documented defaults (both switches on).
func DefaultCompileOptions() CompileOptions {
	return CompileOptions{EnableRules: true, OverwriteBaseRules: true}
}

// GroupType is the allowed mihomo policy-group type.
type GroupType string

const (
	GroupTypeSelect      GroupType = "select"
	GroupTypeURLTest     GroupType = "url-test"
	GroupTypeFallback    GroupType = "fallback"
	GroupTypeLoadBalance GroupType = "load-balance"
)

// Valid reports whether the group type is one of the documented values.
func (t GroupType) Valid() bool {
	switch t {
	case GroupTypeSelect, GroupTypeURLTest, GroupTypeFallback, GroupTypeLoadBalance:
		return true
	}
	return false
}

// MemberKind identifies which single member key is set.
type MemberKind string

const (
	MemberAll           MemberKind = "all"
	MemberMatch         MemberKind = "match"
	MemberRef           MemberKind = "ref"
	MemberLiteral       MemberKind = "literal"
	MemberGroupID       MemberKind = "group_id"
	MemberInsertGroupID MemberKind = "insert_group_id"
	MemberSourceGroup   MemberKind = "source_group"
	MemberNodeType      MemberKind = "node_type"
	MemberPort          MemberKind = "port"
	MemberServer        MemberKind = "server"
)

// Member is one group expansion rule. Exactly one key is set per member; Kind
// and Validate enforce that. Pointer fields distinguish "absent" from the zero
// value, which matters for all=false and empty pattern values.
type Member struct {
	All           *bool   `json:"all,omitempty" yaml:"all,omitempty"`
	Match         *string `json:"match,omitempty" yaml:"match,omitempty"`
	Ref           *string `json:"ref,omitempty" yaml:"ref,omitempty"`
	Literal       *string `json:"literal,omitempty" yaml:"literal,omitempty"`
	GroupID       *string `json:"group_id,omitempty" yaml:"group_id,omitempty"`
	InsertGroupID *string `json:"insert_group_id,omitempty" yaml:"insert_group_id,omitempty"`
	SourceGroup   *string `json:"source_group,omitempty" yaml:"source_group,omitempty"`
	NodeType      *string `json:"node_type,omitempty" yaml:"node_type,omitempty"`
	Port          *string `json:"port,omitempty" yaml:"port,omitempty"`
	Server        *string `json:"server,omitempty" yaml:"server,omitempty"`
}

// Kind returns the single member kind that is set. ok is false when the member
// sets zero or more than one key.
func (m Member) Kind() (MemberKind, bool) {
	kind, _, ok := m.key()
	return kind, ok
}

// Value renders the member value for APIs that report every member as a
// kind/value pair. It returns "" for invalid members.
func (m Member) Value() string {
	_, value, ok := m.key()
	if !ok {
		return ""
	}
	return value
}

func (m Member) key() (MemberKind, string, bool) {
	var (
		kind  MemberKind
		value string
		count int
	)
	add := func(k MemberKind, v string) {
		kind, value = k, v
		count++
	}
	if m.All != nil {
		if *m.All {
			add(MemberAll, "true")
		} else {
			add(MemberAll, "false")
		}
	}
	if m.Match != nil {
		add(MemberMatch, *m.Match)
	}
	if m.Ref != nil {
		add(MemberRef, *m.Ref)
	}
	if m.Literal != nil {
		add(MemberLiteral, *m.Literal)
	}
	if m.GroupID != nil {
		add(MemberGroupID, *m.GroupID)
	}
	if m.InsertGroupID != nil {
		add(MemberInsertGroupID, *m.InsertGroupID)
	}
	if m.SourceGroup != nil {
		add(MemberSourceGroup, *m.SourceGroup)
	}
	if m.NodeType != nil {
		add(MemberNodeType, *m.NodeType)
	}
	if m.Port != nil {
		add(MemberPort, *m.Port)
	}
	if m.Server != nil {
		add(MemberServer, *m.Server)
	}
	if count != 1 {
		return "", "", false
	}
	return kind, value, true
}

// Validate enforces the "exactly one key" member invariant. Pattern and
// identifier values must be non-empty.
func (m Member) Validate() error {
	kind, value, ok := m.key()
	if !ok {
		return fmt.Errorf("%w: member must set exactly one key", ErrInvalid)
	}
	if kind == MemberAll {
		return nil
	}
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("%w: member %q must not be empty", ErrInvalid, kind)
	}
	return nil
}

// Group is one routing policy group. Member order is preserved; expanded
// member lists are produced by the routing compiler.
type Group struct {
	Name      string    `json:"name" yaml:"name"`
	Type      GroupType `json:"type" yaml:"type"`
	Members   []Member  `json:"members" yaml:"members"`
	URL       string    `json:"url,omitempty" yaml:"url,omitempty"`
	Interval  int       `json:"interval,omitempty" yaml:"interval,omitempty"`
	Timeout   int       `json:"timeout,omitempty" yaml:"timeout,omitempty"`
	Tolerance int       `json:"tolerance,omitempty" yaml:"tolerance,omitempty"`
	Strategy  string    `json:"strategy,omitempty" yaml:"strategy,omitempty"`
	HashKey   string    `json:"hash_key,omitempty" yaml:"hash_key,omitempty"`
}

// Validate enforces the group shape documented in the routing schema.
func (g Group) Validate() error {
	if strings.TrimSpace(g.Name) == "" {
		return fmt.Errorf("%w: group name must not be empty", ErrInvalid)
	}
	if !g.Type.Valid() {
		return fmt.Errorf("%w: group %q has unsupported type %q", ErrInvalid, g.Name, g.Type)
	}
	if len(g.Members) == 0 {
		return fmt.Errorf("%w: group %q has no members", ErrInvalid, g.Name)
	}
	for i, m := range g.Members {
		if err := m.Validate(); err != nil {
			return fmt.Errorf("group %q member[%d]: %w", g.Name, i, err)
		}
	}
	if g.Interval < 0 || g.Timeout < 0 || g.Tolerance < 0 {
		return fmt.Errorf("%w: group %q has negative interval/timeout/tolerance", ErrInvalid, g.Name)
	}
	if g.Type == GroupTypeSelect {
		if g.URL != "" || g.Interval != 0 || g.Timeout != 0 || g.Tolerance != 0 || g.Strategy != "" || g.HashKey != "" {
			return fmt.Errorf("%w: select group %q must not set url/interval/timeout/tolerance/strategy/hash_key", ErrInvalid, g.Name)
		}
		return nil
	}
	if strings.TrimSpace(g.URL) == "" {
		return fmt.Errorf("%w: group %q of type %s requires url", ErrInvalid, g.Name, g.Type)
	}
	if g.Interval != 0 && g.Interval < 0 {
		return fmt.Errorf("%w: group %q interval must be positive", ErrInvalid, g.Name)
	}
	if g.Type != GroupTypeLoadBalance {
		if g.Strategy != "" || g.HashKey != "" {
			return fmt.Errorf("%w: group %q of type %s must not set strategy/hash_key", ErrInvalid, g.Name, g.Type)
		}
		return nil
	}
	switch g.Strategy {
	case "", "consistent-hashing", "round-robin", "sticky-sessions":
	default:
		return fmt.Errorf("%w: group %q has unsupported strategy %q", ErrInvalid, g.Name, g.Strategy)
	}
	if g.HashKey != "" && g.Strategy != "consistent-hashing" && g.Strategy != "sticky-sessions" {
		return fmt.Errorf("%w: group %q hash_key requires consistent-hashing or sticky-sessions", ErrInvalid, g.Name)
	}
	return nil
}

// RulesetFormat is the content format of a remote ruleset.
type RulesetFormat string

const (
	RulesetFormatAuto      RulesetFormat = "auto"
	RulesetFormatClassical RulesetFormat = "classical"
	RulesetFormatDomain    RulesetFormat = "domain"
	RulesetFormatIPCIDR    RulesetFormat = "ipcidr"
)

// Valid reports whether the ruleset format is one of the documented values.
func (f RulesetFormat) Valid() bool {
	switch f {
	case RulesetFormatAuto, RulesetFormatClassical, RulesetFormatDomain, RulesetFormatIPCIDR:
		return true
	}
	return false
}

// Ruleset is one routing ruleset reference. Exactly one source (url, geosite,
// geoip or inline) is set; all rules are eventually inlined into "rules", no
// rule-providers are generated.
type Ruleset struct {
	Group    string        `json:"group" yaml:"group"`
	URL      string        `json:"url,omitempty" yaml:"url,omitempty"`
	Geosite  string        `json:"geosite,omitempty" yaml:"geosite,omitempty"`
	Geoip    string        `json:"geoip,omitempty" yaml:"geoip,omitempty"`
	Inline   []string      `json:"inline,omitempty" yaml:"inline,omitempty"`
	Format   RulesetFormat `json:"format,omitempty" yaml:"format,omitempty"`
	Interval int           `json:"interval,omitempty" yaml:"interval,omitempty"`
}

// Validate enforces the "exactly one source" ruleset invariant.
func (r Ruleset) Validate() error {
	if strings.TrimSpace(r.Group) == "" {
		return fmt.Errorf("%w: ruleset group must not be empty", ErrInvalid)
	}
	sources := 0
	if r.URL != "" {
		sources++
	}
	if r.Geosite != "" {
		sources++
	}
	if r.Geoip != "" {
		sources++
	}
	if len(r.Inline) > 0 {
		sources++
	}
	if sources != 1 {
		return fmt.Errorf("%w: ruleset for group %q must set exactly one of url/geosite/geoip/inline", ErrInvalid, r.Group)
	}
	if r.Format != "" {
		if !r.Format.Valid() {
			return fmt.Errorf("%w: ruleset for group %q has unsupported format %q", ErrInvalid, r.Group, r.Format)
		}
		if r.URL == "" {
			return fmt.Errorf("%w: ruleset for group %q sets format without url", ErrInvalid, r.Group)
		}
	}
	if r.Interval < 0 {
		return fmt.Errorf("%w: ruleset for group %q has negative interval", ErrInvalid, r.Group)
	}
	return nil
}

// Rule is a final mihomo rule string such as "DOMAIN-SUFFIX,example.com,Group".
type Rule string

// Type returns the upper-cased rule type (text before the first comma).
func (r Rule) Type() string {
	s := strings.TrimSpace(string(r))
	if s == "" {
		return ""
	}
	if i := strings.IndexByte(s, ','); i >= 0 {
		return strings.ToUpper(strings.TrimSpace(s[:i]))
	}
	return strings.ToUpper(s)
}

// IsMatch reports whether this rule is the terminal MATCH rule.
func (r Rule) IsMatch() bool { return r.Type() == "MATCH" }

// Routing is SubFusion's native intermediate routing model. It is neither a
// mihomo document nor INI; import sources are metadata only.
type Routing struct {
	Version        int            `json:"version" yaml:"version"`
	NodeOps        NodeOps        `json:"node_ops,omitempty" yaml:"node_ops,omitempty"`
	CompileOptions CompileOptions `json:"compile_options,omitempty" yaml:"compile_options,omitempty"`
	Groups         []Group        `json:"groups,omitempty" yaml:"groups,omitempty"`
	Rulesets       []Ruleset      `json:"rulesets,omitempty" yaml:"rulesets,omitempty"`
	Rules          []Rule         `json:"rules,omitempty" yaml:"rules,omitempty"`
}

// NewRouting returns a routing with the documented version and compile
// defaults. Strict YAML parsers decode into a value seeded by NewRouting so
// omitted compile options keep their defaults.
func NewRouting() Routing {
	return Routing{Version: 1, CompileOptions: DefaultCompileOptions()}
}

// Validate enforces the structural routing invariants that define the model
// itself: supported version, unique groups, valid group/member shapes,
// resolvable group references, an acyclic group graph, valid rulesets and a
// single terminal MATCH rule when rules are present.
//
// Rule target resolution against the compiled node pool and rule-set inlining
// belong to the routing compiler, not to the model.
func (r Routing) Validate() error {
	if r.Version != 1 {
		return fmt.Errorf("%w: routing version %d is not supported", ErrInvalid, r.Version)
	}
	groups := make(map[string]struct{}, len(r.Groups))
	for i, g := range r.Groups {
		if err := g.Validate(); err != nil {
			return fmt.Errorf("group[%d]: %w", i, err)
		}
		if _, dup := groups[g.Name]; dup {
			return fmt.Errorf("%w: duplicate group name %q", ErrInvalid, g.Name)
		}
		groups[g.Name] = struct{}{}
	}
	for i, rs := range r.Rulesets {
		if err := rs.Validate(); err != nil {
			return fmt.Errorf("ruleset[%d]: %w", i, err)
		}
		if _, ok := groups[rs.Group]; !ok {
			return fmt.Errorf("%w: ruleset[%d] targets unknown group %q", ErrInvalid, i, rs.Group)
		}
	}
	for _, g := range r.Groups {
		for j, m := range g.Members {
			if m.Ref == nil {
				continue
			}
			if isBuiltinProxy(*m.Ref) {
				continue
			}
			if _, ok := groups[*m.Ref]; !ok {
				return fmt.Errorf("%w: group %q member[%d] references unknown group %q", ErrInvalid, g.Name, j, *m.Ref)
			}
		}
	}
	if err := validateGroupCycles(r.Groups); err != nil {
		return err
	}
	matches := 0
	lastMatch := -1
	for i, rule := range r.Rules {
		if rule.IsMatch() {
			matches++
			lastMatch = i
		}
	}
	if matches > 1 {
		return fmt.Errorf("%w: routing has %d MATCH rules, exactly one is allowed", ErrInvalid, matches)
	}
	if matches == 1 && lastMatch != len(r.Rules)-1 {
		return fmt.Errorf("%w: MATCH rule must be the last rule (found at index %d of %d)", ErrInvalid, lastMatch, len(r.Rules))
	}
	return nil
}

// isBuiltinProxy reports whether ref names a mihomo built-in proxy that is
// always available to groups.
func isBuiltinProxy(ref string) bool {
	switch strings.TrimSpace(ref) {
	case "DIRECT", "REJECT", "PASS":
		return true
	}
	return false
}

// validateGroupCycles rejects cyclic group references: group expansion must be
// a DAG so every group can be fully resolved.
func validateGroupCycles(groups []Group) error {
	byName := make(map[string]Group, len(groups))
	for _, g := range groups {
		byName[g.Name] = g
	}
	const (
		unvisited = 0
		visiting  = 1
		done      = 2
	)
	state := make(map[string]int, len(groups))
	var visit func(name string) error
	visit = func(name string) error {
		switch state[name] {
		case visiting:
			return fmt.Errorf("%w: group dependency cycle detected at %q", ErrInvalid, name)
		case done:
			return nil
		}
		state[name] = visiting
		for _, m := range byName[name].Members {
			if m.Ref == nil {
				continue
			}
			target := strings.TrimSpace(*m.Ref)
			if _, ok := byName[target]; !ok {
				continue
			}
			if err := visit(target); err != nil {
				return err
			}
		}
		state[name] = done
		return nil
	}
	for _, g := range groups {
		if err := visit(g.Name); err != nil {
			return err
		}
	}
	return nil
}
