package links

import (
	"net"
	"net/url"
	"strconv"
	"strings"

	"subfusion/internal/domain"
)

type shadowsocksParser struct{}

// Scheme implements LinkParser.
func (p *shadowsocksParser) Scheme() string { return "ss" }

// Parse implements LinkParser for the SIP002 shadowsocks link and the legacy
// ss://base64(method:password@host:port) form, including common plugins.
func (p *shadowsocksParser) Parse(raw string) (domain.Node, error) {
	link := strings.TrimSpace(raw)
	if !strings.HasPrefix(strings.ToLower(link), "ss://") {
		return domain.Node{}, &ParseError{Scheme: "ss", Message: "link does not start with ss://"}
	}
	body := link[len("ss://"):]

	name := ""
	if i := strings.IndexByte(body, '#'); i >= 0 {
		if decoded, err := url.PathUnescape(body[i+1:]); err == nil {
			name = strings.TrimSpace(decoded)
		} else {
			name = strings.TrimSpace(body[i+1:])
		}
		body = body[:i]
	}
	rawQuery := ""
	if i := strings.IndexByte(body, '?'); i >= 0 {
		rawQuery = body[i+1:]
		body = body[:i]
	}
	body = strings.TrimSuffix(body, "/")

	userinfo, hostport := "", ""
	if at := strings.LastIndexByte(body, '@'); at >= 0 {
		userinfo = body[:at]
		hostport = body[at+1:]
		decodedUserinfo := userinfo
		if unescaped, err := url.PathUnescape(userinfo); err == nil {
			decodedUserinfo = unescaped
		}
		if decoded, err := decodeBase64(decodedUserinfo); err == nil && strings.ContainsRune(string(decoded), ':') {
			userinfo = string(decoded)
		} else {
			userinfo = decodedUserinfo
		}
	} else {
		decoded, err := decodeBase64(body)
		if err != nil {
			return domain.Node{}, &ParseError{Scheme: "ss", Message: "legacy ss link is not valid base64", Err: err}
		}
		decodedText := string(decoded)
		at := strings.LastIndexByte(decodedText, '@')
		if at < 0 {
			return domain.Node{}, &ParseError{Scheme: "ss", Message: "legacy ss link has no host"}
		}
		userinfo, hostport = decodedText[:at], decodedText[at+1:]
	}
	method, password, ok := strings.Cut(userinfo, ":")
	if !ok || method == "" || password == "" {
		return domain.Node{}, &ParseError{Scheme: "ss", Field: "method", Message: "link has no method/password pair"}
	}
	host, port, err := splitHostPort(hostport)
	if err != nil {
		return domain.Node{}, &ParseError{Scheme: "ss", Field: "server", Message: err.Error(), Err: err}
	}
	if name == "" {
		name = host
	}
	m := map[string]any{
		"name":     name,
		"type":     "ss",
		"server":   host,
		"port":     port,
		"cipher":   method,
		"password": password,
		"udp":      true,
	}
	if rawQuery != "" {
		plugin, opts, perr := parseSSPlugin(rawQuery)
		if perr != nil {
			return domain.Node{}, perr
		}
		if plugin != "" {
			m["plugin"] = plugin
			if len(opts) > 0 {
				m["plugin-opts"] = opts
			}
		}
	}
	return domain.Node{Raw: m}, nil
}

// splitHostPort parses "host:port", including bracketed IPv6 literals.
func splitHostPort(hostport string) (string, int, error) {
	hostport = strings.TrimSpace(strings.TrimSuffix(hostport, "/"))
	host, portText, err := net.SplitHostPort(hostport)
	if err != nil {
		// Tolerate a missing bracket around an IPv6 literal by splitting at the
		// last colon.
		if i := strings.LastIndexByte(hostport, ':'); i > 0 {
			host, portText = hostport[:i], hostport[i+1:]
		} else {
			return "", 0, err
		}
	}
	host = strings.Trim(host, "[]")
	if host == "" {
		return "", 0, &ParseError{Field: "server", Message: "link has an empty host"}
	}
	port, err := strconv.Atoi(strings.TrimSpace(portText))
	if err != nil || port < 1 || port > 65535 {
		return "", 0, &ParseError{Field: "port", Message: "link has an invalid port"}
	}
	return host, port, nil
}

// parseSSPlugin decodes the SIP002 "plugin" query parameter. Go's
// url.ParseQuery rejects unescaped semicolons, so the raw query string is
// scanned instead.
func parseSSPlugin(rawQuery string) (string, map[string]any, *ParseError) {
	value := ""
	for _, part := range strings.Split(rawQuery, "&") {
		if !strings.HasPrefix(part, "plugin=") {
			continue
		}
		value = strings.TrimPrefix(part, "plugin=")
		if decoded, err := url.QueryUnescape(value); err == nil {
			value = decoded
		}
		break
	}
	if strings.TrimSpace(value) == "" {
		return "", nil, nil
	}
	parts := strings.Split(value, ";")
	base := strings.ToLower(strings.TrimSpace(parts[0]))
	kv := map[string]string{}
	flags := map[string]bool{}
	for _, part := range parts[1:] {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if key, val, ok := strings.Cut(part, "="); ok {
			kv[strings.ToLower(strings.TrimSpace(key))] = strings.TrimSpace(val)
		} else {
			flags[strings.ToLower(part)] = true
		}
	}
	switch base {
	case "obfs-local", "simple-obfs", "obfs":
		opts := map[string]any{"mode": "http"}
		if mode := kv["obfs"]; mode != "" {
			opts["mode"] = mode
		}
		if host := firstNonEmpty(kv["obfs-host"], kv["host"]); host != "" {
			opts["host"] = host
		}
		return "obfs", opts, nil
	case "v2ray-plugin":
		opts := map[string]any{"mode": "websocket"}
		if flags["tls"] {
			opts["tls"] = true
		}
		if flags["mux"] {
			opts["mux"] = true
		}
		if host := kv["host"]; host != "" {
			opts["host"] = host
		}
		if path := kv["path"]; path != "" {
			opts["path"] = path
		}
		return "v2ray-plugin", opts, nil
	default:
		if base == "" {
			return "", nil, nil
		}
		opts := make(map[string]any, len(kv)+len(flags))
		for key, val := range kv {
			opts[key] = val
		}
		for key := range flags {
			opts[key] = true
		}
		return base, opts, nil
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
