package validate

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"subfusion/internal/domain"
)

// validConfig is a small but complete candidate that passes the internal checks
// and `mihomo -t` (including GEOSITE/GEOIP geodata loading).
const validConfig = `mixed-port: 7890
mode: rule
ipv6: false
dns:
  enable: true
  ipv6: false
  use-hosts: true
  enhanced-mode: fake-ip
  fake-ip-range: 198.18.0.1/16
  default-nameserver:
    - 192.0.2.53
  nameserver:
    - https://doh.example.test/dns-query
  proxy-server-nameserver:
    - https://doh-node.example.test/dns-query
  proxy-server-nameserver-policy:
    "node.example.test":
      - https://doh-node.example.test/dns-query
proxies:
  - {name: "node-a", type: anytls, server: node.example.test, port: 443, password: password-a}
  - {name: "node-b", type: anytls, server: node.example.test, port: 444, password: password-b}
proxy-groups:
  - {name: "GROUP", type: select, proxies: [node-a, node-b, DIRECT]}
rules:
  - "GEOSITE,gfw,GROUP"
  - "GEOIP,CN,GROUP"
  - "MATCH,GROUP"
`

// validateConfig runs only the internal semantic phases.
func validateConfig(t *testing.T, config string) (Result, error) {
	t.Helper()
	return ValidateInternal(Candidate{Config: []byte(config), OutputMode: domain.OutputModeInline})
}

// requireDiagCode fails unless the diagnostics contain an error with the code.
func requireDiagCode(t *testing.T, diags domain.Diagnostics, code domain.DiagnosticCode) {
	t.Helper()
	for _, diag := range diags {
		if string(diag.Code) == string(code) && diag.Severity == domain.SeverityError {
			return
		}
	}
	t.Fatalf("diagnostics %+v do not contain %s", diags, code)
}

