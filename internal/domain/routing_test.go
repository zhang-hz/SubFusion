package domain

import (
	"errors"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func mustRouting(t *testing.T, groups []Group, rulesets []Ruleset, rules []Rule) Routing {
	t.Helper()
	r := NewRouting()
	r.Groups = groups
	r.Rulesets = rulesets
	r.Rules = rules
	return r
}

func strPtr(s string) *string { return &s }
func boolPtr(b bool) *bool    { return &b }

func TestNewRoutingDefaultsAndYAMLSeeding(t *testing.T) {
	r := NewRouting()
	if r.Version != 1 {
		t.Fatalf("version = %d, want 1", r.Version)
	}
	if !r.CompileOptions.EnableRules || !r.CompileOptions.OverwriteBaseRules {
		t.Fatalf("compile defaults = %+v, want both enabled", r.CompileOptions)
	}

	// Strict parsers seed NewRouting before decoding so omitted options keep
	// their documented defaults.
	decoded := NewRouting()
	if err := yaml.Unmarshal([]byte("version: 1\nrules:\n  - \"MATCH,DIRECT\"\n"), &decoded); err != nil {
		t.Fatalf("unmarshal routing: %v", err)
	}
	if !decoded.CompileOptions.EnableRules || !decoded.CompileOptions.OverwriteBaseRules {
		t.Fatalf("seeded compile defaults lost after decode: %+v", decoded.CompileOptions)
	}
	if err := decoded.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
}

func TestRoutingValidateMATCHPlacement(t *testing.T) {
	tests := []struct {
		name    string
		rules   []Rule
		wantErr string
	}{
		{
			name:  "match last",
			rules: []Rule{"DOMAIN-SUFFIX,example.com,DIRECT", "MATCH,DIRECT"},
		},
		{
			name:    "match not last",
			rules:   []Rule{"MATCH,DIRECT", "DOMAIN-SUFFIX,example.com,DIRECT"},
			wantErr: "must be the last rule",
		},
		{
			name:    "duplicate match",
			rules:   []Rule{"MATCH,DIRECT", "MATCH,DIRECT"},
			wantErr: "exactly one is allowed",
		},
		{
			name:  "no match is allowed at model level",
			rules: []Rule{"DOMAIN-SUFFIX,example.com,DIRECT"},
		},
		{
			name:  "match alone",
			rules: []Rule{"MATCH,DIRECT"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := mustRouting(t, nil, nil, tt.rules).Validate()
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("Validate: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("Validate() = %v, want containing %q", err, tt.wantErr)
			}
		})
	}
}

func TestRoutingValidateGroupsAndRulesets(t *testing.T) {
	selectGroup := func(name string, members ...Member) Group {
		return Group{Name: name, Type: GroupTypeSelect, Members: members}
	}
	ref := func(name string) Member { return Member{Ref: strPtr(name)} }

	t.Run("valid graph", func(t *testing.T) {
		r := mustRouting(t,
			[]Group{
				selectGroup("auto", Member{All: boolPtr(true)}),
				{Name: "hk", Type: GroupTypeURLTest, URL: "https://example.com/204", Members: []Member{ref("auto")}},
			},
			[]Ruleset{{Group: "auto", URL: "https://example.com/direct.list"}},
			[]Rule{"MATCH,auto"},
		)
		if err := r.Validate(); err != nil {
			t.Fatalf("Validate: %v", err)
		}
	})

	t.Run("duplicate group name", func(t *testing.T) {
		r := mustRouting(t, []Group{
			selectGroup("dup", Member{All: boolPtr(true)}),
			selectGroup("dup", Member{All: boolPtr(true)}),
		}, nil, nil)
		if err := r.Validate(); err == nil || !strings.Contains(err.Error(), "duplicate group name") {
			t.Fatalf("Validate() = %v, want duplicate group error", err)
		}
	})

	t.Run("unknown group reference", func(t *testing.T) {
		r := mustRouting(t, []Group{selectGroup("a", ref("missing"))}, nil, nil)
		if err := r.Validate(); err == nil || !strings.Contains(err.Error(), "unknown group") {
			t.Fatalf("Validate() = %v, want unknown group error", err)
		}
	})

	t.Run("builtin proxy reference allowed", func(t *testing.T) {
		r := mustRouting(t, []Group{selectGroup("a", ref("DIRECT"), ref("REJECT"), ref("PASS"))}, nil, nil)
		if err := r.Validate(); err != nil {
			t.Fatalf("Validate: %v", err)
		}
	})

	t.Run("group cycle", func(t *testing.T) {
		r := mustRouting(t, []Group{
			selectGroup("a", ref("b")),
			selectGroup("b", ref("a")),
		}, nil, nil)
		if err := r.Validate(); err == nil || !strings.Contains(err.Error(), "cycle") {
			t.Fatalf("Validate() = %v, want cycle error", err)
		}
	})

	t.Run("ruleset unknown target", func(t *testing.T) {
		r := mustRouting(t, []Group{selectGroup("a", Member{All: boolPtr(true)})},
			[]Ruleset{{Group: "missing", URL: "https://example.com/x.list"}}, nil)
		if err := r.Validate(); err == nil || !strings.Contains(err.Error(), "unknown group") {
			t.Fatalf("Validate() = %v, want unknown ruleset target", err)
		}
	})

	t.Run("ruleset must have exactly one source", func(t *testing.T) {
		r := mustRouting(t, []Group{selectGroup("a", Member{All: boolPtr(true)})},
			[]Ruleset{{Group: "a", URL: "https://example.com/x.list", Geosite: "openai"}}, nil)
		if err := r.Validate(); err == nil || !strings.Contains(err.Error(), "exactly one") {
			t.Fatalf("Validate() = %v, want exactly-one-source error", err)
		}
	})

	t.Run("unsupported version", func(t *testing.T) {
		r := NewRouting()
		r.Version = 2
		if err := r.Validate(); !errors.Is(err, ErrInvalid) {
			t.Fatalf("Validate() = %v, want ErrInvalid", err)
		}
	})
}

func TestGroupValidate(t *testing.T) {
	tests := []struct {
		name    string
		group   Group
		wantErr string
	}{
		{
			name:  "select with all",
			group: Group{Name: "a", Type: GroupTypeSelect, Members: []Member{{All: boolPtr(true)}}},
		},
		{
			name:    "select with url",
			group:   Group{Name: "a", Type: GroupTypeSelect, Members: []Member{{All: boolPtr(true)}}, URL: "https://example.com/204"},
			wantErr: "must not set",
		},
		{
			name:    "url-test without url",
			group:   Group{Name: "a", Type: GroupTypeURLTest, Members: []Member{{All: boolPtr(true)}}},
			wantErr: "requires url",
		},
		{
			name:    "unknown type",
			group:   Group{Name: "a", Type: "smart", Members: []Member{{All: boolPtr(true)}}},
			wantErr: "unsupported type",
		},
		{
			name:    "no members",
			group:   Group{Name: "a", Type: GroupTypeSelect},
			wantErr: "no members",
		},
		{
			name:    "negative tolerance",
			group:   Group{Name: "a", Type: GroupTypeURLTest, URL: "https://example.com/204", Members: []Member{{All: boolPtr(true)}}, Tolerance: -1},
			wantErr: "negative",
		},
		{
			name: "load-balance strategy",
			group: Group{Name: "a", Type: GroupTypeLoadBalance, URL: "https://example.com/204",
				Members: []Member{{All: boolPtr(true)}}, Strategy: "consistent-hashing", HashKey: "host"},
		},
		{
			name: "load-balance unsupported strategy",
			group: Group{Name: "a", Type: GroupTypeLoadBalance, URL: "https://example.com/204",
				Members: []Member{{All: boolPtr(true)}}, Strategy: "random"},
			wantErr: "unsupported strategy",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.group.Validate()
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("Validate: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("Validate() = %v, want containing %q", err, tt.wantErr)
			}
		})
	}
}

