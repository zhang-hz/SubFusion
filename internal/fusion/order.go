package fusion

import (
	"fmt"
	"sort"

	"subfusion/internal/dnsfusion"
	"subfusion/internal/domain"
	"subfusion/internal/routing"
)

// Stable output order. The top-level contract, the DNS field contract and the
// group/provider/node field contracts follow the documented mihomo section order
// and the mihomo v1.19.34 RawConfig field order. Keys outside the explicit lists
// (unknown/Alpha mihomo fields) are appended sorted, so a base change cannot
// reorder the generated sections.
var (
	topLevelOrder = []string{
		"port", "socks-port", "redir-port", "tproxy-port", "mixed-port",
		"ss-config", "vmess-config", "inbound-tfo", "inbound-mptcp",
		"authentication", "skip-auth-prefixes", "lan-allowed-ips", "lan-disallowed-ips",
		"allow-lan", "bind-address", "mode", "unified-delay", "log-level", "ipv6",
		"external-controller", "external-controller-tls", "external-controller-unix",
		"external-controller-pipe", "external-controller-routing-mark",
		"external-controller-cors", "external-ui", "external-ui-url", "external-ui-name",
		"external-doh-server", "secret", "interface-name", "routing-mark",
		"geo-auto-update", "geo-update-interval", "geodata-mode", "geodata-loader",
		"geosite-matcher", "tcp-concurrent", "find-process-mode",
		"global-client-fingerprint", "global-ua", "etag-support",
		"keep-alive-idle", "keep-alive-interval", "disable-keep-alive",
		"dns",
		"proxies",
		"proxy-providers",
		"proxy-groups",
		"rule-providers",
		"rules",
		"sub-rules",
		"listeners",
		"tunnels",
		"hosts",
		"tun",
		"sniffer",
		"ntp",
		"tls",
		"experimental",
		"profile",
		"geox-url",
	}

	dnsFieldOrder = []string{
		"enable", "prefer-h3", "ipv6", "ipv6-timeout", "use-hosts", "use-system-hosts",
		"respect-rules", "nameserver", "fallback", "fallback-filter",
		"fallback-lazy-query", "listen", "listen-routing-mark", "enhanced-mode",
		"fake-ip-range", "fake-ip-range6", "fake-ip-filter", "fake-ip-filter-mode",
		"fake-ip-ttl", "default-nameserver", "cache-algorithm", "cache-max-size",
		"nameserver-policy", "proxy-server-nameserver",
		"proxy-server-nameserver-policy", "direct-nameserver",
		"direct-nameserver-follow-policy",
	}

	groupFieldOrder = []string{
		"name", "type", "proxies", "use", "url", "interval", "timeout", "tolerance",
		"lazy", "expected-status", "max-failed-times", "empty-fallback", "hidden",
		"icon", "disable-udp", "default-selected", "strategy", "hash-key",
		"filter", "exclude-filter", "exclude-type", "include-all",
		"include-all-proxies", "include-all-providers",
	}

	providerFieldOrder = []string{
		"type", "url", "path", "proxy", "interval", "filter", "exclude-filter",
		"exclude-type", "dialer-proxy", "size-limit", "payload", "age-secret-key",
		"header", "health-check", "override",
	}

	nodeFieldOrder = []string{
		"name", "type", "server", "port", "password", "uuid", "cipher", "alterId",
		"udp", "network", "tls", "sni", "servername", "alpn", "skip-cert-verify",
		"fingerprint", "client-fingerprint", "flow", "encryption", "plugin",
		"plugin-opts", "obfs", "obfs-password", "auth", "up", "down",
		"reality-opts", "ws-opts", "grpc-opts", "h2-opts", "xhttp-opts", "ech-opts",
		"ip-version", "dialer-proxy", "interface-name", "routing-mark", "smux",
		"packet-encoding", "mptcp", "xudp", "global-padding",
		"disable-mtu-discovery", "reduce-rtt", "fast-open",
	}
)