// TestInternalValidationNegatives covers the phase 1-5 failure matrix.
func TestInternalValidationNegatives(t *testing.T) {
	tests := []struct {
		name   string
		config func() string
		code   domain.DiagnosticCode
	}{
		{
			name: "legacy capitalised key",
			config: func() string {
				return validConfig + "Proxy:\n  - {name: legacy, type: socks5, server: 127.0.0.1, port: 1080}\n"
			},
			code: "CFG_LEGACY_KEY",
		},
		{
			name: "duplicate mapping key",
			config: func() string {
				return strings.Replace(validConfig, "mixed-port: 7890", "mixed-port: 7890\nmode: global", 1)
			},
			code: "CFG_DUP_KEY",
		},
		{
			name: "multiple documents",
			config: func() string {
				return validConfig + "---\nmixed-port: 7891\n"
			},
			code: "CFG_YAML",
		},
		{
			name: "top level not a mapping",
			config: func() string {
				return "- mixed-port\n- mode\n"
			},
			code: "CFG_TYPE",
		},
		{
			name: "proxies not a sequence",
			config: func() string {
				return strings.Replace(validConfig,
					"proxies:\n  - {name: \"node-a\", type: anytls, server: node.example.test, port: 443, password: password-a}\n  - {name: \"node-b\", type: anytls, server: node.example.test, port: 444, password: password-b}\n",
					"proxies: {}\n", 1)
			},
			code: "CFG_TYPE",
		},
		{
			name: "duplicate node name",
			config: func() string {
				return strings.Replace(validConfig, `name: "node-b"`, `name: "node-a"`, 1)
			},
			code: "NODE_NAME",
		},
		{
			name: "node without server",
			config: func() string {
				return strings.Replace(validConfig, "server: node.example.test, port: 443", "port: 443", 1)
			},
			code: "NODE_SERVER",
		},
		{
			name: "node port out of range",
			config: func() string {
				return strings.Replace(validConfig, "port: 444", "port: 70000", 1)
			},
			code: "NODE_PORT",
		},
		{
			name: "group member missing",
			config: func() string {
				return strings.Replace(validConfig, "proxies: [node-a, node-b, DIRECT]", "proxies: [node-a, missing-node, DIRECT]", 1)
			},
			code: "REF_PROXY",
		},
		{
			name: "group cycle",
			config: func() string {
				return strings.Replace(validConfig,
					`  - {name: "GROUP", type: select, proxies: [node-a, node-b, DIRECT]}`,
					"  - {name: \"GROUP\", type: select, proxies: [OTHER, node-a]}\n  - {name: \"OTHER\", type: select, proxies: [GROUP, DIRECT]}", 1)
			},
			code: "REF_CYCLE",
		},
		{
			name: "rule target missing",
			config: func() string {
				return strings.Replace(validConfig, `  - "MATCH,GROUP"`, "  - \"DOMAIN-SUFFIX,example.test,MissingGroup\"\n  - \"MATCH,GROUP\"", 1)
			},
			code: "REF_RULE_TARGET",
		},
		{
			name: "duplicate MATCH",
			config: func() string {
				return strings.Replace(validConfig, `  - "MATCH,GROUP"`, "  - \"MATCH,GROUP\"\n  - \"MATCH,GROUP\"", 1)
			},
			code: "CFG_MATCH",
		},
		{
			name: "MATCH not last",
			config: func() string {
				return strings.Replace(validConfig, `  - "MATCH,GROUP"`, "  - \"MATCH,GROUP\"\n  - \"DOMAIN-SUFFIX,example.test,GROUP\"", 1)
			},
			code: "CFG_MATCH",
		},
		{
			name: "rule type unsupported",
			config: func() string {
				return strings.Replace(validConfig, `  - "MATCH,GROUP"`, `  - "NOT-A-RULE,value,GROUP"`, 1)
			},
			code: "CFG_TYPE",
		},
		{
			name: "rule-set provider missing",
			config: func() string {
				return strings.Replace(validConfig, `  - "MATCH,GROUP"`, "  - \"RULE-SET,missing-provider,GROUP\"\n  - \"MATCH,GROUP\"", 1)
			},
			code: "REF_RULE_PROVIDER",
		},
		{
			name: "sub-rule missing",
			config: func() string {
				return strings.Replace(validConfig, `  - "MATCH,GROUP"`, "  - \"SUB-RULE,(NETWORK,tcp),missing-sub\"\n  - \"MATCH,GROUP\"", 1)
			},
			code: "REF_SUBRULE",
		},
		{
			name: "listener proxy missing",
			config: func() string {
				return validConfig + "listeners:\n  - {name: in1, type: mixed, port: 7891, proxy: MissingGroup}\n"
			},
			code: "REF_LISTENER",
		},
		{
			name: "tunnel proxy missing",
			config: func() string {
				return validConfig + "tunnels:\n  - {network: tcp, address: \"0.0.0.0:8080\", target: \"example.com:80\", proxy: Missing}\n"
			},
			code: "REF_TUNNEL",
		},
		{
			name: "dns nameserver empty while enabled",
			config: func() string {
				return strings.Replace(validConfig, "  nameserver:\n    - https://doh.example.test/dns-query\n", "  nameserver: []\n", 1)
			},
			code: "DNS_NAMESERVER_EMPTY",
		},
		{
			name: "default nameserver not pure ip",
			config: func() string {
				return strings.Replace(validConfig, "    - 192.0.2.53", "    - doh.example.test", 1)
			},
			code: "DNS_DEFAULT_NS",
		},
		{
			name: "policy without proxy-server-nameserver",
			config: func() string {
				return strings.Replace(validConfig, "  proxy-server-nameserver:\n    - https://doh-node.example.test/dns-query\n", "", 1)
			},
			code: "DNS_POLICY_PRECOND",
		},
		{
			name: "respect-rules without proxy-server-nameserver",
			config: func() string {
				without := strings.Replace(validConfig, "  proxy-server-nameserver:\n    - https://doh-node.example.test/dns-query\n", "", 1)
				return strings.Replace(without, "  proxy-server-nameserver-policy:\n    \"node.example.test\":\n      - https://doh-node.example.test/dns-query\n", "  respect-rules: true\n", 1)
			},
			code: "DNS_POLICY_PRECOND",
		},
		{
			name: "invalid fake ip range",
			config: func() string {
				return strings.Replace(validConfig, "fake-ip-range: 198.18.0.1/16", `fake-ip-range: "999.0.0.0/8"`, 1)
			},
			code: "DNS_FAKE_IP",
		},
		{
			name: "invalid policy key",
			config: func() string {
				return strings.Replace(validConfig, `"node.example.test":`, `"bad key/here":`, 1)
			},
			code: "DNS_POLICY_KEY",
		},
		{
			name: "hosts alias cycle",
			config: func() string {
				return validConfig + "hosts:\n  \"a.example.test\": \"b.example.test\"\n  \"b.example.test\": \"a.example.test\"\n"
			},
			code: "CFG_HOSTS",
		},
		{
			name: "invalid proxy provider structure",
			config: func() string {
				return validConfig + "proxy-providers:\n  bad: {type: http}\n"
			},
			code: "PROV_STRUCT",
		},
		{
			name: "sub-rule cycle",
			config: func() string {
				return strings.Replace(validConfig, `  - "MATCH,GROUP"`,
					"  - \"SUB-RULE,(NETWORK,tcp),sub-a\"\n  - \"MATCH,GROUP\"", 1) +
					"sub-rules:\n  sub-a:\n    - \"SUB-RULE,(NETWORK,tcp),sub-b\"\n  sub-b:\n    - \"SUB-RULE,(NETWORK,tcp),sub-a\"\n"
			},
			code: "REF_CYCLE",
		},
		{
			name: "select group with url",
			config: func() string {
				return strings.Replace(validConfig, `  - {name: "GROUP", type: select, proxies: [node-a, node-b, DIRECT]}`,
					"  - {name: \"GROUP\", type: select, proxies: [node-a, DIRECT], url: \"https://cp.example.test/generate_204\"}", 1)
			},
			code: "CFG_TYPE",
		},
		{
			name: "group uses missing provider",
			config: func() string {
				return strings.Replace(validConfig,
					`  - {name: "GROUP", type: select, proxies: [node-a, node-b, DIRECT]}`,
					"  - {name: \"GROUP\", type: select, proxies: [node-a, DIRECT], use: [missing-provider]}", 1)
			},
			code: "PROV_STRUCT",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			result, err := validateConfig(t, test.config())
			if err != nil {
				t.Fatalf("ValidateInternal error: %v", err)
			}
			if result.OK {
				t.Fatalf("configuration unexpectedly accepted:\n%s", test.config())
			}
			requireDiagCode(t, result.Diags, test.code)
		})
	}
}

