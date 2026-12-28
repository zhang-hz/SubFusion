package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/netip"
	"sort"
	"strings"

	"subfusion/internal/dnsfusion"
	"subfusion/internal/domain"
)

// DNS view sources and warning codes. The warning codes are read-only hints for
// the legacy derivation and for Base/model inconsistencies; they never block a
// GET.
const (
	dnsSourceModel  = "model"
	dnsSourceLegacy = "legacy"
)

const (
	diagDNSModelDerived       domain.DiagnosticCode = "DNS_MODEL_DERIVED"
	diagDNSModelPolicySkipped domain.DiagnosticCode = "DNS_MODEL_POLICY_KEY_SKIPPED"
	diagDNSModelRuleSet       domain.DiagnosticCode = "DNS_MODEL_RULE_SET_MISSING"
	diagDNSModelNoNameserver  domain.DiagnosticCode = "DNS_MODEL_NAMESERVER_EMPTY"
	diagDNSModelBaseIgnored   domain.DiagnosticCode = "DNS_MODEL_BASE_IGNORED"
	diagDNSModelCompile       domain.DiagnosticCode = "DNS_MODEL_COMPILE"
	diagDNSManagedIgnored     domain.DiagnosticCode = "DNS_MANAGED_DNS_IGNORED"
)

// dnsAdvancedKeys is the documented set of editable non-model mihomo DNS
// fields. Unknown DNS fields in the Base are preserved and exposed in advanced
// without being interpreted here.
var dnsAdvancedKeys = []string{
	"enable", "prefer-h3", "ipv6", "ipv6-timeout", "use-hosts", "use-system-hosts",
	"respect-rules", "fallback-filter", "fallback-lazy-query", "listen",
	"listen-routing-mark", "enhanced-mode", "fake-ip-range", "fake-ip-range6",
	"fake-ip-filter", "fake-ip-filter-mode", "fake-ip-ttl", "cache-algorithm",
	"cache-max-size", "direct-nameserver-follow-policy",
}

var dnsFallbackFilterKeys = []string{"geoip", "geoip-code", "geosite", "ipcidr", "domain"}

// mihomo defaults for the advanced DNS fields that the built-in template does
// not set.
const (
	defaultIPv6Timeout          = 100
	defaultFakeIPFilterMode     = "blacklist"
	defaultFakeIPTTL            = 1
	defaultCacheMaxSize         = 4096
	defaultListenRoutingMark    = 0
	defaultDirectNSFollowPolicy = false
	defaultFallbackLazyQuery    = false
	defaultUseSystemHosts       = true
	defaultPreferH3             = false
	defaultCacheAlgorithm       = ""
	defaultFakeIPRange6         = ""
)

// dnsFallbackFilterConfig is the effective fallback-filter block.
type dnsFallbackFilterConfig struct {
	GeoIP     bool
	GeoIPCode string
	GeoSite   []string
	IPCIDR    []string
	Domain    []string
}

// dnsAdvancedConfig is the effective non-model DNS block.
type dnsAdvancedConfig struct {
	Enable                       bool
	PreferH3                     bool
	IPv6                         bool
	IPv6Timeout                  int
	UseHosts                     bool
	UseSystemHosts               bool
	RespectRules                 bool
	FallbackFilter               dnsFallbackFilterConfig
	FallbackLazyQuery            bool
	Listen                       string
	ListenRoutingMark            int
	EnhancedMode                 string
	FakeIPRange                  string
	FakeIPRange6                 string
	FakeIPFilter                 []string
	FakeIPFilterMode             string
	FakeIPTTL                    int
	CacheAlgorithm               string
	CacheMaxSize                 int
	DirectNameserverFollowPolicy bool
}

// defaultDNSAdvanced returns the effective advanced DNS values of a profile
// that sets none of them: mihomo defaults overlaid by the built-in template.
func defaultDNSAdvanced() dnsAdvancedConfig {
	base := baseDNSDefaults()
	return dnsAdvancedConfig{
		Enable:         base.Enable,
		PreferH3:       defaultPreferH3,
		IPv6:           base.IPv6,
		IPv6Timeout:    defaultIPv6Timeout,
		UseHosts:       base.UseHosts,
		UseSystemHosts: defaultUseSystemHosts,
		RespectRules:   base.RespectRules,
		FallbackFilter: dnsFallbackFilterConfig{
			GeoIP:     base.FallbackFilter.GeoIP,
			GeoIPCode: base.FallbackFilter.GeoIPCode,
			GeoSite:   append([]string{}, base.FallbackFilter.GeoSite...),
			IPCIDR:    append([]string{}, base.FallbackFilter.IPCIDR...),
			Domain:    append([]string{}, base.FallbackFilter.Domain...),
		},
		FallbackLazyQuery:            defaultFallbackLazyQuery,
		Listen:                       base.Listen,
		ListenRoutingMark:            defaultListenRoutingMark,
		EnhancedMode:                 base.EnhancedMode,
		FakeIPRange:                  base.FakeIPRange,
		FakeIPRange6:                 defaultFakeIPRange6,
		FakeIPFilter:                 append([]string{}, base.FakeIPFilter...),
		FakeIPFilterMode:             defaultFakeIPFilterMode,
		FakeIPTTL:                    defaultFakeIPTTL,
		CacheAlgorithm:               defaultCacheAlgorithm,
		CacheMaxSize:                 defaultCacheMaxSize,
		DirectNameserverFollowPolicy: defaultDirectNSFollowPolicy,
	}
}

