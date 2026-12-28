package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"subfusion/internal/domain"
)

// Base configuration API codes. BASE_MANAGED_DNS is the stable rejection code
// for dns.proxy-server-nameserver / -policy, which are generated from sources.
// BASE_DNS_MODEL_MANAGED rejects model-owned DNS keys written through the Base
// after a profile switched to the structured DNS model.
const (
	CodeBaseInvalid         = "BASE_INVALID"
	CodeBaseManagedDNS      = "BASE_MANAGED_DNS"
	CodeBaseDNSModelManaged = "BASE_DNS_MODEL_MANAGED"
	CodeDNSModelInvalid     = "DNS_MODEL_INVALID"
)

// Structured base diagnostics use their own stable codes.
const (
	diagBaseDNSInvalid   domain.DiagnosticCode = "BASE_DNS_INVALID"
	diagBaseGeoIPInvalid domain.DiagnosticCode = "BASE_GEOIP_INVALID"
	diagBaseManagedDNS   domain.DiagnosticCode = "BASE_MANAGED_DNS"
	diagBaseDNSModel     domain.DiagnosticCode = "BASE_DNS_MODEL_MANAGED"
)

// BaseFallbackFilter is the editable dns.fallback-filter block with all
// effective values materialized.
type BaseFallbackFilter struct {
	GeoIP     bool     `json:"geoip"`
	GeoIPCode string   `json:"geoip-code"`
	GeoSite   []string `json:"geosite"`
	IPCIDR    []string `json:"ipcidr"`
	Domain    []string `json:"domain"`
}

// BaseFallbackFilterOverrides carries only the fallback-filter keys present in
// the profile base.
type BaseFallbackFilterOverrides struct {
	GeoIP     *bool     `json:"geoip,omitempty"`
	GeoIPCode *string   `json:"geoip-code,omitempty"`
	GeoSite   *[]string `json:"geosite,omitempty"`
	IPCIDR    *[]string `json:"ipcidr,omitempty"`
	Domain    *[]string `json:"domain,omitempty"`
}

// BaseDNSConfig is the editable DNS configuration with all fields present.
type BaseDNSConfig struct {
	Enable            bool                `json:"enable"`
	Listen            string              `json:"listen"`
	IPv6              bool                `json:"ipv6"`
	EnhancedMode      string              `json:"enhanced-mode"`
	FakeIPRange       string              `json:"fake-ip-range"`
	FakeIPFilter      []string            `json:"fake-ip-filter"`
	UseHosts          bool                `json:"use-hosts"`
	RespectRules      bool                `json:"respect-rules"`
	DefaultNameserver []string            `json:"default-nameserver"`
	Nameserver        []string            `json:"nameserver"`
	Fallback          []string            `json:"fallback"`
	FallbackFilter    BaseFallbackFilter  `json:"fallback-filter"`
	NameserverPolicy  map[string][]string `json:"nameserver-policy"`
}

// BaseDNSOverrides carries only the DNS keys explicitly set in the profile
// base. It never includes the system-generated proxy-server DNS keys.
type BaseDNSOverrides struct {
	Enable            *bool                        `json:"enable,omitempty"`
	Listen            *string                      `json:"listen,omitempty"`
	IPv6              *bool                        `json:"ipv6,omitempty"`
	EnhancedMode      *string                      `json:"enhanced-mode,omitempty"`
	FakeIPRange       *string                      `json:"fake-ip-range,omitempty"`
	FakeIPFilter      *[]string                    `json:"fake-ip-filter,omitempty"`
	UseHosts          *bool                        `json:"use-hosts,omitempty"`
	RespectRules      *bool                        `json:"respect-rules,omitempty"`
	DefaultNameserver *[]string                    `json:"default-nameserver,omitempty"`
	Nameserver        *[]string                    `json:"nameserver,omitempty"`
	Fallback          *[]string                    `json:"fallback,omitempty"`
	FallbackFilter    *BaseFallbackFilterOverrides `json:"fallback-filter,omitempty"`
	NameserverPolicy  *map[string][]string         `json:"nameserver-policy,omitempty"`
}

// BaseDNSView groups the effective DNS values, the base overrides and the
// built-in template/mihomo defaults.
type BaseDNSView struct {
	Effective BaseDNSConfig    `json:"effective"`
	Overrides BaseDNSOverrides `json:"overrides"`
	Defaults  BaseDNSConfig    `json:"defaults"`
}

