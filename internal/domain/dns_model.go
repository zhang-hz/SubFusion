package domain

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"net/url"
	"strings"
)

// CodeDNSModelInvalid is the stable diagnostic and API code for every DNS
// model validation failure.
const CodeDNSModelInvalid DiagnosticCode = "DNS_MODEL_INVALID"

// Base DNS keys owned by the per-profile DNS model. The model compiles these
// five fields; Base only stores the remaining (advanced) DNS fields. When a
// model exists a Base carrying any of them is rejected by the API to keep one
// source of truth.
const (
	DNSNameserver        = "nameserver"
	DNSFallback          = "fallback"
	DNSDefaultNameserver = "default-nameserver"
	DNSDirectNameserver  = "direct-nameserver"
	DNSNameserverPolicy  = "nameserver-policy"
)

// DNSModelOwnedKeys lists the model-owned Base DNS keys in documented order.
var DNSModelOwnedKeys = []string{
	DNSNameserver,
	DNSFallback,
	DNSDefaultNameserver,
	DNSDirectNameserver,
	DNSNameserverPolicy,
}

// IsDNSModelOwnedKey reports whether key is owned by the profile DNS model.
func IsDNSModelOwnedKey(key string) bool {
	for _, owned := range DNSModelOwnedKeys {
		if owned == key {
			return true
		}
	}
	return false
}

// DNSModelVersion is the only supported DNS model schema version.
const DNSModelVersion = 1

// DNSRuleKind names the supported nameserver-policy rule kinds. GeoIP is
// deliberately absent: mihomo has no geoip: nameserver-policy key and GeoIP /
// GeoSite based DNS selection belongs to the fallback-filter + fallback group.
type DNSRuleKind string

// Supported DNS rule kinds.
const (
	DNSRuleKindDomain     DNSRuleKind = "domain"
	DNSRuleKindSuffixPlus DNSRuleKind = "suffix_plus"
	DNSRuleKindSuffixDot  DNSRuleKind = "suffix_dot"
	DNSRuleKindGeosite    DNSRuleKind = "geosite"
	DNSRuleKindRuleSet    DNSRuleKind = "rule_set"
)

// DNSProfile is the structured DNS model of one profile. It owns the regular
// DNS lists and the nameserver policy; advanced DNS fields stay in the Base.
type DNSProfile struct {
	Version int         `json:"version" yaml:"version"`
	Sources []DNSSource `json:"sources" yaml:"sources"`
	Groups  []DNSGroup  `json:"groups" yaml:"groups"`
	Policy  DNSPolicy   `json:"policy" yaml:"policy"`
}

// DNSSource is one reusable DNS server entry. Server is the raw mihomo server
// string, for example "https://dns.alidns.com/dns-query#h3=true".
type DNSSource struct {
	ID     string `json:"id" yaml:"id"`
	Name   string `json:"name" yaml:"name"`
	Server string `json:"server" yaml:"server"`
}

// DNSGroup is an ordered list of source IDs. A source may belong to several
// groups; groups never nest and carry no weights.
type DNSGroup struct {
	ID      string   `json:"id" yaml:"id"`
	Name    string   `json:"name" yaml:"name"`
	Sources []string `json:"sources" yaml:"sources"`
}

// DNSPolicy assigns groups to the mihomo DNS roles and declares ordered
// nameserver-policy rules. Empty FallbackGroup, DefaultNameserverGroup and
// DirectNameserverGroup omit the corresponding field at compile time;
// NameserverGroup is required.
type DNSPolicy struct {
	NameserverGroup        string    `json:"nameserver_group" yaml:"nameserver_group"`
	FallbackGroup          string    `json:"fallback_group" yaml:"fallback_group"`
	DefaultNameserverGroup string    `json:"default_nameserver_group" yaml:"default_nameserver_group"`
	DirectNameserverGroup  string    `json:"direct_nameserver_group" yaml:"direct_nameserver_group"`
	Rules                  []DNSRule `json:"rules" yaml:"rules"`
}

// DNSRule is one nameserver-policy rule: domains matching Kind/Value resolve
// through the servers of Group, in declaration order.
type DNSRule struct {
	Kind  DNSRuleKind `json:"kind" yaml:"kind"`
	Value string      `json:"value" yaml:"value"`
	Group string      `json:"group" yaml:"group"`
}

