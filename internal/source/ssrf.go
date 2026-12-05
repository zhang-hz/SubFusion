package source

import (
	"context"
	"fmt"
	"net"
	"time"
)

// BlockedAddressError reports a target whose resolved addresses are all
// non-public (private, loopback, link-local, metadata or otherwise special).
type BlockedAddressError struct {
	Host string
	IPs  []net.IP
}

// Error implements error.
func (e *BlockedAddressError) Error() string {
	if len(e.IPs) == 0 {
		return fmt.Sprintf("target host %q does not resolve to a public address", e.Host)
	}
	return fmt.Sprintf("target host %q resolves only to blocked addresses %v", e.Host, e.IPs)
}

// metadataIPs are cloud metadata endpoints that live outside RFC 1918 ranges
// and therefore need explicit entries.
var metadataIPs = []net.IP{
	net.ParseIP("169.254.169.254"), // AWS/GCP/Azure/OpenStack
	net.ParseIP("169.254.170.2"),   // AWS ECS task metadata
	net.ParseIP("100.100.100.200"), // Alibaba Cloud
	net.ParseIP("192.0.0.192"),     // Oracle Cloud legacy
	net.ParseIP("fd00:ec2::254"),   // AWS IPv6
}

// blockedIP reports whether ip may not be fetched by default.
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

// newDialContext returns the transport dial function used by the fetcher. When
// allowPrivate is false every resolved address is validated first and the
// validated literal IP is dialed directly, so a DNS answer cannot change
// between validation and connection (DNS rebinding).
func newDialContext(allowPrivate bool) func(ctx context.Context, network, address string) (net.Conn, error) {
	dialer := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	if allowPrivate {
		return dialer.DialContext
	}
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, fmt.Errorf("source fetch: split dial address %q: %w", address, err)
		}
		resolved, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, fmt.Errorf("source fetch: resolve %q: %w", host, err)
		}
		blocked := make([]net.IP, 0, len(resolved))
		var lastErr error
		for _, addr := range resolved {
			if blockedIP(addr.IP) {
				blocked = append(blocked, addr.IP)
				continue
			}
			conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(addr.IP.String(), port))
			if err == nil {
				return conn, nil
			}
			lastErr = err
		}
		if lastErr != nil {
			return nil, lastErr
		}
		return nil, &BlockedAddressError{Host: host, IPs: blocked}
	}
}
