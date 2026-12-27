package app

import (
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"subfusion/internal/domain"
	"subfusion/internal/fusion"
)

// mihomo v1.19.34 defaults for the top-level GeoIP/geodata fields. geodata-mode
// defaults to the build's geodata mode (false for the standard release), the
// loader defaults to memconservative, geo-auto-update to off and the update
// interval to 24 hours.
const (
	defaultGeodataLoader     = "memconservative"
	defaultGeoUpdateInterval = 24
	defaultGeoIPURL          = "https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/geoip.dat"
	defaultGeoSiteURL        = "https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/geosite.dat"
	defaultMMDBURL           = "https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/geoip.metadb"
	defaultASNURL            = "https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/GeoLite2-ASN.mmdb"
)

// dnsServerSchemes lists the DNS server schemes mihomo accepts for nameserver
// entries (mirrors the generated-configuration validator).
var dnsServerSchemes = map[string]bool{
	"udp": true, "tcp": true, "tls": true, "https": true, "quic": true,
	"h3": true, "dhcp": true, "system": true, "ts": true, "et": true,
}

// baseDNSDefaults builds the editable DNS defaults: mihomo defaults overlaid by
// the built-in SubFusion template. The template is the effective starting point
// of every generated configuration.
func baseDNSDefaults() BaseDNSConfig {
	defaults := BaseDNSConfig{
		Enable:            false,
		Listen:            "",
		IPv6:              false,
		EnhancedMode:      "redir-host",
		FakeIPRange:       "198.18.0.1/16",
		FakeIPFilter:      []string{"dns.msftnsci.com", "www.msftnsci.com", "www.msftconnecttest.com"},
		UseHosts:          true,
		RespectRules:      false,
		DefaultNameserver: []string{"114.114.114.114", "223.5.5.5", "8.8.8.8", "1.0.0.1"},
		Nameserver:        []string{"https://doh.pub/dns-query", "tls://223.5.5.5:853"},
		Fallback:          []string{},
		FallbackFilter: BaseFallbackFilter{
			GeoIP:     true,
			GeoIPCode: "CN",
			IPCIDR:    []string{},
			Domain:    []string{},
		},
		NameserverPolicy: map[string][]string{},
	}
	template := fusion.BuiltinTemplate()
	raw, present := template["dns"]
	if !present || raw == nil {
		return defaults
	}
	dns, ok := raw.(map[string]any)
	if !ok {
		return defaults
	}
	_, effective, diags := extractDNSValues(dns, defaults)
	if len(diags) > 0 {
		return defaults
	}
	return effective
}

// baseGeoIPDefaults returns the mihomo kernel defaults for the GeoIP fields.
func baseGeoIPDefaults() BaseGeoIPConfig {
	return BaseGeoIPConfig{
		GeodataMode:       false,
		GeodataLoader:     defaultGeodataLoader,
		GeoAutoUpdate:     false,
		GeoUpdateInterval: defaultGeoUpdateInterval,
		GeoXURL: BaseGeoXURL{
			GeoIP:   defaultGeoIPURL,
			GeoSite: defaultGeoSiteURL,
			MMDB:    defaultMMDBURL,
			ASN:     defaultASNURL,
		},
	}
}

// assembleBaseView extracts the editable view from a parsed base document.
// Syntax errors and invalid editable fields fail with a 422-classified failure;
// legacy managed DNS keys are reported as ignored instead of exposed.
func assembleBaseView(profileID, raw string, doc baseDocument) (ProfileBaseView, *Failure) {
	dnsDefaults := baseDNSDefaults()
	geoDefaults := baseGeoIPDefaults()
	dnsOverrides, dnsEffective, dnsDiags := extractDNSView(doc.mapping, dnsDefaults)
	geoOverrides, geoEffective, geoDiags := extractGeoIPView(doc.mapping, geoDefaults)
	diags := append(dnsDiags, geoDiags...)
	if len(diags) > 0 {
		return ProfileBaseView{}, invalid(CodeBaseInvalid,
			"profile base contains invalid DNS/GeoIP fields", diags...)
	}
	ignored := []string{}
	for _, field := range managedBaseDNSFields(doc.mapping) {
		ignored = append(ignored, "dns."+field)
	}
	return ProfileBaseView{
		ProfileID: profileID,
		Base:      raw,
		DNS: BaseDNSView{
			Effective: dnsEffective,
			Overrides: dnsOverrides,
			Defaults:  dnsDefaults,
		},
		GeoIP: BaseGeoIPView{
			Effective: geoEffective,
			Overrides: geoOverrides,
			Defaults:  geoDefaults,
		},
		ManagedDNS: BaseManagedDNS{
			Keys: []string{
				"dns." + domain.DNSProxyServerNameserver,
				"dns." + domain.DNSProxyServerNameserverPolicy,
			},
			Ignored: ignored,
		},
	}, nil
}

