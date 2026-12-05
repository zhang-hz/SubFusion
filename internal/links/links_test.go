package links

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"testing"

	"subfusion/internal/domain"
)

// mustParse parses raw through the default registry and fails the test on error.
func mustParse(t *testing.T, raw string) domain.Node {
	t.Helper()
	node, err := NewRegistry().Parse(raw)
	if err != nil {
		t.Fatalf("Parse(%q) = %v", raw, err)
	}
	if node.Raw == nil {
		t.Fatalf("Parse(%q) returned no raw mapping", raw)
	}
	return node
}

func rawString(t *testing.T, node domain.Node, key string) string {
	t.Helper()
	v, ok := node.Raw[key]
	if !ok {
		t.Fatalf("raw[%q] missing in %+v", key, node.Raw)
	}
	s, ok := v.(string)
	if !ok {
		t.Fatalf("raw[%q] = %T, want string", key, v)
	}
	return s
}

func rawInt(t *testing.T, node domain.Node, key string) int {
	t.Helper()
	v, ok := node.Raw[key]
	if !ok {
		t.Fatalf("raw[%q] missing in %+v", key, node.Raw)
	}
	n, ok := v.(int)
	if !ok {
		t.Fatalf("raw[%q] = %T, want int", key, v)
	}
	return n
}

func rawMap(t *testing.T, node domain.Node, key string) map[string]any {
	t.Helper()
	v, ok := node.Raw[key]
	if !ok {
		t.Fatalf("raw[%q] missing in %+v", key, node.Raw)
	}
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("raw[%q] = %T, want map", key, v)
	}
	return m
}

func TestVLESSRealityVision(t *testing.T) {
	node := mustParse(t, "vless://11111111-1111-1111-1111-111111111111@node.example.test:443?type=tcp&security=reality&pbk=public-key&sid=0123abcd&fp=chrome&sni=www.example.com&flow=xtls-rprx-vision&alpn=h2,http/1.1#%F0%9F%87%AD%F0%9F%87%B0%20HK")
	if got, want := rawString(t, node, "name"), "🇭🇰 HK"; got != want {
		t.Errorf("name = %q, want %q", got, want)
	}
	if got := rawString(t, node, "uuid"); got != "11111111-1111-1111-1111-111111111111" {
		t.Errorf("uuid = %q", got)
	}
	if got := rawInt(t, node, "port"); got != 443 {
		t.Errorf("port = %d", got)
	}
	if got := rawString(t, node, "network"); got != "tcp" {
		t.Errorf("network = %q", got)
	}
	if node.Raw["tls"] != true {
		t.Errorf("tls not enabled: %+v", node.Raw)
	}
	if got := rawString(t, node, "flow"); got != "xtls-rprx-vision" {
		t.Errorf("flow = %q", got)
	}
	reality := rawMap(t, node, "reality-opts")
	if reality["public-key"] != "public-key" || reality["short-id"] != "0123abcd" {
		t.Errorf("reality-opts = %+v", reality)
	}
	if got := rawString(t, node, "client-fingerprint"); got != "chrome" {
		t.Errorf("client-fingerprint = %q", got)
	}
	if got := rawString(t, node, "servername"); got != "www.example.com" {
		t.Errorf("servername = %q", got)
	}
	alpn, _ := node.Raw["alpn"].([]string)
	if len(alpn) != 2 || alpn[0] != "h2" {
		t.Errorf("alpn = %v", node.Raw["alpn"])
	}
}

