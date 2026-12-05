package links

import (
	"subfusion/internal/domain"
)

type anyTLSParser struct{}

// Scheme implements LinkParser.
func (p *anyTLSParser) Scheme() string { return "anytls" }

// Parse implements LinkParser for the commonly used anytls://password@host:port
// shape (there is no official standard share link; panels extend the Trojan
// style URI with AnyTLS query parameters).
func (p *anyTLSParser) Parse(raw string) (domain.Node, error) {
	host, port, q, u, perr := parseHostPortURL(raw, "anytls")
	if perr != nil {
		return domain.Node{}, perr
	}
	password := linkAuth(u)
	if password == "" {
		password = queryFirst(q, "password")
	}
	if password == "" {
		return domain.Node{}, &ParseError{Scheme: "anytls", Field: "password", Message: "link has no password"}
	}
	m := map[string]any{
		"name":     linkName(u),
		"type":     "anytls",
		"server":   host,
		"port":     port,
		"password": password,
	}
	if m["name"] == "" {
		m["name"] = host
	}
	setIf(m, "sni", queryFirst(q, "sni", "peer"))
	setIf(m, "client-fingerprint", queryFirst(q, "fp", "fingerprint"))
	setIf(m, "alpn", splitList(queryFirst(q, "alpn")))
	if insecure, ok := queryBool(q, "insecure", "allowInsecure", "skip-cert-verify"); ok && insecure {
		m["skip-cert-verify"] = true
	}
	if udp, ok := queryBool(q, "udp"); ok {
		m["udp"] = udp
	} else {
		m["udp"] = true
	}
	if n, err := queryInt(q, "idle-session-check-interval", "idle_session_check_interval"); err != nil {
		err.Scheme = "anytls"
		return domain.Node{}, err
	} else if n != 0 {
		m["idle-session-check-interval"] = n
	}
	if n, err := queryInt(q, "idle-session-timeout", "idle_session_timeout"); err != nil {
		err.Scheme = "anytls"
		return domain.Node{}, err
	} else if n != 0 {
		m["idle-session-timeout"] = n
	}
	if n, err := queryInt(q, "min-idle-session", "min_idle_session"); err != nil {
		err.Scheme = "anytls"
		return domain.Node{}, err
	} else if n != 0 {
		m["min-idle-session"] = n
	}
	return domain.Node{Raw: m}, nil
}
