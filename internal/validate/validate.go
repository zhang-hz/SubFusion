// Package validate answers two questions about one generated candidate:
//
//  1. Is the configuration self-consistent in SubFusion's semantics (YAML shape,
//     node/group/rule/listener/tunnel references, cycles, DNS preconditions,
//     provider content, MATCH placement, legacy keys)?
//  2. Does the target mihomo binary accept it (`mihomo -t`)?
//
// Both layers must pass before publication. The package is a functional
// boundary: it reads no storage and writes nothing; only the caller decides to
// replace the current configuration. Provider-mode builds are additionally
// checked by synthesizing all provider proxies into one inline temporary
// configuration and loading it with the same binary.
package validate

import (
	"context"
	"errors"
	"fmt"
	"time"

	"subfusion/internal/domain"
)

// Diagnostic codes owned by the validator. Stages of the generator (nodes, DNS,
// routing) emit their own codes; this package covers the final document and the
// external binary.
const (
	// codeYAML marks invalid YAML syntax or structure.
	codeYAML domain.DiagnosticCode = "CFG_YAML"
	// codeDupKey marks a duplicated YAML mapping key.
	codeDupKey domain.DiagnosticCode = "CFG_DUP_KEY"
	// codeStruct marks a section/value of the wrong YAML type.
	codeStruct domain.DiagnosticCode = "CFG_TYPE"
	// codeLegacyKey marks a legacy capitalised Proxy / Proxy Group / Rule key.
	codeLegacyKey domain.DiagnosticCode = "CFG_LEGACY_KEY"
	// codeMatch marks a missing/duplicated/misplaced MATCH rule.
	codeMatch domain.DiagnosticCode = "CFG_MATCH"
	// codeHosts marks an invalid hosts graph (cycle).
	codeHosts domain.DiagnosticCode = "CFG_HOSTS"

	// codeNodeName marks an invalid or duplicated node name.
	codeNodeName domain.DiagnosticCode = "NODE_NAME"
	// codeNodeServer marks a missing/empty node server.
	codeNodeServer domain.DiagnosticCode = "NODE_SERVER"
	// codeNodePort marks an invalid node port.
	codeNodePort domain.DiagnosticCode = "NODE_PORT"

	// codeRefProxy marks a group/tunnel/listener reference to a missing proxy.
	codeRefProxy domain.DiagnosticCode = "REF_PROXY"
	// codeRefGroup marks a reference to a missing group.
	codeRefGroup domain.DiagnosticCode = "REF_GROUP"
	// codeRefCycle marks a group/sub-rule dependency cycle.
	codeRefCycle domain.DiagnosticCode = "REF_CYCLE"
	// codeRefRuleTarget marks a rule target that does not exist.
	codeRefRuleTarget domain.DiagnosticCode = "REF_RULE_TARGET"
	// codeRefRuleProvider marks a RULE-SET reference to a missing provider.
	codeRefRuleProvider domain.DiagnosticCode = "REF_RULE_PROVIDER"
	// codeRefSubRule marks a SUB-RULE reference to a missing sub-rule.
	codeRefSubRule domain.DiagnosticCode = "REF_SUBRULE"
	// codeRefListener marks an invalid listener reference.
	codeRefListener domain.DiagnosticCode = "REF_LISTENER"
	// codeRefTunnel marks an invalid tunnel reference.
	codeRefTunnel domain.DiagnosticCode = "REF_TUNNEL"

	// codeDNSNameserverEmpty marks dns.enable without nameserver.
	codeDNSNameserverEmpty domain.DiagnosticCode = "DNS_NAMESERVER_EMPTY"
	// codeDNSDefault marks a missing/non-pure-IP default-nameserver.
	codeDNSDefault domain.DiagnosticCode = "DNS_DEFAULT_NS"
	// codeDNSPolicyPrecond marks a violated proxy-server-nameserver precondition.
	codeDNSPolicyPrecond domain.DiagnosticCode = "DNS_POLICY_PRECOND"
	// codeDNSPolicyConflict marks duplicated/conflicting policy keys.
	codeDNSPolicyConflict domain.DiagnosticCode = "DNS_POLICY_CONFLICT"
	// codeDNSPolicyKey marks an invalid policy key.
	codeDNSPolicyKey domain.DiagnosticCode = "DNS_POLICY_KEY"
	// codeDNSPolicyValue marks an invalid policy/nameserver value.
	codeDNSPolicyValue domain.DiagnosticCode = "DNS_POLICY_VALUE"
	// codeDNSFakeIP marks an invalid fake-ip range or enhanced-mode.
	codeDNSFakeIP domain.DiagnosticCode = "DNS_FAKE_IP"

	// codeProviderStruct marks provider-mode structure violations.
	codeProviderStruct domain.DiagnosticCode = "PROV_STRUCT"
	// codeProviderDup marks a node name duplicated across provider documents.
	codeProviderDup domain.DiagnosticCode = "PROV_DUP"
	// codeProviderSynth marks a failure of the synthesized provider check.
	codeProviderSynth domain.DiagnosticCode = "PROV_SYNTH"

	// codeMihomoBinary marks a missing/unusable mihomo binary.
	codeMihomoBinary domain.DiagnosticCode = "MIMO_BINARY"
	// codeMihomoVersion marks a binary below the required version.
	codeMihomoVersion domain.DiagnosticCode = "MIMO_VERSION"
	// codeMihomoExit marks a rejected configuration.
	codeMihomoExit domain.DiagnosticCode = "MIMO_EXIT"
	// codeMihomoTimeout marks an expired mihomo -t run.
	codeMihomoTimeout domain.DiagnosticCode = "MIMO_TIMEOUT"
	// codeMihomoGeodata marks a geodata load failure.
	codeMihomoGeodata domain.DiagnosticCode = "MIMO_GEODATA"
)