// toMap renders the effective advanced values plus preserved unknown Base DNS
// fields as the API advanced object.
func (c dnsAdvancedConfig) toMap(unknown map[string]any) map[string]any {
	out := map[string]any{
		"enable":                          c.Enable,
		"prefer-h3":                       c.PreferH3,
		"ipv6":                            c.IPv6,
		"ipv6-timeout":                    c.IPv6Timeout,
		"use-hosts":                       c.UseHosts,
		"use-system-hosts":                c.UseSystemHosts,
		"respect-rules":                   c.RespectRules,
		"fallback-lazy-query":             c.FallbackLazyQuery,
		"listen":                          c.Listen,
		"listen-routing-mark":             c.ListenRoutingMark,
		"enhanced-mode":                   c.EnhancedMode,
		"fake-ip-range":                   c.FakeIPRange,
		"fake-ip-range6":                  c.FakeIPRange6,
		"fake-ip-filter":                  append([]string{}, c.FakeIPFilter...),
		"fake-ip-filter-mode":             c.FakeIPFilterMode,
		"fake-ip-ttl":                     c.FakeIPTTL,
		"cache-algorithm":                 c.CacheAlgorithm,
		"cache-max-size":                  c.CacheMaxSize,
		"direct-nameserver-follow-policy": c.DirectNameserverFollowPolicy,
		"fallback-filter": map[string]any{
			"geoip":      c.FallbackFilter.GeoIP,
			"geoip-code": c.FallbackFilter.GeoIPCode,
			"geosite":    append([]string{}, c.FallbackFilter.GeoSite...),
			"ipcidr":     append([]string{}, c.FallbackFilter.IPCIDR...),
			"domain":     append([]string{}, c.FallbackFilter.Domain...),
		},
	}
	for key, value := range unknown {
		out[key] = value
	}
	return out
}

// dnsModelOwnedDNS is the effective legacy Base DNS subset owned by the model.
type dnsModelOwnedDNS struct {
	Nameserver        []string
	Fallback          []string
	DefaultNameserver []string
	DirectNameserver  []string
	Policy            map[string][]string
}

// ProfileDNS returns the structured DNS view of one profile. A profile without
// a stored model reports a read-only model derived from its effective Base DNS.
func (s *Service) ProfileDNS(ctx context.Context, id string) (DNSView, error) {
	profile, err := s.Store.GetProfile(ctx, id)
	if err != nil {
		return DNSView{}, err
	}
	return buildDNSView(profile)
}

// UpdateProfileDNS saves a complete DNS model plus optional advanced DNS edits.
// The model and the updated Base are validated first and persisted together in
// one profile update; any failure leaves the stored profile untouched.
func (s *Service) UpdateProfileDNS(ctx context.Context, id string, update ProfileDNSUpdate) (DNSView, error) {
	profile, err := s.Store.GetProfile(ctx, id)
	if err != nil {
		return DNSView{}, err
	}
	doc, parseErr := parseBaseDocument(profile.BaseYAML)
	if parseErr != nil {
		return DNSView{}, baseYAMLFailure(parseErr)
	}
	if managed := managedBaseDNSFields(doc.mapping); len(managed) > 0 {
		return DNSView{}, managedDNSFailure(managed)
	}

	model, err := decodeDNSModelUpdate(update.Model)
	if err != nil {
		return DNSView{}, dnsModelDecodeFailure(err)
	}
	if diags := model.Validate(); diags.HasErrors() {
		return DNSView{}, invalid(CodeDNSModelInvalid, "profile DNS model is invalid", diags...)
	}

	advancedEdits, managedAdvanced, advancedDiags := dnsAdvancedPatchEdits(update.Advanced)
	if len(managedAdvanced) > 0 {
		return DNSView{}, managedAdvancedDNSFailure(managedAdvanced)
	}
	if advancedDiags.HasErrors() {
		return DNSView{}, invalid(CodeBaseInvalid, "profile DNS advanced configuration is invalid", advancedDiags...)
	}

	edits := make([]baseFieldEdit, 0, len(advancedEdits)+len(domain.DNSModelOwnedKeys))
	edits = append(edits, advancedEdits...)
	for _, key := range domain.DNSModelOwnedKeys {
		edits = append(edits, baseFieldEdit{Key: key, Delete: true})
	}
	newRaw, changed, applyErr := applyBaseEdits(doc, edits, nil)
	if applyErr != nil {
		return DNSView{}, invalid(CodeBaseInvalid, "profile base update cannot be applied",
			errDiagnostic(diagBaseDNSInvalid, domain.ScopeProfile, applyErr.Error()))
	}
	newDoc := doc
	if changed {
		newDoc, parseErr = parseBaseDocument(newRaw)
		if parseErr != nil {
			return DNSView{}, baseYAMLFailure(parseErr)
		}
	}
	if managed := managedBaseDNSFields(newDoc.mapping); len(managed) > 0 {
		return DNSView{}, managedDNSFailure(managed)
	}
	rawDNS, _, dnsDiags := dnsSectionMapping(newDoc)
	if dnsDiags.HasErrors() {
		return DNSView{}, invalid(CodeBaseInvalid, "profile base DNS configuration is invalid", dnsDiags...)
	}
	effectiveAdvanced, _, effectiveDiags := extractEffectiveAdvanced(rawDNS)
	if effectiveDiags.HasErrors() {
		return DNSView{}, invalid(CodeBaseInvalid, "profile base DNS configuration is invalid", effectiveDiags...)
	}
	if _, failure := assembleBaseView(profile.ID, newRaw, newDoc); failure != nil {
		return DNSView{}, failure
	}

	compiled, compileDiags, compileErr := dnsfusion.CompileModel(model, dnsfusion.RuleProviderNames(newDoc.mapping))
	if compileErr != nil {
		return DNSView{}, invalid(CodeDNSModelInvalid, "profile DNS model is invalid", compileDiags...)
	}
	if effectiveAdvanced.Enable && len(compiled.Nameserver) == 0 {
		return DNSView{}, invalid(CodeDNSModelInvalid, "profile DNS model is invalid", domain.Diagnostic{
			Severity: domain.SeverityError,
			Code:     domain.CodeDNSModelInvalid,
			Scope:    domain.ScopeDNS,
			Location: domain.Location{"field": "model.policy.nameserver_group"},
			Message:  "dns.enable is true but the DNS model compiles to an empty nameserver list",
			Hint:     "assign at least one source to the nameserver group",
		})
	}
	encodedModel, err := domain.EncodeDNSProfile(model)
	if err != nil {
		return DNSView{}, err
	}

	updated := profile
	updated.BaseYAML = newRaw
	updated.DNSConfig = encodedModel
	if err := s.validateProfileDefinition(ctx, updated); err != nil {
		return DNSView{}, err
	}
	if changed || updated.DNSConfig != profile.DNSConfig {
		if err := s.Store.UpdateProfile(ctx, updated); err != nil {
			return DNSView{}, err
		}
	}
	return buildDNSView(updated)
}