// TestInternalValidationAcceptsValidCandidate checks the positive path.
// TestInternalValidationAcceptsDNSPolicyForms covers mihomo policy forms the
// DNS model compiler emits: .suffix and +.suffix keys, geosite list in
// fallback-filter, http/rcode nameservers and scheme+IP default-nameserver.
func TestInternalValidationAcceptsDNSPolicyForms(t *testing.T) {
	config := strings.Replace(validConfig, `  nameserver:
    - https://doh.example.test/dns-query
  proxy-server-nameserver:`, `  nameserver:
    - http://1.1.1.1/dns-query
    - rcode://success
    - https://doh.example.test/dns-query
  fallback-filter:
    geoip: false
    geosite:
      - gfw
      - cn
  nameserver-policy:
    "example.test":
      - https://doh.example.test/dns-query
    "+.plus.example.test":
      - https://doh.example.test/dns-query
    ".dot.example.test":
      - https://doh.example.test/dns-query
    "geosite:cn":
      - https://doh.example.test/dns-query
    "rule-set:my-set":
      - https://doh.example.test/dns-query
  direct-nameserver:
    - https://doh.example.test/dns-query
  proxy-server-nameserver:`, 1)
	config = strings.Replace(config, "  default-nameserver:\n    - 192.0.2.53",
		"  default-nameserver:\n    - 192.0.2.53\n    - tls://223.5.5.5:853", 1)
	result, err := validateConfig(t, config)
	if err != nil {
		t.Fatalf("validateConfig: %v", err)
	}
	if !result.InternalOK {
		t.Fatalf("valid DNS policy forms rejected: %+v", result.Diags)
	}
}