func TestVLESSTransports(t *testing.T) {
	ws := mustParse(t, "vless://uuid@ws.example.test:443?type=ws&security=tls&host=cdn.example.com&path=%2Fws&sni=ws.example.test#WS")
	opts := rawMap(t, ws, "ws-opts")
	if opts["path"] != "/ws" {
		t.Errorf("ws path = %v", opts["path"])
	}
	headers, _ := opts["headers"].(map[string]any)
	if headers["Host"] != "cdn.example.com" {
		t.Errorf("ws host header = %v", opts["headers"])
	}

	grpc := mustParse(t, "vless://uuid@grpc.example.test:443?type=grpc&security=tls&serviceName=gun&sni=grpc.example.test#GRPC")
	if got := rawString(t, grpc, "network"); got != "grpc" {
		t.Errorf("network = %q", got)
	}
	grpcOpts := rawMap(t, grpc, "grpc-opts")
	if grpcOpts["grpc-service-name"] != "gun" {
		t.Errorf("grpc-opts = %+v", grpcOpts)
	}

	h2 := mustParse(t, "vless://uuid@h2.example.test:443?type=h2&security=tls&host=h2.example.com&path=%2Fh2#H2")
	if got := rawString(t, h2, "network"); got != "h2" {
		t.Errorf("network = %q", got)
	}
	h2Opts := rawMap(t, h2, "h2-opts")
	hosts, _ := h2Opts["host"].([]string)
	if len(hosts) != 1 || hosts[0] != "h2.example.com" {
		t.Errorf("h2 hosts = %v", h2Opts["host"])
	}

	xhttp := mustParse(t, "vless://uuid@x.example.test:443?type=xhttp&security=tls&path=%2Fx&host=cdn.example.com&mode=auto&ech=QUJD&ech-server-name=ech.example.com&encryption=none#XHTTP")
	if got := rawString(t, xhttp, "network"); got != "xhttp" {
		t.Errorf("network = %q", got)
	}
	xopts := rawMap(t, xhttp, "xhttp-opts")
	if xopts["path"] != "/x" || xopts["host"] != "cdn.example.com" || xopts["mode"] != "auto" {
		t.Errorf("xhttp-opts = %+v", xopts)
	}
	ech := rawMap(t, xhttp, "ech-opts")
	if ech["enable"] != true || ech["config"] != "QUJD" || ech["query-server-name"] != "ech.example.com" {
		t.Errorf("ech-opts = %+v", ech)
	}
	if got := rawString(t, xhttp, "encryption"); got != "none" {
		t.Errorf("encryption = %q", got)
	}
}

func TestVLESSHTTPUpgrade(t *testing.T) {
	node := mustParse(t, "vless://uuid@hu.example.test:443?type=httpupgrade&security=tls&host=cdn.example.com&path=%2Fup#HU")
	if got := rawString(t, node, "network"); got != "ws" {
		t.Errorf("network = %q, want ws", got)
	}
	opts := rawMap(t, node, "ws-opts")
	if opts["v2ray-http-upgrade"] != true {
		t.Errorf("ws-opts = %+v", opts)
	}
}

func TestAnyTLS(t *testing.T) {
	node := mustParse(t, "anytls://secret-password@any.example.test:443?sni=any.example.test&insecure=1&alpn=h2,http/1.1&fp=chrome&idle_session_check_interval=30#Any")
	if got := rawString(t, node, "password"); got != "secret-password" {
		t.Errorf("password = %q", got)
	}
	if node.Raw["skip-cert-verify"] != true {
		t.Errorf("skip-cert-verify missing: %+v", node.Raw)
	}
	if got := rawString(t, node, "client-fingerprint"); got != "chrome" {
		t.Errorf("client-fingerprint = %q", got)
	}
	if got := rawString(t, node, "sni"); got != "any.example.test" {
		t.Errorf("sni = %q", got)
	}
	if n, ok := node.Raw["idle-session-check-interval"].(int); !ok || n != 30 {
		t.Errorf("idle-session-check-interval = %v", node.Raw["idle-session-check-interval"])
	}
}

func vmessLink(t *testing.T, payload map[string]any) string {
	t.Helper()
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal vmess payload: %v", err)
	}
	return "vmess://" + base64.StdEncoding.EncodeToString(encoded)
}

func TestVMessWebSocketTLS(t *testing.T) {
	raw := vmessLink(t, map[string]any{
		"v": "2", "ps": "VM node", "add": "vm.example.test", "port": "443",
		"id": "11111111-1111-1111-1111-111111111111", "aid": "0", "scy": "auto",
		"net": "ws", "type": "none", "host": "cdn.example.com", "path": "/ws",
		"tls": "tls", "sni": "cdn.example.com", "fp": "chrome", "alpn": "h2,http/1.1",
	})
	node := mustParse(t, raw)
	if got := rawString(t, node, "name"); got != "VM node" {
		t.Errorf("name = %q", got)
	}
	if got := rawString(t, node, "uuid"); got != "11111111-1111-1111-1111-111111111111" {
		t.Errorf("uuid = %q", got)
	}
	if node.Raw["tls"] != true {
		t.Errorf("tls missing: %+v", node.Raw)
	}
	if got := rawString(t, node, "servername"); got != "cdn.example.com" {
		t.Errorf("servername = %q", got)
	}
	opts := rawMap(t, node, "ws-opts")
	if opts["path"] != "/ws" {
		t.Errorf("ws-opts = %+v", opts)
	}
}