// extractDNSView validates the base dns section and returns the overrides plus
// the effective values (defaults overlaid by overrides).
func extractDNSView(mapping map[string]any, defaults BaseDNSConfig) (BaseDNSOverrides, BaseDNSConfig, domain.Diagnostics) {
	raw, present := mapping["dns"]
	if !present {
		return BaseDNSOverrides{}, defaults, nil
	}
	if raw == nil {
		return BaseDNSOverrides{}, defaults, domain.Diagnostics{
			baseFieldError(diagBaseDNSInvalid, "dns", "dns must be a mapping"),
		}
	}
	dns, ok := raw.(map[string]any)
	if !ok {
		return BaseDNSOverrides{}, defaults, domain.Diagnostics{
			baseFieldError(diagBaseDNSInvalid, "dns", "dns must be a mapping"),
		}
	}
	return extractDNSValues(dns, defaults)
}

// extractDNSValues reads the editable DNS fields from one dns mapping.
func extractDNSValues(dns map[string]any, defaults BaseDNSConfig) (BaseDNSOverrides, BaseDNSConfig, domain.Diagnostics) {
	overrides := BaseDNSOverrides{}
	effective := defaults
	var diags domain.Diagnostics

	if value := takeBool(dns, "enable", "dns.enable", &diags); value != nil {
		overrides.Enable = value
		effective.Enable = *value
	}
	if value := takeString(dns, "listen", "dns.listen", &diags); value != nil {
		if !validDNSListen(*value) {
			diags = append(diags, baseFieldError(diagBaseDNSInvalid, "dns.listen",
				fmt.Sprintf("dns.listen %q must be a host:port listener or empty", *value)))
		} else {
			overrides.Listen = value
			effective.Listen = *value
		}
	}
	if value := takeBool(dns, "ipv6", "dns.ipv6", &diags); value != nil {
		overrides.IPv6 = value
		effective.IPv6 = *value
	}
	if value := takeString(dns, "enhanced-mode", "dns.enhanced-mode", &diags); value != nil {
		if *value != "fake-ip" && *value != "redir-host" {
			diags = append(diags, baseFieldError(diagBaseDNSInvalid, "dns.enhanced-mode",
				fmt.Sprintf("dns.enhanced-mode %q must be fake-ip or redir-host", *value)))
		} else {
			overrides.EnhancedMode = value
			effective.EnhancedMode = *value
		}
	}
	if value := takeString(dns, "fake-ip-range", "dns.fake-ip-range", &diags); value != nil {
		if !validIPv4Prefix(*value) {
			diags = append(diags, baseFieldError(diagBaseDNSInvalid, "dns.fake-ip-range",
				fmt.Sprintf("dns.fake-ip-range %q must be an IPv4 CIDR prefix", *value)))
		} else {
			overrides.FakeIPRange = value
			effective.FakeIPRange = *value
		}
	}
	if value := takeStringList(dns, "fake-ip-filter", "dns.fake-ip-filter", &diags); value != nil {
		overrides.FakeIPFilter = value
		effective.FakeIPFilter = *value
	}
	if value := takeBool(dns, "use-hosts", "dns.use-hosts", &diags); value != nil {
		overrides.UseHosts = value
		effective.UseHosts = *value
	}
	if value := takeBool(dns, "respect-rules", "dns.respect-rules", &diags); value != nil {
		overrides.RespectRules = value
		effective.RespectRules = *value
	}
	if value := takeStringList(dns, "default-nameserver", "dns.default-nameserver", &diags); value != nil {
		var valid = true
		for _, entry := range *value {
			if !validDefaultNameserver(entry) {
				valid = false
				diags = append(diags, baseFieldError(diagBaseDNSInvalid, "dns.default-nameserver",
					fmt.Sprintf("dns.default-nameserver entry %q must be a pure IP, scheme+IP or system", entry)))
			}
		}
		if valid {
			overrides.DefaultNameserver = value
			effective.DefaultNameserver = *value
		}
	}
	if value := takeStringList(dns, "nameserver", "dns.nameserver", &diags); value != nil {
		if validateDNSServers(*value, "dns.nameserver", &diags) {
			overrides.Nameserver = value
			effective.Nameserver = *value
		}
	}
	if value := takeStringList(dns, "fallback", "dns.fallback", &diags); value != nil {
		if validateDNSServers(*value, "dns.fallback", &diags) {
			overrides.Fallback = value
			effective.Fallback = *value
		}
	}
	if raw, present := dns["fallback-filter"]; present {
		if raw == nil {
			diags = append(diags, baseFieldError(diagBaseDNSInvalid, "dns.fallback-filter",
				"dns.fallback-filter must be a mapping"))
		} else if filter, ok := raw.(map[string]any); !ok {
			diags = append(diags, baseFieldError(diagBaseDNSInvalid, "dns.fallback-filter",
				"dns.fallback-filter must be a mapping"))
		} else {
			filterOverrides, filterEffective, filterDiags := extractFallbackFilter(filter, defaults.FallbackFilter)
			diags = append(diags, filterDiags...)
			overrides.FallbackFilter = &filterOverrides
			effective.FallbackFilter = filterEffective
		}
	}
	if raw, present := dns["nameserver-policy"]; present {
		if raw == nil {
			diags = append(diags, baseFieldError(diagBaseDNSInvalid, "dns.nameserver-policy",
				"dns.nameserver-policy must be a mapping"))
		} else if policy, ok := raw.(map[string]any); !ok {
			diags = append(diags, baseFieldError(diagBaseDNSInvalid, "dns.nameserver-policy",
				"dns.nameserver-policy must be a mapping"))
		} else {
			policyOverrides, policyDiags := extractNameserverPolicy(policy)
			diags = append(diags, policyDiags...)
			overrides.NameserverPolicy = &policyOverrides
			effective.NameserverPolicy = copyPolicyMap(policyOverrides)
		}
	}
	return overrides, effective, diags
}