// BaseGeoXURL is the editable geox-url mapping.
type BaseGeoXURL struct {
	GeoIP   string `json:"geoip"`
	GeoSite string `json:"geosite"`
	MMDB    string `json:"mmdb"`
	ASN     string `json:"asn"`
}

// BaseGeoXURLOverrides carries only the geox-url keys present in the base.
type BaseGeoXURLOverrides struct {
	GeoIP   *string `json:"geoip,omitempty"`
	GeoSite *string `json:"geosite,omitempty"`
	MMDB    *string `json:"mmdb,omitempty"`
	ASN     *string `json:"asn,omitempty"`
}

// BaseGeoIPConfig is the effective GeoIP/geodata configuration.
type BaseGeoIPConfig struct {
	GeodataMode       bool        `json:"geodata-mode"`
	GeodataLoader     string      `json:"geodata-loader"`
	GeoAutoUpdate     bool        `json:"geo-auto-update"`
	GeoUpdateInterval int         `json:"geo-update-interval"`
	GeoXURL           BaseGeoXURL `json:"geox-url"`
}

// BaseGeoIPOverrides carries only the GeoIP keys present in the base.
type BaseGeoIPOverrides struct {
	GeodataMode       *bool                 `json:"geodata-mode,omitempty"`
	GeodataLoader     *string               `json:"geodata-loader,omitempty"`
	GeoAutoUpdate     *bool                 `json:"geo-auto-update,omitempty"`
	GeoUpdateInterval *int                  `json:"geo-update-interval,omitempty"`
	GeoXURL           *BaseGeoXURLOverrides `json:"geox-url,omitempty"`
}

// BaseGeoIPView groups effective GeoIP values, base overrides and the mihomo
// kernel defaults.
type BaseGeoIPView struct {
	Effective BaseGeoIPConfig    `json:"effective"`
	Overrides BaseGeoIPOverrides `json:"overrides"`
	Defaults  BaseGeoIPConfig    `json:"defaults"`
}

// BaseManagedDNS documents the DNS keys owned by the system. Ignored lists the
// legacy keys found in the raw base (they are never exposed as editable).
type BaseManagedDNS struct {
	Keys    []string `json:"keys"`
	Ignored []string `json:"ignored"`
}

// ProfileBaseView is the response of GET and PATCH /api/profiles/{id}/base.
type ProfileBaseView struct {
	ProfileID  string         `json:"profile_id"`
	Base       string         `json:"base"`
	DNS        BaseDNSView    `json:"dns"`
	GeoIP      BaseGeoIPView  `json:"geoip"`
	ManagedDNS BaseManagedDNS `json:"managed_dns"`
}

// BaseFallbackFilterPatch is the fallback-filter block of a base update. Null
// removes one subkey; an omitted subkey is left untouched.
type BaseFallbackFilterPatch struct {
	GeoIP     Nullable[bool]     `json:"geoip"`
	GeoIPCode Nullable[string]   `json:"geoip-code"`
	GeoSite   Nullable[[]string] `json:"geosite"`
	IPCIDR    Nullable[[]string] `json:"ipcidr"`
	Domain    Nullable[[]string] `json:"domain"`
}

// BaseDNSPatch is the DNS block of a base update. A null field removes the Base
// override; an omitted field is left untouched. The system-generated
// proxy-server DNS keys are rejected with BASE_MANAGED_DNS.
type BaseDNSPatch struct {
	Enable            Nullable[bool]                    `json:"enable"`
	Listen            Nullable[string]                  `json:"listen"`
	IPv6              Nullable[bool]                    `json:"ipv6"`
	EnhancedMode      Nullable[string]                  `json:"enhanced-mode"`
	FakeIPRange       Nullable[string]                  `json:"fake-ip-range"`
	FakeIPFilter      Nullable[[]string]                `json:"fake-ip-filter"`
	UseHosts          Nullable[bool]                    `json:"use-hosts"`
	RespectRules      Nullable[bool]                    `json:"respect-rules"`
	DefaultNameserver Nullable[[]string]                `json:"default-nameserver"`
	Nameserver        Nullable[[]string]                `json:"nameserver"`
	Fallback          Nullable[[]string]                `json:"fallback"`
	FallbackFilter    Nullable[BaseFallbackFilterPatch] `json:"fallback-filter"`
	NameserverPolicy  Nullable[map[string][]string]     `json:"nameserver-policy"`

	// The managed keys are decoded only so they can be rejected with the
	// dedicated code instead of a generic unknown-field error.
	ProxyServerNameserver       json.RawMessage `json:"proxy-server-nameserver"`
	ProxyServerNameserverPolicy json.RawMessage `json:"proxy-server-nameserver-policy"`
	// DirectNameserver is owned by the DNS model. It is decoded only so a
	// structured Base update can reject it with the dedicated code instead of
	// a generic unknown-field error.
	DirectNameserver json.RawMessage `json:"direct-nameserver"`
}

