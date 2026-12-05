package links

import (
	"strings"

	"subfusion/internal/domain"
)

type trojanParser struct{}

// Scheme implements LinkParser.
func (p *trojanParser) Scheme() string { return "trojan" }

// Parse implements LinkParser for trojan://password@host:port links with the
// common ws/grpc/tls fields.
func (p *trojanParser) Parse(raw string) (domain.Node, error) {
	host, port, q, u, perr := parseHostPortURL(raw, "trojan")
	if perr != nil {
		return domain.Node{}, perr
	}
	password := u.User.Username()
	if pw, ok := u.User.Password(); ok {
		// Some panels encode "user:pass" in the userinfo; trojan authenticates
		// with the whole string.
		password = password + ":" + pw
	}
	if password == "" {
		password = queryFirst(q, "password")
	}
	if password == "" {
		return domain.Node{}, &ParseError{Scheme: "trojan", Field: "password", Message: "link has no password"}
	}
	m := map[string]any{
		"name":     linkName(u),
		"type":     "trojan",
		"server":   host,
		"port":     port,
		"password": password,
		"udp":      true,
	}
	if m["name"] == "" {
		m["name"] = host
	}
	network := queryFirst(q, "type", "network")
	if err := applyNetwork(m, transportSpec{
		Network:     network,
		Host:        queryFirst(q, "host"),
		Path:        queryFirst(q, "path"),
		ServiceName: queryFirst(q, "serviceName", "service_name", "grpc-service-name"),
	}, false); err != nil {
		err.Scheme = "trojan"
		return domain.Node{}, err
	}
	setIf(m, "sni", queryFirst(q, "sni", "peer"))
	setIf(m, "alpn", splitList(queryFirst(q, "alpn")))
	setIf(m, "client-fingerprint", queryFirst(q, "fp", "fingerprint"))
	if insecure, ok := queryBool(q, "allowInsecure", "insecure", "skip-cert-verify"); ok && insecure {
		m["skip-cert-verify"] = true
	}
	security := strings.ToLower(queryFirst(q, "security"))
	if security == "xtls" || security == "reality" {
		return domain.Node{}, &ParseError{
			Scheme:  "trojan",
			Field:   "security",
			Message: "trojan REALITY/XTLS links are not supported",
		}
	}
	return domain.Node{Raw: m}, nil
}
