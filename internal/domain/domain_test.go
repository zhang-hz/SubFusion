package domain

import (
	"errors"
	"reflect"
	"testing"
)

func TestValidID(t *testing.T) {
	valid := []string{"a", "vpn1", "acl4ssr", "a-1", "0123456789abcdef"}
	for _, id := range valid {
		if !ValidID(id) {
			t.Errorf("ValidID(%q) = false, want true", id)
		}
	}
	invalid := []string{"", "A", "-a", "a_b", "a b", "a.b", "a/b", "012345678901234567890123456789012"}
	for _, id := range invalid {
		if ValidID(id) {
			t.Errorf("ValidID(%q) = true, want false", id)
		}
	}
}

func TestHashes(t *testing.T) {
	if got, want := HashContent([]byte("abc")), "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"; got != want {
		t.Fatalf("HashContent = %q, want %q", got, want)
	}
	first := RulesetID("https://example.com/a.list")
	second := RulesetID(" https://example.com/a.list ")
	if first != second {
		t.Fatalf("RulesetID not stable across whitespace: %q vs %q", first, second)
	}
	if len(first) != len("sha256:")+64 || first[:len("sha256:")] != "sha256:" {
		t.Fatalf("RulesetID = %q, want sha256: prefix + 64 hex chars", first)
	}
	if RulesetID("https://example.com/b.list") == first {
		t.Fatalf("RulesetID ignores the URL")
	}
}

func TestDiagnosticsHasErrors(t *testing.T) {
	if (Diagnostics{}).HasErrors() {
		t.Fatalf("empty diagnostics reported errors")
	}
	warnings := Diagnostics{{Severity: SeverityWarning, Code: "SRC_X", Message: "warn"}}
	if warnings.HasErrors() {
		t.Fatalf("warning-only diagnostics reported errors")
	}
	mixed := append(warnings, Diagnostic{Severity: SeverityError, Code: "SRC_Y", Message: "fail"})
	if !mixed.HasErrors() {
		t.Fatalf("mixed diagnostics did not report errors")
	}
}

func TestSettingsDefaultsAndValidate(t *testing.T) {
	s := DefaultSettings()
	if err := s.Validate(); err != nil {
		t.Fatalf("default settings invalid: %v", err)
	}
	if s.DefaultUserAgent != "clash-verge/v2.6.0" || s.FetchConcurrency != 4 || s.SessionTTLSeconds != 86400 {
		t.Fatalf("unexpected defaults: %+v", s)
	}

	bad := []struct {
		name   string
		mutate func(*Settings)
	}{
		{"base url scheme", func(s *Settings) { s.PublicBaseURL = "ftp://example.com" }},
		{"base url host", func(s *Settings) { s.PublicBaseURL = "https://" }},
		{"fetch timeout", func(s *Settings) { s.FetchTimeoutMS = 0 }},
		{"body limit", func(s *Settings) { s.FetchMaxBodyBytes = 0 }},
		{"concurrency low", func(s *Settings) { s.FetchConcurrency = 0 }},
		{"concurrency high", func(s *Settings) { s.FetchConcurrency = 17 }},
		{"mihomo timeout", func(s *Settings) { s.MihomoTimeoutMS = -1 }},
		{"session ttl", func(s *Settings) { s.SessionTTLSeconds = 0 }},
	}
	for _, tt := range bad {
		t.Run(tt.name, func(t *testing.T) {
			s := DefaultSettings()
			tt.mutate(&s)
			if err := s.Validate(); !errors.Is(err, ErrInvalid) {
				t.Fatalf("Validate() = %v, want ErrInvalid", err)
			}
		})
	}

	withURL := DefaultSettings()
	withURL.PublicBaseURL = "https://sub.example.com"
	if err := withURL.Validate(); err != nil {
		t.Fatalf("valid public_base_url rejected: %v", err)
	}
}

func TestProfileValidate(t *testing.T) {
	p := Profile{
		ID:              "router",
		Name:            "路由器",
		SourceIDs:       []string{"vpn1", "vpn2"},
		RoutingID:       "acl4ssr",
		OutputMode:      OutputModeInline,
		ProviderOptions: DefaultProviderOptions(),
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("valid profile rejected: %v", err)
	}

	cases := []struct {
		name   string
		mutate func(*Profile)
	}{
		{"missing id", func(p *Profile) { p.ID = "" }},
		{"bad id", func(p *Profile) { p.ID = "Router" }},
		{"missing name", func(p *Profile) { p.Name = "" }},
		{"no sources", func(p *Profile) { p.SourceIDs = nil }},
		{"duplicate sources", func(p *Profile) { p.SourceIDs = []string{"vpn1", "vpn1"} }},
		{"bad source id", func(p *Profile) { p.SourceIDs = []string{"VPN1"} }},
		{"bad routing id", func(p *Profile) { p.RoutingID = "" }},
		{"bad output mode", func(p *Profile) { p.OutputMode = "both" }},
		{"negative interval", func(p *Profile) { p.ProviderOptions.Interval = -1 }},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			p := p
			tt.mutate(&p)
			if err := p.Validate(); !errors.Is(err, ErrInvalid) {
				t.Fatalf("Validate() = %v, want ErrInvalid", err)
			}
		})
	}
}

