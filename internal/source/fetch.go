package source

import (
	"compress/gzip"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"

	"subfusion/internal/domain"
	"subfusion/internal/githubmirror"
)

// Documented fetch defaults (docs/architecture/security-deployment.md and
// docs/design/config-files.md settings).
const (
	DefaultUserAgent = "clash-verge/v2.6.0"
	DefaultTimeout   = 20 * time.Second
	DefaultMaxBody   = int64(10 << 20)
	maxRedirects     = 10
)

var (
	errRedirectLimit       = errors.New("redirect limit exceeded")
	errRedirectScheme      = errors.New("redirect to unsupported URL scheme")
	errRedirectCredentials = errors.New("redirect with URL credentials is rejected")
)

// FetchRequest is one source pull. URL and Content are mutually exclusive:
// Content carries an inline source body and never touches the network.
//
// ETag and LastModified are the conditional-request validators taken from the
// source cache; a 304 response is reported through FetchResult.NotModified.
type FetchRequest struct {
	URL                string
	Content            []byte
	Headers            map[string]string
	Timeout            time.Duration
	AllowPrivate       bool
	MaxBody            int64
	ETag               string
	LastModified       string
	InsecureSkipVerify bool
	// GitHubMirrorPrefix rewrites GitHub file URLs to the configured mirror
	// (prefix + original URL) at this transport boundary. Other URLs, the
	// cache key and the reported target stay the original URL.
	GitHubMirrorPrefix string
	// GitHubMirrorTargets is the host scope of the mirror. A nil list means the
	// built-in defaults; an explicit empty list disables every rewrite.
	GitHubMirrorTargets []string
}

// FetchResult is one successful source pull.
type FetchResult struct {
	Content      []byte
	ETag         string
	LastModified string
	NotModified  bool
	Status       int
	// FromCache reports that Content came from the fetch cache.
	FromCache bool
	// Stale reports that the upstream fetch failed and cached content was used.
	Stale    bool
	Warnings domain.Diagnostics
}

// Fetcher is the source/ruleset fetch boundary.
type Fetcher interface {
	Fetch(ctx context.Context, req FetchRequest) (FetchResult, error)
}

// FetcherOptions configures an HTTPFetcher from runtime settings.
type FetcherOptions struct {
	UserAgent          string
	DefaultHeaders     map[string]string
	Timeout            time.Duration
	MaxBody            int64
	Cache              Cache
	InsecureSkipVerify bool
	Now                func() time.Time
}

// HTTPFetcher fetches source content directly, without proxy, enforcing URL
// scheme, SSRF, redirect, timeout, response-size, content-encoding and
// content-type boundaries.
type HTTPFetcher struct {
	userAgent          string
	defaultHeaders     map[string]string
	timeout            time.Duration
	maxBody            int64
	cache              Cache
	insecureSkipVerify bool
	now                func() time.Time
	transports         [4]*http.Transport
}

// NewFetcher builds an HTTPFetcher. Empty options fall back to the documented
// defaults.
func NewFetcher(opts FetcherOptions) *HTTPFetcher {
	f := &HTTPFetcher{
		userAgent:          opts.UserAgent,
		defaultHeaders:     make(map[string]string, len(opts.DefaultHeaders)),
		timeout:            opts.Timeout,
		maxBody:            opts.MaxBody,
		cache:              opts.Cache,
		insecureSkipVerify: opts.InsecureSkipVerify,
		now:                opts.Now,
	}
	if strings.TrimSpace(f.userAgent) == "" {
		f.userAgent = DefaultUserAgent
	}
	if f.timeout <= 0 {
		f.timeout = DefaultTimeout
	}
	if f.maxBody <= 0 {
		f.maxBody = DefaultMaxBody
	}
	if f.now == nil {
		f.now = time.Now
	}
	for k, v := range opts.DefaultHeaders {
		f.defaultHeaders[k] = v
	}
	for i := range f.transports {
		f.transports[i] = newTransport(i&1 != 0, i&2 != 0)
	}
	return f
}

// newTransport builds one of the four transport variants (private allowed x
// certificate verification skipped). Proxies are never used: source pulls are
// direct connections.
func newTransport(allowPrivate, insecure bool) *http.Transport {
	return &http.Transport{
		Proxy:                 nil,
		DialContext:           newDialContext(allowPrivate),
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          8,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
		DisableCompression:    true,
		TLSClientConfig: &tls.Config{
			MinVersion:         tls.VersionTLS12,
			InsecureSkipVerify: insecure,
		},
	}
}

