package nodes

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"subfusion/internal/domain"
	"subfusion/internal/source"
)

// testNode builds a minimal raw node mapping.
func testNode(name, server string) map[string]any {
	return map[string]any{
		"name":     name,
		"type":     "ss",
		"server":   server,
		"port":     443,
		"cipher":   "aes-128-gcm",
		"password": "secret",
	}
}

func testSnapshot(sourceID string, raws ...map[string]any) domain.SourceSnapshot {
	nodes := make([]domain.Node, 0, len(raws))
	for _, raw := range raws {
		nodes = append(nodes, domain.Node{Raw: raw, SourceID: sourceID, Domains: nodeDomains(raw)})
	}
	return domain.SourceSnapshot{SourceID: sourceID, Nodes: nodes}
}

func applyPipeline(t *testing.T, in NodeInput) (domain.NodePool, domain.Diagnostics, error) {
	t.Helper()
	pool, diags, err := Pipeline{}.Apply(context.Background(), in)
	return pool, diags, err
}

func compilePattern(t *testing.T, pattern string) *regexp.Regexp {
	t.Helper()
	re, err := regexp.Compile(pattern)
	if err != nil {
		t.Fatalf("compile %q: %v", pattern, err)
	}
	return re
}

func finalNames(pool domain.NodePool) []string {
	names := make([]string, 0, len(pool.Nodes))
	for _, node := range pool.Nodes {
		names = append(names, node.FinalName)
	}
	return names
}

func TestPipelineFixedOrder(t *testing.T) {
	sourceA := testSnapshot("vpn1",
		testNode("🇭🇰 香港 01", "a1.example.test"),
		testNode("剩余流量：100GB", "a2.example.test"),
		testNode("🇭🇰 香港 02 [0.5X]", "a3.example.test"),
		testNode("日本 01", "a4.example.test"),
	)
	sourceB := testSnapshot("vpn2",
		testNode("🇭🇰 香港 01", "b1.example.test"),
		testNode("官网 | b2.example.test", "b2.example.test"),
	)
	in := NodeInput{
		Sources:  []domain.SourceSnapshot{sourceA, sourceB},
		Prefixes: map[string]string{"vpn1": "[VPN1] ", "vpn2": "[VPN2] "},
		NodeOps: domain.NodeOps{
			Rename: []domain.RenameRule{{Match: ` \[0\.5X\]`, Replace: ""}},
			Emoji: domain.EmojiOptions{
				Add:       true,
				RemoveOld: true,
				Rules: []domain.EmojiRule{
					{Match: "香港|HK", Emoji: "🇭🇰"},
					{Match: "日本", Emoji: "🇯🇵"},
				},
			},
		},
	}
	pool, diags, err := applyPipeline(t, in)
	if err != nil {
		t.Fatalf("Apply: %v (diags %+v)", err, diags)
	}
	want := []string{
		"[VPN1] 🇭🇰 香港 01",
		"[VPN1] 🇭🇰 香港 02",
		"[VPN1] 🇯🇵 日本 01",
		"[VPN2] 🇭🇰 香港 01",
	}
	if got := finalNames(pool); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("names = %v, want %v", got, want)
	}
	if pool.Nodes[0].SourceIndex != 0 || pool.Nodes[3].SourceIndex != 1 {
		t.Errorf("source indexes = %d, %d", pool.Nodes[0].SourceIndex, pool.Nodes[3].SourceIndex)
	}
	if pool.Nodes[0].Fingerprint == "" {
		t.Error("fingerprint not set")
	}
	for _, node := range pool.Nodes {
		if rawName, _ := node.Raw["name"].(string); rawName != node.FinalName {
			t.Errorf("raw name %q != final name %q", rawName, node.FinalName)
		}
	}
	if len(pool.Nodes[0].Domains) != 1 || pool.Nodes[0].Domains[0] != "a1.example.test" {
		t.Errorf("domains = %v", pool.Nodes[0].Domains)
	}
	if len(diags) != 0 {
		t.Errorf("diags = %+v", diags)
	}
}