func TestSourceKind(t *testing.T) {
	cases := []struct {
		name string
		src  Source
		want SourceKind
	}{
		{"url", Source{URL: "https://example.test/sub"}, SourceKindURL},
		{"content", Source{Content: "proxies: []\n"}, SourceKindContent},
		{"trimmed url wins", Source{URL: " https://example.test/sub "}, SourceKindURL},
		{"empty definition behaves as content", Source{}, SourceKindContent},
	}
	for _, tc := range cases {
		if got := tc.src.Kind(); got != tc.want {
			t.Errorf("%s: Kind() = %q, want %q", tc.name, got, tc.want)
		}
	}
	for _, kind := range []SourceKind{SourceKindURL, SourceKindContent} {
		if !kind.Valid() {
			t.Errorf("Valid(%q) = false", kind)
		}
	}
	if SourceKind("inline").Valid() {
		t.Fatalf("unknown source kind reported valid")
	}
}

// TestSettingsGitHubMirrorTargets pins the target scope contract: nil means the
// built-in defaults (old stored settings), an explicit empty list stays empty
// (mirror nothing), and a present list is canonicalized or rejected.
func TestSettingsGitHubMirrorTargets(t *testing.T) {
	defaults := []string{
		"raw.githubusercontent.com",
		"gist.githubusercontent.com",
		"objects.githubusercontent.com",
		"codeload.github.com",
		"media.githubusercontent.com",
		"github.com",
	}
	settings := DefaultSettings()
	if !reflect.DeepEqual(settings.GitHubMirrorTargets, defaults) {
		t.Fatalf("default targets = %v, want %v", settings.GitHubMirrorTargets, defaults)
	}

	// nil is normalized to the built-in defaults, never to "mirror nothing".
	nilTargets := DefaultSettings()
	nilTargets.GitHubMirrorTargets = nil
	if err := nilTargets.Normalize(); err != nil {
		t.Fatalf("Normalize(nil targets): %v", err)
	}
	if !reflect.DeepEqual(nilTargets.GitHubMirrorTargets, defaults) {
		t.Fatalf("nil targets normalized to %v, want defaults", nilTargets.GitHubMirrorTargets)
	}

	// An explicit empty list means no host is rewritten and survives Normalize.
	empty := DefaultSettings()
	empty.GitHubMirrorTargets = []string{}
	if err := empty.Normalize(); err != nil {
		t.Fatalf("Normalize(empty targets): %v", err)
	}
	if empty.GitHubMirrorTargets == nil || len(empty.GitHubMirrorTargets) != 0 {
		t.Fatalf("empty targets normalized to %v, want an explicit empty list", empty.GitHubMirrorTargets)
	}

	// Hosts are trimmed, lowercased, deduplicated and keep their order.
	custom := DefaultSettings()
	custom.GitHubMirrorTargets = []string{" Files.GH.Example ", "raw.githubusercontent.com", "files.gh.example"}
	if err := custom.Normalize(); err != nil {
		t.Fatalf("Normalize(custom targets): %v", err)
	}
	want := []string{"files.gh.example", "raw.githubusercontent.com"}
	if !reflect.DeepEqual(custom.GitHubMirrorTargets, want) {
		t.Fatalf("custom targets = %v, want %v", custom.GitHubMirrorTargets, want)
	}
	if err := custom.Validate(); err != nil {
		t.Fatalf("Validate(custom targets): %v", err)
	}

	// Invalid hosts are blocking settings errors.
	bad := []string{"https://github.com", "github.com:443", "github.com/o/r", "*.github.com", "github .com"}
	for _, raw := range bad {
		settings := DefaultSettings()
		settings.GitHubMirrorTargets = []string{raw}
		if err := settings.Normalize(); !errors.Is(err, ErrInvalid) {
			t.Fatalf("Normalize(%q) = %v, want ErrInvalid", raw, err)
		}
		if err := settings.Validate(); !errors.Is(err, ErrInvalid) {
			t.Fatalf("Validate(%q) = %v, want ErrInvalid", raw, err)
		}
	}
}
