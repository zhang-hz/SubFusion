package links

import (
	"subfusion/internal/domain"
)

type tuicParser struct{}

// Scheme implements LinkParser.
func (p *tuicParser) Scheme() string { return "tuic" }

// Parse implements LinkParser for tuic:// links. TUIC v5 uses
// uuid:password@host, TUIC v4 uses a single token@host.
func (p *tuicParser) Parse(raw string) (domain.Node, error) {
	host, port, q, u, perr := parseHostPortURL(raw, "tuic")
	if perr != nil {
		return domain.Node{}, perr
	}
	m := map[string]any{
		"name":   linkName(u),
		"type":   "tuic",
		"server": host,
		"port":   port,
	}
	if m["name"] == "" {
		m["name"] = host
	}
	user, password := splitUserInfo(u)
	switch {
	case password != "":
		m["uuid"] = user
		m["password"] = password
	case user != "":
		m["token"] = user
	}
	if token := queryFirst(q, "token"); token != "" {
		m["token"] = token
	}
	if user != "" && queryFirst(q, "uuid") != "" {
		m["uuid"] = queryFirst(q, "uuid")
	}
	if pw := queryFirst(q, "password"); pw != "" {
		m["password"] = pw
	}
	if _, ok := m["token"]; !ok {
		if _, ok := m["uuid"]; !ok {
			return domain.Node{}, &ParseError{Scheme: "tuic", Field: "uuid", Message: "link has neither token nor uuid/password"}
		}
	}

	setIf(m, "sni", queryFirst(q, "sni", "peer"))
	setIf(m, "alpn", splitList(queryFirst(q, "alpn")))
	setIf(m, "congestion-controller", queryFirst(q, "congestion_control", "congestion-control"))
	setIf(m, "udp-relay-mode", queryFirst(q, "udp_relay_mode", "udp-relay-mode"))
	if v, ok := queryBool(q, "reduce_rtt", "reduce-rtt"); ok {
		m["reduce-rtt"] = v
	}
	if v, ok := queryBool(q, "disable_sni", "disable-sni"); ok {
		m["disable-sni"] = v
	}
	if insecure, ok := queryBool(q, "insecure", "allow_insecure", "allowInsecure", "skip-cert-verify"); ok && insecure {
		m["skip-cert-verify"] = true
	}
	if n, err := queryInt(q, "heartbeat_interval", "heartbeat-interval"); err != nil {
		err.Scheme = "tuic"
		return domain.Node{}, err
	} else if n != 0 {
		m["heartbeat-interval"] = n
	}
	if n, err := queryInt(q, "max_udp_relay_packet_size", "max-udp-relay-packet-size"); err != nil {
		err.Scheme = "tuic"
		return domain.Node{}, err
	} else if n != 0 {
		m["max-udp-relay-packet-size"] = n
	}
	return domain.Node{Raw: m}, nil
}