func TestPipelineFilters(t *testing.T) {
	snapshot := testSnapshot("s",
		testNode("香港 01", "a.example.test"),
		testNode("香港 02", "b.example.test"),
		testNode("日本 01", "c.example.test"),
	)
	pool, _, err := applyPipeline(t, NodeInput{
		Sources: []domain.SourceSnapshot{snapshot},
		SourceOptions: map[string]SourceOptions{
			"s": {Include: "香港", Exclude: "02"},
		},
		NodeOps: domain.NodeOps{Include: []string{"香港"}, Exclude: []string{"01"}},
	})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if got := len(pool.Nodes); got != 0 {
		t.Errorf("nodes = %d (%v), want 0: per-source keeps 香港01, global exclude drops 01", got, finalNames(pool))
	}

	// Empty include/exclude means no restriction.
	pool, _, err = applyPipeline(t, NodeInput{Sources: []domain.SourceSnapshot{snapshot}})
	if err != nil {
		t.Fatalf("Apply without filters: %v", err)
	}
	if got := len(pool.Nodes); got != 3 {
		t.Errorf("nodes = %d, want 3", got)
	}
}

func TestPipelinePseudoFilter(t *testing.T) {
	snapshot := testSnapshot("s",
		testNode("剩余流量：10GB", "a.example.test"),
		testNode("官网公告", "b.example.test"),
		testNode("免费节点", "c.example.test"),
		testNode("香港 01", "d.example.test"),
	)
	extra := []*regexp.Regexp{compilePattern(t, "免费")}
	pool, _, err := applyPipeline(t, NodeInput{
		Sources: []domain.SourceSnapshot{snapshot},
		Pseudo:  extra,
	})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if got := finalNames(pool); len(got) != 1 || got[0] != "香港 01" {
		t.Errorf("names = %v", got)
	}

	// disable_pseudo_filter disables the built-in patterns only; explicit
	// source pseudo_filter patterns still apply.
	pool, _, err = applyPipeline(t, NodeInput{
		Sources: []domain.SourceSnapshot{snapshot},
		SourceOptions: map[string]SourceOptions{
			"s": {DisablePseudoFilter: true, PseudoFilter: []string{"免费"}},
		},
	})
	if err != nil {
		t.Fatalf("Apply with disabled builtin: %v", err)
	}
	want := []string{"剩余流量：10GB", "官网公告", "香港 01"}
	if got := finalNames(pool); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("names = %v, want %v", got, want)
	}
}

func TestPipelineDuplicateNames(t *testing.T) {
	sourceA := testSnapshot("a", testNode("节点", "a.example.test"))
	sourceB := testSnapshot("b", testNode("节点", "b.example.test"))
	pool, _, err := applyPipeline(t, NodeInput{
		Sources:  []domain.SourceSnapshot{sourceA, sourceB},
		Prefixes: map[string]string{"a": "P ", "b": "P "},
	})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	want := []string{"P 节点", "P 节点 #2"}
	if got := finalNames(pool); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("names = %v, want %v", got, want)
	}
}

func TestPipelineFingerprintDedupe(t *testing.T) {
	duplicateA := testNode("节点 A", "same.example.test")
	duplicateB := testNode("节点 B", "same.example.test")
	snapshotA := testSnapshot("a", duplicateA)
	snapshotB := testSnapshot("b", duplicateB)
	pool, _, err := applyPipeline(t, NodeInput{
		Sources:  []domain.SourceSnapshot{snapshotA, snapshotB},
		Prefixes: map[string]string{"a": "[A] ", "b": "[B] "},
	})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if got := len(pool.Nodes); got != 1 {
		t.Fatalf("nodes = %d, want 1 after fingerprint dedupe (%v)", got, finalNames(pool))
	}
	if pool.Nodes[0].FinalName != "[A] 节点 A" {
		t.Errorf("kept node = %q, want first occurrence", pool.Nodes[0].FinalName)
	}
}