func TestInternalValidationAcceptsValidCandidate(t *testing.T) {
	result, err := validateConfig(t, validConfig)
	if err != nil {
		t.Fatalf("ValidateInternal error: %v", err)
	}
	if !result.OK {
		t.Fatalf("valid configuration rejected: %+v", result.Diags)
	}
	if !result.InternalOK {
		t.Fatal("InternalOK not set for an accepted configuration")
	}
}

// TestInternalFailureSkipsExternalPhase verifies the stage flags: an internal
// failure leaves OK/InternalOK false and marks the external phase as not run.
func TestInternalFailureSkipsExternalPhase(t *testing.T) {
	cfg := mihomoConfig(t)
	validator := New(cfg)
	result, err := validator.Validate(context.Background(), Candidate{
		Config:     []byte(strings.Replace(validConfig, `  - "MATCH,GROUP"`, "  - \"MATCH,MissingGroup\"", 1)),
		OutputMode: domain.OutputModeInline,
	})
	if err != nil {
		t.Fatalf("Validate error: %v", err)
	}
	if result.OK || result.InternalOK {
		t.Fatalf("internal failure not reported: %+v", result)
	}
	if result.MihomoRan {
		t.Fatal("external phase ran although the internal phase failed")
	}
	if result.CheckedAt.IsZero() {
		t.Fatal("CheckedAt was not set for an internal failure")
	}
	if result.InternalDuration <= 0 {
		t.Fatalf("internal duration = %s", result.InternalDuration)
	}
	requireDiagCode(t, result.Diags, "REF_RULE_TARGET")
}