// assemble renders the merged base plus the generated sections into the final
// document and builds (in provider mode) one provider document per source.
func assemble(
	in BuildInput,
	mode domain.OutputMode,
	options domain.ProviderOptions,
	merged map[string]any,
	sections baseSections,
	plan *dnsfusion.Plan,
	compiled routing.CompiledRouting,
	pool *domain.NodePool,
	sourceOrder []string,
) (Candidate, domain.Diagnostics, error) {
	candidate := Candidate{OutputMode: mode}
	diags := domain.Diagnostics{}

	var generatedProviders orderedEntries
	if mode == domain.OutputModeProviders {
		providerFiles, entries, providerDiags, providerErr := buildProviderDocuments(in, pool, sourceOrder, options)
		diags = append(diags, providerDiags...)
		if providerErr != nil {
			return candidate, diags, providerErr
		}
		candidate.Providers = providerFiles
		generatedProviders = entries
	}

	baseGroupSet := make(map[string]struct{}, len(sections.groupNames))
	for _, name := range sections.groupNames {
		baseGroupSet[name] = struct{}{}
	}
	for _, group := range compiled.Groups {
		if _, conflict := baseGroupSet[group.Name]; conflict {
			diags = append(diags, domain.Diagnostic{
				Severity: domain.SeverityError,
				Code:     codeGroupConflict,
				Scope:    domain.ScopeRender,
				Location: domain.Location{"group": group.Name},
				Message:  fmt.Sprintf("group %q is defined by both routing and the base configuration", group.Name),
				Hint:     "rename the routing group or remove the base proxy group",
			})
		}
	}

	doc := cloneMapping(merged)
	delete(doc, "dns")
	delete(doc, "proxies")
	delete(doc, "proxy-groups")
	delete(doc, "rules")
	delete(doc, "hosts")

	doc["dns"] = assembledDNS(merged, plan)
	doc["proxies"] = assembledProxies(mode, pool)
	doc["proxy-groups"] = assembledGroups(compiled, sections)
	doc["rules"] = compiled.Rules
	if len(plan.Hosts) > 0 {
		doc["hosts"] = map[string]any(plan.Hosts)
	}
	if mode == domain.OutputModeProviders {
		entries, entryDiags := assembledProviderEntries(sections.proxyProviders, generatedProviders)
		diags = append(diags, entryDiags...)
		if entryDiags.HasErrors() {
			return candidate, diags, newError(ErrOutput, diags)
		}
		if len(entries) > 0 {
			doc["proxy-providers"] = entries
		} else {
			delete(doc, "proxy-providers")
		}
	}
	if diags.HasErrors() {
		return candidate, diags, newError(ErrOutput, diags)
	}

	encoded, err := encodeDocument(topLevelEntries(doc))
	if err != nil {
		diags = append(diags, errorDiag(codeType, "generated configuration cannot be serialized", err.Error()))
		return candidate, diags, newError(ErrOutput, diags)
	}
	candidate.Config = encoded
	return candidate, diags, nil
}

// assembledDNS applies the generated resolver plan on top of the base DNS
// section. Every base DNS field the plan does not own is preserved.
func assembledDNS(merged map[string]any, plan *dnsfusion.Plan) keyedMapping {
	baseDNS, _ := merged["dns"].(map[string]any)
	dns := cloneMapping(baseDNS)
	if plan.ForceEnable {
		dns["enable"] = true
	}
	if len(plan.ForceDefaultNameservers) > 0 {
		dns["default-nameserver"] = append([]string(nil), plan.ForceDefaultNameservers...)
	}
	if len(plan.NameServers) > 0 {
		dns["proxy-server-nameserver"] = append([]string(nil), plan.NameServers...)
	}
	policy := make(orderedEntries, 0, len(plan.Policy))
	for _, entry := range plan.Policy {
		policy = append(policy, orderedEntry{key: entry.Domain, value: append([]string(nil), entry.Servers...)})
	}
	if len(policy) > 0 {
		dns["proxy-server-nameserver-policy"] = policy
	}
	return keyedMapping{value: dns, keys: dnsFieldOrder}
}

// assembledProxies renders the "proxies" sequence. Inline mode carries every
// pool node (source nodes in profile order, then base static nodes); provider
// mode only carries the base static nodes because providers own the rest.
func assembledProxies(mode domain.OutputMode, pool *domain.NodePool) any {
	nodes := make([]any, 0, len(pool.Nodes)+len(pool.BaseNodes))
	if mode == domain.OutputModeInline {
		for _, node := range pool.Nodes {
			nodes = append(nodes, keyedMapping{value: node.Raw, keys: nodeFieldOrder})
		}
	}
	for _, node := range pool.BaseNodes {
		nodes = append(nodes, keyedMapping{value: node.Raw, keys: nodeFieldOrder})
	}
	return nodes
}

// assembledGroups renders the compiled routing groups followed by the extra base
// groups. Base groups keep every field they define.
func assembledGroups(compiled routing.CompiledRouting, sections baseSections) []any {
	groups := make([]any, 0, len(compiled.Groups)+len(sections.groups))
	for _, group := range compiled.Groups {
		groups = append(groups, keyedMapping{value: group.Map(), keys: groupFieldOrder})
	}
	for _, group := range sections.groups {
		groups = append(groups, keyedMapping{value: group, keys: groupFieldOrder})
	}
	return groups
}