func (f *HTTPFetcher) transport(allowPrivate, insecure bool) *http.Transport {
	index := 0
	if allowPrivate {
		index |= 1
	}
	if insecure {
		index |= 2
	}
	return f.transports[index]
}

// Fetch implements Fetcher.
func (f *HTTPFetcher) Fetch(ctx context.Context, req FetchRequest) (FetchResult, error) {
	if err := ctx.Err(); err != nil {
		return FetchResult{}, &FetchError{Code: CodeFetch, Message: "request canceled before start", Err: err}
	}
	if req.URL == "" {
		if req.Content == nil {
			return FetchResult{}, &FetchError{Code: CodeURL, Message: "fetch request has neither url nor inline content"}
		}
		limit := f.bodyLimit(req.MaxBody)
		if int64(len(req.Content)) > limit {
			return FetchResult{}, &FetchError{
				Code:    CodeBody,
				Message: fmt.Sprintf("inline content of %d bytes exceeds the %d byte limit", len(req.Content), limit),
				Hint:    "raise fetch_max_body_bytes or store the source upstream",
			}
		}
		return FetchResult{Content: append([]byte(nil), req.Content...), Status: http.StatusOK}, nil
	}
	if req.Content != nil {
		return FetchResult{}, &FetchError{Code: CodeURL, Message: "fetch request sets both url and inline content"}
	}

	target, ferr := parseTargetURL(req.URL)
	if ferr != nil {
		return FetchResult{}, ferr
	}
	mirror, mirrorErr := githubmirror.Parse(req.GitHubMirrorPrefix)
	if mirrorErr != nil {
		return FetchResult{}, &FetchError{
			Code:    CodeURL,
			Target:  redactedURL(target),
			Message: githubmirror.InvalidPrefixError(mirrorErr).Error(),
			Hint:    "fix github_mirror_prefix in settings",
		}
	}
	// A request without a target list comes from a caller that predates the
	// configurable scope, so it keeps the built-in default hosts. An explicit
	// empty list disables mirroring for every host even when the prefix is set.
	targets := req.GitHubMirrorTargets
	if targets == nil {
		targets = githubmirror.DefaultTargets()
	}
	targets, targetsErr := githubmirror.ParseTargets(targets)
	if targetsErr != nil {
		return FetchResult{}, &FetchError{
			Code:    CodeURL,
			Target:  redactedURL(target),
			Message: githubmirror.InvalidTargetsError(targetsErr).Error(),
			Hint:    "fix github_mirror_targets in settings",
		}
	}
	safeURL := redactedURL(target)
	requestURL, authorization := requestURLAndAuth(target)
	// Mirroring is a transport hop only: the GitHub URL stays the identity of
	// the source (diagnostics target, cache key and HTTP validators), while the
	// request goes through prefix + original URL. The SSRF check applies to the
	// mirror host because that is the address actually dialed. A failed mirror
	// request is reported as a normal fetch failure; it never falls back to a
	// direct request.
	if effective, applied := githubmirror.Apply(mirror, targets, requestURL); applied {
		effectiveTarget, effectiveErr := parseTargetURL(effective)
		if effectiveErr != nil {
			return FetchResult{}, &FetchError{
				Code:    CodeURL,
				Target:  safeURL,
				Message: "mirrored request URL is not a valid http(s) URL",
				Hint:    "fix github_mirror_prefix in settings",
			}
		}
		mirrorAuthorization := ""
		requestURL, mirrorAuthorization = requestURLAndAuth(effectiveTarget)
		if authorization == "" {
			authorization = mirrorAuthorization
		}
	}

	limit := f.bodyLimit(req.MaxBody)
	timeout := f.timeout
	if req.Timeout > 0 {
		timeout = req.Timeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	httpReq, err := http.NewRequestWithContext(runCtx, http.MethodGet, requestURL, nil)
	if err != nil {
		return FetchResult{}, &FetchError{Code: CodeURL, Target: safeURL, Message: "cannot build HTTP request", Err: errors.New("invalid request target")}
	}
	httpReq.Header = f.requestHeader(req.Headers, authorization, req.ETag, req.LastModified)

	client := &http.Client{
		Transport: f.transport(req.AllowPrivate, req.InsecureSkipVerify || f.insecureSkipVerify),
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) > maxRedirects {
				return errRedirectLimit
			}
			if r.URL.Scheme != "http" && r.URL.Scheme != "https" {
				return errRedirectScheme
			}
			if r.URL.User != nil {
				return errRedirectCredentials
			}
			return nil
		},
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		return FetchResult{}, f.wrapTransportError(ctx, err, requestURL, safeURL)
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusNotModified:
		result := FetchResult{
			NotModified:  true,
			Status:       resp.StatusCode,
			ETag:         firstNonEmpty(resp.Header.Get("ETag"), req.ETag),
			LastModified: firstNonEmpty(resp.Header.Get("Last-Modified"), req.LastModified),
		}
		return result, nil
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
	default:
		return FetchResult{}, &FetchError{
			Code:    CodeFetch,
			Target:  safeURL,
			Status:  resp.StatusCode,
			Message: fmt.Sprintf("upstream returned HTTP status %d %s", resp.StatusCode, http.StatusText(resp.StatusCode)),
			Hint:    "check the source URL and upstream availability",
		}
	}

	if contentType := resp.Header.Get("Content-Type"); binaryContentType(contentType) {
		return FetchResult{}, &FetchError{
			Code:    CodeContentType,
			Target:  safeURL,
			Status:  resp.StatusCode,
			Message: fmt.Sprintf("upstream returned binary content type %q", contentType),
			Hint:    "a source must be a mihomo YAML document or a share-link subscription",
		}
	}
	if resp.ContentLength > limit {
		return FetchResult{}, &FetchError{
			Code:    CodeBody,
			Target:  safeURL,
			Status:  resp.StatusCode,
			Message: fmt.Sprintf("upstream content length %d exceeds the %d byte limit", resp.ContentLength, limit),
		}
	}

	content, err := readBody(resp, limit)
	if err != nil {
		if fe, ok := err.(*FetchError); ok {
			fe.Target = safeURL
			fe.Status = resp.StatusCode
			return FetchResult{}, fe
		}
		return FetchResult{}, &FetchError{Code: CodeFetch, Target: safeURL, Status: resp.StatusCode, Message: "cannot read upstream body", Err: err}
	}
	return FetchResult{
		Content:      content,
		ETag:         resp.Header.Get("ETag"),
		LastModified: resp.Header.Get("Last-Modified"),
		Status:       resp.StatusCode,
	}, nil
}