// BaseGeoXURLPatch is the geox-url block of a base update.
type BaseGeoXURLPatch struct {
	GeoIP   Nullable[string] `json:"geoip"`
	GeoSite Nullable[string] `json:"geosite"`
	MMDB    Nullable[string] `json:"mmdb"`
	ASN     Nullable[string] `json:"asn"`
}

// BaseGeoIPPatch is the GeoIP block of a base update.
type BaseGeoIPPatch struct {
	GeodataMode       Nullable[bool]             `json:"geodata-mode"`
	GeodataLoader     Nullable[string]           `json:"geodata-loader"`
	GeoAutoUpdate     Nullable[bool]             `json:"geo-auto-update"`
	GeoUpdateInterval Nullable[int]              `json:"geo-update-interval"`
	GeoXURL           Nullable[BaseGeoXURLPatch] `json:"geox-url"`
}

// ProfileBasePatch is the JSON input of PATCH /api/profiles/{id}/base.
type ProfileBasePatch struct {
	DNS   Nullable[BaseDNSPatch]   `json:"dns"`
	GeoIP Nullable[BaseGeoIPPatch] `json:"geoip"`
}

// Nullable decodes an optional JSON property while distinguishing an absent
// property (Set=false), an explicit null (Set=true, Null=true) and a value.
// Nested objects are decoded strictly so unknown DNS/GeoIP fields are rejected.
type Nullable[T any] struct {
	Set   bool
	Null  bool
	Value T
}

// UnmarshalJSON implements json.Unmarshaler.
func (n *Nullable[T]) UnmarshalJSON(data []byte) error {
	n.Set = true
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		n.Null = true
		return nil
	}
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&n.Value); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err != nil {
			return err
		}
		return errors.New("unexpected trailing JSON value")
	}
	return nil
}

// ProfileBase returns the raw base override plus the effective DNS and GeoIP
// configuration. The system-generated proxy-server DNS keys are never exposed
// as editable values; legacy entries are reported in managed-dns.ignored.
func (s *Service) ProfileBase(ctx context.Context, id string) (ProfileBaseView, error) {
	profile, err := s.Store.GetProfile(ctx, id)
	if err != nil {
		return ProfileBaseView{}, err
	}
	doc, parseErr := parseBaseDocument(profile.BaseYAML)
	if parseErr != nil {
		return ProfileBaseView{}, baseYAMLFailure(parseErr)
	}
	view, failure := assembleBaseView(profile.ID, profile.BaseYAML, doc)
	if failure != nil {
		return ProfileBaseView{}, failure
	}
	return view, nil
}

