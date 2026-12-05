package legacyini

import (
	"strings"
	"testing"

	"subfusion/internal/domain"
)

// TestParseGroupHistoricalGroupReferenceTypo covers the narrow compatibility
// rule for the historical ACL4SSR typo ".[]NAME": the leading dot is dropped,
// the member becomes a group reference and the import reports INI015 instead of
// failing on an invalid regular expression.
func TestParseGroupHistoricalGroupReferenceTypo(t *testing.T) {
	origin := Origin{Ref: "https://cfg.example.test/ACL4SSR_Online_Full_DIY.ini", Kind: sourceURL, Line: 117}
	group, diagnostics := parseGroup("🐟 Default`select`[]♻️ Auto`.[]DIRECT`[]🇺🇸 美国节点", origin)
	if diagnostics.HasErrors() {
		t.Fatalf("parseGroup diagnostics:\n%s", formatDiagnostics(diagnostics))
	}
	if len(group.Members) != 3 {
		t.Fatalf("members = %+v, want three", group.Members)
	}
	// The normalized typo keeps its position and becomes a plain group reference.
	if kind, ok := group.Members[1].Kind(); !ok || kind != domain.MemberRef || group.Members[1].Value() != "DIRECT" {
		t.Fatalf("normalized member = %+v kind=%v ok=%v", group.Members[1], kind, ok)
	}
	compat := requireCode(t, diagnostics, CodeCompat)
	if compat.Severity != domain.SeverityWarning {
		t.Fatalf("INI015 severity = %s, want warning", compat.Severity)
	}
	if !strings.Contains(compat.Message, ".[]DIRECT") || !strings.Contains(compat.Message, "[]DIRECT") {
		t.Fatalf("INI015 message = %q, want original and normalized member", compat.Message)
	}
	if compat.Location["line"] != 117 || compat.Location["url"] != origin.Ref {
		t.Fatalf("INI015 location = %v", compat.Location)
	}
}

// TestImportHistoricalGroupReferenceTypo covers a full import of the upstream
// snippet: the group exists, the FINAL rule resolves to MATCH on that group and
// the import stays successful with only warnings.
func TestImportHistoricalGroupReferenceTypo(t *testing.T) {
	preview := importPreview(t, ImportRequest{
		Entry: "main.ini",
		Files: map[string][]byte{
			"main.ini": []byte("[custom]\n" +
				"custom_proxy_group=🐟 Default`select`.[]DIRECT\n" +
				"ruleset=🐟 Default,[]FINAL\n"),
		},
	})
	if preview.Diagnostics.HasErrors() {
		t.Fatalf("unexpected error diagnostics:\n%s", formatDiagnostics(preview.Diagnostics))
	}
	findGroup(t, preview.Routing, "🐟 Default")
	if len(preview.Routing.Rules) != 1 || string(preview.Routing.Rules[0]) != "MATCH,🐟 Default" {
		t.Fatalf("rules = %v", preview.Routing.Rules)
	}
	if !hasCode(preview.Diagnostics, CodeCompat) {
		t.Fatalf("missing INI015 warning:\n%s", formatDiagnostics(preview.Diagnostics))
	}
	if preview.Tree.Kind != nodeKindEntry {
		t.Fatalf("tree = %+v", preview.Tree)
	}
}

// TestImportHistoricalTypoStaysNarrow confirms only the exact ".[]" prefix is
// normalized: regular expressions keep their strict RE2 validation and other
// malformed members still fail.
func TestImportHistoricalTypoStaysNarrow(t *testing.T) {
	t.Run("dot regex is not normalized", func(t *testing.T) {
		preview := importPreview(t, ImportRequest{
			Entry: "main.ini",
			Files: map[string][]byte{
				"main.ini": []byte("[custom]\n" +
					"custom_proxy_group=A`select`.gh|hk\n" +
					"ruleset=A,[]FINAL\n"),
			},
		})
		if hasCode(preview.Diagnostics, CodeCompat) {
			t.Fatalf("dot regex was reported as a compatibility fix")
		}
		group := findGroup(t, preview.Routing, "A")
		if kind, _ := group.Members[0].Kind(); kind != domain.MemberMatch || group.Members[0].Value() != ".gh|hk" {
			t.Fatalf("member = %+v, want the regex unchanged", group.Members[0])
		}
	})

	t.Run("other invalid regex still fails", func(t *testing.T) {
		preview := importFailure(t, ImportRequest{
			Entry: "main.ini",
			Files: map[string][]byte{
				"main.ini": []byte("[custom]\ncustom_proxy_group=G`select`.[abc\n"),
			},
		})
		requireCode(t, preview.Diagnostics, CodeRegex)
	})

	t.Run("empty historical reference fails", func(t *testing.T) {
		preview := importFailure(t, ImportRequest{
			Entry: "main.ini",
			Files: map[string][]byte{
				"main.ini": []byte("[custom]\ncustom_proxy_group=G`select`.[]`[]DIRECT\n"),
			},
		})
		requireCode(t, preview.Diagnostics, CodeMember)
	})
}