// extractFallbackFilter reads the editable fallback-filter subkeys. Unknown
// subkeys (for example geosite) are preserved in the raw base and ignored here.
func extractFallbackFilter(filter map[string]any, defaults BaseFallbackFilter) (BaseFallbackFilterOverrides, BaseFallbackFilter, domain.Diagnostics) {
	overrides := BaseFallbackFilterOverrides{}
	effective := defaults
	var diags domain.Diagnostics

	if raw, present := filter["geoip"]; present {
		if value, ok := raw.(bool); !ok {
			diags = append(diags, baseFieldError(diagBaseDNSInvalid, "dns.fallback-filter.geoip",
				"dns.fallback-filter.geoip must be a boolean"))
		} else {
			overrides.GeoIP = &value
			effective.GeoIP = value
		}
	}
	if raw, present := filter["geoip-code"]; present {
		value, ok := raw.(string)
		value = strings.TrimSpace(value)
		if !ok || value == "" {
			diags = append(diags, baseFieldError(diagBaseDNSInvalid, "dns.fallback-filter.geoip-code",
				"dns.fallback-filter.geoip-code must be a non-empty string"))
		} else {
			overrides.GeoIPCode = &value
			effective.GeoIPCode = value
		}
	}
	if raw, present := filter["ipcidr"]; present {
		if value, ok := normalizedStringList(raw); !ok {
			diags = append(diags, baseFieldError(diagBaseDNSInvalid, "dns.fallback-filter.ipcidr",
				"dns.fallback-filter.ipcidr must be a sequence of CIDR strings"))
		} else {
			valid := true
			for _, entry := range value {
				if _, err := netip.ParsePrefix(entry); err != nil {
					valid = false
					diags = append(diags, baseFieldError(diagBaseDNSInvalid, "dns.fallback-filter.ipcidr",
						fmt.Sprintf("dns.fallback-filter.ipcidr entry %q is not a CIDR prefix", entry)))
				}
			}
			if valid {
				overrides.IPCIDR = &value
				effective.IPCIDR = value
			}
		}
	}
	if raw, present := filter["domain"]; present {
		if value, ok := normalizedStringList(raw); !ok {
			diags = append(diags, baseFieldError(diagBaseDNSInvalid, "dns.fallback-filter.domain",
				"dns.fallback-filter.domain must be a sequence of domain strings"))
		} else {
			valid := true
			for _, entry := range value {
				if !validDomainPattern(entry) {
					valid = false
					diags = append(diags, baseFieldError(diagBaseDNSInvalid, "dns.fallback-filter.domain",
						fmt.Sprintf("dns.fallback-filter.domain entry %q is not a valid domain pattern", entry)))
				}
			}
			if valid {
				overrides.Domain = &value
				effective.Domain = value
			}
		}
	}
	return overrides, effective, diags
}

