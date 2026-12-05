package githubmirror

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseNormalizesPrefix(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"empty disables", "", ""},
		{"whitespace disables", "   ", ""},
		{"adds trailing slash", "https://ghproxy.example", "https://ghproxy.example/"},
		{"keeps trailing slash", "https://ghproxy.example/", "https://ghproxy.example/"},
		{"collapses repeated slashes", "https://ghproxy.example///", "https://ghproxy.example/"},
		{"keeps path", "https://ghproxy.example/github", "https://ghproxy.example/github/"},
		{"keeps path slash", "https://ghproxy.example/github/", "https://ghproxy.example/github/"},
		{"trims spaces", "  https://ghproxy.example/base  ", "https://ghproxy.example/base/"},
		{"keeps userinfo", "http://user:pass@mirror.example:8443/gh", "http://user:pass@mirror.example:8443/gh/"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Parse(tc.raw)
			if err != nil {
				t.Fatalf("Parse(%q): %v", tc.raw, err)
			}
			if got.String() != tc.want {
				t.Fatalf("Parse(%q) = %q, want %q", tc.raw, got, tc.want)
			}
			if got.Enabled() != (tc.want != "") {
				t.Fatalf("Enabled() = %v for %q", got.Enabled(), tc.want)
			}
		})
	}
}

func TestParseRejectsInvalidPrefix(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"relative", "ghproxy.example"},
		{"unsupported scheme", "ftp://ghproxy.example/"},
		{"missing host", "https:///ghproxy"},
		{"query", "https://ghproxy.example/?token=secret"},
		{"empty query", "https://ghproxy.example/?"},
		{"fragment", "https://ghproxy.example/#top"},
		{"empty fragment", "https://ghproxy.example/#"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Parse(tc.raw); err == nil {
				t.Fatalf("Parse(%q) accepted an invalid prefix", tc.raw)
			}
		})
	}
}

// TestParseErrorsDoNotLeakCredentials pins the log/diagnostic boundary: a
// prefix may carry userinfo, so validation errors must never echo it.
func TestParseErrorsDoNotLeakCredentials(t *testing.T) {
	_, err := Parse("https://mirror-user:super-secret@ghproxy.example/?token=abc")
	if err == nil {
		t.Fatalf("invalid prefix accepted")
	}
	if strings.Contains(err.Error(), "super-secret") || strings.Contains(err.Error(), "mirror-user") {
		t.Fatalf("error leaks mirror credentials: %q", err.Error())
	}
	if !strings.Contains(err.Error(), "query") {
		t.Fatalf("error = %q, want the violated constraint", err.Error())
	}
}

// TestDefaultTargets pins the built-in scope: the GitHub download hosts plus
// github.com in documented order. Callers may mutate the returned slice, so each
// call must return an independent copy.
func TestDefaultTargets(t *testing.T) {
	want := []string{
		"raw.githubusercontent.com",
		"gist.githubusercontent.com",
		"objects.githubusercontent.com",
		"codeload.github.com",
		"media.githubusercontent.com",
		"github.com",
	}
	got := DefaultTargets()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("DefaultTargets() = %v, want %v", got, want)
	}
	got[0] = "mutated.example"
	if again := DefaultTargets(); again[0] != "raw.githubusercontent.com" {
		t.Fatalf("DefaultTargets() shares mutable state: %v", again)
	}
}