// buildDNSView builds the documented DNS view from one stored profile.
func buildDNSView(profile domain.Profile) (DNSView, error) {
	doc, parseErr := parseBaseDocument(profile.BaseYAML)
	if parseErr != nil {
		return DNSView{}, baseYAMLFailure(parseErr)
	}
	rawDNS, _, dnsDiags := dnsSectionMapping(doc)
	if dnsDiags.HasErrors() {
		return DNSView{}, invalid(CodeBaseInvalid, "profile base DNS configuration is invalid", dnsDiags...)
	}
	view := DNSView{
		ProfileID: profile.ID,
		Managed: DNSManaged{
			Keys: []string{
				"dns." + domain.DNSProxyServerNameserver,
				"dns." + domain.DNSProxyServerNameserverPolicy,
			},
			Ignored: []string{},
		},
	}
	for _, field := range managedBaseDNSFields(doc.mapping) {
		view.Managed.Ignored = append(view.Managed.Ignored, "dns."+field)
	}
	warnings := domain.Diagnostics{}
	for _, path := range view.Managed.Ignored {
		warnings = append(warnings, dnsWarning(diagDNSManagedIgnored,
			path+" is generated from sources and is ignored; managed.ignored lists it",
			"remove "+path+" from the profile base; the generated value always wins"))
	}

	if strings.TrimSpace(profile.DNSConfig) != "" {
		model, err := domain.DecodeDNSProfile(profile.DNSConfig)
		if err != nil {
			return DNSView{}, dnsModelDecodeFailure(err)
		}
		if diags := model.Validate(); diags.HasErrors() {
			return DNSView{}, invalid(CodeDNSModelInvalid, "profile DNS model is invalid", diags...)
		}
		advanced, unknown, advDiags := extractEffectiveAdvanced(rawDNS)
		if advDiags.HasErrors() {
			return DNSView{}, invalid(CodeBaseInvalid, "profile base DNS configuration is invalid", advDiags...)
		}
		view.Source = dnsSourceModel
		view.Derived = false
		view.Model = model
		view.Advanced = advanced.toMap(unknown)
		for _, field := range modelOwnedBaseDNSFields(doc.mapping) {
			warnings = append(warnings, dnsWarning(diagDNSModelBaseIgnored,
				"base dns."+field+" is managed by the profile DNS model and is ignored",
				"remove dns."+field+" from the profile base; saving the DNS model removes it"))
		}
		if _, compileDiags, compileErr := dnsfusion.CompileModel(model, dnsfusion.RuleProviderNames(doc.mapping)); compileErr != nil {
			for _, diag := range compileDiags {
				warnings = append(warnings, dnsWarning(diagDNSModelCompile,
					"the stored DNS model cannot compile against the current Base: "+diag.Message, diag.Hint))
			}
		}
		view.Warnings = warnings
		return view, nil
	}

	owned, ownedDiags := effectiveModelOwnedDNS(rawDNS)
	if ownedDiags.HasErrors() {
		return DNSView{}, invalid(CodeBaseInvalid, "profile base DNS configuration is invalid", ownedDiags...)
	}
	advanced, unknown, advDiags := extractEffectiveAdvanced(rawDNS)
	if advDiags.HasErrors() {
		return DNSView{}, invalid(CodeBaseInvalid, "profile base DNS configuration is invalid", advDiags...)
	}
	derived, deriveWarnings := deriveDNSModel(owned, dnsfusion.RuleProviderNames(doc.mapping))
	view.Source = dnsSourceLegacy
	view.Derived = true
	view.Model = derived
	view.Advanced = advanced.toMap(unknown)
	stale := modelOwnedBaseDNSFields(doc.mapping)
	if len(stale) > 0 {
		paths := make([]string, 0, len(stale))
		for _, field := range stale {
			paths = append(paths, "dns."+field)
		}
		warnings = append(warnings, dnsWarning(diagDNSModelDerived,
			"profile has no DNS model; the model is derived from legacy Base fields "+strings.Join(paths, ", ")+"; saving the model switches to model mode and removes these fields from Base",
			"review the derived model and save it; after saving, edit DNS only through the model"))
	} else {
		warnings = append(warnings, dnsWarning(diagDNSModelDerived,
			"profile has no DNS model; the model is derived from the built-in DNS defaults; saving the model persists these defaults and switches to model mode",
			"review the derived model and save it to make it authoritative"))
	}
	warnings = append(warnings, deriveWarnings...)
	view.Warnings = warnings
	return view, nil
}