// assembledProviderEntries merges the base proxy-providers with the generated
// provider entries. Base providers keep their entries and are emitted first in
// sorted name order; generated providers follow in source order. A name defined
// by both is a generation error.
func assembledProviderEntries(base map[string]any, generated orderedEntries) (orderedEntries, domain.Diagnostics) {
	var diags domain.Diagnostics
	entries := make(orderedEntries, 0, len(base)+len(generated))
	for _, name := range sortedMappingKeys(base) {
		value, ok := base[name].(map[string]any)
		if !ok {
			diags = append(diags, errorDiag(codeProviderConfig,
				fmt.Sprintf("base proxy-providers[%q] must be a mapping", name),
				"remove or fix the base proxy-provider entry"))
			continue
		}
		entries = append(entries, orderedEntry{key: name, value: keyedMapping{value: value, keys: providerFieldOrder}})
	}
	seen := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		seen[entry.key] = struct{}{}
	}
	for _, entry := range generated {
		if _, duplicate := seen[entry.key]; duplicate {
			diags = append(diags, domain.Diagnostic{
				Severity: domain.SeverityError,
				Code:     codeProviderConfig,
				Scope:    domain.ScopeRender,
				Location: domain.Location{"provider": entry.key},
				Message:  fmt.Sprintf("generated proxy provider %q conflicts with a base proxy provider", entry.key),
				Hint:     "rename the source id/prefix or the base proxy-provider",
			})
			continue
		}
		seen[entry.key] = struct{}{}
		entries = append(entries, entry)
	}
	return entries, diags
}

// topLevelEntries renders the top-level document in the stable section order,
// appending unknown/Alpha base sections sorted at the end.
func topLevelEntries(doc map[string]any) orderedEntries {
	known := make(map[string]struct{}, len(topLevelOrder))
	entries := make(orderedEntries, 0, len(doc))
	for _, key := range topLevelOrder {
		known[key] = struct{}{}
		value, present := doc[key]
		if !present {
			continue
		}
		entries = append(entries, orderedEntry{key: key, value: value})
	}
	rest := make([]string, 0, len(doc)-len(entries))
	for key := range doc {
		if _, present := known[key]; !present {
			rest = append(rest, key)
		}
	}
	sort.Strings(rest)
	for _, key := range rest {
		entries = append(entries, orderedEntry{key: key, value: doc[key]})
	}
	return entries
}

// buildProviderDocuments serializes one provider document per source and renders
// the matching "proxy-providers" entries. Provider content contains only the
// source "proxies" sequence; routing groups reference it through
// include-all-providers/filter/proxies.
func buildProviderDocuments(
	in BuildInput,
	pool *domain.NodePool,
	sourceOrder []string,
	options domain.ProviderOptions,
) ([]domain.ProviderFile, orderedEntries, domain.Diagnostics, error) {
	diags := domain.Diagnostics{}
	nodesBySource := make(map[string][]map[string]any, len(sourceOrder))
	for _, node := range pool.Nodes {
		nodesBySource[node.SourceID] = append(nodesBySource[node.SourceID], node.Raw)
	}
	files := make([]domain.ProviderFile, 0, len(sourceOrder))
	entries := make(orderedEntries, 0, len(sourceOrder))
	for _, sourceID := range sourceOrder {
		publicURL, ok := providerURL(in, sourceID)
		if !ok {
			diags = append(diags, domain.Diagnostic{
				Severity: domain.SeverityError,
				Code:     codeProviderConfig,
				Scope:    domain.ScopeRender,
				Location: domain.Location{"source": sourceID},
				Message:  fmt.Sprintf("provider mode needs a public base URL for source %q", sourceID),
				Hint:     "configure public_base_url or wire the provider URL builder",
			})
			continue
		}
		providerDoc := orderedEntries{{
			key:   "proxies",
			value: providerNodeSequence(nodesBySource[sourceID]),
		}}
		encoded, err := encodeDocument(providerDoc)
		if err != nil {
			diags = append(diags, errorDiag(codeType,
				fmt.Sprintf("provider document of source %q cannot be serialized", sourceID), err.Error()))
			continue
		}
		files = append(files, domain.ProviderFile{SourceID: sourceID, YAML: encoded})
		entries = append(entries, orderedEntry{key: sourceID, value: keyedMapping{
			value: map[string]any{
				"type":     "http",
				"url":      publicURL,
				"interval": options.Interval,
				"health-check": map[string]any{
					"enable": options.HealthCheck,
				},
			},
			keys: providerFieldOrder,
		}})
	}
	if diags.HasErrors() {
		return nil, nil, diags, newError(ErrOutput, diags)
	}
	return files, entries, diags, nil
}

// providerNodeSequence renders provider node mappings in pool order.
func providerNodeSequence(nodes []map[string]any) []any {
	items := make([]any, 0, len(nodes))
	for _, node := range nodes {
		items = append(items, keyedMapping{value: node, keys: nodeFieldOrder})
	}
	return items
}