// Candidate is one generated configuration handed to the validator. It mirrors
// the generation output and is independent of the fusion package types.
type Candidate struct {
	Config     []byte
	Providers  []domain.ProviderFile
	OutputMode domain.OutputMode
}

// MihomoResult is the observed outcome of one external validation run.
type MihomoResult struct {
	Version  string
	ExitCode int
	Stderr   string
	TimedOut bool
	// Duration is the wall-clock time spent in this external run.
	Duration time.Duration
}

// OK reports whether the binary accepted the configuration.
func (r MihomoResult) OK() bool { return !r.TimedOut && r.ExitCode == 0 }

// Result is the validator output. OK=true means both layers passed. Warnings do
// not block publication; error diagnostics always do.
//
// The per-layer fields exist so callers can report which stage actually failed
// instead of inferring it from the aggregate OK flag: InternalOK is the internal
// semantic phase, MihomoOK the external `mihomo -t` phase and ProviderMihomoOK
// the provider synthesis phase. A phase that did not run is reported by its
// matching Ran flag plus a false OK.
type Result struct {
	OK         bool
	InternalOK bool
	MihomoOK   bool
	Diags      domain.Diagnostics
	Mihomo     MihomoResult
	// MihomoRan reports whether the external binary phase executed. It is false
	// when the internal phase already failed.
	MihomoRan bool
	CheckedAt time.Time
	// ProviderMihomo is the outcome of the provider synthesis check. It is the
	// zero value in inline mode and when the synthesis itself failed.
	ProviderMihomo MihomoResult
	// ProviderMihomoRan reports whether the provider synthesis check executed.
	ProviderMihomoRan bool
	// ProviderMihomoOK reports whether the provider synthesis check passed.
	ProviderMihomoOK bool
	// InternalDuration is the wall-clock time spent in the internal phase.
	InternalDuration time.Duration
}

// Config wires the validator to one mihomo binary and geodata directory. The
// zero Timeout uses the documented 10s budget.
type Config struct {
	BinaryPath string
	GeodataDir string
	TempDir    string
	Timeout    time.Duration
	MinVersion string
}

// DefaultTimeout is the documented mihomo validation time budget.
const DefaultTimeout = 10 * time.Second

// DefaultMinVersion is the minimum accepted mihomo version.
const DefaultMinVersion = "1.19.20"

// Validator runs the internal checks and the external mihomo validation. It is
// safe for concurrent use; the binary version probe is cached per path.
type Validator struct {
	runner *Runner
	now    func() time.Time
}

// New returns a validator for one binary/geodata configuration.
func New(cfg Config) *Validator {
	return &Validator{runner: NewRunner(cfg), now: time.Now}
}