// extractNameserverPolicy validates and normalizes dns.nameserver-policy.
func extractNameserverPolicy(policy map[string]any) (map[string][]string, domain.Diagnostics) {
	out := make(map[string][]string, len(policy))
	var diags domain.Diagnostics
	keys := make([]string, 0, len(policy))
	for key := range policy {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	seen := make(map[string]string, len(keys))
	for _, rawKey := range keys {
		key := strings.TrimSpace(rawKey)
		if key == "" {
			diags = append(diags, baseFieldError(diagBaseDNSInvalid, "dns.nameserver-policy",
				"dns.nameserver-policy key must not be empty"))
			continue
		}
		parts := strings.Split(key, ",")
		validKey := true
		for _, part := range parts {
			part = strings.TrimSpace(part)
			if part == "" {
				validKey = false
				diags = append(diags, baseFieldError(diagBaseDNSInvalid, "dns.nameserver-policy",
					fmt.Sprintf("dns.nameserver-policy key %q contains an empty domain", key)))
				continue
			}
			normalized := normalizePolicyKey(part)
			if !validPolicyKey(normalized) {
				validKey = false
				diags = append(diags, baseFieldError(diagBaseDNSInvalid, "dns.nameserver-policy",
					fmt.Sprintf("dns.nameserver-policy key %q is not a valid domain, +.suffix, geosite: or rule-set: key", part)))
				continue
			}
			if previous, duplicate := seen[normalized]; duplicate {
				validKey = false
				diags = append(diags, baseFieldError(diagBaseDNSInvalid, "dns.nameserver-policy",
					fmt.Sprintf("dns.nameserver-policy maps %q more than once (%q and %q)", normalized, previous, key)))
				continue
			}
			seen[normalized] = key
		}
		servers, ok := policyServers(policy[rawKey])
		if !ok {
			diags = append(diags, baseFieldError(diagBaseDNSInvalid, "dns.nameserver-policy",
				fmt.Sprintf("dns.nameserver-policy[%q] must be a string or a sequence of strings", key)))
			continue
		}
		if len(servers) == 0 {
			diags = append(diags, baseFieldError(diagBaseDNSInvalid, "dns.nameserver-policy",
				fmt.Sprintf("dns.nameserver-policy[%q] must contain at least one DNS server", key)))
			continue
		}
		validServers := true
		for _, server := range servers {
			if !validDNSServer(server) {
				validServers = false
				diags = append(diags, baseFieldError(diagBaseDNSInvalid, "dns.nameserver-policy",
					fmt.Sprintf("dns.nameserver-policy[%q] value %q is not a supported DNS server", key, server)))
			}
		}
		if validKey && validServers {
			out[key] = servers
		}
	}
	return out, diags
}

// extractGeoIPView validates the top-level GeoIP fields and returns the base
// overrides plus effective values.
func extractGeoIPView(mapping map[string]any, defaults BaseGeoIPConfig) (BaseGeoIPOverrides, BaseGeoIPConfig, domain.Diagnostics) {
	overrides := BaseGeoIPOverrides{}
	effective := defaults
	var diags domain.Diagnostics

	if raw, present := mapping["geodata-mode"]; present {
		if value, ok := raw.(bool); !ok {
			diags = append(diags, baseFieldError(diagBaseGeoIPInvalid, "geodata-mode",
				"geodata-mode must be a boolean"))
		} else {
			overrides.GeodataMode = &value
			effective.GeodataMode = value
		}
	}
	if raw, present := mapping["geodata-loader"]; present {
		value, ok := raw.(string)
		value = strings.TrimSpace(value)
		if !ok || !validGeodataLoader(value) {
			diags = append(diags, baseFieldError(diagBaseGeoIPInvalid, "geodata-loader",
				fmt.Sprintf("geodata-loader %q must be memconservative, memc or standard", value)))
		} else {
			overrides.GeodataLoader = &value
			effective.GeodataLoader = value
		}
	}
	if raw, present := mapping["geo-auto-update"]; present {
		if value, ok := raw.(bool); !ok {
			diags = append(diags, baseFieldError(diagBaseGeoIPInvalid, "geo-auto-update",
				"geo-auto-update must be a boolean"))
		} else {
			overrides.GeoAutoUpdate = &value
			effective.GeoAutoUpdate = value
		}
	}
	if raw, present := mapping["geo-update-interval"]; present {
		if value, ok := intValue(raw); !ok || value <= 0 {
			diags = append(diags, baseFieldError(diagBaseGeoIPInvalid, "geo-update-interval",
				"geo-update-interval must be a positive integer number of hours"))
		} else {
			overrides.GeoUpdateInterval = &value
			effective.GeoUpdateInterval = value
		}
	}
	if raw, present := mapping["geox-url"]; present {
		if raw == nil {
			diags = append(diags, baseFieldError(diagBaseGeoIPInvalid, "geox-url",
				"geox-url must be a mapping"))
		} else if urls, ok := raw.(map[string]any); !ok {
			diags = append(diags, baseFieldError(diagBaseGeoIPInvalid, "geox-url",
				"geox-url must be a mapping"))
		} else {
			urlOverrides, urlEffective, urlDiags := extractGeoXURL(urls, defaults.GeoXURL)
			diags = append(diags, urlDiags...)
			overrides.GeoXURL = &urlOverrides
			effective.GeoXURL = urlEffective
		}
	}
	return overrides, effective, diags
}

// extractGeoXURL validates the four geox-url entries. Unknown subkeys are
// preserved in the raw base and ignored here.
func extractGeoXURL(urls map[string]any, defaults BaseGeoXURL) (BaseGeoXURLOverrides, BaseGeoXURL, domain.Diagnostics) {
	overrides := BaseGeoXURLOverrides{}
	effective := defaults
	var diags domain.Diagnostics
	fields := []struct {
		key    string
		target **string
		value  *string
	}{
		{"geoip", &overrides.GeoIP, &effective.GeoIP},
		{"geosite", &overrides.GeoSite, &effective.GeoSite},
		{"mmdb", &overrides.MMDB, &effective.MMDB},
		{"asn", &overrides.ASN, &effective.ASN},
	}
	for _, field := range fields {
		raw, present := urls[field.key]
		if !present {
			continue
		}
		value, ok := raw.(string)
		value = strings.TrimSpace(value)
		if !ok || !validGeoURL(value) {
			diags = append(diags, baseFieldError(diagBaseGeoIPInvalid, "geox-url."+field.key,
				fmt.Sprintf("geox-url.%s %q must be an absolute http(s) URL", field.key, value)))
			continue
		}
		*field.target = &value
		*field.value = value
	}
	return overrides, effective, diags
}

// validateEffectiveBaseDNS enforces the cross-field DNS constraints that can be
// checked without sources. Preconditions that depend on derived resolvers stay
// in dnsfusion and are reported by preview.
func validateEffectiveBaseDNS(effective BaseDNSConfig) domain.Diagnostics {
	var diags domain.Diagnostics
	if effective.Enable && len(effective.Nameserver) == 0 {
		diags = append(diags, baseFieldError(diagBaseDNSInvalid, "dns.nameserver",
			"dns.enable is true but dns.nameserver is empty"))
	}
	if len(effective.DefaultNameserver) == 0 {
		diags = append(diags, baseFieldError(diagBaseDNSInvalid, "dns.default-nameserver",
			"dns.default-nameserver must contain at least one pure IP entry"))
	}
	return diags
}

// takeBool reads an optional boolean field.
func takeBool(m map[string]any, key, path string, diags *domain.Diagnostics) *bool {
	raw, present := m[key]
	if !present {
		return nil
	}
	value, ok := raw.(bool)
	if !ok {
		*diags = append(*diags, baseFieldError(diagBaseDNSInvalid, path, path+" must be a boolean"))
		return nil
	}
	return &value
}

// takeString reads an optional trimmed string field.
func takeString(m map[string]any, key, path string, diags *domain.Diagnostics) *string {
	raw, present := m[key]
	if !present {
		return nil
	}
	value, ok := raw.(string)
	if !ok {
		*diags = append(*diags, baseFieldError(diagBaseDNSInvalid, path, path+" must be a string"))
		return nil
	}
	value = strings.TrimSpace(value)
	return &value
}

// takeStringList reads an optional normalized string list.
func takeStringList(m map[string]any, key, path string, diags *domain.Diagnostics) *[]string {
	raw, present := m[key]
	if !present {
		return nil
	}
	value, ok := normalizedStringList(raw)
	if !ok {
		*diags = append(*diags, baseFieldError(diagBaseDNSInvalid, path, path+" must be a sequence of strings"))
		return nil
	}
	return &value
}

// normalizedStringList converts a YAML string sequence to trimmed, non-empty
// strings. Empty strings are documented no-ops and are dropped.
func normalizedStringList(raw any) ([]string, bool) {
	var items []string
	switch typed := raw.(type) {
	case []string:
		items = typed
	case []any:
		items = make([]string, 0, len(typed))
		for _, item := range typed {
			text, ok := item.(string)
			if !ok {
				return nil, false
			}
			items = append(items, text)
		}
	default:
		return nil, false
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item != "" {
			out = append(out, item)
		}
	}
	return out, true
}

// policyServers normalizes one nameserver-policy value; mihomo accepts either
// a single string or a sequence of strings.
func policyServers(raw any) ([]string, bool) {
	switch typed := raw.(type) {
	case string:
		text := strings.TrimSpace(typed)
		if text == "" {
			return []string{}, true
		}
		return []string{text}, true
	case []string:
		return normalizedStringList(typed)
	case []any:
		return normalizedStringList(typed)
	default:
		return nil, false
	}
}

// validateDNSServers validates server list entries and records one diagnostic
// per unusable entry.
func validateDNSServers(servers []string, path string, diags *domain.Diagnostics) bool {
	valid := true
	for _, server := range servers {
		if validDNSServer(server) {
			continue
		}
		valid = false
		*diags = append(*diags, baseFieldError(diagBaseDNSInvalid, path,
			fmt.Sprintf("%s entry %q is not a supported DNS server", path, server)))
	}
	return valid
}

// baseFieldError builds one DNS/GeoIP field diagnostic.
func baseFieldError(code domain.DiagnosticCode, field, message string) domain.Diagnostic {
	return domain.Diagnostic{
		Severity: domain.SeverityError,
		Code:     code,
		Scope:    domain.ScopeProfile,
		Location: domain.Location{"field": field},
		Message:  message,
	}
}

// validDNSListen reports whether a dns.listen value is empty or a host:port
// address (":7874" is accepted, matching mihomo).
func validDNSListen(raw string) bool {
	if raw == "" {
		return true
	}
	_, portText, err := net.SplitHostPort(raw)
	if err != nil {
		return false
	}
	port, err := strconv.Atoi(portText)
	return err == nil && port >= 1 && port <= 65535
}

// validIPv4Prefix reports whether raw is an IPv4 CIDR prefix.
func validIPv4Prefix(raw string) bool {
	prefix, err := netip.ParsePrefix(raw)
	return err == nil && prefix.Addr().Is4()
}

// validDNSServer reports whether one DNS server entry is accepted by mihomo.
func validDNSServer(entry string) bool {
	entry = strings.TrimSpace(entry)
	if entry == "" {
		return false
	}
	if index := strings.IndexByte(entry, '#'); index >= 0 {
		entry = strings.TrimSpace(entry[:index])
	}
	if entry == "" {
		return false
	}
	if strings.EqualFold(entry, "system") {
		return true
	}
	if index := strings.Index(entry, "://"); index > 0 {
		return dnsServerSchemes[strings.ToLower(entry[:index])]
	}
	_, err := netip.ParseAddr(entry)
	return err == nil
}

// validDefaultNameserver reports whether one default-nameserver entry is a
// pure IP (optionally with a scheme and port) or system.
func validDefaultNameserver(entry string) bool {
	entry = strings.TrimSpace(entry)
	if entry == "" {
		return false
	}
	if index := strings.IndexByte(entry, '#'); index >= 0 {
		entry = strings.TrimSpace(entry[:index])
	}
	if strings.EqualFold(entry, "system") {
		return true
	}
	rest := entry
	if index := strings.Index(entry, "://"); index > 0 {
		scheme := strings.ToLower(entry[:index])
		if !dnsServerSchemes[scheme] {
			return false
		}
		if scheme == "https" || scheme == "h3" {
			parsed, err := url.Parse(entry)
			if err != nil || parsed.Host == "" {
				return false
			}
			_, parseErr := netip.ParseAddr(parsed.Hostname())
			return parseErr == nil
		}
		rest = entry[index+3:]
	}
	if host, _, err := net.SplitHostPort(rest); err == nil {
		rest = host
	}
	rest = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(rest), "["), "]")
	_, err := netip.ParseAddr(rest)
	return err == nil
}