// UpdateProfileBase applies a structured DNS/GeoIP patch to one profile base.
// Only provided fields change; null removes an override; unknown Base fields
// and sections are preserved. The resulting base is validated like a profile
// save before it is stored.
func (s *Service) UpdateProfileBase(ctx context.Context, id string, patch ProfileBasePatch) (ProfileBaseView, error) {
	profile, err := s.Store.GetProfile(ctx, id)
	if err != nil {
		return ProfileBaseView{}, err
	}
	if patch.DNS.Set && patch.DNS.Null {
		return ProfileBaseView{}, invalid(CodeBaseInvalid,
			"dns must be an object; use null on individual fields to remove overrides")
	}
	if patch.GeoIP.Set && patch.GeoIP.Null {
		return ProfileBaseView{}, invalid(CodeBaseInvalid,
			"geoip must be an object; use null on individual fields to remove overrides")
	}

	var requestedManaged []string
	if patch.DNS.Set {
		if len(patch.DNS.Value.ProxyServerNameserver) > 0 {
			requestedManaged = append(requestedManaged, domain.DNSProxyServerNameserver)
		}
		if len(patch.DNS.Value.ProxyServerNameserverPolicy) > 0 {
			requestedManaged = append(requestedManaged, domain.DNSProxyServerNameserverPolicy)
		}
	}
	if len(requestedManaged) > 0 {
		return ProfileBaseView{}, managedDNSFailure(requestedManaged)
	}
	hasModel := strings.TrimSpace(profile.DNSConfig) != ""
	if patch.DNS.Set && !patch.DNS.Null {
		if requested := requestedModelOwnedDNSFields(&patch.DNS.Value); len(requested) > 0 {
			if hasModel {
				return ProfileBaseView{}, dnsModelManagedFailure(requested)
			}
			if len(patch.DNS.Value.DirectNameserver) > 0 {
				return ProfileBaseView{}, invalid(CodeBaseInvalid,
					"profile base update is invalid",
					baseFieldError(diagBaseDNSInvalid, "dns."+domain.DNSDirectNameserver,
						"dns.direct-nameserver is model-owned; configure it through the DNS model or the raw base"))
			}
		}
	}

	doc, parseErr := parseBaseDocument(profile.BaseYAML)
	if parseErr != nil {
		return ProfileBaseView{}, baseYAMLFailure(parseErr)
	}
	if existing := managedBaseDNSFields(doc.mapping); len(existing) > 0 {
		return ProfileBaseView{}, managedDNSFailure(existing)
	}
	if _, failure := assembleBaseView(profile.ID, profile.BaseYAML, doc); failure != nil {
		return ProfileBaseView{}, failure
	}

	dnsEdits, dnsDiags := dnsPatchEdits(patch.DNS)
	geoEdits, geoDiags := geoIPPatchEdits(patch.GeoIP)
	diags := append(dnsDiags, geoDiags...)
	if diags.HasErrors() {
		return ProfileBaseView{}, invalid(CodeBaseInvalid, "profile base update is invalid", diags...)
	}
	if hasModel {
		// A model-owned key left in the Base by an earlier raw edit is removed
		// when the Base is saved through the structured API; the model is the
		// single source of truth from then on.
		for _, field := range modelOwnedBaseDNSFields(doc.mapping) {
			dnsEdits = append(dnsEdits, baseFieldEdit{Key: field, Delete: true})
		}
	}

	newRaw, changed, applyErr := applyBaseEdits(doc, dnsEdits, geoEdits)
	if applyErr != nil {
		return ProfileBaseView{}, invalid(CodeBaseInvalid,
			"profile base update cannot be applied",
			errDiagnostic(diagBaseDNSInvalid, domain.ScopeProfile, applyErr.Error()))
	}
	newDoc := doc
	if changed {
		newDoc, parseErr = parseBaseDocument(newRaw)
		if parseErr != nil {
			return ProfileBaseView{}, baseYAMLFailure(parseErr)
		}
	}
	if managed := managedBaseDNSFields(newDoc.mapping); len(managed) > 0 {
		return ProfileBaseView{}, managedDNSFailure(managed)
	}
	view, failure := assembleBaseView(profile.ID, newRaw, newDoc)
	if failure != nil {
		return ProfileBaseView{}, failure
	}
	if effectiveDiags := validateEffectiveBaseDNS(view.DNS.Effective); len(effectiveDiags) > 0 {
		return ProfileBaseView{}, invalid(CodeBaseInvalid,
			"profile base DNS configuration is invalid", effectiveDiags...)
	}

	if changed {
		updated := profile
		updated.BaseYAML = newRaw
		if err := s.validateProfileDefinition(ctx, updated); err != nil {
			return ProfileBaseView{}, err
		}
		if err := s.Store.UpdateProfile(ctx, updated); err != nil {
			return ProfileBaseView{}, err
		}
	}
	return view, nil
}

// baseYAMLFailure classifies an unparsable stored base.
func baseYAMLFailure(err error) *Failure {
	return invalid(CodeBaseInvalid, "profile base is not valid YAML",
		errDiagnostic("CFG_YAML", domain.ScopeProfile, err.Error()))
}

// managedBaseDNSFields returns the system-generated DNS keys present in a
// decoded base mapping, in stable order.
func managedBaseDNSFields(mapping map[string]any) []string {
	dns, ok := mapping["dns"].(map[string]any)
	if !ok {
		return nil
	}
	var fields []string
	for _, key := range []string{domain.DNSProxyServerNameserver, domain.DNSProxyServerNameserverPolicy} {
		if _, present := dns[key]; present {
			fields = append(fields, key)
		}
	}
	return fields
}