// NormalizeDNSProfile replaces nil slices with empty ones so JSON and YAML
// output is stable ([] instead of null).
func NormalizeDNSProfile(model DNSProfile) DNSProfile {
	if model.Sources == nil {
		model.Sources = []DNSSource{}
	}
	if model.Groups == nil {
		model.Groups = []DNSGroup{}
	}
	for index := range model.Groups {
		if model.Groups[index].Sources == nil {
			model.Groups[index].Sources = []string{}
		}
	}
	if model.Policy.Rules == nil {
		model.Policy.Rules = []DNSRule{}
	}
	return model
}

// DecodeDNSProfileJSON strictly decodes one DNS model JSON document. Unknown
// fields, trailing data and wrong types are rejected so a typo can never be
// silently dropped.
func DecodeDNSProfileJSON(data []byte) (DNSProfile, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return DNSProfile{}, errors.New("DNS model is empty")
	}
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.DisallowUnknownFields()
	var model DNSProfile
	if err := decoder.Decode(&model); err != nil {
		return DNSProfile{}, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err != nil {
			return DNSProfile{}, err
		}
		return DNSProfile{}, errors.New("DNS model must be a single JSON value")
	}
	return NormalizeDNSProfile(model), nil
}

// DecodeDNSProfile decodes a stored or raw DNS model JSON string.
func DecodeDNSProfile(raw string) (DNSProfile, error) {
	return DecodeDNSProfileJSON([]byte(raw))
}

// EncodeDNSProfile encodes one DNS model as compact JSON for storage.
func EncodeDNSProfile(model DNSProfile) (string, error) {
	encoded, err := json.Marshal(NormalizeDNSProfile(model))
	if err != nil {
		return "", fmt.Errorf("domain: encode DNS model: %w", err)
	}
	return string(encoded), nil
}