// dnsSectionMapping extracts the Base dns mapping, reporting a type error when
// the section is present but not a mapping.
func dnsSectionMapping(doc baseDocument) (map[string]any, bool, domain.Diagnostics) {
	raw, present := doc.mapping["dns"]
	if !present {
		return nil, false, nil
	}
	if raw == nil {
		return nil, true, domain.Diagnostics{baseFieldError(diagBaseDNSInvalid, "dns", "dns must be a mapping")}
	}
	mapping, ok := raw.(map[string]any)
	if !ok {
		return nil, true, domain.Diagnostics{baseFieldError(diagBaseDNSInvalid, "dns", "dns must be a mapping")}
	}
	return mapping, true, nil
}

// effectiveModelOwnedDNS reads the effective legacy DNS values owned by the
// model: explicit Base values, falling back to the built-in template defaults.
func effectiveModelOwnedDNS(rawDNS map[string]any) (dnsModelOwnedDNS, domain.Diagnostics) {
	defaults := baseDNSDefaults()
	owned := dnsModelOwnedDNS{}
	var diags domain.Diagnostics
	add := func(field, message string) {
		diags = append(diags, baseFieldError(diagBaseDNSInvalid, "dns."+field, message))
	}
	parseServers := func(field string, raw any, validate func(string) bool, describe string) ([]string, bool) {
		list, ok := normalizedStringList(raw)
		if !ok {
			add(field, fmt.Sprintf("dns.%s must be a sequence of strings", field))
			return nil, false
		}
		valid := true
		for _, entry := range list {
			if !validate(entry) {
				valid = false
				add(field, fmt.Sprintf("dns.%s entry %q is not a %s", field, entry, describe))
			}
		}
		return list, valid
	}

	if raw, present := rawDNS[domain.DNSNameserver]; present {
		if list, ok := parseServers(domain.DNSNameserver, raw, validDNSServer, "supported DNS server"); ok {
			owned.Nameserver = list
		}
	} else {
		owned.Nameserver = append([]string{}, defaults.Nameserver...)
	}
	if raw, present := rawDNS[domain.DNSFallback]; present {
		if list, ok := parseServers(domain.DNSFallback, raw, validDNSServer, "supported DNS server"); ok {
			owned.Fallback = list
		}
	}
	if raw, present := rawDNS[domain.DNSDefaultNameserver]; present {
		if list, ok := parseServers(domain.DNSDefaultNameserver, raw, validDefaultNameserver, "pure IP default nameserver or system"); ok {
			owned.DefaultNameserver = list
		}
	} else {
		owned.DefaultNameserver = append([]string{}, defaults.DefaultNameserver...)
	}
	if raw, present := rawDNS[domain.DNSDirectNameserver]; present {
		if list, ok := parseServers(domain.DNSDirectNameserver, raw, validDNSServer, "supported DNS server"); ok {
			owned.DirectNameserver = list
		}
	}
	if raw, present := rawDNS[domain.DNSNameserverPolicy]; present {
		if raw == nil {
			add(domain.DNSNameserverPolicy, "dns.nameserver-policy must be a mapping")
		} else if policy, ok := raw.(map[string]any); !ok {
			add(domain.DNSNameserverPolicy, "dns.nameserver-policy must be a mapping")
		} else {
			extracted, policyDiags := extractNameserverPolicy(policy)
			diags = append(diags, policyDiags...)
			owned.Policy = extracted
		}
	}
	return owned, diags
}

