package legacyini

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"subfusion/internal/githubmirror"
)

// Fetch defaults of the import reference boundary. They match the documented
// import limits (single file 5MiB) and the source fetch timeout.
const (
	defaultFetchTimeout = 20 * time.Second
	maxFetchRedirects   = 10
)

// Fetcher fetches one remote import reference. Implementations must enforce the
// documented URL boundary; allowPrivate mirrors the allow_private_sources
// setting and is false unless the caller explicitly opted in.
type Fetcher interface {
	Fetch(ctx context.Context, ref string, allowPrivate bool) ([]byte, error)
}

// HTTPFetcher is the default Fetcher. It fetches directly, so imports do not
// depend on the system proxy, and rejects private, loopback, link-local,
// multicast and cloud-metadata targets unless allowPrivate is set. DNS answers
// are validated and the validated IP is dialed directly, so a rebinding answer
// cannot change between validation and connection.
type HTTPFetcher struct {
	Timeout   time.Duration
	MaxBody   int64
	UserAgent string
}

// NewHTTPFetcher builds a fetcher with the documented defaults.
func NewHTTPFetcher() *HTTPFetcher {
	return &HTTPFetcher{}
}

// mirrorFetcher rewrites GitHub file references through the configured mirror
// before the import fetcher dials them. The import reference itself stays the
// original URL (it remains the dedupe/tree identity); only the transport target
// changes, and the SSRF policy validates the mirror host actually dialed. A
// failed mirror request is returned as-is, never retried directly, and mirror
// userinfo is scrubbed from the error text so credentials do not reach
// diagnostics.
type mirrorFetcher struct {
	fetcher Fetcher
	prefix  githubmirror.Prefix
	targets []string
}

// Fetch implements Fetcher.
func (f mirrorFetcher) Fetch(ctx context.Context, ref string, allowPrivate bool) ([]byte, error) {
	effective, applied := githubmirror.Apply(f.prefix, f.targets, ref)
	content, err := f.fetcher.Fetch(ctx, effective, allowPrivate)
	if err != nil && applied {
		return nil, errors.New(scrubImportURL(err.Error(), effective, ref))
	}
	return content, err
}

// safeURLDisplay is the display form of an import URL used by the import tree,
// diagnostics and error messages: scheme, host and path only. Userinfo, query
// and fragment are dropped, so saved access tokens and credentials never appear
// in trees, API responses or logs. The canonical full URL stays the dedupe key
// and fetch target.
func safeURLDisplay(target *url.URL) string {
	if target == nil {
		return ""
	}
	safe := url.URL{
		Scheme: strings.ToLower(target.Scheme),
		Host:   strings.ToLower(target.Host),
		Path:   target.Path,
	}
	return safe.String()
}

// scrubImportURL replaces raw URLs and their masked userinfo renderings in a
// transport error with the safe display form. The Go HTTP client renders the
// request URL (including query tokens) in its errors, so scrubbing is what keeps
// saved URLs and tokens out of diagnostics.
func scrubImportURL(text string, rawURLs ...string) string {
	for _, raw := range rawURLs {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		parsed, err := url.Parse(raw)
		if err != nil {
			continue
		}
		safe := safeURLDisplay(parsed)
		variants := urlRenderings(raw, parsed)
		for _, variant := range variants {
			if variant == "" || variant == safe {
				continue
			}
			text = strings.ReplaceAll(text, variant, safe)
		}
		text = githubmirror.ScrubURL(text, raw)
		// A mirror error renders prefix + raw URL, so the raw reference can appear
		// again after userinfo scrubbing; drop every rendering a second time.
		for _, variant := range variants {
			if variant == "" || variant == safe {
				continue
			}
			text = strings.ReplaceAll(text, variant, safe)
		}
	}
	return text
}

// urlRenderings returns the URL forms a transport error may contain: the raw
// URL, the URL without userinfo and the masked userinfo renderings Go's HTTP
// client produces. Query strings are kept so they can be replaced with the
// query-free safe display.
func urlRenderings(raw string, parsed *url.URL) []string {
	variants := make([]string, 0, 5)
	add := func(value string) {
		for _, existing := range variants {
			if existing == value {
				return
			}
		}
		if value != "" {
			variants = append(variants, value)
		}
	}
	add(raw)
	withoutUser := *parsed
	withoutUser.User = nil
	add(withoutUser.String())
	if parsed.User != nil {
		for _, mask := range []string{"***", "xxxxx"} {
			masked := *parsed
			masked.User = url.UserPassword(parsed.User.Username(), mask)
			add(masked.String())
		}
		add(strings.Replace(raw, parsed.User.String()+"@", "", 1))
	}
	return variants
}