// validPolicyKey mirrors the generated-configuration validator's policy key
// rules. normalized is lowercase without a trailing dot.
func validPolicyKey(normalized string) bool {
	if normalized == "" || strings.ContainsAny(normalized, " \t/") {
		return false
	}
	if strings.HasPrefix(normalized, "geosite:") || strings.HasPrefix(normalized, "rule-set:") {
		return len(strings.SplitN(normalized, ":", 2)[1]) > 0
	}
	suffix := strings.TrimPrefix(normalized, "+.")
	if suffix == "" {
		return false
	}
	for _, label := range strings.Split(suffix, ".") {
		if label == "" {
			return false
		}
		for _, r := range label {
			switch {
			case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_', r == '*', r > 127:
			default:
				return false
			}
		}
	}
	return true
}

// normalizePolicyKey lowercases a policy key and removes its trailing dot.
func normalizePolicyKey(key string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(key), "."))
}

// validDomainPattern is a deliberately broad check for fallback-filter domains.
func validDomainPattern(value string) bool {
	return value != "" && !strings.ContainsAny(value, " \t/")
}

// validGeodataLoader reports whether mihomo accepts the geodata loader name.
// "memc" is mihomo's alias for "memconservative".
func validGeodataLoader(loader string) bool {
	return loader == "memconservative" || loader == "standard" || loader == "memc"
}

// validGeoURL reports whether a geox-url entry is an absolute http(s) URL.
func validGeoURL(raw string) bool {
	parsed, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Host != ""
}

// intValue extracts an integer from a decoded YAML scalar.
func intValue(raw any) (int, bool) {
	switch typed := raw.(type) {
	case int:
		return typed, true
	case int64:
		return int(typed), true
	case uint64:
		return int(typed), true
	default:
		return 0, false
	}
}

// copyPolicyMap clones a nameserver-policy map.
func copyPolicyMap(policy map[string][]string) map[string][]string {
	out := make(map[string][]string, len(policy))
	for key, servers := range policy {
		out[key] = append([]string(nil), servers...)
	}
	return out
}