func TestParseTargetsNormalizes(t *testing.T) {
	cases := []struct {
		name string
		raw  []string
		want []string
	}{
		{"nil is empty", nil, []string{}},
		{"empty is empty", []string{}, []string{}},
		{"lowercases and trims", []string{" RAW.githubusercontent.com ", "GitHub.com"}, []string{"raw.githubusercontent.com", "github.com"}},
		{"drops duplicates", []string{"github.com", "GitHub.com", "raw.githubusercontent.com", "github.com"}, []string{"github.com", "raw.githubusercontent.com"}},
		{"keeps custom hosts", []string{"files.gh.example"}, []string{"files.gh.example"}},
		{"keeps host with digits and hyphens", []string{"gh-1.example"}, []string{"gh-1.example"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseTargets(tc.raw)
			if err != nil {
				t.Fatalf("ParseTargets(%v): %v", tc.raw, err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("ParseTargets(%v) = %v, want %v", tc.raw, got, tc.want)
			}
			if got == nil {
				t.Fatalf("ParseTargets(%v) returned nil, want an empty non-nil list", tc.raw)
			}
		})
	}
}

func TestParseTargetsRejectsInvalidHosts(t *testing.T) {
	cases := []struct {
		name string
		raw  []string
	}{
		{"empty entry", []string{""}},
		{"blank entry", []string{"  "}},
		{"scheme", []string{"https://github.com"}},
		{"path", []string{"github.com/owner/repo"}},
		{"port", []string{"github.com:443"}},
		{"query", []string{"github.com?x=1"}},
		{"fragment", []string{"github.com#top"}},
		{"userinfo", []string{"user:pass@github.com"}},
		{"wildcard", []string{"*.github.com"}},
		{"leading space inside", []string{"github .com"}},
		{"underscore", []string{"raw_githubusercontent.com"}},
		{"leading hyphen label", []string{"-github.com"}},
		{"trailing dot", []string{"github.com."}},
		{"ipv6 literal", []string{"[::1]"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseTargets(tc.raw); err == nil {
				t.Fatalf("ParseTargets(%v) accepted an invalid host", tc.raw)
			}
		})
	}
}

// TestParseTargetsErrorsDoNotEchoValues keeps invalid input out of diagnostics;
// a rejected entry may itself look like a URL with credentials.
func TestParseTargetsErrorsDoNotEchoValues(t *testing.T) {
	_, err := ParseTargets([]string{"https://mirror-user:super-secret@github.com/"})
	if err == nil {
		t.Fatalf("invalid target accepted")
	}
	for _, secret := range []string{"super-secret", "mirror-user"} {
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("error leaks the rejected value: %q", err.Error())
		}
	}
	if !strings.Contains(err.Error(), "entry 1") {
		t.Fatalf("error = %q, want the failing entry index", err.Error())
	}
}