func TestVMessGRPCAndH2(t *testing.T) {
	grpc := mustParse(t, vmessLink(t, map[string]any{
		"ps": "g", "add": "g.example.test", "port": 443, "id": "uuid",
		"net": "grpc", "path": "GunService", "tls": "tls",
	}))
	if got := rawString(t, grpc, "network"); got != "grpc" {
		t.Errorf("network = %q", got)
	}
	if got := rawMap(t, grpc, "grpc-opts")["grpc-service-name"]; got != "GunService" {
		t.Errorf("grpc service = %v", got)
	}

	h2 := mustParse(t, vmessLink(t, map[string]any{
		"ps": "h2", "add": "h2.example.test", "port": 443, "id": "uuid",
		"net": "h2", "host": "h2.example.com", "path": "/h2", "tls": "tls",
	}))
	if got := rawString(t, h2, "network"); got != "h2" {
		t.Errorf("network = %q", got)
	}
	hosts, _ := rawMap(t, h2, "h2-opts")["host"].([]string)
	if len(hosts) != 1 || hosts[0] != "h2.example.com" {
		t.Errorf("h2 hosts = %v", hosts)
	}
}

func TestTrojanWebSocket(t *testing.T) {
	node := mustParse(t, "trojan://p%40ssword@tr.example.test:443?sni=tr.example.test&type=ws&path=%2Ft&host=cdn.example.com&allowInsecure=1&alpn=h2#TR")
	if got := rawString(t, node, "password"); got != "p@ssword" {
		t.Errorf("password = %q", got)
	}
	if node.Raw["skip-cert-verify"] != true {
		t.Errorf("skip-cert-verify missing: %+v", node.Raw)
	}
	if got := rawString(t, node, "network"); got != "ws" {
		t.Errorf("network = %q", got)
	}
	opts := rawMap(t, node, "ws-opts")
	headers, _ := opts["headers"].(map[string]any)
	if opts["path"] != "/t" || headers["Host"] != "cdn.example.com" {
		t.Errorf("ws-opts = %+v", opts)
	}
}

func TestHysteria2(t *testing.T) {
	node := mustParse(t, "hysteria2://auth-password@hy.example.test:8443?sni=hy.example.test&insecure=1&obfs=salamander&obfs-password=obfs-secret&alpn=h3&up=30&down=100&mport=2000-3000&pinSHA256=AB%3ACD#HY")
	if got := rawString(t, node, "type"); got != "hysteria2" {
		t.Errorf("type = %q", got)
	}
	if got := rawString(t, node, "password"); got != "auth-password" {
		t.Errorf("password = %q", got)
	}
	if got := rawString(t, node, "obfs"); got != "salamander" {
		t.Errorf("obfs = %q", got)
	}
	if got := rawString(t, node, "obfs-password"); got != "obfs-secret" {
		t.Errorf("obfs-password = %q", got)
	}
	if got := rawString(t, node, "ports"); got != "2000-3000" {
		t.Errorf("ports = %q", got)
	}
	if got := rawString(t, node, "fingerprint"); got != "AB:CD" {
		t.Errorf("fingerprint = %q", got)
	}
	if node.Raw["skip-cert-verify"] != true {
		t.Errorf("skip-cert-verify missing: %+v", node.Raw)
	}
}

func TestHysteria2Alias(t *testing.T) {
	node := mustParse(t, "hy2://pw@hy.example.test:443?sni=hy.example.test#HY2")
	if got := rawString(t, node, "type"); got != "hysteria2" {
		t.Errorf("type = %q", got)
	}
}