// deriveDNSModel builds a deterministic, read-only DNS model from the legacy
// effective Base DNS: each non-empty list becomes a role group, each
// nameserver-policy key becomes a rule and a group, and sources are deduplicated
// by server string with stable IDs (s1, s2, ...).
func deriveDNSModel(owned dnsModelOwnedDNS, ruleProviders map[string]bool) (domain.DNSProfile, domain.Diagnostics) {
	model := domain.DNSProfile{
		Version: domain.DNSModelVersion,
		Sources: []domain.DNSSource{},
		Groups:  []domain.DNSGroup{},
		Policy:  domain.DNSPolicy{Rules: []domain.DNSRule{}},
	}
	var warnings domain.Diagnostics
	warn := func(code domain.DiagnosticCode, location domain.Location, message, hint string) {
		warnings = append(warnings, domain.Diagnostic{
			Severity: domain.SeverityWarning,
			Code:     code,
			Scope:    domain.ScopeDNS,
			Location: location,
			Message:  message,
			Hint:     hint,
		})
	}
	sourceByServer := map[string]string{}
	addSource := func(server string) string {
		if id, ok := sourceByServer[server]; ok {
			return id
		}
		id := fmt.Sprintf("s%d", len(model.Sources)+1)
		sourceByServer[server] = id
		model.Sources = append(model.Sources, domain.DNSSource{
			ID:     id,
			Name:   fmt.Sprintf("Source %d", len(model.Sources)+1),
			Server: server,
		})
		return id
	}
	addGroup := func(id, name string, servers []string) string {
		refs := make([]string, 0, len(servers))
		seen := make(map[string]bool, len(servers))
		for _, server := range servers {
			ref := addSource(server)
			if seen[ref] {
				continue
			}
			seen[ref] = true
			refs = append(refs, ref)
		}
		model.Groups = append(model.Groups, domain.DNSGroup{ID: id, Name: name, Sources: refs})
		return id
	}

	if len(owned.Nameserver) > 0 {
		model.Policy.NameserverGroup = addGroup("nameserver", "Nameserver", owned.Nameserver)
	} else {
		warn(diagDNSModelNoNameserver, domain.Location{"field": "dns.nameserver"},
			"effective Base dns.nameserver is empty; the derived DNS model has no nameserver group and cannot be saved until one is configured",
			"add a nameserver source and assign it to the nameserver group")
	}
	if len(owned.Fallback) > 0 {
		model.Policy.FallbackGroup = addGroup("fallback", "Fallback", owned.Fallback)
	}
	if len(owned.DefaultNameserver) > 0 {
		model.Policy.DefaultNameserverGroup = addGroup("default-nameserver", "Default Nameserver", owned.DefaultNameserver)
	}
	if len(owned.DirectNameserver) > 0 {
		model.Policy.DirectNameserverGroup = addGroup("direct-nameserver", "Direct Nameserver", owned.DirectNameserver)
	}

	policyKeys := make([]string, 0, len(owned.Policy))
	for key := range owned.Policy {
		policyKeys = append(policyKeys, key)
	}
	sort.Strings(policyKeys)
	policyGroupIndex := 0
	for _, rawKey := range policyKeys {
		servers := owned.Policy[rawKey]
		if len(servers) == 0 {
			continue
		}
		var rules []domain.DNSRule
		for _, part := range strings.Split(rawKey, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			rule, ok := deriveDNSRule(part)
			if !ok {
				lower := strings.ToLower(part)
				hint := "only exact domains, +.suffix, .suffix, geosite: and rule-set: keys can be represented by the DNS model; edit the derived model to replace this key"
				if strings.HasPrefix(lower, "geoip:") {
					hint = "geoip: is not a nameserver-policy key; use fallback-filter (geoip/geosite) with the fallback group instead"
				}
				warn(diagDNSModelPolicySkipped, domain.Location{"policy_key": rawKey},
					fmt.Sprintf("legacy nameserver-policy key %q cannot be represented by the DNS model and was skipped", part), hint)
				continue
			}
			if rule.Kind == domain.DNSRuleKindRuleSet && !ruleProviders[rule.Value] {
				warn(diagDNSModelRuleSet, domain.Location{"policy_key": rawKey, "rule_provider": rule.Value},
					fmt.Sprintf("legacy nameserver-policy key rule-set:%s references a missing Base rule-provider %q", rule.Value, rule.Value),
					fmt.Sprintf("define rule-providers.%s in the profile base or replace the rule", rule.Value))
			}
			rules = append(rules, rule)
		}
		if len(rules) == 0 {
			continue
		}
		policyGroupIndex++
		groupID := fmt.Sprintf("policy-%d", policyGroupIndex)
		addGroup(groupID, "Policy "+rawKey, servers)
		for index := range rules {
			rules[index].Group = groupID
		}
		model.Policy.Rules = append(model.Policy.Rules, rules...)
	}
	return domain.NormalizeDNSProfile(model), warnings
}

// deriveDNSRule maps one legacy nameserver-policy key to a DNS model rule.
func deriveDNSRule(part string) (domain.DNSRule, bool) {
	lower := strings.ToLower(part)
	var rule domain.DNSRule
	switch {
	case strings.HasPrefix(lower, "geosite:"):
		rule = domain.DNSRule{Kind: domain.DNSRuleKindGeosite, Value: strings.TrimSpace(part[len("geosite:"):])}
	case strings.HasPrefix(lower, "rule-set:"):
		rule = domain.DNSRule{Kind: domain.DNSRuleKindRuleSet, Value: strings.TrimSpace(part[len("rule-set:"):])}
	case strings.HasPrefix(part, "+."):
		rule = domain.DNSRule{Kind: domain.DNSRuleKindSuffixPlus, Value: part[2:]}
	case strings.HasPrefix(part, "."):
		rule = domain.DNSRule{Kind: domain.DNSRuleKindSuffixDot, Value: part[1:]}
	default:
		rule = domain.DNSRule{Kind: domain.DNSRuleKindDomain, Value: part}
	}
	if _, ok := rule.PolicyKey(); !ok {
		return domain.DNSRule{}, false
	}
	return rule, true
}

// extractEffectiveAdvanced validates the advanced Base DNS fields and returns
// the effective values plus unknown Base DNS fields. Model-owned and managed
// proxy-server fields are excluded; unknown fields are preserved verbatim.
func extractEffectiveAdvanced(rawDNS map[string]any) (dnsAdvancedConfig, map[string]any, domain.Diagnostics) {
	config := defaultDNSAdvanced()
	var diags domain.Diagnostics
	for _, key := range dnsAdvancedKeys {
		raw, present := rawDNS[key]
		if !present {
			continue
		}
		if key == "fallback-filter" {
			filter, filterDiags := extractAdvancedFallbackFilter(raw)
			diags = append(diags, filterDiags...)
			config.FallbackFilter = filter
			continue
		}
		value, message := validateAdvancedScalar(key, raw)
		if message != "" {
			diags = append(diags, baseFieldError(diagBaseDNSInvalid, "dns."+key, message))
			continue
		}
		applyAdvancedScalar(&config, key, value)
	}
	known := make(map[string]bool, len(dnsAdvancedKeys))
	for _, key := range dnsAdvancedKeys {
		known[key] = true
	}
	extra := make([]string, 0)
	for key := range rawDNS {
		if known[key] || domain.IsDNSModelOwnedKey(key) {
			continue
		}
		if key == domain.DNSProxyServerNameserver || key == domain.DNSProxyServerNameserverPolicy {
			continue
		}
		extra = append(extra, key)
	}
	sort.Strings(extra)
	var unknown map[string]any
	for _, key := range extra {
		if unknown == nil {
			unknown = map[string]any{}
		}
		unknown[key] = rawDNS[key]
	}
	return config, unknown, diags
}

