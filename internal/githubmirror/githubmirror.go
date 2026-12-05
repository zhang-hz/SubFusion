// Package githubmirror is the single URL-rewrite boundary of GitHub file
// mirroring.
//
// A configured mirror prefix turns one GitHub file download URL into
// prefix + original absolute URL: the mirror receives the original URL as its
// request path, so the original query and fragment survive and the mirror stays
// a pure transport hop. Only target hosts listed in the configured scope are
// rewritten; every other URL (subscriptions, rulesets, provider and public base
// URLs) passes through untouched. The boundary performs no I/O: callers
// validate the prefix and targets once with Parse and ParseTargets, keep the
// canonical values as settings, and apply them at their transport boundary,
// where the SSRF policy then applies to the actual mirror URL. A failed mirror
// request is reported as-is; there is no direct fallback.
package githubmirror

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// DefaultTargets returns the built-in mirror targets: the GitHub download hosts
// plus github.com, whose raw/blob file routes are recognized by MatchesTargets.
// A nil configured target list means this default set (settings written before
// the list existed); an explicit empty list disables every rewrite.
func DefaultTargets() []string {
	return []string{
		"raw.githubusercontent.com",
		"gist.githubusercontent.com",
		"objects.githubusercontent.com",
		"codeload.github.com",
		"media.githubusercontent.com",
		"github.com",
	}
}

// githubFileHost is the one target whose path is restricted: only
// /owner/repo/(raw|blob)/ref/file downloads are GitHub files, repository, tree,
// release and API pages are not.
const githubFileHost = "github.com"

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

// ParseTargets validates and canonicalizes a configured target host list. Every
// entry must be a bare host: no scheme, path, port, userinfo, wildcard or
// whitespace. Hosts are lowercased and trimmed, duplicates are dropped and the
// first occurrence order is kept, so the stored value is canonical and stable.
// An empty input yields an empty list; nil and empty are equivalent here
// because callers resolve "unset" to DefaultTargets before validating.
func ParseTargets(raw []string) ([]string, error) {
	parsed := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for index, entry := range raw {
		host, err := parseTarget(entry)
		if err != nil {
			return nil, fmt.Errorf("entry %d %w", index+1, err)
		}
		if _, ok := seen[host]; ok {
			continue
		}
		seen[host] = struct{}{}
		parsed = append(parsed, host)
	}
	return parsed, nil
}

// parseTarget canonicalizes one bare host target.
func parseTarget(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("must be a host")
	}
	if strings.ContainsAny(trimmed, "/?#@*\\ \t") {
		return "", errors.New("must be a bare host without scheme, path, port, userinfo, wildcard or spaces")
	}
	host := strings.ToLower(trimmed)
	if !isHostname(host) {
		return "", errors.New("must be a bare host name")
	}
	return host, nil
}

// isHostname reports a syntactically valid DNS host name: dot-separated
// non-empty labels of letters, digits and inner hyphens. Ports, schemes and
// IPv6 brackets never reach this check because their separators are rejected.
func isHostname(host string) bool {
	if len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 {
			return false
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for index := 0; index < len(label); index++ {
			char := label[index]
			if (char >= 'a' && char <= 'z') || (char >= '0' && char <= '9') || char == '-' {
				continue
			}
			return false
		}
	}
	return true
}

// MatchesTargets reports whether rawURL is a GitHub file download URL the
// mirror applies to under targets. The host match is exact after lowercasing,
// so a target never matches a subdomain or a suffix impersonation such as
// github.com.evil.example. github.com matches only its raw/blob file routes;
// every other target host matches all of its paths.
func MatchesTargets(rawURL string, targets []string) bool {
	if len(targets) == 0 {
		return false
	}
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	for _, target := range targets {
		if host != strings.ToLower(strings.TrimSpace(target)) {
			continue
		}
		if host == githubFileHost {
			return isGitHubRawOrBlobFile(parsed.Path)
		}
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

// Apply returns the URL to request for original. Only a configured prefix with
// a non-empty target list rewrites GitHub file URLs; an empty target list
// disables every rewrite even when the prefix is set. Ordinary and API URLs are
// returned unchanged, as is a URL that already carries the prefix (applying is
// idempotent). The original query and fragment survive because the prefix is
// concatenated literally.
func Apply(prefix Prefix, targets []string, original string) (effective string, applied bool) {
	trimmed := strings.TrimSpace(original)
	if !prefix.Enabled() || len(targets) == 0 || strings.HasPrefix(trimmed, prefix.String()) || !MatchesTargets(trimmed, targets) {
		return original, false
	}
	return prefix.String() + trimmed, true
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

// InvalidTargetsError builds the diagnostic message of an invalid configured
// target list; it never includes the configured values.
func InvalidTargetsError(err error) error {
	if err == nil {
		return errors.New("github_mirror_targets is invalid")
	}
	return fmt.Errorf("github_mirror_targets is invalid: %w", err)
}