// TestProviderContentStructure covers provider-mode internal checks.
func TestProviderContentStructure(t *testing.T) {
	mainConfig := `mixed-port: 7890
mode: rule
proxies: []
proxy-providers:
  vpn1: {type: http, url: "https://subfusion.example.test/p/router/g1/vpn1.yaml", interval: 3600}
proxy-groups:
  - {name: "GROUP", type: select, include-all-providers: true}
rules:
  - "MATCH,GROUP"
`
	provider := func(sourceID, yaml string) domain.ProviderFile {
		return domain.ProviderFile{SourceID: sourceID, YAML: []byte(yaml)}
	}
	validProvider := `proxies:
  - {name: "node-a", type: anytls, server: node.example.test, port: 443, password: password-a}
`
	t.Run("valid provider content", func(t *testing.T) {
		result, err := ValidateInternal(Candidate{
			Config:     []byte(mainConfig),
			Providers:  []domain.ProviderFile{provider("vpn1", validProvider)},
			OutputMode: domain.OutputModeProviders,
		})
		if err != nil {
			t.Fatalf("ValidateInternal error: %v", err)
		}
		if !result.OK {
			t.Fatalf("valid provider candidate rejected: %+v", result.Diags)
		}
	})
	t.Run("provider mode without provider documents", func(t *testing.T) {
		result, err := ValidateInternal(Candidate{
			Config:     []byte(mainConfig),
			OutputMode: domain.OutputModeProviders,
		})
		if err != nil {
			t.Fatalf("ValidateInternal error: %v", err)
		}
		requireDiagCode(t, result.Diags, "PROV_STRUCT")
	})
	t.Run("provider content not a mapping", func(t *testing.T) {
		result, err := ValidateInternal(Candidate{
			Config:     []byte(mainConfig),
			Providers:  []domain.ProviderFile{provider("vpn1", "- not-a-mapping\n")},
			OutputMode: domain.OutputModeProviders,
		})
		if err != nil {
			t.Fatalf("ValidateInternal error: %v", err)
		}
		requireDiagCode(t, result.Diags, "CFG_TYPE")
	})
	t.Run("provider not declared in main config", func(t *testing.T) {
		second := provider("vpn2", validProvider)
		result, err := ValidateInternal(Candidate{
			Config:     []byte(mainConfig),
			Providers:  []domain.ProviderFile{provider("vpn1", validProvider), second},
			OutputMode: domain.OutputModeProviders,
		})
		if err != nil {
			t.Fatalf("ValidateInternal error: %v", err)
		}
		requireDiagCode(t, result.Diags, "PROV_STRUCT")
	})
	t.Run("duplicate node names across providers", func(t *testing.T) {
		declared := `mixed-port: 7890
mode: rule
proxies: []
proxy-providers:
  vpn1: {type: http, url: "https://subfusion.example.test/p/router/g1/vpn1.yaml", interval: 3600}
  vpn2: {type: http, url: "https://subfusion.example.test/p/router/g1/vpn2.yaml", interval: 3600}
proxy-groups:
  - {name: "GROUP", type: select, include-all-providers: true}
rules:
  - "MATCH,GROUP"
`
		result, err := ValidateInternal(Candidate{
			Config: []byte(declared),
			Providers: []domain.ProviderFile{
				provider("vpn1", validProvider),
				provider("vpn2", validProvider),
			},
			OutputMode: domain.OutputModeProviders,
		})
		if err != nil {
			t.Fatalf("ValidateInternal error: %v", err)
		}
		requireDiagCode(t, result.Diags, "PROV_DUP")
	})
}

// mihomoConfig resolves the fixed validation binary/geodata; tests skip when the
// environment does not provide them.
func mihomoConfig(t *testing.T) Config {
	t.Helper()
	binary := os.Getenv("SUBFUSION_TEST_MIHOMO")
	if binary == "" {
		binary = "/tmp/mihomo"
	}
	geodata := os.Getenv("SUBFUSION_TEST_GEODATA")
	if geodata == "" {
		geodata = "/tmp/mihomo-home"
	}
	if _, err := os.Stat(binary); err != nil {
		t.Skipf("mihomo binary not available at %s: %v", binary, err)
	}
	if _, err := os.Stat(geodata); err != nil {
		t.Skipf("mihomo geodata not available at %s: %v", geodata, err)
	}
	return Config{BinaryPath: binary, GeodataDir: geodata, TempDir: t.TempDir()}
}

// TestValidateAcceptsLoadableConfig runs the real mihomo binary on a valid
// candidate, including geodata-backed GEOSITE/GEOIP rules.
func TestValidateAcceptsLoadableConfig(t *testing.T) {
	cfg := mihomoConfig(t)
	validator := New(cfg)
	result, err := validator.Validate(context.Background(), Candidate{
		Config:     []byte(validConfig),
		OutputMode: domain.OutputModeInline,
	})
	if err != nil {
		t.Fatalf("Validate error: %v", err)
	}
	if !result.OK {
		t.Fatalf("candidate rejected: %+v", result.Diags)
	}
	if !result.InternalOK || !result.MihomoOK || !result.MihomoRan {
		t.Fatalf("stage flags not reported: %+v", result)
	}
	if result.Mihomo.Version == "" {
		t.Fatal("mihomo version was not reported")
	}
	if result.CheckedAt.IsZero() {
		t.Fatal("CheckedAt was not set")
	}
	if result.InternalDuration <= 0 || result.Mihomo.Duration <= 0 {
		t.Fatalf("durations not measured: internal=%s mihomo=%s", result.InternalDuration, result.Mihomo.Duration)
	}
	if result.Mihomo.ExitCode != 0 || result.Mihomo.TimedOut {
		t.Fatalf("unexpected mihomo result: %+v", result.Mihomo)
	}
	if result.ProviderMihomoRan {
		t.Fatalf("inline mode ran the provider synthesis check: %+v", result.ProviderMihomo)
	}
}