func TestMatchesTargets(t *testing.T) {
	targets := DefaultTargets()
	cases := []struct {
		url  string
		want bool
	}{
		{"https://raw.githubusercontent.com/o/r/main/sub.yaml", true},
		{"https://raw.githubusercontent.com/o/r/main/sub.yaml?token=1", true},
		{"https://RAW.GitHubusercontent.com/o/r/main/sub.yaml", true},
		{"https://gist.githubusercontent.com/user/id/raw/hash/file.ini", true},
		{"https://objects.githubusercontent.com/github-production-release-asset/x", true},
		{"https://codeload.github.com/o/r/tar.gz/refs/heads/main", true},
		{"https://media.githubusercontent.com/media/o/r/main/image.png", true},
		{"https://github.com/o/r/raw/main/sub.yaml", true},
		{"https://github.com/o/r/blob/main/dir/sub.yaml", true},
		{"https://github.com/o/r/RAW/main/sub.yaml", true},
		{"https://github.com:443/o/r/raw/main/sub.yaml", true},
		{"https://github.com/o/r/blob/main", false},
		{"https://github.com/o/r/tree/main/dir", false},
		{"https://github.com/o/r", false},
		{"https://github.com/o/r/archive/refs/heads/main.zip", false},
		{"https://api.github.com/repos/o/r/contents/sub.yaml", false},
		{"https://github.com.evil.example/o/r/raw/main/sub.yaml", false},
		{"https://raw.githubusercontent.com.evil.example/o/r/main/sub.yaml", false},
		{"https://example.com/o/r/raw/main/sub.yaml", false},
		{"ftp://raw.githubusercontent.com/o/r/main/sub.yaml", false},
		{"not a url", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := MatchesTargets(tc.url, targets); got != tc.want {
			t.Errorf("MatchesTargets(%q) = %v, want %v", tc.url, got, tc.want)
		}
	}
}

// TestMatchesTargetsCustomHost covers the custom-host semantics: an exact host
// match applies to every path, while other hosts and impersonations never match.
func TestMatchesTargetsCustomHost(t *testing.T) {
	targets := []string{"files.gh.example"}
	cases := []struct {
		url  string
		want bool
	}{
		{"https://files.gh.example/o/r/main/sub.yaml", true},
		{"https://files.gh.example/anything/at/all?token=1", true},
		{"https://FILES.gh.example/sub.yaml", true},
		{"https://files.gh.example.evil.test/o/r/main/sub.yaml", false},
		{"https://evil-files.gh.example/sub.yaml", false},
		{"https://raw.githubusercontent.com/o/r/main/sub.yaml", false},
	}
	for _, tc := range cases {
		if got := MatchesTargets(tc.url, targets); got != tc.want {
			t.Errorf("MatchesTargets(%q, %v) = %v, want %v", tc.url, targets, got, tc.want)
		}
	}
}

// TestMatchesTargetsEmptyList verifies that an empty scope matches nothing,
// even for hosts that are built-in defaults.
func TestMatchesTargetsEmptyList(t *testing.T) {
	for _, url := range []string{
		"https://raw.githubusercontent.com/o/r/main/sub.yaml",
		"https://github.com/o/r/raw/main/sub.yaml",
	} {
		if MatchesTargets(url, nil) || MatchesTargets(url, []string{}) {
			t.Fatalf("MatchesTargets(%q, empty) = true, want false", url)
		}
	}
}

func TestApply(t *testing.T) {
	prefix, err := Parse("https://ghproxy.example/")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	defaults := DefaultTargets()
	cases := []struct {
		name        string
		prefix      Prefix
		targets     []string
		url         string
		wantURL     string
		wantApplied bool
	}{
		{
			name:        "raw file is prefixed",
			prefix:      prefix,
			targets:     defaults,
			url:         "https://raw.githubusercontent.com/o/r/main/sub.yaml?token=1",
			wantURL:     "https://ghproxy.example/https://raw.githubusercontent.com/o/r/main/sub.yaml?token=1",
			wantApplied: true,
		},
		{
			name:        "fragment survives",
			prefix:      prefix,
			targets:     defaults,
			url:         "https://github.com/o/r/blob/main/sub.yaml#L3",
			wantURL:     "https://ghproxy.example/https://github.com/o/r/blob/main/sub.yaml#L3",
			wantApplied: true,
		},
		{
			name:        "custom host is prefixed",
			prefix:      prefix,
			targets:     []string{"files.gh.example"},
			url:         "https://files.gh.example/sub.yaml",
			wantURL:     "https://ghproxy.example/https://files.gh.example/sub.yaml",
			wantApplied: true,
		},
		{
			name:        "ordinary url unchanged",
			prefix:      prefix,
			targets:     defaults,
			url:         "https://airport.example/sub?token=1",
			wantURL:     "https://airport.example/sub?token=1",
			wantApplied: false,
		},
		{
			name:        "api url unchanged",
			prefix:      prefix,
			targets:     defaults,
			url:         "https://api.github.com/repos/o/r/contents/sub.yaml",
			wantURL:     "https://api.github.com/repos/o/r/contents/sub.yaml",
			wantApplied: false,
		},
		{
			name:        "github page unchanged",
			prefix:      prefix,
			targets:     defaults,
			url:         "https://github.com/o/r",
			wantURL:     "https://github.com/o/r",
			wantApplied: false,
		},
		{
			name:        "custom host excluded from a narrower scope",
			prefix:      prefix,
			targets:     []string{"raw.githubusercontent.com"},
			url:         "https://files.gh.example/sub.yaml",
			wantURL:     "https://files.gh.example/sub.yaml",
			wantApplied: false,
		},
		{
			name:        "already prefixed unchanged",
			prefix:      prefix,
			targets:     defaults,
			url:         "https://ghproxy.example/https://raw.githubusercontent.com/o/r/main/sub.yaml",
			wantURL:     "https://ghproxy.example/https://raw.githubusercontent.com/o/r/main/sub.yaml",
			wantApplied: false,
		},
		{
			name:        "disabled prefix unchanged",
			prefix:      "",
			targets:     defaults,
			url:         "https://raw.githubusercontent.com/o/r/main/sub.yaml",
			wantURL:     "https://raw.githubusercontent.com/o/r/main/sub.yaml",
			wantApplied: false,
		},
		{
			name:        "empty targets disable rewrites",
			prefix:      prefix,
			targets:     []string{},
			url:         "https://raw.githubusercontent.com/o/r/main/sub.yaml",
			wantURL:     "https://raw.githubusercontent.com/o/r/main/sub.yaml",
			wantApplied: false,
		},
		{
			name:        "nil targets disable rewrites",
			prefix:      prefix,
			targets:     nil,
			url:         "https://raw.githubusercontent.com/o/r/main/sub.yaml",
			wantURL:     "https://raw.githubusercontent.com/o/r/main/sub.yaml",
			wantApplied: false,
		},
		{
			name:        "invalid url unchanged",
			prefix:      prefix,
			targets:     defaults,
			url:         "://nope",
			wantURL:     "://nope",
			wantApplied: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, applied := Apply(tc.prefix, tc.targets, tc.url)
			if got != tc.wantURL || applied != tc.wantApplied {
				t.Fatalf("Apply(%q) = (%q, %v), want (%q, %v)", tc.url, got, applied, tc.wantURL, tc.wantApplied)
			}
		})
	}
}