// Validate runs the internal phases, then `mihomo -t` on the candidate and, in
// provider mode, on the synthesized provider configuration. A semantic failure
// is reported through Result (OK=false plus diagnostics) with a nil error;
// infrastructure failures (context, runner wiring) return an error.
func (v *Validator) Validate(ctx context.Context, candidate Candidate) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	internalStart := time.Now()
	result, err := ValidateInternal(candidate)
	if err != nil {
		return Result{}, err
	}
	result.InternalDuration = time.Since(internalStart)
	if v.now != nil {
		result.CheckedAt = v.now()
	} else {
		result.CheckedAt = time.Now()
	}
	if !result.OK {
		return result, nil
	}
	if v.runner == nil {
		return Result{}, errors.New("validate: mihomo runner is not configured")
	}

	mihomoStart := time.Now()
	mihomo, mihomoDiags := v.runner.Check(ctx, candidate.Config)
	result.Mihomo = mihomo
	result.Mihomo.Duration = time.Since(mihomoStart)
	result.MihomoRan = true
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	result.Diags = append(result.Diags, mihomoDiags...)
	result.MihomoOK = !mihomoDiags.HasErrors()
	if !result.MihomoOK {
		result.OK = false
		return result, nil
	}
	if candidate.OutputMode == domain.OutputModeProviders {
		synthConfig, synthDiags := synthesizeProviders(candidate.Providers)
		result.Diags = append(result.Diags, synthDiags...)
		if synthDiags.HasErrors() {
			result.OK = false
			return result, nil
		}
		providerStart := time.Now()
		providerMihomo, providerDiags := v.runner.Check(ctx, synthConfig)
		result.ProviderMihomo = providerMihomo
		result.ProviderMihomo.Duration = time.Since(providerStart)
		result.ProviderMihomoRan = true
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		result.Diags = append(result.Diags, providerDiags...)
		result.ProviderMihomoOK = !providerDiags.HasErrors()
		if !result.ProviderMihomoOK {
			result.OK = false
			return result, nil
		}
	}
	result.OK = !result.Diags.HasErrors()
	return result, nil
}

// ValidateInternal runs the internal phases only: YAML/duplicate keys, section
// structure, node fields, references and cycles, DNS preconditions and provider
// content structure. It never executes the mihomo binary.
func ValidateInternal(candidate Candidate) (Result, error) {
	result := Result{}
	doc, yamlErr := decodeStrictYAML(candidate.Config)
	if yamlErr != nil {
		result.Diags = domain.Diagnostics{yamlErr.diag()}
		return result, nil
	}
	diags := checkConfig(doc)
	if !diags.HasErrors() {
		providerDiags := checkProviderContent(candidate, doc)
		diags = append(diags, providerDiags...)
	}
	result.Diags = diags
	result.OK = !diags.HasErrors()
	result.InternalOK = result.OK
	return result, nil
}

// synthesizeProviders merges every provider document into one temporary inline
// configuration used only for node syntax validation.
func synthesizeProviders(providers []domain.ProviderFile) ([]byte, domain.Diagnostics) {
	diags := domain.Diagnostics{}
	var (
		proxies []any
		names   []any
	)
	seen := make(map[string]struct{})
	for _, provider := range providers {
		doc, yamlErr := decodeStrictYAML(provider.YAML)
		if yamlErr != nil {
			inside := yamlErr.diag()
			inside.Message = fmt.Sprintf("provider %q: %s", provider.SourceID, inside.Message)
			diags = append(diags, inside)
			continue
		}
		rawProxies, present := doc["proxies"]
		if !present {
			diags = append(diags, providerDiag(codeProviderStruct,
				fmt.Sprintf("provider %q has no proxies section", provider.SourceID)))
			continue
		}
		items, ok := rawProxies.([]any)
		if !ok {
			diags = append(diags, providerDiag(codeProviderStruct,
				fmt.Sprintf("provider %q proxies must be a sequence", provider.SourceID)))
			continue
		}
		for index, item := range items {
			mapping, ok := item.(map[string]any)
			if !ok {
				diags = append(diags, providerDiag(codeProviderStruct,
					fmt.Sprintf("provider %q proxies[%d] must be a mapping", provider.SourceID, index)))
				continue
			}
			name, ok := mapping["name"].(string)
			if !ok || name == "" {
				diags = append(diags, providerDiag(codeProviderStruct,
					fmt.Sprintf("provider %q proxies[%d] has no non-empty name", provider.SourceID, index)))
				continue
			}
			if _, duplicate := seen[name]; duplicate {
				diags = append(diags, providerDiag(codeProviderDup,
					fmt.Sprintf("node name %q is defined more than once across providers", name)))
				continue
			}
			seen[name] = struct{}{}
			proxies = append(proxies, mapping)
			names = append(names, name)
		}
	}
	if diags.HasErrors() {
		return nil, diags
	}
	groupMembers := append(append([]any(nil), names...), "DIRECT")
	synthesis := map[string]any{
		"proxies": proxies,
		"proxy-groups": []any{map[string]any{
			"name":    "VALIDATION",
			"type":    "select",
			"proxies": groupMembers,
		}},
		"rules": []any{"MATCH,VALIDATION"},
	}
	config, err := encodeSynthesis(synthesis)
	if err != nil {
		diags = append(diags, providerDiag(codeProviderSynth, "synthesized provider configuration cannot be serialized: "+err.Error()))
		return nil, diags
	}
	return config, diags
}

// providerDiag builds a provider-scope diagnostic.
func providerDiag(code domain.DiagnosticCode, message string) domain.Diagnostic {
	return domain.Diagnostic{
		Severity: domain.SeverityError,
		Code:     code,
		Scope:    domain.ScopeRender,
		Message:  message,
	}
}
