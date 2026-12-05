package links

// transportSpec is the protocol-independent transport description decoded from
// a share link. The same mihomo network/opts mapping serves VLESS, VMess and
// Trojan, so it lives here instead of being repeated per protocol.
type transportSpec struct {
	Network     string // raw link transport: tcp, ws, httpupgrade, grpc, h2, http, xhttp
	Host        string
	Path        string
	ServiceName string
	Mode        string
	HTTPUpgrade bool
}

// applyNetwork writes the mihomo network fields of spec into raw. allowHTTP
// enables the VMess-only HTTP/2-over-HTTP transport (network "http").
func applyNetwork(raw map[string]any, spec transportSpec, allowHTTP bool) *ParseError {
	network := normalizeNetwork(spec.Network)
	path := spec.Path
	if path == "" {
		path = "/"
	}
	switch network {
	case "", "tcp":
		raw["network"] = "tcp"
	case "ws":
		raw["network"] = "ws"
		opts := map[string]any{"path": path}
		if spec.Host != "" {
			opts["headers"] = map[string]any{"Host": spec.Host}
		}
		if spec.HTTPUpgrade {
			opts["v2ray-http-upgrade"] = true
		}
		raw["ws-opts"] = opts
	case "httpupgrade":
		raw["network"] = "ws"
		opts := map[string]any{
			"path":               path,
			"v2ray-http-upgrade": true,
		}
		if spec.Host != "" {
			opts["headers"] = map[string]any{"Host": spec.Host}
		}
		raw["ws-opts"] = opts
	case "grpc":
		raw["network"] = "grpc"
		if spec.ServiceName != "" {
			raw["grpc-opts"] = map[string]any{"grpc-service-name": spec.ServiceName}
		}
	case "h2":
		raw["network"] = "h2"
		opts := map[string]any{"path": path}
		if spec.Host != "" {
			opts["host"] = []string{spec.Host}
		}
		raw["h2-opts"] = opts
	case "xhttp":
		raw["network"] = "xhttp"
		opts := map[string]any{"path": path}
		if spec.Host != "" {
			opts["host"] = spec.Host
		}
		if spec.Mode != "" {
			opts["mode"] = spec.Mode
		}
		raw["xhttp-opts"] = opts
	case "http":
		if !allowHTTP {
			return &ParseError{Field: "type", Message: "HTTP transport is not supported for this protocol"}
		}
		raw["network"] = "http"
		opts := map[string]any{
			"method": "GET",
			"path":   []string{path},
		}
		if spec.Host != "" {
			opts["headers"] = map[string]any{"Host": []string{spec.Host}}
		}
		raw["http-opts"] = opts
	default:
		return &ParseError{
			Field:   "type",
			Message: "unsupported transport " + network,
			Hint:    "supported transports are tcp, ws, httpupgrade, grpc, h2 and xhttp",
		}
	}
	return nil
}

// normalizeNetwork folds the transport aliases used by different panels.
func normalizeNetwork(network string) string {
	switch network {
	case "", "tcp", "raw":
		return "tcp"
	case "ws":
		return "ws"
	case "httpupgrade":
		return "httpupgrade"
	case "grpc", "gun":
		return "grpc"
	case "h2", "http2", "http/2":
		return "h2"
	case "xhttp", "splithttp":
		return "xhttp"
	case "http":
		return "http"
	default:
		return network
	}
}
