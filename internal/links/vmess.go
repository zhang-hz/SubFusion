package links

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"subfusion/internal/domain"
)

type vmessParser struct{}

// Scheme implements LinkParser.
func (p *vmessParser) Scheme() string { return "vmess" }

// Parse implements LinkParser for the standardized vmess://<base64 JSON> link.
func (p *vmessParser) Parse(raw string) (domain.Node, error) {
	link := strings.TrimSpace(raw)
	payload := link
	if i := strings.Index(link, "://"); i >= 0 {
		payload = link[i+3:]
		if !strings.EqualFold(link[:i], "vmess") {
			return domain.Node{}, &ParseError{Scheme: "vmess", Message: fmt.Sprintf("expected vmess scheme, got %q", link[:i])}
		}
	}
	var obj map[string]any
	if trimmed := strings.TrimSpace(payload); strings.HasPrefix(trimmed, "{") {
		if err := json.Unmarshal([]byte(trimmed), &obj); err != nil {
			return domain.Node{}, &ParseError{Scheme: "vmess", Message: "link JSON is invalid", Err: err}
		}
	} else {
		decoded, err := decodeBase64(payload)
		if err != nil {
			return domain.Node{}, &ParseError{Scheme: "vmess", Message: "link payload is not base64 JSON", Err: err}
		}
		if err := json.Unmarshal(decoded, &obj); err != nil {
			return domain.Node{}, &ParseError{Scheme: "vmess", Message: "link JSON is invalid", Err: err}
		}
	}

	add := jsonString(obj, "add")
	if add == "" {
		return domain.Node{}, &ParseError{Scheme: "vmess", Field: "add", Message: "link has no server address"}
	}
	port, err := jsonInt(obj, "port")
	if err != nil || port < 1 || port > 65535 {
		return domain.Node{}, &ParseError{Scheme: "vmess", Field: "port", Message: "link has an invalid port"}
	}
	uuid := jsonString(obj, "id")
	if uuid == "" {
		return domain.Node{}, &ParseError{Scheme: "vmess", Field: "id", Message: "link has no UUID"}
	}
	name := jsonString(obj, "ps")
	if name == "" {
		name = fmt.Sprintf("%s:%d", add, port)
	}
	alterID, perr := jsonIntOptional(obj, "aid")
	if perr != nil {
		return domain.Node{}, &ParseError{Scheme: "vmess", Field: "aid", Message: "link has an invalid alterId"}
	}
	m := map[string]any{
		"name":   name,
		"type":   "vmess",
		"server": add,
		"port":   port,
		"uuid":   uuid,
		"cipher": jsonStringDefault(obj, "auto", "scy"),
		"udp":    true,
	}
	if alterID != 0 {
		m["alterId"] = alterID
	}

	network := jsonString(obj, "net")
	headerType := strings.ToLower(jsonString(obj, "type"))
	if network == "" || strings.EqualFold(network, "tcp") {
		if headerType == "http" {
			// Xray's TCP+HTTP header obfuscation maps to mihomo's vmess
			// HTTP transport with GET requests.
			network = "http"
		}
	}
	serviceName := jsonString(obj, "path")
	if !strings.EqualFold(network, "grpc") {
		serviceName = ""
	}
	if err := applyNetwork(m, transportSpec{
		Network:     network,
		Host:        jsonString(obj, "host"),
		Path:        jsonString(obj, "path"),
		ServiceName: serviceName,
	}, true); err != nil {
		err.Scheme = "vmess"
		return domain.Node{}, err
	}

	if strings.EqualFold(jsonString(obj, "tls"), "tls") {
		m["tls"] = true
	}
	if sni := jsonString(obj, "sni"); sni != "" {
		m["servername"] = sni
	}
	if fp := jsonString(obj, "fp"); fp != "" {
		m["client-fingerprint"] = fp
	}
	if alpn := jsonStringList(obj, "alpn"); len(alpn) > 0 {
		m["alpn"] = alpn
	}
	if insecure, ok := jsonBool(obj, "allowInsecure", "skip-cert-verify"); ok && insecure {
		m["skip-cert-verify"] = true
	}
	return domain.Node{Raw: m}, nil
}

// jsonString returns the first non-empty string value among keys.
func jsonString(obj map[string]any, keys ...string) string {
	for _, key := range keys {
		switch v := obj[key].(type) {
		case string:
			if s := strings.TrimSpace(v); s != "" {
				return s
			}
		case json.Number:
			return v.String()
		case float64:
			return strconv.FormatFloat(v, 'f', -1, 64)
		}
	}
	return ""
}

// jsonStringDefault returns the first non-empty value among keys, or def.
func jsonStringDefault(obj map[string]any, def string, keys ...string) string {
	if v := jsonString(obj, keys...); v != "" {
		return v
	}
	return def
}

// jsonStringList decodes a JSON array or comma separated string.
func jsonStringList(obj map[string]any, key string) []string {
	switch v := obj[key].(type) {
	case string:
		return splitList(v)
	case []any:
		var out []string
		for _, item := range v {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out
	}
	return nil
}

// jsonInt decodes an integer JSON value; a missing value returns 0.
func jsonInt(obj map[string]any, key string) (int, error) {
	return jsonIntOptional(obj, key)
}

// jsonIntOptional decodes an integer JSON value; a missing value returns 0.
func jsonIntOptional(obj map[string]any, key string) (int, error) {
	switch v := obj[key].(type) {
	case nil:
		return 0, nil
	case float64:
		return int(v), nil
	case json.Number:
		n, err := v.Int64()
		return int(n), err
	case string:
		if strings.TrimSpace(v) == "" {
			return 0, nil
		}
		n, err := strconv.Atoi(strings.TrimSpace(v))
		return n, err
	}
	return 0, fmt.Errorf("unsupported value type %T", obj[key])
}

// jsonBool decodes a boolean JSON value; ok is false when absent.
func jsonBool(obj map[string]any, keys ...string) (value bool, ok bool) {
	for _, key := range keys {
		switch v := obj[key].(type) {
		case bool:
			return v, true
		case string:
			switch strings.ToLower(strings.TrimSpace(v)) {
			case "1", "true":
				return true, true
			case "0", "false":
				return false, true
			}
		case float64:
			return v != 0, true
		}
	}
	return false, false
}
