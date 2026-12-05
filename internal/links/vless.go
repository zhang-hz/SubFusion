package links

import (
	"net/url"
	"strings"

	"subfusion/internal/domain"
)

type vlessParser struct{}

// Scheme implements LinkParser.
func (p *vlessParser) Scheme() string { return "vless" }

// Parse implements LinkParser for vless:// UUID links covering TCP, WS,
// gRPC, H2, XHTTP, TLS, REALITY, ECH, flow and encryption fields.
func (p *vlessParser) Parse(raw string) (domain.Node, error) {
	u, perr := parseShareURL(raw, "vless")
	if perr != nil {
		return domain.Node{}, perr
	}
	host, port, perr := hostPort(u)
	if perr != nil {
		perr.Scheme = "vless"
		return domain.Node{}, perr
	}
	q := u.Query()
	uuid := u.User.Username()
	if uuid == "" {
		// Some panels put the UUID in the password part.
		if _, pw := splitUserInfo(u); pw != "" {
			uuid = pw
		}
	}
	if uuid == "" {
		return domain.Node{}, &ParseError{Scheme: "vless", Field: "uuid", Message: "link has no UUID"}
	}

	m := map[string]any{
		"name":   linkName(u),
		"type":   "vless",
		"server": host,
		"port":   port,
		"uuid":   uuid,
		"udp":    true,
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
		Mode:        queryFirst(q, "mode"),
		HTTPUpgrade: false,
	}, false); err != nil {
		err.Scheme = "vless"
		return domain.Node{}, err
	}
	if headerType := strings.ToLower(queryFirst(q, "headerType", "header-type")); headerType != "" && headerType != "none" {
		if strings.EqualFold(network, "tcp") || network == "" {
			return domain.Node{}, &ParseError{
				Scheme:  "vless",
				Field:   "headerType",
				Message: "TCP header obfuscation is not supported by mihomo vless nodes",
				Hint:    "use ws, grpc, h2 or xhttp transport instead",
			}
		}
	}

	security := strings.ToLower(queryFirst(q, "security"))
	switch security {
	case "", "none":
	case "tls", "xtls":
		m["tls"] = true
	case "reality":
		m["tls"] = true
	default:
		return domain.Node{}, &ParseError{Scheme: "vless", Field: "security", Message: "unsupported security " + security}
	}

	setIf(m, "servername", queryFirst(q, "sni", "serverName", "server-name", "peer"))
	setIf(m, "client-fingerprint", queryFirst(q, "fp", "fingerprint"))
	setIf(m, "flow", queryFirst(q, "flow"))
	setIf(m, "encryption", queryFirst(q, "encryption"))
	setIf(m, "alpn", splitList(queryFirst(q, "alpn")))
	setIf(m, "packet-encoding", queryFirst(q, "packetEncoding", "packet-encoding"))
	if insecure, ok := queryBool(q, "allowInsecure", "insecure", "skip-cert-verify"); ok && insecure {
		m["skip-cert-verify"] = true
	}

	if pbk := queryFirst(q, "pbk", "publicKey", "public-key"); pbk != "" {
		m["tls"] = true
		reality := map[string]any{"public-key": pbk}
		setIf(reality, "short-id", queryFirst(q, "sid", "shortId", "short-id"))
		m["reality-opts"] = reality
	}
	if ech := queryFirst(q, "ech"); ech != "" {
		m["tls"] = true
		opts := map[string]any{"enable": true, "config": ech}
		setIf(opts, "query-server-name", queryFirst(q, "ech-server-name", "echServerName"))
		m["ech-opts"] = opts
	}
	if flow := strings.ToLower(queryFirst(q, "flow")); flow != "" {
		m["flow"] = flow
	}
	return domain.Node{Raw: m}, nil
}

// parseHostPortURL is shared by the authority-based parsers.
func parseHostPortURL(raw, scheme string) (host string, port int, q url.Values, u *url.URL, err *ParseError) {
	u, err = parseShareURL(raw, scheme)
	if err != nil {
		return "", 0, nil, nil, err
	}
	host, port, err = hostPort(u)
	if err != nil {
		err.Scheme = scheme
		return "", 0, nil, nil, err
	}
	return host, port, u.Query(), u, nil
}