// extractAdvancedFallbackFilter validates one fallback-filter mapping. Unknown
// subkeys stay preserved in the raw Base and are ignored here.
func extractAdvancedFallbackFilter(raw any) (dnsFallbackFilterConfig, domain.Diagnostics) {
	defaults := defaultDNSAdvanced().FallbackFilter
	config := dnsFallbackFilterConfig{
		GeoIP:     defaults.GeoIP,
		GeoIPCode: defaults.GeoIPCode,
		GeoSite:   append([]string{}, defaults.GeoSite...),
		IPCIDR:    append([]string{}, defaults.IPCIDR...),
		Domain:    append([]string{}, defaults.Domain...),
	}
	var diags domain.Diagnostics
	mapping, ok := raw.(map[string]any)
	if !ok {
		return config, domain.Diagnostics{baseFieldError(diagBaseDNSInvalid, "dns.fallback-filter", "dns.fallback-filter must be a mapping")}
	}
	for _, key := range dnsFallbackFilterKeys {
		value, present := mapping[key]
		if !present {
			continue
		}
		validated, message := validateAdvancedFallbackSubkey(key, value)
		if message != "" {
			diags = append(diags, baseFieldError(diagBaseDNSInvalid, "dns.fallback-filter."+key, message))
			continue
		}
		applyAdvancedFallbackSubkey(&config, key, validated)
	}
	return config, diags
}

// validateAdvancedFallbackSubkey validates one fallback-filter subkey and
// returns its canonical value.
func validateAdvancedFallbackSubkey(key string, raw any) (any, string) {
	path := "dns.fallback-filter." + key
	switch key {
	case "geoip":
		value, ok := raw.(bool)
		if !ok {
			return nil, path + " must be a boolean"
		}
		return value, ""
	case "geoip-code":
		value, ok := raw.(string)
		value = strings.TrimSpace(value)
		if !ok || value == "" {
			return nil, path + " must be a non-empty string"
		}
		return value, ""
	case "geosite":
		value, ok := normalizedStringList(raw)
		if !ok {
			return nil, path + " must be a sequence of geosite codes"
		}
		for _, entry := range value {
			if !domain.ValidGeositeCode(entry) {
				return nil, fmt.Sprintf("%s entry %q is not a valid geosite code", path, entry)
			}
		}
		return value, ""
	case "ipcidr":
		value, ok := normalizedStringList(raw)
		if !ok {
			return nil, path + " must be a sequence of CIDR strings"
		}
		for _, entry := range value {
			if _, err := netip.ParsePrefix(entry); err != nil {
				return nil, fmt.Sprintf("%s entry %q is not a CIDR prefix", path, entry)
			}
		}
		return value, ""
	case "domain":
		value, ok := normalizedStringList(raw)
		if !ok {
			return nil, path + " must be a sequence of domain strings"
		}
		for _, entry := range value {
			if !validDomainPattern(entry) {
				return nil, fmt.Sprintf("%s entry %q is not a valid domain pattern", path, entry)
			}
		}
		return value, ""
	default:
		return nil, path + " is not a supported fallback-filter field"
	}
}

// applyAdvancedFallbackSubkey stores one validated fallback-filter subvalue.
func applyAdvancedFallbackSubkey(config *dnsFallbackFilterConfig, key string, value any) {
	switch key {
	case "geoip":
		config.GeoIP = value.(bool)
	case "geoip-code":
		config.GeoIPCode = value.(string)
	case "geosite":
		config.GeoSite = value.([]string)
	case "ipcidr":
		config.IPCIDR = value.([]string)
	case "domain":
		config.Domain = value.([]string)
	}
}