// modelOwnedBaseDNSFields returns the DNS model-owned keys present in a
// decoded base mapping, in documented ownership order.
func modelOwnedBaseDNSFields(mapping map[string]any) []string {
	dns, ok := mapping["dns"].(map[string]any)
	if !ok {
		return nil
	}
	var fields []string
	for _, key := range domain.DNSModelOwnedKeys {
		if _, present := dns[key]; present {
			fields = append(fields, key)
		}
	}
	return fields
}

// BaseModelOwnedDNSFields returns the DNS model-owned keys present in a raw
// base YAML document. It exposes the same single-source-of-truth check the API
// applies so non-service callers (the CLI bundle builder) can reject a Base
// that overlaps a profile DNS model.
func BaseModelOwnedDNSFields(baseYAML string) ([]string, error) {
	doc, err := parseBaseDocument(baseYAML)
	if err != nil {
		return nil, err
	}
	return modelOwnedBaseDNSFields(doc.mapping), nil
}

// requestedModelOwnedDNSFields lists the DNS model-owned keys the Base patch
// tries to write. Presence counts even for a null value: the model owns those
// keys, so the patch must fail instead of silently dropping the request.
func requestedModelOwnedDNSFields(patch *BaseDNSPatch) []string {
	if patch == nil {
		return nil
	}
	var fields []string
	if patch.Nameserver.Set {
		fields = append(fields, domain.DNSNameserver)
	}
	if patch.Fallback.Set {
		fields = append(fields, domain.DNSFallback)
	}
	if patch.DefaultNameserver.Set {
		fields = append(fields, domain.DNSDefaultNameserver)
	}
	if patch.NameserverPolicy.Set {
		fields = append(fields, domain.DNSNameserverPolicy)
	}
	if len(patch.DirectNameserver) > 0 {
		fields = append(fields, domain.DNSDirectNameserver)
	}
	return fields
}

// dnsModelManagedFailure builds the stable 422 rejection for DNS model-owned
// fields written through a Base/Raw path after the profile adopted a model.
func dnsModelManagedFailure(fields []string) *Failure {
	qualified := make([]string, 0, len(fields))
	diags := make(domain.Diagnostics, 0, len(fields))
	for _, field := range fields {
		path := "dns." + field
		qualified = append(qualified, path)
		diags = append(diags, domain.Diagnostic{
			Severity: domain.SeverityError,
			Code:     diagBaseDNSModel,
			Scope:    domain.ScopeProfile,
			Location: domain.Location{"field": path},
			Message:  path + " is managed by the profile DNS model and cannot be configured in the profile base",
			Hint:     "edit it in the profile DNS configuration (GET/PUT /api/profiles/{id}/dns) instead of the base",
		})
	}
	message := "base must not configure DNS model-owned fields: " + strings.Join(qualified, ", ")
	return invalid(CodeBaseDNSModelManaged, message, diags...)
}

// managedDNSFailure builds the stable 422 rejection for managed DNS fields.
func managedDNSFailure(fields []string) *Failure {
	return managedDNSFailureFor("dns", "base", fields)
}

// managedAdvancedDNSFailure builds the stable 422 rejection for system-managed
// proxy-server DNS fields placed in the DNS model advanced block.
func managedAdvancedDNSFailure(fields []string) *Failure {
	return managedDNSFailureFor("advanced", "advanced", fields)
}

// managedDNSFailureFor builds the stable 422 rejection for the system-generated
// proxy-server DNS fields. prefix is the request path prefix ("dns" or
// "advanced") and container names the rejected object in the message.
func managedDNSFailureFor(prefix, container string, fields []string) *Failure {
	qualified := make([]string, 0, len(fields))
	diags := make(domain.Diagnostics, 0, len(fields))
	for _, field := range fields {
		path := prefix + "." + field
		qualified = append(qualified, path)
		diags = append(diags, domain.Diagnostic{
			Severity: domain.SeverityError,
			Code:     diagBaseManagedDNS,
			Scope:    domain.ScopeProfile,
			Location: domain.Location{"field": path},
			Message:  path + " is generated from sources automatically and cannot be configured in the " + container,
			Hint:     "remove " + path + " from the " + container + "; the generated value always wins",
		})
	}
	message := container + " must not configure system-generated DNS fields: " + strings.Join(qualified, ", ")
	return invalid(CodeBaseManagedDNS, message, diags...)
}