// TestValidateRejectsMihomoFailure verifies that a semantically valid document
// which mihomo cannot load is rejected by the external phase.
func TestValidateRejectsMihomoFailure(t *testing.T) {
	cfg := mihomoConfig(t)
	validator := New(cfg)
	// The internal validator does not whitelist listener types (mihomo owns the
	// structure decoder), so this reaches the external binary and fails there.
	config := strings.Replace(validConfig, "rules:", "listeners:\n  - {name: in1, type: not-a-listener, port: 7891}\nrules:", 1)
	result, err := validator.Validate(context.Background(), Candidate{
		Config:     []byte(config),
		OutputMode: domain.OutputModeInline,
	})
	if err != nil {
		t.Fatalf("Validate error: %v", err)
	}
	if result.OK {
		t.Fatal("candidate with an unknown listener type was accepted")
	}
	requireDiagCode(t, result.Diags, "MIMO_EXIT")
}

// TestValidateProviderSynthesis verifies the provider-mode synthesis run.
func TestValidateProviderSynthesis(t *testing.T) {
	cfg := mihomoConfig(t)
	validator := New(cfg)
	mainConfig := `mixed-port: 7890
mode: rule
proxies: []
proxy-providers:
  vpn1: {type: http, url: "https://subfusion.example.test/p/router/g1/vpn1.yaml", interval: 3600}
proxy-groups:
  - {name: "GROUP", type: select, include-all-providers: true}
rules:
  - "MATCH,GROUP"
`
	providers := []domain.ProviderFile{{
		SourceID: "vpn1",
		YAML: []byte(`proxies:
  - {name: "node-a", type: anytls, server: node.example.test, port: 443, password: password-a}
`),
	}}
	result, err := validator.Validate(context.Background(), Candidate{
		Config:     []byte(mainConfig),
		Providers:  providers,
		OutputMode: domain.OutputModeProviders,
	})
	if err != nil {
		t.Fatalf("Validate error: %v", err)
	}
	if !result.OK {
		t.Fatalf("provider candidate rejected: %+v", result.Diags)
	}
	if !result.ProviderMihomo.OK() {
		t.Fatalf("provider synthesis was not checked: %+v", result.ProviderMihomo)
	}
	if !result.ProviderMihomoRan || !result.ProviderMihomoOK || !result.MihomoOK || !result.InternalOK {
		t.Fatalf("provider stage flags not reported: %+v", result)
	}
	if result.ProviderMihomo.Duration <= 0 {
		t.Fatalf("provider duration not measured: %s", result.ProviderMihomo.Duration)
	}

	// A provider node that only the synthesis check can reject: the main config
	// has no inline nodes, so the failure must come from the synthesized load.
	broken := []domain.ProviderFile{{
		SourceID: "vpn1",
		YAML: []byte(`proxies:
  - {name: "node-a", server: node.example.test, port: 443}
`),
	}}
	brokenResult, err := validator.Validate(context.Background(), Candidate{
		Config:     []byte(mainConfig),
		Providers:  broken,
		OutputMode: domain.OutputModeProviders,
	})
	if err != nil {
		t.Fatalf("Validate error: %v", err)
	}
	if brokenResult.OK {
		t.Fatal("invalid provider node was accepted")
	}
}

