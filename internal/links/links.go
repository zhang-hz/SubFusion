// Package links parses proxy share links into the raw mihomo node mappings
// consumed by the source parser and the node pipeline.
//
// A parser only translates one link into one mapping; naming, filtering,
// grouping and reference rewriting belong to the node pipeline. Parsers keep
// unknown protocol fields out of the result on purpose: the raw mapping is
// later emitted into a mihomo configuration, so only fields mihomo understands
// are produced. Failure details are reported as SRC_LINK diagnostics with a
// stable scheme/field location.
package links

import (
	"encoding/base64"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"subfusion/internal/domain"
)

// CodeLink is the stable diagnostic code for share-link parse failures.
const CodeLink domain.DiagnosticCode = "SRC_LINK"

// LinkParser converts one share link into a raw mihomo proxy mapping.
type LinkParser interface {
	Scheme() string
	Parse(raw string) (domain.Node, error)
}

// ParseError describes one invalid share link. Scheme and Field are part of the
// diagnostic contract; they identify the protocol and the offending component
// without echoing secrets from the link.
type ParseError struct {
	Scheme  string
	Field   string
	Message string
	Hint    string
	Err     error
}

// Error implements error.
func (e *ParseError) Error() string {
	if e.Field != "" {
		return fmt.Sprintf("%s link field %q: %s", e.Scheme, e.Field, e.Message)
	}
	return fmt.Sprintf("%s link: %s", e.Scheme, e.Message)
}

// Unwrap exposes the wrapped cause, if any.
func (e *ParseError) Unwrap() error { return e.Err }

// Diagnostic renders the error as a source-scoped diagnostic. line is the
// 1-based line of the link list, or 0 when unknown.
func (e *ParseError) Diagnostic(line int) domain.Diagnostic {
	loc := domain.Location{}
	if line > 0 {
		loc["line"] = line
	}
	if e.Scheme != "" {
		loc["scheme"] = e.Scheme
	}
	if e.Field != "" {
		loc["field"] = e.Field
	}
	return domain.Diagnostic{
		Severity: domain.SeverityError,
		Code:     CodeLink,
		Scope:    domain.ScopeSource,
		Location: loc,
		Message:  e.Message,
		Hint:     e.Hint,
	}
}

// Registry dispatches share links to the parser registered for their scheme.
// The zero value is not usable; use NewRegistry.
type Registry struct {
	parsers map[string]LinkParser
}

// NewRegistry returns a registry with every supported protocol registered.
func NewRegistry() *Registry {
	r := &Registry{parsers: make(map[string]LinkParser)}
	r.Register(&vlessParser{})
	r.Register(&anyTLSParser{})
	r.Register(&vmessParser{})
	r.Register(&trojanParser{})
	r.Register(&hysteria2Parser{scheme: "hysteria2"})
	r.Register(&hysteria2Parser{scheme: "hy2"})
	r.Register(&tuicParser{})
	r.Register(&shadowsocksParser{})
	r.Register(&ssrParser{})
	return r
}

// Register adds one parser. A nil parser or empty scheme is ignored.
func (r *Registry) Register(p LinkParser) {
	if p == nil || strings.TrimSpace(p.Scheme()) == "" {
		return
	}
	r.parsers[strings.ToLower(strings.TrimSpace(p.Scheme()))] = p
}

// Parse dispatches raw to the parser of its scheme. The scheme is matched
// case-insensitively; unknown schemes and malformed links return *ParseError.
func (r *Registry) Parse(raw string) (domain.Node, error) {
	link := strings.TrimSpace(raw)
	if link == "" {
		return domain.Node{}, &ParseError{Message: "link is empty"}
	}
	scheme, _ := splitScheme(link)
	if scheme == "" {
		return domain.Node{}, &ParseError{Message: "link has no scheme prefix", Hint: "expected a share link such as vless:// or ss://"}
	}
	p, ok := r.parsers[scheme]
	if !ok {
		return domain.Node{}, &ParseError{
			Scheme:  scheme,
			Message: fmt.Sprintf("unsupported link scheme %q", scheme),
			Hint:    "only vless, anytls, vmess, trojan, hysteria2, tuic, ss and ssr links are supported",
		}
	}
	node, err := p.Parse(link)
	if err != nil {
		if pe, ok := err.(*ParseError); ok {
			if pe.Scheme == "" {
				pe.Scheme = scheme
			}
			return domain.Node{}, pe
		}
		return domain.Node{}, &ParseError{Scheme: scheme, Message: err.Error(), Err: err}
	}
	return node, nil
}