func TestPipelineReferenceRewrite(t *testing.T) {
	exit := testNode("落地", "exit.example.test")
	chain := testNode("入口", "chain.example.test")
	chain["dialer-proxy"] = "落地"
	base := domain.Node{Raw: testNode("Base 静态", "base.example.test")}
	in := NodeInput{
		Sources:    []domain.SourceSnapshot{testSnapshot("a", exit, chain)},
		Prefixes:   map[string]string{"a": "[A] "},
		BaseNodes:  []domain.Node{base},
		GroupNames: []string{"🚀 节点选择"},
	}
	pool, diags, err := applyPipeline(t, in)
	if err != nil {
		t.Fatalf("Apply: %v (diags %+v)", err, diags)
	}
	if got := pool.Nodes[1].Raw["dialer-proxy"]; got != "[A] 落地" {
		t.Errorf("dialer-proxy = %v, want rewritten final name", got)
	}
	refs := pool.Nodes[1].References
	if len(refs) != 1 || refs[0].Field != "dialer-proxy" || refs[0].Target != "[A] 落地" {
		t.Errorf("references = %+v", refs)
	}

	// A base node may reference a source node by its stale name.
	baseNode := domain.Node{Raw: map[string]any{
		"name": "Base 静态", "type": "ss", "server": "base.example.test", "port": 443,
		"cipher": "aes-128-gcm", "password": "p", "dialer-proxy": "入口",
	}}
	pool, _, err = applyPipeline(t, NodeInput{
		Sources:    []domain.SourceSnapshot{testSnapshot("a", exit, chain)},
		Prefixes:   map[string]string{"a": "[A] "},
		BaseNodes:  []domain.Node{baseNode},
		GroupNames: []string{"🚀 节点选择"},
	})
	if err != nil {
		t.Fatalf("Apply with base reference: %v", err)
	}
	if got := pool.BaseNodes[0].Raw["dialer-proxy"]; got != "[A] 入口" {
		t.Errorf("base dialer-proxy = %v", got)
	}

	// References may target routing group names, which are supplied by the
	// caller because routing groups are not nodes.
	groupNode := testNode("组引用", "g.example.test")
	groupNode["dialer-proxy"] = "🚀 节点选择"
	pool, _, err = applyPipeline(t, NodeInput{
		Sources:    []domain.SourceSnapshot{testSnapshot("a", groupNode)},
		GroupNames: []string{"🚀 节点选择"},
	})
	if err != nil {
		t.Fatalf("Apply with group reference: %v", err)
	}
	if got := pool.Nodes[0].Raw["dialer-proxy"]; got != "🚀 节点选择" {
		t.Errorf("group dialer-proxy = %v", got)
	}
}

func TestPipelineMissingReferenceFails(t *testing.T) {
	chain := testNode("入口", "chain.example.test")
	chain["dialer-proxy"] = "不存在"
	pool, diags, err := applyPipeline(t, NodeInput{
		Sources: []domain.SourceSnapshot{testSnapshot("a", chain)},
	})
	if err == nil {
		t.Fatalf("Apply succeeded with pool %v, want reference error", finalNames(pool))
	}
	if !errors.Is(err, ErrReferencesMissing) {
		t.Errorf("error = %v, want ErrReferencesMissing", err)
	}
	if len(pool.Nodes) != 0 || len(pool.BaseNodes) != 0 {
		t.Errorf("partial pool returned: %+v", pool)
	}
	if len(diags) != 1 || diags[0].Code != CodeRefProxy || diags[0].Severity != domain.SeverityError {
		t.Fatalf("diags = %+v", diags)
	}
	missing, _ := diags[0].Location["missing"].([]string)
	if len(missing) != 1 || !strings.Contains(missing[0], "不存在") {
		t.Errorf("missing list = %v", missing)
	}
}

func TestPipelineAmbiguousReferenceFails(t *testing.T) {
	sourceA := testSnapshot("a", testNode("同名", "a.example.test"))
	sourceB := testSnapshot("b", testNode("同名", "b.example.test"))
	chain := testNode("入口", "chain.example.test")
	chain["dialer-proxy"] = "同名"
	pool, diags, err := applyPipeline(t, NodeInput{
		Sources:  []domain.SourceSnapshot{sourceA, sourceB, testSnapshot("c", chain)},
		Prefixes: map[string]string{"a": "[A] ", "b": "[B] ", "c": "[C] "},
	})
	if err == nil {
		t.Fatalf("Apply succeeded with pool %v, want ambiguity error", finalNames(pool))
	}
	if len(diags) != 1 || diags[0].Code != CodeRefProxy {
		t.Fatalf("diags = %+v", diags)
	}
}

func TestPipelineBaseNodes(t *testing.T) {
	baseOne := domain.Node{Raw: testNode("Base 1", "b1.example.test")}
	baseTwo := domain.Node{Raw: testNode("Base 2", "b2.example.test")}
	pool, _, err := applyPipeline(t, NodeInput{
		Sources:   []domain.SourceSnapshot{testSnapshot("a", testNode("机场节点", "ap.example.test"))},
		Prefixes:  map[string]string{"a": "[A] "},
		BaseNodes: []domain.Node{baseOne, baseTwo},
	})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if len(pool.BaseNodes) != 2 {
		t.Fatalf("base nodes = %d", len(pool.BaseNodes))
	}
	if pool.BaseNodes[0].FinalName != "Base 1" || pool.BaseNodes[0].SourceIndex != -1 {
		t.Errorf("base node = %+v", pool.BaseNodes[0])
	}
	if pool.BaseNodes[0].SourceID != "" {
		t.Errorf("base node SourceID = %q", pool.BaseNodes[0].SourceID)
	}

	// A base static node colliding with a source node name is a failure: the
	// merged proxies list must keep names unique.
	_, diags, err := applyPipeline(t, NodeInput{
		Sources:   []domain.SourceSnapshot{testSnapshot("a", testNode("Base 1", "ap.example.test"))},
		BaseNodes: []domain.Node{baseOne},
	})
	if err == nil {
		t.Fatalf("Apply succeeded, want base/source name conflict")
	}
	if len(diags) != 1 || diags[0].Code != CodeNodeName {
		t.Errorf("diags = %+v", diags)
	}
}