// TestValidateBinaryMissing verifies the MIMO_BINARY diagnostic.
func TestValidateBinaryMissing(t *testing.T) {
	validator := New(Config{BinaryPath: filepath.Join(t.TempDir(), "missing-mihomo"), TempDir: t.TempDir()})
	result, err := validator.Validate(context.Background(), Candidate{
		Config:     []byte(validConfig),
		OutputMode: domain.OutputModeInline,
	})
	if err != nil {
		t.Fatalf("Validate error: %v", err)
	}
	if result.OK {
		t.Fatal("missing binary was not reported")
	}
	requireDiagCode(t, result.Diags, "MIMO_BINARY")
}

// fakeBinary writes an executable stub and returns its path.
func fakeBinary(t *testing.T, script string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fake-mihomo.sh")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake binary: %v", err)
	}
	return path
}

// TestValidateVersionTooOld verifies the minimum version gate.
func TestValidateVersionTooOld(t *testing.T) {
	binary := fakeBinary(t, "#!/bin/sh\necho \"Mihomo Meta v1.18.10 linux amd64\"\nexit 0\n")
	validator := New(Config{BinaryPath: binary, TempDir: t.TempDir()})
	result, err := validator.Validate(context.Background(), Candidate{
		Config:     []byte(validConfig),
		OutputMode: domain.OutputModeInline,
	})
	if err != nil {
		t.Fatalf("Validate error: %v", err)
	}
	if result.OK {
		t.Fatal("old binary was accepted")
	}
	requireDiagCode(t, result.Diags, "MIMO_VERSION")
}

// TestValidateTimeout verifies the timeout diagnostic and process-group kill.
func TestValidateTimeout(t *testing.T) {
	binary := fakeBinary(t, "#!/bin/sh\ncase \"$1\" in\n  -v) echo \"Mihomo Meta v1.19.34 linux amd64\"; exit 0;;\nesac\nsleep 10\nexit 0\n")
	validator := New(Config{BinaryPath: binary, TempDir: t.TempDir(), Timeout: 150 * time.Millisecond})
	start := time.Now()
	result, err := validator.Validate(context.Background(), Candidate{
		Config:     []byte(validConfig),
		OutputMode: domain.OutputModeInline,
	})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("Validate error: %v", err)
	}
	if result.OK {
		t.Fatal("timed-out validation was accepted")
	}
	requireDiagCode(t, result.Diags, "MIMO_TIMEOUT")
	if !result.Mihomo.TimedOut {
		t.Fatalf("TimedOut flag not set: %+v", result.Mihomo)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("timeout took %s, process group was not killed", elapsed)
	}
}

// TestValidateGeodataMissing verifies the pre-provisioned geodata contract; the
// check must fail before mihomo could attempt a network download.
func TestValidateGeodataMissing(t *testing.T) {
	cfg := mihomoConfig(t)
	cfg.GeodataDir = filepath.Join(t.TempDir(), "missing-geodata")
	validator := New(cfg)
	result, err := validator.Validate(context.Background(), Candidate{
		Config:     []byte(validConfig),
		OutputMode: domain.OutputModeInline,
	})
	if err != nil {
		t.Fatalf("Validate error: %v", err)
	}
	if result.OK {
		t.Fatal("missing geodata directory was not reported")
	}
	requireDiagCode(t, result.Diags, "MIMO_GEODATA")
}

// TestValidateGeodataEmpty verifies an empty geodata directory is rejected.
func TestValidateGeodataEmpty(t *testing.T) {
	cfg := mihomoConfig(t)
	cfg.GeodataDir = t.TempDir()
	validator := New(cfg)
	result, err := validator.Validate(context.Background(), Candidate{
		Config:     []byte(validConfig),
		OutputMode: domain.OutputModeInline,
	})
	if err != nil {
		t.Fatalf("Validate error: %v", err)
	}
	if result.OK {
		t.Fatal("empty geodata directory was not reported")
	}
	requireDiagCode(t, result.Diags, "MIMO_GEODATA")
}