// validateAdvancedScalar validates one scalar/list advanced DNS field and
// returns its canonical value.
func validateAdvancedScalar(key string, raw any) (any, string) {
	path := "dns." + key
	switch key {
	case "enable", "prefer-h3", "ipv6", "use-hosts", "use-system-hosts",
		"respect-rules", "fallback-lazy-query", "direct-nameserver-follow-policy":
		value, ok := raw.(bool)
		if !ok {
			return nil, path + " must be a boolean"
		}
		return value, ""
	case "ipv6-timeout", "listen-routing-mark", "fake-ip-ttl", "cache-max-size":
		value, ok := intFromAny(raw)
		if !ok {
			return nil, path + " must be an integer"
		}
		if value < 0 {
			return nil, path + " must be a non-negative integer"
		}
		return value, ""
	case "listen":
		value, ok := raw.(string)
		if !ok {
			return nil, path + " must be a string"
		}
		value = strings.TrimSpace(value)
		if !validDNSListen(value) {
			return nil, fmt.Sprintf("%s %q must be a host:port listener or empty", path, value)
		}
		return value, ""
	case "enhanced-mode":
		value, ok := raw.(string)
		if !ok {
			return nil, path + " must be a string"
		}
		if value != "fake-ip" && value != "redir-host" {
			return nil, fmt.Sprintf("%s %q must be fake-ip or redir-host", path, value)
		}
		return value, ""
	case "fake-ip-range":
		value, ok := raw.(string)
		if !ok || !validIPv4Prefix(value) {
			return nil, fmt.Sprintf("%s %q must be an IPv4 CIDR prefix", path, fmt.Sprint(raw))
		}
		return value, ""
	case "fake-ip-range6":
		value, ok := raw.(string)
		if !ok {
			return nil, path + " must be a string"
		}
		if value != "" && !validIPv6Prefix(value) {
			return nil, fmt.Sprintf("%s %q must be an IPv6 CIDR prefix or empty", path, value)
		}
		return value, ""
	case "fake-ip-filter":
		value, ok := normalizedStringList(raw)
		if !ok {
			return nil, path + " must be a sequence of strings"
		}
		return value, ""
	case "fake-ip-filter-mode":
		value, ok := raw.(string)
		if !ok {
			return nil, path + " must be a string"
		}
		switch value {
		case "blacklist", "whitelist", "rule":
			return value, ""
		default:
			return nil, fmt.Sprintf("%s %q must be blacklist, whitelist or rule", path, value)
		}
	case "cache-algorithm":
		value, ok := raw.(string)
		if !ok {
			return nil, path + " must be a string"
		}
		switch value {
		case "", "lru", "arc":
			return value, ""
		default:
			return nil, fmt.Sprintf("%s %q must be lru or arc", path, value)
		}
	default:
		return nil, "unsupported advanced DNS field " + key
	}
}

// applyAdvancedScalar stores one validated advanced value on the config.
func applyAdvancedScalar(config *dnsAdvancedConfig, key string, value any) {
	switch key {
	case "enable":
		config.Enable = value.(bool)
	case "prefer-h3":
		config.PreferH3 = value.(bool)
	case "ipv6":
		config.IPv6 = value.(bool)
	case "ipv6-timeout":
		config.IPv6Timeout = value.(int)
	case "use-hosts":
		config.UseHosts = value.(bool)
	case "use-system-hosts":
		config.UseSystemHosts = value.(bool)
	case "respect-rules":
		config.RespectRules = value.(bool)
	case "fallback-lazy-query":
		config.FallbackLazyQuery = value.(bool)
	case "listen":
		config.Listen = value.(string)
	case "listen-routing-mark":
		config.ListenRoutingMark = value.(int)
	case "enhanced-mode":
		config.EnhancedMode = value.(string)
	case "fake-ip-range":
		config.FakeIPRange = value.(string)
	case "fake-ip-range6":
		config.FakeIPRange6 = value.(string)
	case "fake-ip-filter":
		config.FakeIPFilter = value.([]string)
	case "fake-ip-filter-mode":
		config.FakeIPFilterMode = value.(string)
	case "fake-ip-ttl":
		config.FakeIPTTL = value.(int)
	case "cache-algorithm":
		config.CacheAlgorithm = value.(string)
	case "cache-max-size":
		config.CacheMaxSize = value.(int)
	case "direct-nameserver-follow-policy":
		config.DirectNameserverFollowPolicy = value.(bool)
	}
}

// dnsAdvancedPatchEdits converts the advanced request object into ordered Base
// edits. Known fields are validated; unknown DNS fields are preserved and
// written as given; JSON null deletes a field. Managed proxy-server keys are
// reported separately so the caller can return BASE_MANAGED_DNS.
func dnsAdvancedPatchEdits(raw json.RawMessage) ([]baseFieldEdit, []string, domain.Diagnostics) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	var fields map[string]json.RawMessage
	if err := decoder.Decode(&fields); err != nil {
		return nil, nil, domain.Diagnostics{baseFieldError(diagBaseDNSInvalid, "advanced", "advanced must be a JSON object: "+err.Error())}
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, nil, domain.Diagnostics{baseFieldError(diagBaseDNSInvalid, "advanced", "advanced must be a single JSON object")}
	}
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	var (
		edits   []baseFieldEdit
		managed []string
		diags   domain.Diagnostics
	)
	for _, key := range keys {
		value := fields[key]
		switch {
		case key == domain.DNSProxyServerNameserver || key == domain.DNSProxyServerNameserverPolicy:
			managed = append(managed, key)
			continue
		case key == "":
			diags = append(diags, baseFieldError(diagBaseDNSInvalid, "advanced", "advanced field name must not be empty"))
			continue
		case hasControlChars(key):
			diags = append(diags, baseFieldError(diagBaseDNSInvalid, "advanced."+key, "advanced field name contains control characters"))
			continue
		case domain.IsDNSModelOwnedKey(key):
			diags = append(diags, baseFieldError(diagBaseDNSModel, "advanced."+key,
				"advanced must not configure model-owned DNS field "+key+"; configure it in model.policy"))
			continue
		}
		path := "advanced." + key
		isNull := bytes.Equal(bytes.TrimSpace(value), []byte("null"))
		if key == "fallback-filter" {
			if isNull {
				edits = append(edits, baseFieldEdit{Key: key, Delete: true})
				continue
			}
			nested, nestedDiags := fallbackFilterAdvancedPatchEdits(path, value)
			diags = append(diags, nestedDiags...)
			if len(nested) > 0 {
				edits = append(edits, baseFieldEdit{Key: key, Nested: nested})
			}
			continue
		}
		if !dnsAdvancedKeyKnown(key) {
			if isNull {
				edits = append(edits, baseFieldEdit{Key: key, Delete: true})
				continue
			}
			generic, err := decodeJSONValue(value)
			if err != nil {
				diags = append(diags, baseFieldError(diagBaseDNSInvalid, path, path+" is not a valid JSON value: "+err.Error()))
				continue
			}
			edits = append(edits, baseFieldEdit{Key: key, Value: generic})
			continue
		}
		if isNull {
			edits = append(edits, baseFieldEdit{Key: key, Delete: true})
			continue
		}
		generic, err := decodeJSONValue(value)
		if err != nil {
			diags = append(diags, baseFieldError(diagBaseDNSInvalid, path, path+" is not a valid JSON value: "+err.Error()))
			continue
		}
		validated, message := validateAdvancedScalar(key, generic)
		if message != "" {
			diags = append(diags, baseFieldError(diagBaseDNSInvalid, path, message))
			continue
		}
		edits = append(edits, baseFieldEdit{Key: key, Value: validated})
	}
	return edits, managed, diags
}