func TestMemberExactlyOneKey(t *testing.T) {
	var member Member
	if _, ok := member.Kind(); ok {
		t.Fatalf("zero member reported a kind")
	}
	if err := member.Validate(); err == nil {
		t.Fatalf("zero member validated")
	}

	member = Member{All: boolPtr(true), Match: strPtr("HK")}
	if _, ok := member.Kind(); ok {
		t.Fatalf("multi-key member reported a kind")
	}
	if err := member.Validate(); err == nil {
		t.Fatalf("multi-key member validated")
	}

	member = Member{Match: strPtr("(港|HK)")}
	kind, ok := member.Kind()
	if !ok || kind != MemberMatch || member.Value() != "(港|HK)" {
		t.Fatalf("Kind/Value = %q/%q/%v", kind, member.Value(), ok)
	}
	if err := member.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}

	if kind, _ := (Member{All: boolPtr(false)}).Kind(); kind != MemberAll {
		t.Fatalf("all=false kind = %q", kind)
	}
}

func TestRuleTypeAndMatch(t *testing.T) {
	if got := Rule("DOMAIN-SUFFIX,example.com,G").Type(); got != "DOMAIN-SUFFIX" {
		t.Fatalf("Type = %q", got)
	}
	if !Rule("MATCH,G").IsMatch() {
		t.Fatalf("MATCH not detected")
	}
	if !Rule("match , G").IsMatch() {
		t.Fatalf("lowercase MATCH not detected")
	}
	if Rule("DOMAIN,example.com,G").IsMatch() {
		t.Fatalf("DOMAIN misdetected as MATCH")
	}
}