// Validate enforces every DNS model invariant: schema version, unique
// non-empty ids/names, existing references, non-empty groups, source server
// syntax, role groups, rule kinds/values and duplicate policy keys.
func (m DNSProfile) Validate() Diagnostics {
	var diags Diagnostics
	add := func(field, message, hint string) {
		diags = append(diags, Diagnostic{
			Severity: SeverityError,
			Code:     CodeDNSModelInvalid,
			Scope:    ScopeDNS,
			Location: Location{"field": field},
			Message:  message,
			Hint:     hint,
		})
	}

	if m.Version != DNSModelVersion {
		add("model.version", fmt.Sprintf("DNS model version %d is not supported", m.Version), "use version 1")
	}
	if len(m.Sources) == 0 {
		add("model.sources", "DNS model must define at least one source", "add a source with id, name and server")
	}

	sourceIDs := make(map[string]int, len(m.Sources))
	sourceNames := make(map[string]int, len(m.Sources))
	for index, source := range m.Sources {
		base := fmt.Sprintf("model.sources[%d]", index)
		id := source.ID
		switch {
		case strings.TrimSpace(id) == "":
			add(base+".id", "DNS source id must not be empty", "")
		case hasControlChars(id):
			add(base+".id", fmt.Sprintf("DNS source id %q contains control characters", id), "")
		default:
			if previous, duplicate := sourceIDs[id]; duplicate {
				add(base+".id", fmt.Sprintf("DNS source id %q is already defined by model.sources[%d]", id, previous), "source ids must be unique")
			} else {
				sourceIDs[id] = index
			}
		}
		name := source.Name
		switch {
		case strings.TrimSpace(name) == "":
			add(base+".name", "DNS source name must not be empty", "")
		case hasControlChars(name):
			add(base+".name", fmt.Sprintf("DNS source name %q contains control characters", name), "")
		default:
			if previous, duplicate := sourceNames[name]; duplicate {
				add(base+".name", fmt.Sprintf("DNS source name %q is already defined by model.sources[%d]", name, previous), "source names must be unique")
			} else {
				sourceNames[name] = index
			}
		}
		server := strings.TrimSpace(source.Server)
		switch {
		case server == "":
			add(base+".server", "DNS source server must not be empty", "use a mihomo DNS server such as https://dns.example.com/dns-query")
		case !ValidDNSModelServer(server):
			add(base+".server", fmt.Sprintf("DNS source server %q is not a valid DNS server", source.Server), "use scheme://host[:port][/path][#fragment] such as https://dns.example.com/dns-query, tls://1.1.1.1:853 or an IP address")
		}
	}

	groupIDs := make(map[string]int, len(m.Groups))
	groupNames := make(map[string]int, len(m.Groups))
	for index, group := range m.Groups {
		base := fmt.Sprintf("model.groups[%d]", index)
		id := group.ID
		switch {
		case strings.TrimSpace(id) == "":
			add(base+".id", "DNS group id must not be empty", "")
		case hasControlChars(id):
			add(base+".id", fmt.Sprintf("DNS group id %q contains control characters", id), "")
		default:
			if previous, duplicate := groupIDs[id]; duplicate {
				add(base+".id", fmt.Sprintf("DNS group id %q is already defined by model.groups[%d]", id, previous), "group ids must be unique")
			} else {
				groupIDs[id] = index
			}
		}
		name := group.Name
		switch {
		case strings.TrimSpace(name) == "":
			add(base+".name", "DNS group name must not be empty", "")
		case hasControlChars(name):
			add(base+".name", fmt.Sprintf("DNS group name %q contains control characters", name), "")
		default:
			if previous, duplicate := groupNames[name]; duplicate {
				add(base+".name", fmt.Sprintf("DNS group name %q is already defined by model.groups[%d]", name, previous), "group names must be unique")
			} else {
				groupNames[name] = index
			}
		}
		if len(group.Sources) == 0 {
			add(base+".sources", "DNS group must reference at least one source", "add at least one source id to the group")
		}
		seen := make(map[string]bool, len(group.Sources))
		for sourceIndex, sourceID := range group.Sources {
			field := fmt.Sprintf("%s.sources[%d]", base, sourceIndex)
			if _, exists := sourceIDs[sourceID]; !exists {
				add(field, fmt.Sprintf("DNS group references unknown source %q", sourceID), "reference a declared source id or add the source")
				continue
			}
			if seen[sourceID] {
				add(field, fmt.Sprintf("DNS group lists source %q more than once", sourceID), "group sources must be unique")
			}
			seen[sourceID] = true
		}
	}

	role := func(field, group string, required bool) {
		if group == "" {
			if required {
				add(field, fmt.Sprintf("%s is required", field), "assign an existing DNS group to the nameserver role")
			}
			return
		}
		if _, exists := groupIDs[group]; !exists {
			add(field, fmt.Sprintf("%s references unknown DNS group %q", field, group), "reference a declared group id")
		}
	}
	role("model.policy.nameserver_group", m.Policy.NameserverGroup, true)
	role("model.policy.fallback_group", m.Policy.FallbackGroup, false)
	role("model.policy.default_nameserver_group", m.Policy.DefaultNameserverGroup, false)
	role("model.policy.direct_nameserver_group", m.Policy.DirectNameserverGroup, false)

	ruleKeys := make(map[string]int, len(m.Policy.Rules))
	for index, rule := range m.Policy.Rules {
		base := fmt.Sprintf("model.policy.rules[%d]", index)
		kindValid := false
		switch rule.Kind {
		case DNSRuleKindDomain, DNSRuleKindSuffixPlus, DNSRuleKindSuffixDot, DNSRuleKindGeosite, DNSRuleKindRuleSet:
			kindValid = true
		case DNSRuleKind("geoip"):
			add(base+".kind", "geoip is not a valid nameserver-policy rule kind", "GeoIP/GeoSite based DNS selection uses fallback-filter (geoip/geosite) together with the fallback group instead of nameserver-policy")
		default:
			add(base+".kind", fmt.Sprintf("unsupported DNS rule kind %q", rule.Kind), "use domain, suffix_plus, suffix_dot, geosite or rule_set")
		}
		valueOK := false
		if kindValid {
			_, ok := rule.PolicyKey()
			if ok {
				valueOK = true
			} else {
				add(base+".value", ruleValueError(rule.Kind, rule.Value), ruleValueHint(rule.Kind, rule.Value))
			}
		}
		if rule.Group == "" {
			add(base+".group", "DNS rule group is required", "assign an existing DNS group to the rule")
		} else if _, exists := groupIDs[rule.Group]; !exists {
			add(base+".group", fmt.Sprintf("DNS rule references unknown DNS group %q", rule.Group), "reference a declared group id")
		}
		if kindValid && valueOK {
			key, _ := rule.PolicyKey()
			dedupe := ruleDedupeKey(rule, key)
			if previous, duplicate := ruleKeys[dedupe]; duplicate {
				add(base+".value", fmt.Sprintf("DNS policy key %q is already declared by model.policy.rules[%d]", key, previous), "duplicate nameserver-policy keys are rejected; merge the rules")
			} else {
				ruleKeys[dedupe] = index
			}
		}
	}
	return diags
}

