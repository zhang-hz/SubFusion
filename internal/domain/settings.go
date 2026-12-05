package domain

import (
	"fmt"
	"net/url"

	"subfusion/internal/githubmirror"
)

// SubscriptionToken is the instance-wide subscription/provider credential. It
// is carried as a query parameter, compared in constant time by the subscription
// path and rotated as a whole: every old URL stops working at rotation. The
// token never appears in logs, errors, configuration examples or the startup
// file.
type SubscriptionToken string

// Settings holds the runtime parameters managed through the admin API and
// stored in SQLite. It does not include startup configuration (listen address,
// data directory, web directory).
type Settings struct {
	PublicBaseURL       string            `json:"public_base_url"`
	DefaultUserAgent    string            `json:"default_user_agent"`
	DefaultHeaders      map[string]string `json:"default_headers"`
	FetchTimeoutMS      int               `json:"fetch_timeout_ms"`
	FetchMaxBodyBytes   int64             `json:"fetch_max_body_bytes"`
	FetchConcurrency    int               `json:"fetch_concurrency"`
	AllowPrivateSources bool              `json:"allow_private_sources"`
	// GitHubMirrorPrefix is the mirror prefix prepended to GitHub file
	// download URLs. Empty disables mirroring; a configured value is
	// canonicalized to an absolute http(s) URL ending in "/".
	GitHubMirrorPrefix string `json:"github_mirror_prefix"`
	// GitHubMirrorTargets is the host scope the mirror prefix applies to.
	// nil means the built-in defaults (settings written before the scope
	// existed); an empty list disables every rewrite even when the prefix is
	// set. Values are canonicalized to bare lowercase hosts.
	GitHubMirrorTargets []string          `json:"github_mirror_targets"`
	MihomoBinary        string            `json:"mihomo_binary"`
	MihomoTimeoutMS     int               `json:"mihomo_timeout_ms"`
	GeodataDir          string            `json:"geodata_dir"`
	SessionTTLSeconds   int               `json:"session_ttl_seconds"`
	SubscriptionToken   SubscriptionToken `json:"subscription_token"`
}

// DefaultSettings returns the documented defaults. The subscription token and
// public base URL are empty here: the token is generated on first startup and
// the base URL is deployment-specific.
func DefaultSettings() Settings {
	return Settings{
		DefaultUserAgent:    "clash-verge/v2.6.0",
		DefaultHeaders:      map[string]string{},
		FetchTimeoutMS:      20000,
		FetchMaxBodyBytes:   10485760,
		FetchConcurrency:    4,
		AllowPrivateSources: false,
		GitHubMirrorTargets: githubmirror.DefaultTargets(),
		MihomoBinary:        "/app/mihomo",
		MihomoTimeoutMS:     10000,
		GeodataDir:          "/app/geodata",
		SessionTTLSeconds:   86400,
	}
}

// Normalize canonicalizes settings values that have one canonical form and
// fails on values the canonicalizer rejects. It runs before Validate so both
// the admin API and the storage/startup boundaries persist the canonical value
// (for example the trailing slash of github_mirror_prefix and the lowercase,
// deduplicated github_mirror_targets).
func (s *Settings) Normalize() error {
	prefix, err := githubmirror.Parse(s.GitHubMirrorPrefix)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, githubmirror.InvalidPrefixError(err))
	}
	s.GitHubMirrorPrefix = prefix.String()
	// A nil list is a stored value from before the scope existed, so it takes
	// the built-in defaults; an explicit empty list keeps mirroring off for
	// every host.
	if s.GitHubMirrorTargets == nil {
		s.GitHubMirrorTargets = githubmirror.DefaultTargets()
	}
	targets, err := githubmirror.ParseTargets(s.GitHubMirrorTargets)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, githubmirror.InvalidTargetsError(err))
	}
	s.GitHubMirrorTargets = targets
	return nil
}

// Validate enforces the documented settings constraints that are checkable
// without touching the filesystem or network.
func (s Settings) Validate() error {
	if s.PublicBaseURL != "" {
		u, err := url.Parse(s.PublicBaseURL)
		if err != nil {
			return fmt.Errorf("%w: public_base_url is not a valid URL: %v", ErrInvalid, err)
		}
		if u.Scheme != "http" && u.Scheme != "https" {
			return fmt.Errorf("%w: public_base_url must use http or https", ErrInvalid)
		}
		if u.Host == "" {
			return fmt.Errorf("%w: public_base_url must include a host", ErrInvalid)
		}
	}
	// A prefix that cannot be parsed would be silently dropped at fetch time,
	// so an invalid value is a blocking settings error.
	if _, err := githubmirror.Parse(s.GitHubMirrorPrefix); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, githubmirror.InvalidPrefixError(err))
	}
	// nil targets mean the defaults and are valid; a present list must contain
	// bare hosts only.
	if s.GitHubMirrorTargets != nil {
		if _, err := githubmirror.ParseTargets(s.GitHubMirrorTargets); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalid, githubmirror.InvalidTargetsError(err))
		}
	}
	if s.FetchTimeoutMS <= 0 {
		return fmt.Errorf("%w: fetch_timeout_ms must be positive", ErrInvalid)
	}
	if s.FetchMaxBodyBytes <= 0 {
		return fmt.Errorf("%w: fetch_max_body_bytes must be positive", ErrInvalid)
	}
	if s.FetchConcurrency < 1 || s.FetchConcurrency > 16 {
		return fmt.Errorf("%w: fetch_concurrency must be within 1..16", ErrInvalid)
	}
	if s.MihomoTimeoutMS <= 0 {
		return fmt.Errorf("%w: mihomo_timeout_ms must be positive", ErrInvalid)
	}
	if s.SessionTTLSeconds <= 0 {
		return fmt.Errorf("%w: session_ttl_seconds must be positive", ErrInvalid)
	}
	return nil
}