// f.wrapTransportError classifies a client.Do failure without leaking source
// credentials through wrapped errors.
func (f *HTTPFetcher) wrapTransportError(parent context.Context, err error, rawRequestURL, safeURL string) error {
	var blocked *BlockedAddressError
	if errors.As(err, &blocked) {
		return &FetchError{
			Code:    CodeSSRF,
			Target:  safeURL,
			Message: "target resolves to a private, loopback, link-local or metadata address",
			Hint:    "enable allow_private_sources only when the source is intentionally internal",
			Err:     errors.New("blocked target address"),
		}
	}
	switch {
	case errors.Is(err, errRedirectLimit):
		return &FetchError{Code: CodeFetch, Target: safeURL, Message: fmt.Sprintf("more than %d redirects", maxRedirects), Err: errRedirectLimit}
	case errors.Is(err, errRedirectScheme):
		return &FetchError{Code: CodeURL, Target: safeURL, Message: "redirect to a non-http(s) URL", Err: errRedirectScheme}
	case errors.Is(err, errRedirectCredentials):
		return &FetchError{Code: CodeURL, Target: safeURL, Message: "redirect to a URL with credentials", Err: errRedirectCredentials}
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(parent.Err(), context.DeadlineExceeded):
		return &FetchError{Code: CodeFetch, Target: safeURL, Message: "request timed out", Hint: "increase the source or fetch timeout", Err: context.DeadlineExceeded}
	case errors.Is(err, context.Canceled) || errors.Is(parent.Err(), context.Canceled):
		return &FetchError{Code: CodeFetch, Target: safeURL, Message: "request canceled", Err: context.Canceled}
	}
	return &FetchError{Code: CodeFetch, Target: safeURL, Message: "request failed: " + scrub(err.Error(), rawRequestURL, safeURL), Err: errors.New("request failed")}
}

// requestHeader composes the documented header set: defaults, then URL
// userinfo authorization, then per-source overrides (case-insensitive), then
// conditional-request validators.
func (f *HTTPFetcher) requestHeader(overrides map[string]string, authorization, etag, lastModified string) http.Header {
	header := http.Header{}
	header.Set("User-Agent", f.userAgent)
	header.Set("Accept", "*/*")
	header.Set("Accept-Encoding", "gzip")
	for key, value := range f.defaultHeaders {
		header.Set(key, value)
	}
	if authorization != "" {
		header.Set("Authorization", authorization)
	}
	for key, value := range overrides {
		header.Set(key, value)
	}
	if etag != "" {
		header.Set("If-None-Match", etag)
	}
	if lastModified != "" {
		header.Set("If-Modified-Since", lastModified)
	}
	return header
}