// PolicyKey returns the compiled mihomo nameserver-policy key of one rule:
// domain as-is, "+.value" for suffix_plus, ".value" for suffix_dot,
// "geosite:value" and "rule-set:value". It returns false when the kind or value
// is not representable.
func (r DNSRule) PolicyKey() (string, bool) {
	switch r.Kind {
	case DNSRuleKindDomain:
		// Domain keys are compiled verbatim (trimmed); validation is
		// case-insensitive and the dedupe key normalizes case/trailing dot.
		if _, ok := normalizeModelDomain(r.Value); !ok {
			return "", false
		}
		return strings.TrimSpace(r.Value), true
	case DNSRuleKindSuffixPlus:
		if _, ok := normalizeModelDomain(r.Value); !ok {
			return "", false
		}
		return "+." + strings.TrimSpace(r.Value), true
	case DNSRuleKindSuffixDot:
		if _, ok := normalizeModelDomain(r.Value); !ok {
			return "", false
		}
		return "." + strings.TrimSpace(r.Value), true
	case DNSRuleKindGeosite:
		value := strings.TrimSpace(r.Value)
		if !validGeositeValue(value) {
			return "", false
		}
		return "geosite:" + value, true
	case DNSRuleKindRuleSet:
		value := strings.TrimSpace(r.Value)
		if !validRuleSetValue(value) {
			return "", false
		}
		return "rule-set:" + value, true
	default:
		return "", false
	}
}

// ruleDedupeKey maps a compiled key to its duplicate-comparison form. Domain
// names are case-insensitive; geosite codes are compared case-insensitively;
// rule-set provider names are case-sensitive.
func ruleDedupeKey(rule DNSRule, key string) string {
	switch rule.Kind {
	case DNSRuleKindRuleSet:
		return key
	case DNSRuleKindGeosite:
		return strings.ToLower(key)
	default:
		return strings.ToLower(strings.TrimSuffix(key, "."))
	}
}

// ruleValueError describes why one rule value is unusable.
func ruleValueError(kind DNSRuleKind, value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "DNS rule value must not be empty"
	}
	if strings.HasPrefix(strings.ToLower(trimmed), "geoip:") {
		return fmt.Sprintf("DNS rule value %q uses a geoip: key, which mihomo nameserver-policy does not support", trimmed)
	}
	switch kind {
	case DNSRuleKindDomain, DNSRuleKindSuffixPlus, DNSRuleKindSuffixDot:
		if strings.HasPrefix(trimmed, "+.") || strings.HasPrefix(trimmed, ".") {
			return fmt.Sprintf("DNS rule value %q must be a bare domain without the +. or . prefix", value)
		}
		return fmt.Sprintf("DNS rule value %q is not a valid domain (use the bare domain, for example example.com)", value)
	case DNSRuleKindGeosite:
		return fmt.Sprintf("DNS rule value %q is not a valid geosite code", value)
	case DNSRuleKindRuleSet:
		return fmt.Sprintf("DNS rule value %q is not a valid rule-set name", value)
	default:
		return fmt.Sprintf("DNS rule value %q is not valid for kind %q", value, kind)
	}
}

// ruleValueHint adds the symptom-specific hint for one unusable rule value.
func ruleValueHint(kind DNSRuleKind, value string) string {
	trimmed := strings.TrimSpace(value)
	switch {
	case strings.HasPrefix(strings.ToLower(trimmed), "geoip:"):
		return "GeoIP/GeoSite based DNS selection uses fallback-filter (geoip/geosite) together with the fallback group instead of nameserver-policy"
	case kind == DNSRuleKindDomain || kind == DNSRuleKindSuffixPlus || kind == DNSRuleKindSuffixDot:
		if strings.HasPrefix(trimmed, "+.") || strings.HasPrefix(trimmed, ".") {
			return "enter the bare suffix (for example example.com); the rule kind adds the +. or . prefix"
		}
		return "use a bare domain without scheme, path or wildcard; choose suffix_plus or suffix_dot for suffix matching"
	case kind == DNSRuleKindGeosite:
		return "use a geosite code such as cn or category-ads-all without the geosite: prefix"
	case kind == DNSRuleKindRuleSet:
		return "use a Base rule-providers key without the rule-set: prefix"
	default:
		return "use domain, suffix_plus, suffix_dot, geosite or rule_set"
	}
}

