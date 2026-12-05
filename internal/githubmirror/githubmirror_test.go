package githubmirror

import (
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
				t.Fatalf("Enabled() = %v for %q", got.Enabled(), got)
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

func TestIsGitHubFileURL(t *testing.T) {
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
		if got := IsGitHubFileURL(tc.url); got != tc.want {
			t.Errorf("IsGitHubFileURL(%q) = %v, want %v", tc.url, got, tc.want)
		}
	}
}

func TestApply(t *testing.T) {
	prefix, err := Parse("https://ghproxy.example/")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	cases := []struct {
		name        string
		prefix      Prefix
		url         string
		wantURL     string
		wantApplied bool
	}{
		{
			name:        "raw file is prefixed",
			prefix:      prefix,
			url:         "https://raw.githubusercontent.com/o/r/main/sub.yaml?token=1",
			wantURL:     "https://ghproxy.example/https://raw.githubusercontent.com/o/r/main/sub.yaml?token=1",
			wantApplied: true,
		},
		{
			name:        "fragment survives",
			prefix:      prefix,
			url:         "https://github.com/o/r/blob/main/sub.yaml#L3",
			wantURL:     "https://ghproxy.example/https://github.com/o/r/blob/main/sub.yaml#L3",
			wantApplied: true,
		},
		{
			name:        "ordinary url unchanged",
			prefix:      prefix,
			url:         "https://airport.example/sub?token=1",
			wantURL:     "https://airport.example/sub?token=1",
			wantApplied: false,
		},
		{
			name:        "api url unchanged",
			prefix:      prefix,
			url:         "https://api.github.com/repos/o/r/contents/sub.yaml",
			wantURL:     "https://api.github.com/repos/o/r/contents/sub.yaml",
			wantApplied: false,
		},
		{
			name:        "github page unchanged",
			prefix:      prefix,
			url:         "https://github.com/o/r",
			wantURL:     "https://github.com/o/r",
			wantApplied: false,
		},
		{
			name:        "already prefixed unchanged",
			prefix:      prefix,
			url:         "https://ghproxy.example/https://raw.githubusercontent.com/o/r/main/sub.yaml",
			wantURL:     "https://ghproxy.example/https://raw.githubusercontent.com/o/r/main/sub.yaml",
			wantApplied: false,
		},
		{
			name:        "disabled prefix unchanged",
			prefix:      "",
			url:         "https://raw.githubusercontent.com/o/r/main/sub.yaml",
			wantURL:     "https://raw.githubusercontent.com/o/r/main/sub.yaml",
			wantApplied: false,
		},
		{
			name:        "invalid url unchanged",
			prefix:      prefix,
			url:         "://nope",
			wantURL:     "://nope",
			wantApplied: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, applied := tc.prefix.Apply(tc.url)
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
	first, applied := prefix.Apply("https://raw.githubusercontent.com/o/r/main/sub.yaml")
	if !applied {
		t.Fatalf("first Apply was not applied")
	}
	second, appliedAgain := prefix.Apply(first)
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
	got, applied := prefix.Apply("https://raw.githubusercontent.com/o/r/main/sub.yaml")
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
