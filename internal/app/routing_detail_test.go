package app

import (
	"context"
	"errors"
	"testing"

	"subfusion/internal/domain"
)

// structuredRoutingModel is the native routing used by the structured detail
// test: select, url-test and load-balance groups with every optional parameter,
// URL/GEOSITE/GEOIP/inline rulesets and two rules.
const structuredRoutingModel = `version: 1
compile_options:
  enable_rules: true
  overwrite_base_rules: false
groups:
  - name: "🚀 SubProxy"
    type: select
    members:
      - {all: true}
      - {ref: DIRECT}
  - name: "🇺🇸 美国节点"
    type: url-test
    members:
      - {match: "(美国|US)"}
      - {source_group: "^AirportA$"}
    url: "https://cp.example.test/generate_204"
    interval: 300
    timeout: 5000
    tolerance: 50
  - name: "♻️ 自动选择"
    type: load-balance
    members:
      - {node_type: "anytls"}
    url: "https://cp.example.test/generate_204"
    strategy: consistent-hashing
    hash_key: "ip"
rulesets:
  - {group: "🚀 SubProxy", url: "https://raw.example.test/Siliconeer.list", format: auto, interval: 3600}
  - {group: "🇺🇸 美国节点", geosite: "us"}
  - {group: "🚀 SubProxy", geoip: "cn"}
  - {group: "🚀 SubProxy", inline: ["DOMAIN-SUFFIX,inline.example.test"]}
rules:
  - "DOMAIN-SUFFIX,siliconeer.tech,🚀 SubProxy"
  - "MATCH,🚀 SubProxy"
`

// TestRoutingDetailStructuredSummary pins the detail contract: the routing
// model YAML is accompanied by the parsed group/ruleset/rule summary and the
// compile options. The list endpoint keeps counts only.
func TestRoutingDetailStructuredSummary(t *testing.T) {
	env := newTestEnv(t)
	env.service.RoutingParser = NewRoutingParser()
	env.seedRouting(t, "rt", structuredRoutingModel)

	detail, err := env.service.Routing(context.Background(), "rt")
	if err != nil {
		t.Fatalf("Routing: %v", err)
	}
	if detail.ID != "rt" || detail.Model == "" {
		t.Fatalf("detail = %+v", detail)
	}
	if detail.Counts != (RoutingCounts{Groups: 3, Rulesets: 4, Rules: 2}) {
		t.Fatalf("counts = %+v", detail.Counts)
	}
	if len(detail.Groups) != 3 {
		t.Fatalf("groups = %+v", detail.Groups)
	}
	subProxy := detail.Groups[0]
	if subProxy.Name != "🚀 SubProxy" || subProxy.Type != domain.GroupTypeSelect {
		t.Fatalf("subProxy = %+v", subProxy)
	}
	wantMembers := []RoutingGroupMember{{Kind: "all", Value: "true"}, {Kind: "ref", Value: "DIRECT"}}
	if len(subProxy.Members) != len(wantMembers) {
		t.Fatalf("subProxy members = %+v", subProxy.Members)
	}
	for index, want := range wantMembers {
		if subProxy.Members[index] != want {
			t.Fatalf("subProxy member[%d] = %+v, want %+v", index, subProxy.Members[index], want)
		}
	}
	if subProxy.URL != "" || subProxy.Interval != 0 || subProxy.Strategy != "" {
		t.Fatalf("select group carries connection parameters: %+v", subProxy)
	}
	us := detail.Groups[1]
	if us.Name != "🇺🇸 美国节点" || us.Type != domain.GroupTypeURLTest ||
		us.URL != "https://cp.example.test/generate_204" ||
		us.Interval != 300 || us.Timeout != 5000 || us.Tolerance != 50 {
		t.Fatalf("us group = %+v", us)
	}
	if len(us.Members) != 2 || us.Members[0].Kind != "match" || us.Members[1].Kind != "source_group" {
		t.Fatalf("us members = %+v", us.Members)
	}
	balance := detail.Groups[2]
	if balance.Type != domain.GroupTypeLoadBalance || balance.Strategy != "consistent-hashing" || balance.HashKey != "ip" {
		t.Fatalf("load-balance group = %+v", balance)
	}

	if len(detail.Rulesets) != 4 {
		t.Fatalf("rulesets = %+v", detail.Rulesets)
	}
	urlRuleset := detail.Rulesets[0]
	if urlRuleset.Group != "🚀 SubProxy" || urlRuleset.Kind != "url" ||
		urlRuleset.URL != "https://raw.example.test/Siliconeer.list" ||
		urlRuleset.Format != domain.RulesetFormatAuto || urlRuleset.Interval != 3600 {
		t.Fatalf("url ruleset = %+v", urlRuleset)
	}
	if detail.Rulesets[1].Kind != "geosite" || detail.Rulesets[1].Geosite != "us" {
		t.Fatalf("geosite ruleset = %+v", detail.Rulesets[1])
	}
	if detail.Rulesets[2].Kind != "geoip" || detail.Rulesets[2].Geoip != "cn" {
		t.Fatalf("geoip ruleset = %+v", detail.Rulesets[2])
	}
	inline := detail.Rulesets[3]
	if inline.Kind != "inline" || len(inline.Inline) != 1 || inline.Inline[0] != "DOMAIN-SUFFIX,inline.example.test" {
		t.Fatalf("inline ruleset = %+v", inline)
	}

	if len(detail.Rules) != 2 || detail.Rules[0] != "DOMAIN-SUFFIX,siliconeer.tech,🚀 SubProxy" || detail.Rules[1] != "MATCH,🚀 SubProxy" {
		t.Fatalf("rules = %+v", detail.Rules)
	}
	if !detail.CompileOptions.EnableRules || detail.CompileOptions.OverwriteBaseRules {
		t.Fatalf("compile_options = %+v", detail.CompileOptions)
	}

	// The list representation stays counts-only; it must not fail on a parseable
	// model and must not carry the structured collections.
	summaries, err := env.service.Routings(context.Background())
	if err != nil {
		t.Fatalf("Routings: %v", err)
	}
	if len(summaries) != 1 || summaries[0].Counts != detail.Counts {
		t.Fatalf("summaries = %+v", summaries)
	}
}

