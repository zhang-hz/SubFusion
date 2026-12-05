package links

import (
	"strconv"
	"strings"

	"subfusion/internal/domain"
)

type ssrParser struct{}

// Scheme implements LinkParser.
func (p *ssrParser) Scheme() string { return "ssr" }

// Parse implements LinkParser for the legacy
// ssr://base64(host:port:protocol:method:obfs:base64(password)/?params) form.
func (p *ssrParser) Parse(raw string) (domain.Node, error) {
	link := strings.TrimSpace(raw)
	if !strings.HasPrefix(strings.ToLower(link), "ssr://") {
		return domain.Node{}, &ParseError{Scheme: "ssr", Message: "link does not start with ssr://"}
	}
	decoded, err := decodeBase64(link[len("ssr://"):])
	if err != nil {
		return domain.Node{}, &ParseError{Scheme: "ssr", Message: "link payload is not valid base64", Err: err}
	}
	text := string(decoded)
	main, rawQuery := text, ""
	if i := strings.Index(text, "/?"); i >= 0 {
		main, rawQuery = text[:i], text[i+2:]
	} else if i := strings.IndexByte(text, '?'); i >= 0 {
		main, rawQuery = text[:i], text[i+1:]
	}
	fields := strings.SplitN(main, ":", 6)
	if len(fields) != 6 {
		return domain.Node{}, &ParseError{Scheme: "ssr", Message: "link payload has no 6-field server record"}
	}
	server := strings.TrimSpace(fields[0])
	port, err := strconv.Atoi(strings.TrimSpace(fields[1]))
	if server == "" || err != nil || port < 1 || port > 65535 {
		return domain.Node{}, &ParseError{Scheme: "ssr", Field: "server", Message: "link has an invalid server/port"}
	}
	protocol := strings.TrimSpace(fields[2])
	method := strings.TrimSpace(fields[3])
	obfs := strings.TrimSpace(fields[4])
	password := decodeBase64Text(fields[5])
	if protocol == "" || method == "" || obfs == "" || password == "" {
		return domain.Node{}, &ParseError{Scheme: "ssr", Message: "link is missing protocol/method/obfs/password"}
	}
	params := map[string]string{}
	for _, part := range strings.Split(rawQuery, "&") {
		key, value, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		params[strings.ToLower(strings.TrimSpace(key))] = decodeBase64Text(value)
	}
	name := params["remarks"]
	if name == "" {
		name = server
	}
	m := map[string]any{
		"name":     name,
		"type":     "ssr",
		"server":   server,
		"port":     port,
		"cipher":   method,
		"password": password,
		"obfs":     obfs,
		"protocol": protocol,
	}
	setIf(m, "obfs-param", params["obfsparam"])
	setIf(m, "protocol-param", params["protoparam"])
	return domain.Node{Raw: m}, nil
}

// decodeBase64Text decodes a base64 field; plain text is returned unchanged so
// links with unencoded values still parse.
func decodeBase64Text(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if decoded, err := decodeBase64(value); err == nil {
		return string(decoded)
	}
	return value
}
