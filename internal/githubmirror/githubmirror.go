// Package githubmirror is the single URL-rewrite boundary of GitHub file
// mirroring.
//
// A configured mirror prefix turns one GitHub file download URL into
// prefix + original absolute URL: the mirror receives the original URL as its
// request path, so the original query and fragment survive and the mirror stays
// a pure transport hop. Only GitHub file download URLs are rewritten; every
// other URL (subscriptions, rulesets, provider and public base URLs) passes
// through untouched. The boundary performs no I/O: callers validate the prefix
// once with Parse and apply the resulting Prefix at their transport boundary,
// where the SSRF policy then applies to the actual mirror URL. A failed mirror
// request is reported as-is; there is no direct fallback.
package githubmirror

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// Prefix is a canonical mirror prefix. The empty value disables mirroring.
type Prefix string

// Parse validates and canonicalizes a configured mirror prefix. An empty value
// disables mirroring. A prefix must be an absolute http(s) URL with a host and
// must not carry a query or fragment; its path is canonicalized to end with one
// "/", so both "https://ghproxy.example" and "https://ghproxy.example/" yield
// "https://ghproxy.example/".
//
// Error messages never embed the configured value: a prefix may carry URL
// userinfo credentials that must not reach diagnostics or logs.
func Parse(raw string) (Prefix, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", errors.New("must be an absolute http(s) URL")
	}
	switch parsed.Scheme {
	case "http", "https":
	default:
		return "", errors.New("must use the http or https scheme")
	}
	if parsed.Host == "" {
		return "", errors.New("must include a host")
	}
	if parsed.RawQuery != "" || parsed.ForceQuery {
		return "", errors.New("must not contain a query")
	}
	if parsed.Fragment != "" || strings.Contains(trimmed, "#") {
		return "", errors.New("must not contain a fragment")
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/") + "/"
	parsed.RawPath = ""
	return Prefix(parsed.String()), nil
}

// String returns the canonical prefix; it is empty when mirroring is disabled.
func (p Prefix) String() string { return string(p) }

// Enabled reports whether a mirror prefix is configured.
func (p Prefix) Enabled() bool { return p != "" }

// IsGitHubFileURL reports whether rawURL is a GitHub file download URL the
// mirror applies to. It matches the GitHub download hosts and the github.com
// raw/blob file routes; api.github.com and non-file github.com pages do not
// match, so API metadata and repository pages are never mirrored.
func IsGitHubFileURL(rawURL string) bool {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return false
	}
	switch strings.ToLower(parsed.Hostname()) {
	case "github.com":
		return isGitHubRawOrBlobFile(parsed.Path)
	case "raw.githubusercontent.com",
		"gist.githubusercontent.com",
		"objects.githubusercontent.com",
		"codeload.github.com",
		"media.githubusercontent.com":
		return true
	}
	return false
}

// isGitHubRawOrBlobFile reports a github.com /owner/repo/(raw|blob)/ref/file
// path. GitHub's route keywords are case-insensitive; at least a repository
// owner, a repository name, the route, a ref and one path segment are required,
// so repository and tree pages never match.
func isGitHubRawOrBlobFile(path string) bool {
	segments := strings.Split(strings.Trim(path, "/"), "/")
	if len(segments) < 5 {
		return false
	}
	switch strings.ToLower(segments[2]) {
	case "raw", "blob":
		return true
	}
	return false
}

// Apply returns the URL to request for original. Only GitHub file URLs are
// rewritten; ordinary and API URLs are returned unchanged. A URL that already
// carries the prefix is returned unchanged too, so applying a prefix is
// idempotent. The original query and fragment survive because the prefix is
// concatenated literally.
func (p Prefix) Apply(original string) (effective string, applied bool) {
	trimmed := strings.TrimSpace(original)
	if !p.Enabled() || strings.HasPrefix(trimmed, p.String()) || !IsGitHubFileURL(trimmed) {
		return original, false
	}
	return p.String() + trimmed, true
}

// ScrubURL removes rawURL and any rendering of its URL userinfo from text, so
// an error string produced by the HTTP client cannot leak mirror credentials.
// The Go HTTP client renders the request URL with the password masked but the
// username kept ("user:***@host"), so the literal raw URL alone is not enough.
func ScrubURL(text, rawURL string) string {
	if rawURL == "" {
		return text
	}
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return text
	}
	safe := *parsed
	safe.User = nil
	text = strings.ReplaceAll(text, rawURL, safe.String())
	if parsed.User == nil {
		return text
	}
	user := parsed.User.Username()
	if password, ok := parsed.User.Password(); ok {
		for _, mask := range []string{"***", "xxxxx"} {
			text = strings.ReplaceAll(text, user+":"+mask+"@", "")
		}
		text = strings.ReplaceAll(text, ":"+password+"@", "")
		text = strings.ReplaceAll(text, ":"+url.QueryEscape(password)+"@", "")
	}
	return strings.ReplaceAll(text, user+"@", "")
}

// InvalidPrefixError builds the diagnostic message of an invalid configured
// prefix; it never includes the configured value.
func InvalidPrefixError(err error) error {
	if err == nil {
		return errors.New("github_mirror_prefix is invalid")
	}
	return fmt.Errorf("github_mirror_prefix is invalid: %w", err)
}
