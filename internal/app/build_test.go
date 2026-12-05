package app

import (
	"context"
	"testing"

	"subfusion/internal/domain"
)

func TestBuilderRequiresWiring(t *testing.T) {
	builder := NewBuilder(BuildDeps{})
	_, err := builder.Build(context.Background(), BuildRequest{
		Profile:     domain.Profile{ID: "build", Name: "build", SourceIDs: []string{"s1"}, RoutingID: "rt", OutputMode: domain.OutputModeInline},
		Sources:     []domain.Source{{ID: "s1", Name: "s1", Content: "proxies: []", Format: domain.SourceFormatAuto, HostsPolicy: domain.HostsPolicyMerge, Enabled: true, TimeoutMS: 1000}},
		RoutingYAML: testRoutingYAML,
	})
	assertKind(t, err, KindUnavailable)

	_, err = builder.Validate(context.Background(), Candidate{Config: []byte("mixed-port: 7890\n")})
	assertKind(t, err, KindUnavailable)
}

func TestBuilderGeneratesWithFakeCore(t *testing.T) {
	generator := &fakeGenerator{}
	validator := &fakeValidator{ok: true}
	builder := NewBuilder(BuildDeps{
		Parser:    newFakeParser(),
		Generator: generator,
		Validator: validator,
	})
	result, err := builder.Build(context.Background(), BuildRequest{
		Profile: domain.Profile{
			ID: "build", Name: "build", SourceIDs: []string{"s1"}, RoutingID: "rt",
			OutputMode: domain.OutputModeInline, ProviderOptions: domain.DefaultProviderOptions(), Enabled: true,
		},
		Sources: []domain.Source{{
			ID: "s1", Name: "s1", Content: "proxies: []", Format: domain.SourceFormatAuto,
			HostsPolicy: domain.HostsPolicyMerge, Enabled: true, TimeoutMS: 1000,
		}},
		RoutingYAML: testRoutingYAML,
		Validate:    true,
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if string(result.Config) != "mixed-port: 7890\n" {
		t.Fatalf("config = %q", result.Config)
	}
	if generator.callCount() != 1 || !validator.executed {
		t.Fatalf("generator/validator not called: %d %v", generator.callCount(), validator.executed)
	}
	if generator.lastRequest().Sources[0].SourceID != "s1" {
		t.Fatalf("source snapshot not forwarded: %+v", generator.lastRequest().Sources)
	}
}

func TestBuilderValidationFailure(t *testing.T) {
	generator := &fakeGenerator{}
	validator := &fakeValidator{ok: false, diags: domain.Diagnostics{errDiagnostic("CFG_TYPE", domain.ScopeRender, "bad")}}
	builder := NewBuilder(BuildDeps{Parser: newFakeParser(), Generator: generator, Validator: validator})
	_, err := builder.Build(context.Background(), BuildRequest{
		Profile: domain.Profile{
			ID: "build", Name: "build", SourceIDs: []string{"s1"}, RoutingID: "rt",
			OutputMode: domain.OutputModeInline, ProviderOptions: domain.DefaultProviderOptions(), Enabled: true,
		},
		Sources: []domain.Source{{
			ID: "s1", Name: "s1", Content: "proxies: []", Format: domain.SourceFormatAuto,
			HostsPolicy: domain.HostsPolicyMerge, Enabled: true, TimeoutMS: 1000,
		}},
		RoutingYAML: testRoutingYAML,
		Validate:    true,
	})
	failure := assertKind(t, err, KindInvalid)
	if len(failure.Diagnostics) == 0 {
		t.Fatalf("validation diagnostics missing")
	}
}

func TestBuilderRejectsInvalidRouting(t *testing.T) {
	builder := NewBuilder(BuildDeps{})
	_, err := builder.Build(context.Background(), BuildRequest{
		Profile:     domain.Profile{ID: "build", Name: "build", SourceIDs: []string{"s1"}, RoutingID: "rt"},
		RoutingYAML: "version: 2\n",
	})
	assertKind(t, err, KindInvalid)
}
