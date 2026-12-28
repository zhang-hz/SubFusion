package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeBundleFile writes one bundle and returns its path and a temp output path.
func writeBundleFile(t *testing.T, content string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "bundle.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write bundle: %v", err)
	}
	return path, filepath.Join(dir, "config.yaml")
}

const bundleWithDNSModel = `version: 1
kind: bundle
sources:
  - version: 1
    id: vpn1
    name: VPN1
    format: yaml
    content: |
      proxies:
        - {name: n1, type: anytls, server: 127.0.0.1, port: 443}
routings:
  - id: rt
    model: |
      version: 1
      groups:
        - name: Proxy
          type: select
          members:
            - {all: true}
      rules:
        - "MATCH,Proxy"
profile:
  version: 1
  id: build
  name: build
  source_ids: [vpn1]
  routing_id: rt
  base: |
    dns:
      enable: true
      prefer-h3: true
      fallback-filter:
        geoip: false
        geosite: [gfw]
    rule-providers:
      my-set:
        type: http
        behavior: domain
        format: yaml
        url: https://example.test/my-set.yaml
        path: ./my-set.yaml
  dns:
    version: 1
    sources:
      - {id: ali, name: AliDNS, server: "https://dns.alidns.com/dns-query"}
      - {id: ip, name: IP, server: "223.5.5.5"}
    groups:
      - {id: default, name: Default, sources: [ali]}
      - {id: pure, name: Pure, sources: [ip]}
    policy:
      nameserver_group: default
      default_nameserver_group: pure
      rules:
        - {kind: suffix_plus, value: example.test, group: default}
        - {kind: geosite, value: cn, group: default}
        - {kind: rule_set, value: my-set, group: default}
  output:
    mode: inline
`

func TestRunBuildInlineBundleWithDNSModel(t *testing.T) {
	bundlePath, outputPath := writeBundleFile(t, bundleWithDNSModel)
	code, stdout, stderr := runCLI(t, "build", "-p", bundlePath, "-o", outputPath)
	if code != 0 || !strings.Contains(stdout, "wrote") {
		t.Fatalf("build = %d stdout=%q stderr=%q", code, stdout, stderr)
	}
	config, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	text := string(config)
	for _, fragment := range []string{
		"https://dns.alidns.com/dns-query",
		"default-nameserver:",
		"223.5.5.5",
		"nameserver-policy:",
		"+.example.test:",
		"geosite:cn:",
		"rule-set:my-set:",
		"prefer-h3: true",
		"geosite:",
		"gfw",
		"my-set:",
	} {
		if !strings.Contains(text, fragment) {
			t.Fatalf("config does not contain %q:\n%s", fragment, text)
		}
	}
	// The bundle routed through the real fusion model compiler: roles and
	// policy are expanded from the model, not copied from a raw Base.
	if strings.Contains(text, "proxy-server-nameserver:") {
		t.Fatalf("bundle invented proxy-server DNS without source resolvers:\n%s", text)
	}
}

func TestRunBuildBundleDNSModelErrors(t *testing.T) {
	cases := []struct {
		name     string
		mutate   func(string) string
		wantText string
	}{
		{
			name: "invalid model",
			mutate: func(bundle string) string {
				return strings.Replace(bundle, "      nameserver_group: default\n", "", 1)
			},
			wantText: "profile.dns is invalid",
		},
		{
			name: "base model-owned conflict",
			mutate: func(bundle string) string {
				return strings.Replace(bundle,
					"      enable: true\n",
					"      enable: true\n      nameserver:\n        - 1.1.1.1\n", 1)
			},
			wantText: "must not configure DNS model-owned fields",
		},
		{
			name: "missing rule-provider",
			mutate: func(bundle string) string {
				return strings.Replace(bundle, "    rule-providers:\n      my-set:\n        type: http\n        behavior: domain\n        format: yaml\n        url: https://example.test/my-set.yaml\n        path: ./my-set.yaml\n", "", 1)
			},
			wantText: "DNS_MODEL_INVALID",
		},
		{
			name: "unknown dns model field",
			mutate: func(bundle string) string {
				return strings.Replace(bundle, "    version: 1\n    sources:", "    version: 1\n    bogus: true\n    sources:", 1)
			},
			wantText: "bundle",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bundlePath, outputPath := writeBundleFile(t, tc.mutate(bundleWithDNSModel))
			code, _, stderr := runCLI(t, "build", "-p", bundlePath, "-o", outputPath)
			if code != 3 {
				t.Fatalf("build = %d stderr=%q, want exit 3", code, stderr)
			}
			if !strings.Contains(stderr, tc.wantText) {
				t.Fatalf("stderr %q does not contain %q", stderr, tc.wantText)
			}
			if _, err := os.Stat(outputPath); err == nil {
				t.Fatalf("failed build wrote an output file")
			}
		})
	}
}