// TestVersionProbeIsCached verifies the `-v` probe runs once per binary path.
func TestVersionProbeIsCached(t *testing.T) {
	counterPath := filepath.Join(t.TempDir(), "probe-count")
	script := "#!/bin/sh\ncase \"$1\" in\n  -v) echo probe >> \"" + counterPath + "\"; echo \"Mihomo Meta v1.19.34 linux amd64\";;\n  -t) echo \"configuration file test is successful\";;\nesac\nexit 0\n"
	binary := fakeBinary(t, script)
	validator := New(Config{BinaryPath: binary, TempDir: t.TempDir()})
	for i := 0; i < 3; i++ {
		result, err := validator.Validate(context.Background(), Candidate{
			Config:     []byte(validConfig),
			OutputMode: domain.OutputModeInline,
		})
		if err != nil {
			t.Fatalf("Validate error: %v", err)
		}
		if !result.OK {
			t.Fatalf("fake mihomo validation failed: %+v", result.Diags)
		}
	}
	content, err := os.ReadFile(counterPath)
	if err != nil {
		t.Fatalf("read probe counter: %v", err)
	}
	if count := strings.Count(string(content), "probe"); count != 1 {
		t.Fatalf("version probe ran %d times, want 1", count)
	}
}

// TestRunnerTempConfig verifies the 0600 temporary file and its cleanup.
func TestRunnerTempConfig(t *testing.T) {
	tempDir := t.TempDir()
	runner := NewRunner(Config{TempDir: tempDir})
	path, err := runner.writeTempConfig([]byte("mixed-port: 7890\n"))
	if err != nil {
		t.Fatalf("writeTempConfig: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat temp config: %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("temp config mode = %o, want 600", mode)
	}
	if dir := filepath.Dir(path); dir != tempDir {
		t.Fatalf("temp config dir = %s, want %s", dir, tempDir)
	}
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove temp config: %v", err)
	}
}

// TestValidateCleansTempFiles verifies a validation run leaves no temp files.
func TestValidateCleansTempFiles(t *testing.T) {
	cfg := mihomoConfig(t)
	tempDir := t.TempDir()
	cfg.TempDir = tempDir
	validator := New(cfg)
	if _, err := validator.Validate(context.Background(), Candidate{
		Config:     []byte(validConfig),
		OutputMode: domain.OutputModeInline,
	}); err != nil {
		t.Fatalf("Validate error: %v", err)
	}
	entries, err := os.ReadDir(tempDir)
	if err != nil {
		t.Fatalf("read temp dir: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("validation left %d temporary file(s) behind", len(entries))
	}
}

// TestProviderSynthesisSkippedOnInternalFailure verifies a provider-mode
// internal failure marks both external stages as not run.
func TestProviderSynthesisSkippedOnInternalFailure(t *testing.T) {
	cfg := mihomoConfig(t)
	validator := New(cfg)
	mainConfig := `mixed-port: 7890
mode: rule
proxies: []
proxy-providers:
  vpn1: {type: http, url: "https://subfusion.example.test/p/router/g1/vpn1.yaml", interval: 3600}
proxy-groups:
  - {name: "GROUP", type: select, include-all-providers: true}
rules:
  - "MATCH,GROUP"
`
	providers := []domain.ProviderFile{{SourceID: "vpn1", YAML: []byte("- not-a-mapping\n")}}
	result, err := validator.Validate(context.Background(), Candidate{
		Config:     []byte(mainConfig),
		Providers:  providers,
		OutputMode: domain.OutputModeProviders,
	})
	if err != nil {
		t.Fatalf("Validate error: %v", err)
	}
	if result.OK || result.InternalOK {
		t.Fatalf("internal failure not reported: %+v", result)
	}
	if result.MihomoRan || result.ProviderMihomoRan {
		t.Fatalf("external stages ran after an internal failure: %+v", result)
	}
}