// fallbackFilterAdvancedPatchEdits converts one advanced.fallback-filter object
// into nested Base edits. A null subvalue deletes that subkey; unknown subkeys
// are rejected.
func fallbackFilterAdvancedPatchEdits(path string, raw json.RawMessage) ([]baseFieldEdit, domain.Diagnostics) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, domain.Diagnostics{baseFieldError(diagBaseDNSInvalid, path, path+" must be an object")}
	}
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var (
		edits []baseFieldEdit
		diags domain.Diagnostics
	)
	for _, key := range keys {
		value := fields[key]
		subPath := path + "." + key
		if !containsString(dnsFallbackFilterKeys, key) {
			diags = append(diags, baseFieldError(diagBaseDNSInvalid, subPath,
				subPath+" is not a supported fallback-filter field"))
			continue
		}
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			edits = append(edits, baseFieldEdit{Key: key, Delete: true})
			continue
		}
		generic, err := decodeJSONValue(value)
		if err != nil {
			diags = append(diags, baseFieldError(diagBaseDNSInvalid, subPath, subPath+" is not a valid JSON value: "+err.Error()))
			continue
		}
		validated, message := validateAdvancedFallbackSubkey(key, generic)
		if message != "" {
			diags = append(diags, baseFieldError(diagBaseDNSInvalid, subPath, message))
			continue
		}
		edits = append(edits, baseFieldEdit{Key: key, Value: validated})
	}
	return edits, diags
}

// dnsAdvancedKeyKnown reports whether key is one of the documented advanced
// DNS fields.
func dnsAdvancedKeyKnown(key string) bool {
	for _, known := range dnsAdvancedKeys {
		if known == key {
			return true
		}
	}
	return false
}

// decodeDNSModelUpdate decodes the model member of a DNS update.
func decodeDNSModelUpdate(raw json.RawMessage) (domain.DNSProfile, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return domain.DNSProfile{}, errors.New("model is required")
	}
	return domain.DecodeDNSProfileJSON(trimmed)
}

// dnsModelDecodeFailure classifies an undecodable DNS model body.
func dnsModelDecodeFailure(err error) *Failure {
	return invalid(CodeDNSModelInvalid, "profile DNS model is invalid", domain.Diagnostic{
		Severity: domain.SeverityError,
		Code:     domain.CodeDNSModelInvalid,
		Scope:    domain.ScopeDNS,
		Location: domain.Location{"field": "model"},
		Message:  "DNS model cannot be decoded: " + err.Error(),
		Hint:     "send a complete DNS model object with version 1, sources, groups and policy; unknown fields are rejected",
	})
}

// decodeJSONValue decodes one JSON value into YAML-encodable Go values, keeping
// integer precision with json.Number.
func decodeJSONValue(raw []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err != nil {
			return nil, err
		}
		return nil, errors.New("unexpected trailing JSON value")
	}
	return normalizeJSONValue(value), nil
}

// normalizeJSONValue converts json.Number values into int64/float64 so YAML
// encoding keeps integers as integers.
func normalizeJSONValue(value any) any {
	switch typed := value.(type) {
	case json.Number:
		if integer, err := typed.Int64(); err == nil {
			return integer
		}
		if float, err := typed.Float64(); err == nil {
			return float
		}
		return typed.String()
	case map[string]any:
		for key, item := range typed {
			typed[key] = normalizeJSONValue(item)
		}
		return typed
	case []any:
		for index, item := range typed {
			typed[index] = normalizeJSONValue(item)
		}
		return typed
	default:
		return value
	}
}

// intFromAny extracts an integer from a YAML/JSON scalar.
func intFromAny(raw any) (int, bool) {
	switch typed := raw.(type) {
	case int:
		return typed, true
	case int64:
		return int(typed), true
	case uint64:
		return int(typed), true
	case float64:
		if math.IsNaN(typed) || math.IsInf(typed, 0) || typed != math.Trunc(typed) {
			return 0, false
		}
		if typed < math.MinInt32 || typed > math.MaxInt32 {
			return 0, false
		}
		return int(typed), true
	default:
		return 0, false
	}
}

// dnsWarning builds one non-blocking DNS view warning.
func dnsWarning(code domain.DiagnosticCode, message, hint string) domain.Diagnostic {
	return domain.Diagnostic{
		Severity: domain.SeverityWarning,
		Code:     code,
		Scope:    domain.ScopeDNS,
		Message:  message,
		Hint:     hint,
	}
}

// containsString reports whether values contains target.
func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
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
