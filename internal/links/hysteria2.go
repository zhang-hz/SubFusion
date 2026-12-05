package links

import (
	"net/url"

	"subfusion/internal/domain"
)

type hysteria2Parser struct {
	scheme string
}

// Scheme implements LinkParser.
func (p *hysteria2Parser) Scheme() string { return p.scheme }

// Parse implements LinkParser for hysteria2:// (and the hy2:// alias) links.
func (p *hysteria2Parser) Parse(raw string) (domain.Node, error) {
	scheme := p.scheme
	host, port, q, u, perr := parseHostPortURL(raw, scheme)
	if perr != nil {
		return domain.Node{}, perr
	}
	auth := linkAuth(u)
	if auth == "" {
		auth = queryFirst(q, "password", "auth", "auth-str")
	}
	if auth == "" {
		return domain.Node{}, &ParseError{Scheme: scheme, Field: "password", Message: "link has no auth password"}
	}
	m := map[string]any{
		"name":     linkName(u),
		"type":     "hysteria2",
		"server":   host,
		"port":     port,
		"password": auth,
	}
	if m["name"] == "" {
		m["name"] = host
	}
	setIf(m, "sni", queryFirst(q, "sni", "peer"))
	setIf(m, "obfs", queryFirst(q, "obfs"))
	setIf(m, "obfs-password", queryFirst(q, "obfs-password", "obfs_password"))
	setIf(m, "alpn", splitList(queryFirst(q, "alpn")))
	setIf(m, "up", queryFirst(q, "up"))
	setIf(m, "down", queryFirst(q, "down"))
	setIf(m, "ports", queryFirst(q, "mport", "ports"))
	setIf(m, "fingerprint", queryFirst(q, "pinSHA256", "pin-sha256", "fingerprint"))
	if insecure, ok := queryBool(q, "insecure", "allowInsecure", "skip-cert-verify"); ok && insecure {
		m["skip-cert-verify"] = true
	}
	return domain.Node{Raw: m}, nil
}

// linkAuth returns the decoded userinfo string of an authority-based link. A
// password component is joined with a colon because hysteria2/tuic auth strings
// may contain both parts.
func linkAuth(u *url.URL) string {
	if u.User == nil {
		return ""
	}
	user := u.User.Username()
	if pw, ok := u.User.Password(); ok {
		return user + ":" + pw
	}
	return user
}