// normalizeModelDomain normalizes a bare domain or suffix for domain,
// suffix_plus and suffix_dot rules. It returns false for prefixes, wildcards,
// IP literals and malformed labels.
func normalizeModelDomain(raw string) (string, bool) {
	text := strings.ToLower(strings.TrimSpace(raw))
	text = strings.TrimSuffix(text, ".")
	if text == "" || strings.HasPrefix(text, "+") || strings.HasPrefix(text, ".") {
		return "", false
	}
	if _, err := netip.ParseAddr(text); err == nil {
		return "", false
	}
	if strings.ContainsAny(text, " ,#/:*@?\\\t\r\n") {
		return "", false
	}
	labels := strings.Split(text, ".")
	for _, label := range labels {
		if label == "" || len(label) > 63 {
			return "", false
		}
		for _, r := range label {
			switch {
			case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_', r > 127:
			default:
				return "", false
			}
		}
	}
	if len(text) > 253 {
		return "", false
	}
	return text, true
}

// ValidGeositeCode reports whether value can be used as a geosite code
// (without the geosite: prefix), for example in a policy rule or a
// fallback-filter geosite list.
func ValidGeositeCode(value string) bool { return validGeositeValue(value) }

// validGeositeValue reports whether value can be used as a geosite: policy
// code (without the prefix). Geosite codes may contain characters such as "-",
// "_", "@" and "!" (for example "geolocation-!cn"); whitespace, commas and
// colons would break policy key parsing and are rejected.
func validGeositeValue(value string) bool {
	if value == "" || len(value) > 128 || hasControlChars(value) {
		return false
	}
	return !strings.ContainsAny(value, " \t\r\n,:")
}

// validRuleSetValue reports whether value can be used as a rule-set: policy
// name (without the prefix). Names follow the Base rule-providers key, so only
// whitespace, commas, control characters and separators that would break the
// policy key are rejected.
func validRuleSetValue(value string) bool {
	if value == "" || len(value) > 128 || hasControlChars(value) {
		return false
	}
	return !strings.ContainsAny(value, " \t\r\n,:")
}