func TestTUIC(t *testing.T) {
	node := mustParse(t, "tuic://00000000-0000-0000-0000-000000000001:pass-1@tu.example.test:443?congestion_control=bbr&udp_relay_mode=native&alpn=h3&sni=tu.example.test&allow_insecure=1&reduce_rtt=1&heartbeat_interval=10000#TU")
	if got := rawString(t, node, "uuid"); got != "00000000-0000-0000-0000-000000000001" {
		t.Errorf("uuid = %q", got)
	}
	if got := rawString(t, node, "password"); got != "pass-1" {
		t.Errorf("password = %q", got)
	}
	if got := rawString(t, node, "congestion-controller"); got != "bbr" {
		t.Errorf("congestion-controller = %q", got)
	}
	if got := rawString(t, node, "udp-relay-mode"); got != "native" {
		t.Errorf("udp-relay-mode = %q", got)
	}
	if n, ok := node.Raw["heartbeat-interval"].(int); !ok || n != 10000 {
		t.Errorf("heartbeat-interval = %v", node.Raw["heartbeat-interval"])
	}
	if node.Raw["reduce-rtt"] != true || node.Raw["disable-sni"] == true {
		t.Errorf("bool flags = %+v", node.Raw)
	}
	if node.Raw["skip-cert-verify"] != true {
		t.Errorf("skip-cert-verify missing: %+v", node.Raw)
	}
}

func TestTUICToken(t *testing.T) {
	node := mustParse(t, "tuic://token-abc@tu.example.test:443?sni=tu.example.test#TU4")
	if got := rawString(t, node, "token"); got != "token-abc" {
		t.Errorf("token = %q", got)
	}
}

func TestShadowsocksLegacy(t *testing.T) {
	payload := "aes-256-gcm:password@ss.example.test:8388"
	link := "ss://" + base64.RawURLEncoding.EncodeToString([]byte(payload)) + "#SS"
	node := mustParse(t, link)
	if got := rawString(t, node, "cipher"); got != "aes-256-gcm" {
		t.Errorf("cipher = %q", got)
	}
	if got := rawString(t, node, "password"); got != "password" {
		t.Errorf("password = %q", got)
	}
	if got := rawString(t, node, "name"); got != "SS" {
		t.Errorf("name = %q", got)
	}
}

func TestShadowsocksSIP002WithPlugins(t *testing.T) {
	userinfo := base64.RawURLEncoding.EncodeToString([]byte("aes-128-gcm:pass:word"))
	obfs := "ss://" + userinfo + "@ss2.example.test:8388/?plugin=obfs-local%3Bobfs%3Dhttp%3Bobfs-host%3Dbing.com#SS2"
	node := mustParse(t, obfs)
	if got := rawString(t, node, "password"); got != "pass:word" {
		t.Errorf("password = %q", got)
	}
	if got := rawString(t, node, "plugin"); got != "obfs" {
		t.Errorf("plugin = %q", got)
	}
	opts := rawMap(t, node, "plugin-opts")
	if opts["mode"] != "http" || opts["host"] != "bing.com" {
		t.Errorf("plugin-opts = %+v", opts)
	}

	v2ray := "ss://" + userinfo + "@ss3.example.test:8388/?plugin=v2ray-plugin%3Btls%3Bhost%3Dcdn.example.com%3Bpath%3D%2Fws#SS3"
	node = mustParse(t, v2ray)
	if got := rawString(t, node, "plugin"); got != "v2ray-plugin" {
		t.Errorf("plugin = %q", got)
	}
	opts = rawMap(t, node, "plugin-opts")
	if opts["tls"] != true || opts["host"] != "cdn.example.com" || opts["path"] != "/ws" {
		t.Errorf("plugin-opts = %+v", opts)
	}
}

func TestShadowsocksSIP002PercentEncodedUserinfo(t *testing.T) {
	// Some panels percent-encode the standard base64 padding ("=" -> %3D).
	userinfo := base64.RawURLEncoding.EncodeToString([]byte("aes-256-gcm:pw")) + "%3D"
	link := "ss://" + userinfo + "@ss.example.test:8388#SS"
	node, err := NewRegistry().Parse(link)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got := rawString(t, node, "cipher"); got != "aes-256-gcm" {
		t.Errorf("cipher = %q", got)
	}
}