func TestPipelineInvalidPatterns(t *testing.T) {
	_, diags, err := applyPipeline(t, NodeInput{
		Sources: []domain.SourceSnapshot{testSnapshot("a", testNode("n", "a.example.test"))},
		NodeOps: domain.NodeOps{Include: []string{"("}},
	})
	if err == nil || !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("error = %v, want ErrInvalidConfig", err)
	}
	if len(diags) != 1 || diags[0].Code != CodeNodeFilter {
		t.Errorf("diags = %+v", diags)
	}
	if diags[0].Location["field"] != "node_ops.include[0]" {
		t.Errorf("field = %v", diags[0].Location["field"])
	}
}

func TestPipelineInvalidNames(t *testing.T) {
	raw := testNode("坏\x00名字", "a.example.test")
	_, diags, err := applyPipeline(t, NodeInput{Sources: []domain.SourceSnapshot{testSnapshot("a", raw)}})
	if err == nil || !errors.Is(err, ErrInvalidNode) {
		t.Fatalf("error = %v, want ErrInvalidNode", err)
	}
	if len(diags) != 1 || diags[0].Code != CodeNodeName {
		t.Errorf("diags = %+v", diags)
	}

	missing := map[string]any{"type": "ss", "server": "a.example.test", "port": 443}
	if _, _, err := applyPipeline(t, NodeInput{Sources: []domain.SourceSnapshot{testSnapshot("a", missing)}}); err == nil {
		t.Fatal("node without a name was accepted")
	}
}

func TestPipelineContextCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := (Pipeline{}).Apply(ctx, NodeInput{}); err == nil {
		t.Fatal("Apply with canceled context succeeded")
	}
}

func TestPipelineFixtureSources(t *testing.T) {
	parseFixture := func(name string) domain.SourceSnapshot {
		path := filepath.Join("..", "..", "testdata", "fixtures", name)
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read fixture %s: %v", path, err)
		}
		snapshot, err := source.NewParser().ParseFor(context.Background(), domain.Source{ID: strings.TrimSuffix(name, ".yaml")}, content)
		if err != nil {
			t.Fatalf("parse fixture %s: %v", name, err)
		}
		return snapshot
	}
	vpn1 := parseFixture("vpn1.yaml")
	vpn2 := parseFixture("vpn2.yaml")
	pool, _, err := applyPipeline(t, NodeInput{
		Sources: []domain.SourceSnapshot{vpn1, vpn2},
		Prefixes: map[string]string{
			"vpn1": "[VPN1] ",
			"vpn2": "[VPN2] ",
		},
		NodeOps: domain.NodeOps{
			Rename: []domain.RenameRule{{Match: ` \[0\.[0-9]X\]`, Replace: ""}},
			Emoji: domain.EmojiOptions{
				Add:       true,
				RemoveOld: true,
				Rules: []domain.EmojiRule{
					{Match: "香港|HK", Emoji: "🇭🇰"},
					{Match: "日本|JP", Emoji: "🇯🇵"},
					{Match: "新加坡|SG", Emoji: "🇸🇬"},
					{Match: "美国|US", Emoji: "🇺🇸"},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("Apply fixtures: %v", err)
	}
	// VPN1: 3 real nodes + 1 pseudo dropped; VPN2: 3 real nodes.
	if got := len(pool.Nodes); got != 6 {
		t.Fatalf("nodes = %d (%v), want 6", got, finalNames(pool))
	}
	chain := pool.Nodes[2]
	if chain.FinalName != "[VPN1] 🇯🇵 日本 01" {
		t.Errorf("chain node = %q", chain.FinalName)
	}
	if got := chain.Raw["dialer-proxy"]; got != "[VPN1] 🇭🇰 香港 01" {
		t.Errorf("dialer-proxy = %v, want rewritten target", got)
	}
	for _, node := range pool.Nodes {
		if strings.Contains(node.FinalName, "[0.") {
			t.Errorf("ratio suffix not renamed: %q", node.FinalName)
		}
	}
}