// Fetch implements Fetcher.
func (f *HTTPFetcher) Fetch(ctx context.Context, ref string, allowPrivate bool) ([]byte, error) {
	parsed, err := url.Parse(strings.TrimSpace(ref))
	if err != nil {
		return nil, fmt.Errorf("parse import URL: %w", err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, fmt.Errorf("import URL scheme %q is not supported", parsed.Scheme)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("build import request: %w", err)
	}
	userAgent := f.UserAgent
	if userAgent == "" {
		userAgent = "clash-verge/v2.6.0"
	}
	request.Header.Set("User-Agent", userAgent)
	request.Header.Set("Accept", "*/*")
	// Import sync must revalidate upstream content instead of accepting a cached
	// body from a CDN, GitHub raw or a configured mirror. These headers only ask
	// intermediaries to revalidate; import bodies are never cached locally.
	request.Header.Set("Cache-Control", "no-cache")
	request.Header.Set("Pragma", "no-cache")

	timeout := f.Timeout
	if timeout <= 0 {
		timeout = defaultFetchTimeout
	}
	maxBody := f.MaxBody
	if maxBody <= 0 {
		maxBody = MaxImportFileBytes
	}
	client := &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy:                 nil,
			DialContext:           newImportDialContext(allowPrivate),
			TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: timeout,
			DisableKeepAlives:     true,
		},
		CheckRedirect: func(next *http.Request, via []*http.Request) error {
			if len(via) >= maxFetchRedirects {
				return fmt.Errorf("redirect limit exceeded")
			}
			if next.URL.Scheme != "http" && next.URL.Scheme != "https" {
				return fmt.Errorf("redirect to unsupported URL scheme %q", next.URL.Scheme)
			}
			return nil
		},
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("fetch import URL: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("fetch import URL: unexpected status %s", response.Status)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxBody+1))
	if err != nil {
		return nil, fmt.Errorf("read import response: %w", err)
	}
	if int64(len(body)) > maxBody {
		return nil, fmt.Errorf("import response exceeds %d bytes", maxBody)
	}
	return body, nil
}

// blockedIP reports whether ip may not be fetched by default: private, loopback,
// link-local, multicast, reserved ranges and cloud metadata addresses.
func blockedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	for _, metadata := range metadataIPs {
		if metadata.Equal(ip) {
			return true
		}
	}
	if ip.IsUnspecified() || ip.IsLoopback() || ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() {
		return true
	}
	ip4 := ip.To4()
	if ip4 == nil {
		return false
	}
	switch {
	case ip4[0] == 0: // 0.0.0.0/8 "this network"
		return true
	case ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127: // 100.64.0.0/10 shared address space
		return true
	case ip4[0] >= 240: // 240.0.0.0/4 reserved / broadcast
		return true
	}
	return false
}

// metadataIPs are cloud metadata endpoints outside RFC 1918 ranges.
var metadataIPs = []net.IP{
	net.ParseIP("169.254.169.254"), // AWS/GCP/Azure/OpenStack
	net.ParseIP("169.254.170.2"),   // AWS ECS task metadata
	net.ParseIP("100.100.100.200"), // Alibaba Cloud
	net.ParseIP("192.0.0.192"),     // Oracle Cloud legacy
	net.ParseIP("fd00:ec2::254"),   // AWS IPv6
}

// newImportDialContext returns the dial function of the import fetcher.
func newImportDialContext(allowPrivate bool) func(ctx context.Context, network, address string) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	if allowPrivate {
		return dialer.DialContext
	}
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, fmt.Errorf("import fetch: split dial address %q: %w", address, err)
		}
		resolved, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, fmt.Errorf("import fetch: resolve %q: %w", host, err)
		}
		var (
			blocked []net.IP
			lastErr error
		)
		for _, addr := range resolved {
			if blockedIP(addr.IP) {
				blocked = append(blocked, addr.IP)
				continue
			}
			connection, err := dialer.DialContext(ctx, network, net.JoinHostPort(addr.IP.String(), port))
			if err == nil {
				return connection, nil
			}
			lastErr = err
		}
		if lastErr != nil {
			return nil, lastErr
		}
		return nil, fmt.Errorf("import fetch: host %q resolves only to blocked addresses %v", host, blocked)
	}
}