func TestVLESSRealityWithoutSecuritySetsTLS(t *testing.T) {
	node := mustParse(t, "vless://uuid@r.example.test:443?type=tcp&pbk=public-key&sid=abcd&fp=chrome#R")
	if node.Raw["tls"] != true {
		t.Errorf("tls not enabled for reality public key: %+v", node.Raw)
	}
	if rawMap(t, node, "reality-opts")["public-key"] != "public-key" {
		t.Errorf("reality-opts = %+v", node.Raw["reality-opts"])
	}
}

func TestSSR(t *testing.T) {
	password := base64.RawURLEncoding.EncodeToString([]byte("ssr-password"))
	params := "obfsparam=" + base64.RawURLEncoding.EncodeToString([]byte("cdn.example.com")) +
		"&protoparam=" + base64.RawURLEncoding.EncodeToString([]byte("#param")) +
		"&remarks=" + base64.RawURLEncoding.EncodeToString([]byte("SSR 节点"))
	main := "ssr.example.test:8388:auth_sha1_v4:aes-256-cfb:tls1.2_ticket_auth:" + password + "/?" + params
	link := "ssr://" + base64.RawURLEncoding.EncodeToString([]byte(main))
	node := mustParse(t, link)
	if got := rawString(t, node, "type"); got != "ssr" {
		t.Errorf("type = %q", got)
	}
	if got := rawString(t, node, "cipher"); got != "aes-256-cfb" {
		t.Errorf("cipher = %q", got)
	}
	if got := rawString(t, node, "protocol"); got != "auth_sha1_v4" {
		t.Errorf("protocol = %q", got)
	}
	if got := rawString(t, node, "obfs"); got != "tls1.2_ticket_auth" {
		t.Errorf("obfs = %q", got)
	}
	if got := rawString(t, node, "password"); got != "ssr-password" {
		t.Errorf("password = %q", got)
	}
	if got := rawString(t, node, "obfs-param"); got != "cdn.example.com" {
		t.Errorf("obfs-param = %q", got)
	}
	if got := rawString(t, node, "protocol-param"); got != "#param" {
		t.Errorf("protocol-param = %q", got)
	}
	if got := rawString(t, node, "name"); got != "SSR 节点" {
		t.Errorf("name = %q", got)
	}
}

func TestRegistryErrors(t *testing.T) {
	tests := []struct {
		name      string
		link      string
		wantField string
		wantCode  domain.DiagnosticCode
	}{
		{"empty", "", "", CodeLink},
		{"no scheme", "not-a-link", "", CodeLink},
		{"unknown scheme", "http://example.com/sub", "", CodeLink},
		{"vless missing uuid", "vless://@node.example.test:443#X", "uuid", CodeLink},
		{"vless missing port", "vless://uuid@node.example.test#X", "port", CodeLink},
		{"vless bad security", "vless://uuid@node.example.test:443?security=magic#X", "security", CodeLink},
		{"vmess bad base64", "vmess://!!!notbase64!!!", "", CodeLink},
		{"ss bad host", "ss://" + base64.RawURLEncoding.EncodeToString([]byte("aes-256-gcm:pw")) + "@nohost#X", "server", CodeLink},
	}
	registry := NewRegistry()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			node, err := registry.Parse(tt.link)
			if err == nil {
				t.Fatalf("Parse(%q) succeeded with %+v, want error", tt.link, node.Raw)
			}
			var pe *ParseError
			if !errors.As(err, &pe) {
				t.Fatalf("Parse(%q) error = %T, want *ParseError", tt.link, err)
			}
			if tt.wantField != "" && pe.Field != tt.wantField {
				t.Errorf("Field = %q, want %q (err: %v)", pe.Field, tt.wantField, err)
			}
			diag := pe.Diagnostic(7)
			if diag.Code != tt.wantCode || diag.Severity != domain.SeverityError || diag.Scope != domain.ScopeSource {
				t.Errorf("diagnostic = %+v", diag)
			}
			if diag.Location["line"] != 7 {
				t.Errorf("diagnostic line = %v", diag.Location["line"])
			}
		})
	}
}