// hasControlChars reports whether text contains ASCII control characters.
func hasControlChars(text string) bool {
	for _, r := range text {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

// dnsServerSchemes lists the DNS server schemes mihomo accepts in nameserver
// entries. It mirrors the generated-configuration validator.
var dnsServerSchemes = map[string]bool{
	"udp": true, "tcp": true, "tls": true, "http": true, "https": true,
	"quic": true, "h3": true, "dhcp": true, "system": true, "rcode": true,
	"ts": true, "et": true,
}

// ValidDNSServerEntry reports whether one DNS server entry is accepted by
// mihomo as a nameserver / fallback / policy value. It is the shared check used
// by the Base editor and the DNS model.
func ValidDNSServerEntry(entry string) bool {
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

// ValidDefaultNameserverEntry reports whether one default-nameserver entry is
// a pure IP (optionally with a scheme and port) or "system". mihomo resolves
// the other DNS servers through it, so hostnames and dhcp:// are rejected.
func ValidDefaultNameserverEntry(entry string) bool {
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
		if scheme == "https" || scheme == "h3" || scheme == "http" {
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

// ValidDNSModelServer validates the syntax of one mihomo DNS server entry used
// by the DNS model: scheme, host, port, path and query. mihomo-supported
// schemes are accepted with their scheme-specific shape; unknown schemes are
// still checked for a usable URL shape and left to the final mihomo validation.
// Plain entries (no scheme) must be an IP literal (optional port) or "system".
// Fragments (#group, #h3=true, interface names) are allowed and preserved.
func ValidDNSModelServer(entry string) bool {
	trimmed := strings.TrimSpace(entry)
	if trimmed == "" {
		return false
	}
	base := trimmed
	if index := strings.IndexByte(trimmed, '#'); index >= 0 {
		fragment := trimmed[index+1:]
		if hasControlChars(fragment) || strings.ContainsAny(fragment, "\r\n\t") {
			return false
		}
		base = strings.TrimSpace(trimmed[:index])
	}
	if base == "" || strings.ContainsAny(base, " \t\r\n") {
		return false
	}
	if strings.EqualFold(base, "system") {
		return true
	}
	schemeIndex := strings.Index(base, "://")
	if schemeIndex < 0 {
		// No scheme: an IP literal (with optional port), never a path/query.
		if strings.ContainsAny(base, "/?") {
			return false
		}
		host, port, ok := splitModelHostPort(base)
		if !ok {
			return false
		}
		if _, err := netip.ParseAddr(strings.Trim(host, "[]")); err != nil {
			return false
		}
		return port == "" || validModelPort(port)
	}
	scheme := strings.ToLower(base[:schemeIndex])
	rest := base[schemeIndex+3:]
	if !validModelScheme(scheme) {
		return false
	}
	switch scheme {
	case "system":
		return rest == "" || rest == "/"
	case "dhcp":
		return rest != "" && !strings.ContainsAny(rest, "/?") && !hasControlChars(rest)
	case "rcode":
		return rest != "" && !strings.ContainsAny(rest, "/?") && !hasControlChars(rest)
	case "http", "https":
		return validModelHTTPTarget(base)
	case "udp", "tcp", "tls", "quic", "ts", "et":
		if strings.ContainsAny(rest, "/?") {
			return false
		}
		host, port, ok := splitModelHostPort(rest)
		if !ok || host == "" {
			return false
		}
		if !validModelHost(host) {
			return false
		}
		return port == "" || validModelPort(port)
	default:
		// Unknown scheme: require a usable authority; mihomo decides support.
		return validModelHTTPTarget(base)
	}
}

// validModelScheme reports whether scheme has URL scheme syntax.
func validModelScheme(scheme string) bool {
	if scheme == "" {
		return false
	}
	for index, r := range scheme {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9', r == '+', r == '-', r == '.':
			if index == 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// validModelHTTPTarget validates a URL-shaped server entry (http/https or an
// unknown scheme deferred to mihomo).
func validModelHTTPTarget(entry string) bool {
	parsed, err := url.Parse(entry)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return false
	}
	hostname := parsed.Hostname()
	if hostname == "" || !validModelHost(hostname) {
		return false
	}
	if port := parsed.Port(); port != "" && !validModelPort(port) {
		return false
	}
	return true
}

// splitModelHostPort splits modelHost[:port] into host and port. IPv6 literals
// must be bracketed when a port or path follows; bare IPv6 is returned as the
// host with no port.
func splitModelHostPort(value string) (host, port string, ok bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", "", false
	}
	if strings.HasPrefix(value, "[") {
		end := strings.IndexByte(value, ']')
		if end < 0 {
			return "", "", false
		}
		host = value[:end+1]
		tail := value[end+1:]
		switch {
		case tail == "":
			return host, "", true
		case strings.HasPrefix(tail, ":"):
			return host, tail[1:], true
		default:
			return "", "", false
		}
	}
	if strings.Count(value, ":") > 1 {
		return value, "", true
	}
	if index := strings.LastIndexByte(value, ':'); index >= 0 {
		return value[:index], value[index+1:], true
	}
	return value, "", true
}

// validModelPort reports whether port is a numeric TCP/UDP port.
func validModelPort(port string) bool {
	if port == "" || len(port) > 5 {
		return false
	}
	value := 0
	for _, r := range port {
		if r < '0' || r > '9' {
			return false
		}
		value = value*10 + int(r-'0')
	}
	return value >= 1 && value <= 65535
}

// validModelHost reports whether host is an IP literal or a DNS hostname.
func validModelHost(host string) bool {
	if host == "" {
		return false
	}
	trimmed := strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	if _, err := netip.ParseAddr(trimmed); err == nil {
		return true
	}
	name := strings.TrimSuffix(strings.ToLower(host), ".")
	if name == "" || len(name) > 253 {
		return false
	}
	for _, label := range strings.Split(name, ".") {
		if label == "" || len(label) > 63 {
			return false
		}
		for index, r := range label {
			switch {
			case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_':
			case r == '-':
				if index == 0 || index == len(label)-1 {
					return false
				}
			default:
				return false
			}
		}
	}
	return true
}