// TestRoutingDetailInvalidModelReturnsDiagnostics pins the no-partial-summary
// rule: a stored model that no longer parses fails the detail read with the
// production parser diagnostics instead of returning counts/model only.
func TestRoutingDetailInvalidModelReturnsDiagnostics(t *testing.T) {
	env := newTestEnv(t)
	env.service.RoutingParser = NewRoutingParser()
	env.seedRouting(t, "rt-bad", "version: 2\n")

	_, err := env.service.Routing(context.Background(), "rt-bad")
	if err == nil {
		t.Fatal("invalid stored model returned no error")
	}
	var failure *Failure
	if !errors.As(err, &failure) {
		t.Fatalf("error = %T %v, want *Failure", err, err)
	}
	if failure.Kind != KindInvalid || failure.Code != "ROUTING_INVALID" {
		t.Fatalf("failure = %+v", failure)
	}
	if len(failure.Diagnostics) == 0 {
		t.Fatalf("failure carries no diagnostics: %+v", failure)
	}
	found := false
	for _, diag := range failure.Diagnostics {
		if diag.Code == "RTE_SCHEMA" && diag.Message != "" {
			found = true
		}
	}
	if !found {
		t.Fatalf("diagnostics = %+v, want a RTE_SCHEMA diagnostic", failure.Diagnostics)
	}

	// The list endpoint stays available for a broken stored model.
	summaries, err := env.service.Routings(context.Background())
	if err != nil {
		t.Fatalf("Routings with broken model: %v", err)
	}
	if len(summaries) != 1 || summaries[0].Counts != (RoutingCounts{}) {
		t.Fatalf("summaries = %+v", summaries)
	}
}
