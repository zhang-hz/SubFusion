package dnsfusion

import (
	"net"
	"net/url"
	"strings"
)

// dnsServer is the parsed address part of one DNS server entry. raw keeps the
// original entry untouched: generated output must not normalize user-visible
// server strings.
type dnsServer struct {
	raw    string
	host   string
	port   int
	hasNet bool // whether host/port carry a network address
}

// dnsServerDefaults maps a scheme to the port used when the entry omits it.
var dnsServerDefaults = map[string]int{
	"udp":   53,
	"tcp":   53,
	"tls":   853,
	"https": 443,
	"h3":    443,
	"quic":  784,
}

// parseDNSServer extracts the host and port of one mihomo DNS server entry.
// Fragments (#group, #RULES, #h3=true) are ignored here but preserved in raw.
func parseDNSServer(raw string) dnsServer {
	s := raw
	if i := strings.IndexByte(s, '#'); i >= 0 {
		s = s[:i]
	}
	s = strings.TrimSpace(s)
	srv := dnsServer{raw: raw}
	if s == "" {
		return srv
	}

	if i := strings.Index(s, "://"); i >= 0 {
		scheme := strings.ToLower(strings.TrimSpace(s[:i]))
		rest := s[i+3:]
		if scheme == "https" || scheme == "h3" || scheme == "http" {
			if u, err := url.Parse(s); err == nil && u.Host != "" {
				host, port := splitHostPort(u.Host, dnsServerDefaults[scheme])
				srv.host, srv.port, srv.hasNet = host, port, true
				return srv
			}
			return srv
		}
		switch scheme {
		case "udp", "tcp", "tls", "quic":
			host, port := splitHostPort(rest, dnsServerDefaults[scheme])
			srv.host, srv.port, srv.hasNet = host, port, true
		case "system":
			return srv
		}
		return srv
	}

	if strings.EqualFold(s, "system") {
		return srv
	}
	host, port := splitHostPort(s, 0)
	srv.host, srv.port, srv.hasNet = host, port, true
	return srv
}

// splitHostPort parses "host:port", "[v6]:port" and naked host forms. A zero
// defaultPort means the entry has no port when it is not explicit.
func splitHostPort(value string, defaultPort int) (string, int) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", 0
	}
	if host, portText, err := net.SplitHostPort(value); err == nil {
		port := atoiOrZero(portText)
		return normalizeHost(host), port
	}
	// IPv6 literal without brackets.
	if strings.Count(value, ":") > 1 && isIP(value) {
		return normalizeHost(value), defaultPort
	}
	return normalizeHost(value), defaultPort
}

func normalizeHost(host string) string {
	host = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(host), "["), "]")
	return strings.ToLower(host)
}

func atoiOrZero(text string) int {
	var n int
	for _, r := range text {
		if r < '0' || r > '9' {
			return 0
		}
		n = n*10 + int(r-'0')
	}
	return n
}

// listenAddress is one parsed "dns.listen" value.
type listenAddress struct {
	host string
	port int
}

// parseListen parses the configured DNS listener. An empty or malformed value
// disables self-listen detection.
func parseListen(raw string) listenAddress {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return listenAddress{}
	}
	host, portText, err := net.SplitHostPort(raw)
	if err != nil {
		// Accept ":7874" and "7874".
		if strings.HasPrefix(raw, ":") {
			return listenAddress{port: atoiOrZero(raw[1:])}
		}
		if isIP(raw) {
			return listenAddress{host: normalizeHost(raw)}
		}
		return listenAddress{}
	}
	return listenAddress{host: normalizeHost(host), port: atoiOrZero(portText)}
}

// isSelfListen reports whether one proxy-server-nameserver entry points at the
// source's own DNS listener: a loopback or wildcard host on the configured
// dns.listen port. Such entries must be dereferenced, never copied into the
// generated global resolver list, otherwise node lookups would loop back into a
// pipeline that belongs to another source after fusion.
func (s *sourceDNS) isSelfListen(entry string) bool {
	if s.listen.port == 0 {
		return false
	}
	srv := parseDNSServer(entry)
	if !srv.hasNet || srv.port != s.listen.port {
		return false
	}
	return hostIsLoopbackOrWildcard(srv.host)
}

func hostIsLoopbackOrWildcard(host string) bool {
	if host == "" || host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	return ip.IsLoopback() || ip.IsUnspecified()
}

// isPureIPDefaultNameserver reports whether one default-nameserver entry is
// acceptable to mihomo: a pure IP address (optionally with a scheme and port)
// or the special "system" value. mihomo rejects hostnames and dhcp:// interface
// forms there because default-nameserver resolves the other nameservers.
func isPureIPDefaultNameserver(entry string) bool {
	entry = strings.TrimSpace(entry)
	if entry == "" {
		return false
	}
	base := entry
	if i := strings.IndexByte(base, '#'); i >= 0 {
		base = base[:i]
	}
	base = strings.TrimSpace(base)
	if strings.EqualFold(base, "system") {
		return true
	}
	srv := parseDNSServer(entry)
	if !srv.hasNet {
		return false
	}
	if srv.host == "" {
		return false
	}
	return isIP(srv.host)
}

// asObject decodes one decoded YAML mapping value into map[string]any.
func asObject(value any) map[string]any {
	switch v := value.(type) {
	case map[string]any:
		return v
	case map[any]any:
		out := make(map[string]any, len(v))
		for key, item := range v {
			if text, ok := key.(string); ok {
				out[text] = item
			}
		}
		return out
	}
	return nil
}

// asStrings normalizes one decoded YAML value to an ordered string slice. A
// scalar is accepted as a single entry because mihomo accepts both forms.
func asStrings(value any) []string {
	switch v := value.(type) {
	case nil:
		return nil
	case string:
		return []string{v}
	case []string:
		return append([]string(nil), v...)
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if text, ok := item.(string); ok {
				out = append(out, text)
			}
		}
		return out
	}
	return nil
}

// asBool decodes one decoded YAML boolean value.
func asBool(value any) bool {
	b, _ := value.(bool)
	return b
}

// asString decodes one decoded YAML scalar string value.
func asString(value any) string {
	text, _ := value.(string)
	return text
}