// TestApplyIsIdempotent pins the duplicate-application rule: applying the same
// prefix to an already rewritten URL must not nest it twice.
func TestApplyIsIdempotent(t *testing.T) {
	prefix, err := Parse("https://ghproxy.example/")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	first, applied := Apply(prefix, DefaultTargets(), "https://raw.githubusercontent.com/o/r/main/sub.yaml")
	if !applied {
		t.Fatalf("first Apply was not applied")
	}
	second, appliedAgain := Apply(prefix, DefaultTargets(), first)
	if appliedAgain || second != first {
		t.Fatalf("second Apply = (%q, %v), want (%q, false)", second, appliedAgain, first)
	}
}

// TestApplySurvivesPathPrefix mirrors a prefix that has its own path segment.
func TestApplySurvivesPathPrefix(t *testing.T) {
	prefix, err := Parse("https://mirror.example/gh/")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	got, applied := Apply(prefix, DefaultTargets(), "https://raw.githubusercontent.com/o/r/main/sub.yaml")
	if !applied || got != "https://mirror.example/gh/https://raw.githubusercontent.com/o/r/main/sub.yaml" {
		t.Fatalf("Apply = (%q, %v)", got, applied)
	}
}

func TestScrubURLHidesCredentials(t *testing.T) {
	raw := "http://mirror-user:super-secret@mirror.example/gh/https://raw.githubusercontent.com/o/r/main/a.yaml"
	rendered := []string{
		`Get "` + raw + `": dial tcp: connection refused`,
		// The Go HTTP client masks the password but keeps the username.
		`Get "http://mirror-user:***@mirror.example/gh/https://raw.githubusercontent.com/o/r/main/a.yaml": dial tcp: connection refused`,
		`Get "http://mirror-user:xxxxx@mirror.example/gh/https://raw.githubusercontent.com/o/r/main/a.yaml": dial tcp: connection refused`,
	}
	for _, text := range rendered {
		got := ScrubURL(text, raw)
		for _, secret := range []string{"super-secret", "mirror-user"} {
			if strings.Contains(got, secret) {
				t.Fatalf("scrubbed text leaks credentials %q: %q", secret, got)
			}
		}
		if !strings.Contains(got, "mirror.example") {
			t.Fatalf("scrubbed text = %q, want the mirror host kept", got)
		}
	}
}

// TestInvalidErrorsNameTheSetting pins the diagnostic vocabulary: each invalid
// configuration names the setting whose constraint was violated, and never the
// configured value.
func TestInvalidErrorsNameTheSetting(t *testing.T) {
	prefixErr := InvalidPrefixError(nil)
	if !strings.Contains(prefixErr.Error(), "github_mirror_prefix") {
		t.Fatalf("prefix error = %q", prefixErr.Error())
	}
	targetsErr := InvalidTargetsError(nil)
	if !strings.Contains(targetsErr.Error(), "github_mirror_targets") {
		t.Fatalf("targets error = %q", targetsErr.Error())
	}
}