// splitScheme splits "scheme://rest" into its lower-cased scheme and rest.
func splitScheme(link string) (string, string) {
	i := strings.Index(link, "://")
	if i <= 0 {
		return "", ""
	}
	return strings.ToLower(link[:i]), link[i+len("://"):]
}

// parseShareURL parses a standard authority-based share link and verifies its
// scheme.
func parseShareURL(link, scheme string) (*url.URL, *ParseError) {
	u, err := url.Parse(strings.TrimSpace(link))
	if err != nil {
		return nil, &ParseError{Scheme: scheme, Message: "link is not a valid URL", Err: err}
	}
	if !strings.EqualFold(u.Scheme, scheme) {
		return nil, &ParseError{Scheme: scheme, Message: fmt.Sprintf("expected %s scheme, got %q", scheme, u.Scheme)}
	}
	if u.Hostname() == "" {
		return nil, &ParseError{Scheme: scheme, Field: "server", Message: "link has no server address"}
	}
	return u, nil
}

// hostPort returns the validated server host and port of a share link.
func hostPort(u *url.URL) (string, int, *ParseError) {
	host := u.Hostname()
	if host == "" {
		return "", 0, &ParseError{Field: "server", Message: "link has no server address"}
	}
	portText := u.Port()
	if portText == "" {
		return "", 0, &ParseError{Field: "port", Message: "link has no port"}
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return "", 0, &ParseError{Field: "port", Message: fmt.Sprintf("invalid port %q", portText)}
	}
	return host, port, nil
}

// queryFirst returns the first non-empty query value among names.
func queryFirst(q url.Values, names ...string) string {
	for _, name := range names {
		if v := strings.TrimSpace(q.Get(name)); v != "" {
			return v
		}
	}
	return ""
}

// queryBool parses a boolean query value. ok is false when absent.
func queryBool(q url.Values, names ...string) (value bool, ok bool) {
	for _, name := range names {
		v := strings.TrimSpace(strings.ToLower(q.Get(name)))
		if v == "" {
			continue
		}
		switch v {
		case "1", "true", "yes":
			return true, true
		case "0", "false", "no":
			return false, true
		}
	}
	return false, false
}

// queryInt parses an integer query value.
func queryInt(q url.Values, names ...string) (int, *ParseError) {
	for _, name := range names {
		v := strings.TrimSpace(q.Get(name))
		if v == "" {
			continue
		}
		n, err := strconv.Atoi(v)
		if err != nil {
			return 0, &ParseError{Field: name, Message: fmt.Sprintf("invalid integer %q", v)}
		}
		return n, nil
	}
	return 0, nil
}

// splitList splits a comma separated list, dropping empty entries.
func splitList(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	var out []string
	for _, part := range strings.Split(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// linkName returns the decoded fragment of a link.
func linkName(u *url.URL) string {
	return strings.TrimSpace(u.Fragment)
}

// decodeBase64 decodes s with the base64 variants seen in share links. The
// function tolerates embedded whitespace and missing padding.
func decodeBase64(s string) ([]byte, error) {
	compact := strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\r', '\n':
			return -1
		}
		return r
	}, s)
	compact = strings.TrimSpace(compact)
	if compact == "" {
		return nil, fmt.Errorf("empty base64 payload")
	}
	encodings := []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	}
	var lastErr error
	for _, enc := range encodings {
		if b, err := enc.DecodeString(compact); err == nil {
			return b, nil
		} else {
			lastErr = err
		}
	}
	return nil, lastErr
}

// setIf adds key to m only when value is meaningful (non-empty string, true
// bool, non-zero int). It keeps the raw mappings free of empty placeholders
// that mihomo would have to ignore.
func setIf(m map[string]any, key string, value any) {
	switch v := value.(type) {
	case nil:
		return
	case string:
		if v == "" {
			return
		}
	case bool:
		if !v {
			return
		}
	case int:
		if v == 0 {
			return
		}
	case []string:
		if len(v) == 0 {
			return
		}
	}
	m[key] = value
}

// splitUserInfo splits link userinfo into its two decoded components. A link
// without a password component has an empty password.
func splitUserInfo(u *url.URL) (user, password string) {
	if u.User == nil {
		return "", ""
	}
	user = u.User.Username()
	if pw, ok := u.User.Password(); ok {
		password = pw
	}
	return user, password
}
