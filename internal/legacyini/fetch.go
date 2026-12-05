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
		return nil, errors.New(githubmirror.ScrubURL(err.Error(), effective))
	}
	return content, err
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