// bodyLimit returns the effective response size limit.
func (f *HTTPFetcher) bodyLimit(requestLimit int64) int64 {
	if requestLimit > 0 {
		return requestLimit
	}
	return f.maxBody
}

// parseTargetURL validates the scheme and authority of a source URL.
func parseTargetURL(raw string) (*url.URL, *FetchError) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, &FetchError{Code: CodeURL, Message: "source URL is empty"}
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return nil, &FetchError{Code: CodeURL, Message: "source URL is not a valid URL", Err: errors.New("invalid URL")}
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
	default:
		return nil, &FetchError{Code: CodeURL, Message: fmt.Sprintf("unsupported URL scheme %q", u.Scheme), Hint: "only http and https sources are allowed"}
	}
	if u.Hostname() == "" {
		return nil, &FetchError{Code: CodeURL, Message: "source URL has no host"}
	}
	return u, nil
}

// requestURLAndAuth strips userinfo from the request URL and turns it into a
// Basic authorization header.
func requestURLAndAuth(target *url.URL) (string, string) {
	clone := *target
	clone.User = nil
	authorization := ""
	if target.User != nil {
		user := target.User.Username()
		if password, ok := target.User.Password(); ok {
			user += ":" + password
		}
		authorization = "Basic " + base64.StdEncoding.EncodeToString([]byte(user))
	}
	return clone.String(), authorization
}

// redactedURL is the log/diagnostic form of a source URL: scheme, host, port
// and path only, never userinfo, query or fragment.
func redactedURL(target *url.URL) string {
	safe := url.URL{Scheme: target.Scheme, Host: target.Host, Path: target.Path}
	return safe.String()
}

// scrub removes the raw request URL (which may carry subscription tokens in
// the query) from an error string.
func scrub(text, rawURL, safeURL string) string {
	if rawURL != "" && rawURL != safeURL {
		text = strings.ReplaceAll(text, rawURL, safeURL)
	}
	return text
}

// binaryContentType reports a media type that can never be a valid source.
func binaryContentType(contentType string) bool {
	if strings.TrimSpace(contentType) == "" {
		return false
	}
	mediaType := contentType
	if parsed, _, err := mime.ParseMediaType(contentType); err == nil {
		mediaType = parsed
	} else if i := strings.IndexByte(mediaType, ';'); i >= 0 {
		mediaType = mediaType[:i]
	}
	mediaType = strings.ToLower(strings.TrimSpace(mediaType))
	switch {
	case strings.HasPrefix(mediaType, "image/"),
		strings.HasPrefix(mediaType, "video/"),
		strings.HasPrefix(mediaType, "audio/"):
		return true
	}
	switch mediaType {
	case "application/pdf",
		"application/zip",
		"application/gzip",
		"application/x-gzip",
		"application/x-tar",
		"application/x-7z-compressed",
		"application/x-rar-compressed",
		"application/x-bzip2",
		"application/x-xz",
		"application/vnd.rar":
		return true
	}
	return false
}

// readBody reads at most limit decoded bytes, handling gzip content encoding.
func readBody(resp *http.Response, limit int64) ([]byte, error) {
	reader := io.Reader(io.LimitReader(resp.Body, limit+1))
	switch encoding := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Encoding"))); encoding {
	case "", "identity":
	case "gzip":
		gzipReader, err := gzip.NewReader(reader)
		if err != nil {
			return nil, &FetchError{Code: CodeGzip, Message: "upstream declared gzip but the body is not gzip", Err: errors.New("invalid gzip body")}
		}
		defer gzipReader.Close()
		reader = io.LimitReader(gzipReader, limit+1)
	default:
		return nil, &FetchError{Code: CodeGzip, Message: fmt.Sprintf("unsupported content encoding %q", encoding), Hint: "source pulls only decode gzip"}
	}
	content, err := io.ReadAll(reader)
	if err != nil {
		return nil, &FetchError{Code: CodeFetch, Message: "cannot read upstream body", Err: errors.New("read failed")}
	}
	if int64(len(content)) > limit {
		return nil, &FetchError{Code: CodeBody, Message: fmt.Sprintf("upstream body exceeds the %d byte limit", limit)}
	}
	return content, nil
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
