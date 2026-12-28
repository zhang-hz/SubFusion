package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"

	"gopkg.in/yaml.v3"

	"subfusion/internal/domain"
	"subfusion/internal/store"
)

// defaultRoutingParser is the built-in strict routing decoder used when the
// routing compiler package is not wired yet. It rejects unknown fields and
// duplicate keys, then applies the domain model invariants; it is a strict
// schema check, not a generation substitute.
func defaultRoutingParser(_ context.Context, modelYAML []byte) (domain.Routing, error) {
	if strings.TrimSpace(string(modelYAML)) == "" {
		return domain.Routing{}, fmt.Errorf("%w: routing model must not be empty", domain.ErrInvalid)
	}
	routing := domain.NewRouting()
	decoder := yaml.NewDecoder(bytes.NewReader(modelYAML))
	decoder.KnownFields(true)
	if err := decoder.Decode(&routing); err != nil {
		if errors.Is(err, io.EOF) {
			return domain.Routing{}, fmt.Errorf("%w: routing model document is empty", domain.ErrInvalid)
		}
		return domain.Routing{}, fmt.Errorf("%w: routing model: %v", domain.ErrInvalid, err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err != nil {
			return domain.Routing{}, fmt.Errorf("%w: routing model trailing document: %v", domain.ErrInvalid, err)
		}
		return domain.Routing{}, fmt.Errorf("%w: routing model must be a single YAML document", domain.ErrInvalid)
	}
	if err := routing.Validate(); err != nil {
		return domain.Routing{}, err
	}
	return routing, nil
}

// parseRouting parses a stored routing model through the wired parser or the
// built-in strict decoder.
func (s *Service) parseRouting(ctx context.Context, modelYAML string) (domain.Routing, error) {
	parser := s.RoutingParser
	if parser == nil {
		return defaultRoutingParser(ctx, []byte(modelYAML))
	}
	routing, err := parser.Parse(ctx, []byte(modelYAML))
	if err != nil {
		return domain.Routing{}, err
	}
	if err := routing.Validate(); err != nil {
		return domain.Routing{}, err
	}
	return routing, nil
}

// marshalRouting renders a routing model back to YAML for storage and the
// import preview response.
func marshalRouting(routing domain.Routing) (string, error) {
	if routing.CompileOptions == (domain.CompileOptions{}) {
		routing.CompileOptions = domain.DefaultCompileOptions()
	}
	if routing.Version == 0 {
		routing.Version = 1
	}
	data, err := yaml.Marshal(routing)
	if err != nil {
		return "", fmt.Errorf("app: encode routing model: %w", err)
	}
	return string(data), nil
}

// countRouting summarizes the native routing model.
func countRouting(routing domain.Routing) RoutingCounts {
	return RoutingCounts{Groups: len(routing.Groups), Rulesets: len(routing.Rulesets), Rules: len(routing.Rules)}
}

// importPreviewRouting summarizes the converted model for a structured import
// preview. The summary mirrors the intermediate model: rulesets keep their
// source reference (URL/GEOSITE/GEOIP/inline) and are inlined only when a
// profile is generated, so their expanded rules are intentionally absent here.
func importPreviewRouting(routing domain.Routing, modelYAML string) ImportPreviewRouting {
	summary := ImportPreviewRouting{
		Model:    modelYAML,
		Counts:   countRouting(routing),
		Groups:   make([]ImportPreviewGroup, 0, len(routing.Groups)),
		Rulesets: make([]ImportPreviewRuleset, 0, len(routing.Rulesets)),
		Rules:    make([]ImportPreviewRule, 0, len(routing.Rules)),
	}
	for _, group := range routing.Groups {
		summary.Groups = append(summary.Groups, ImportPreviewGroup{
			Name:    group.Name,
			Type:    group.Type,
			Members: routingGroupMembers(group.Members),
		})
	}
	for _, ruleset := range routing.Rulesets {
		summary.Rulesets = append(summary.Rulesets, ImportPreviewRuleset{
			Group:    ruleset.Group,
			Kind:     routingRulesetKind(ruleset),
			URL:      ruleset.URL,
			Geosite:  ruleset.Geosite,
			Geoip:    ruleset.Geoip,
			Format:   ruleset.Format,
			Interval: ruleset.Interval,
			Items:    len(ruleset.Inline),
		})
	}
	for _, rule := range routing.Rules {
		summary.Rules = append(summary.Rules, ImportPreviewRule{Rule: string(rule), Type: rule.Type()})
	}
	return summary
}

// routingDetailFromRecord builds the detail payload from a stored record and its
// already parsed model. The parse result is the single source of the structured
// summary, so counts and collections can never disagree.
func routingDetailFromRecord(record domain.RoutingRecord, routing domain.Routing) RoutingDetail {
	groups := make([]RoutingGroupSummary, 0, len(routing.Groups))
	for _, group := range routing.Groups {
		groups = append(groups, RoutingGroupSummary{
			Name:      group.Name,
			Type:      group.Type,
			Members:   routingGroupMembers(group.Members),
			URL:       group.URL,
			Interval:  group.Interval,
			Timeout:   group.Timeout,
			Tolerance: group.Tolerance,
			Strategy:  group.Strategy,
			HashKey:   group.HashKey,
		})
	}
	rulesets := make([]RoutingRulesetSummary, 0, len(routing.Rulesets))
	for _, ruleset := range routing.Rulesets {
		summary := RoutingRulesetSummary{
			Group:    ruleset.Group,
			Kind:     routingRulesetKind(ruleset),
			URL:      ruleset.URL,
			Geosite:  ruleset.Geosite,
			Geoip:    ruleset.Geoip,
			Format:   ruleset.Format,
			Interval: ruleset.Interval,
		}
		if len(ruleset.Inline) > 0 {
			summary.Inline = append([]string{}, ruleset.Inline...)
		}
		rulesets = append(rulesets, summary)
	}
	rules := make([]string, 0, len(routing.Rules))
	for _, rule := range routing.Rules {
		rules = append(rules, string(rule))
	}
	return RoutingDetail{
		RoutingSummary: routingSummaryFromModel(record, routing),
		Model:          record.ModelYAML,
		Groups:         groups,
		Rulesets:       rulesets,
		Rules:          rules,
		CompileOptions: routing.CompileOptions,
		ImportSource:   routingImportSourceForRecord(record),
	}
}

// routingGroupMembers converts declared members into kind/value pairs. Members
// that do not set exactly one selector are skipped here; the strict parser
// rejects them, so a successfully parsed model never hits that branch.
func routingGroupMembers(members []domain.Member) []RoutingGroupMember {
	summary := make([]RoutingGroupMember, 0, len(members))
	for _, member := range members {
		kind, ok := member.Kind()
		if !ok {
			continue
		}
		summary = append(summary, RoutingGroupMember{Kind: string(kind), Value: member.Value()})
	}
	return summary
}

// routingRulesetKind names the single source of a ruleset reference.
func routingRulesetKind(ruleset domain.Ruleset) string {
	switch {
	case ruleset.URL != "":
		return "url"
	case ruleset.Geosite != "":
		return "geosite"
	case ruleset.Geoip != "":
		return "geoip"
	default:
		return "inline"
	}
}

// routingSummaryFromModel builds the list representation from an already parsed
// model.
func routingSummaryFromModel(record domain.RoutingRecord, routing domain.Routing) RoutingSummary {
	return RoutingSummary{
		ID:          record.ID,
		Name:        record.Name,
		Counts:      countRouting(routing),
		Refreshable: routingRefreshable(record),
		CreatedAt:   record.CreatedAt,
		UpdatedAt:   record.UpdatedAt,
	}
}

// validRoutingModel validates the native routing model and wraps the failure
// as an API diagnostic.
func (s *Service) validateRoutingModel(ctx context.Context, modelYAML string) (domain.Routing, RoutingCounts, error) {
	routing, err := s.parseRouting(ctx, modelYAML)
	if err != nil {
		diags := diagnosticsFromError(err)
		if len(diags) == 0 {
			diags = domain.Diagnostics{errDiagnostic("RTE_INVALID", domain.ScopeRouting, err.Error())}
		}
		return domain.Routing{}, RoutingCounts{}, invalid("ROUTING_INVALID", "routing model is invalid", diags...)
	}
	return routing, countRouting(routing), nil
}

// routingSummary builds the list representation of one stored routing. It stays
// counts-only: parsing failures are tolerated here so one broken stored model
// cannot fail the whole list; the detail read reports the real diagnostics.
func (s *Service) routingSummary(ctx context.Context, record domain.RoutingRecord) (RoutingSummary, error) {
	routing, err := s.parseRouting(ctx, record.ModelYAML)
	if err != nil {
		return routingSummaryFromModel(record, domain.Routing{}), nil
	}
	return routingSummaryFromModel(record, routing), nil
}

// Routings returns every routing ordered by display name.
func (s *Service) Routings(ctx context.Context) ([]RoutingSummary, error) {
	records, err := s.Store.ListRoutings(ctx)
	if err != nil {
		return nil, err
	}
	summaries := make([]RoutingSummary, 0, len(records))
	for _, record := range records {
		summary, err := s.routingSummary(ctx, record)
		if err != nil {
			return nil, err
		}
		summaries = append(summaries, summary)
	}
	return summaries, nil
}

// Routing returns one routing including its model and structured summary. The
// stored model is parsed with the production parser; when it no longer parses
// the failure is returned with its real diagnostics and no partial summary.
func (s *Service) Routing(ctx context.Context, id string) (RoutingDetail, error) {
	record, err := s.Store.GetRouting(ctx, id)
	if err != nil {
		return RoutingDetail{}, err
	}
	routing, err := s.parseRouting(ctx, record.ModelYAML)
	if err != nil {
		diags := diagnosticsFromError(err)
		if len(diags) == 0 {
			diags = domain.Diagnostics{errDiagnostic("RTE_INVALID", domain.ScopeRouting, err.Error())}
		}
		return RoutingDetail{}, invalid("ROUTING_INVALID", "routing model is invalid", diags...)
	}
	return routingDetailFromRecord(record, routing), nil
}

// CreateRouting creates a routing either from a direct model or from a pending
// import preview. The converted model is validated before it reaches storage.
// A non-empty RoutingID instead commits the import as an in-place replacement of
// that routing; the replacement preserves the routing id and name and discards
// every hand edit of the previous model.
func (s *Service) CreateRouting(ctx context.Context, in RoutingCreateInput) (RoutingDetail, error) {
	if strings.TrimSpace(in.RoutingID) != "" {
		return s.replaceRoutingFromImport(ctx, in)
	}
	var (
		modelYAML  string
		importMeta string
		name       = strings.TrimSpace(in.Name)
	)
	if in.ImportID != "" {
		pending, ok := s.imports.take(in.ImportID, s.now().UTC())
		if !ok {
			return RoutingDetail{}, invalid("IMPORT_NOT_FOUND", "import preview does not exist or expired")
		}
		modelYAML = pending.routingYAML
		importMeta = pending.importMeta
		if name == "" {
			name = pending.name
		}
	} else {
		modelYAML = in.Model
	}
	if strings.TrimSpace(modelYAML) == "" {
		return RoutingDetail{}, badRequest("MODEL_REQUIRED", "either model or import_id is required")
	}
	if _, _, err := s.validateRoutingModel(ctx, modelYAML); err != nil {
		return RoutingDetail{}, err
	}
	id := strings.TrimSpace(in.ID)
	if id == "" {
		generated, err := newID("rt")
		if err != nil {
			return RoutingDetail{}, err
		}
		id = generated
	}
	if !domain.ValidID(id) {
		return RoutingDetail{}, invalid("ID_INVALID", "routing id does not match the identifier format")
	}
	if name == "" {
		name = id
	}
	if existing, err := s.Store.GetRouting(ctx, id); err == nil {
		_ = existing
		return RoutingDetail{}, invalid("ROUTING_EXISTS", "routing "+id+" already exists")
	} else if !errors.Is(err, store.ErrNotFound) {
		return RoutingDetail{}, err
	}
	if err := s.Store.CreateRouting(ctx, domain.RoutingRecord{ID: id, Name: name, ModelYAML: modelYAML, ImportMeta: importMeta}); err != nil {
		return RoutingDetail{}, err
	}
	return s.Routing(ctx, id)
}

// replaceRoutingFromImport commits one pending import preview by replacing an
// existing routing. The target routing is resolved before the pending preview
// is consumed; the single-statement store update then changes model and import
// metadata together, so a failed replace never modifies the stored routing.
func (s *Service) replaceRoutingFromImport(ctx context.Context, in RoutingCreateInput) (RoutingDetail, error) {
	targetID := strings.TrimSpace(in.RoutingID)
	if strings.TrimSpace(in.ImportID) == "" {
		return RoutingDetail{}, badRequest("IMPORT_REQUIRED", "routing_id replacement requires import_id")
	}
	if id := strings.TrimSpace(in.ID); id != "" && id != targetID {
		return RoutingDetail{}, badRequest("ROUTING_ID_CONFLICT", "id and routing_id must agree for a replacement")
	}
	if !domain.ValidID(targetID) {
		return RoutingDetail{}, invalid("ID_INVALID", "routing id does not match the identifier format")
	}
	if _, err := s.Store.GetRouting(ctx, targetID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return RoutingDetail{}, notFound("ROUTING_NOT_FOUND", "target routing "+targetID+" does not exist")
		}
		return RoutingDetail{}, err
	}
	pending, ok := s.imports.take(in.ImportID, s.now().UTC())
	if !ok {
		return RoutingDetail{}, invalid("IMPORT_NOT_FOUND", "import preview does not exist or expired")
	}
	if _, _, err := s.validateRoutingModel(ctx, pending.routingYAML); err != nil {
		return RoutingDetail{}, err
	}
	if err := s.Store.ReplaceRoutingModel(ctx, targetID, pending.routingYAML, pending.importMeta); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return RoutingDetail{}, notFound("ROUTING_NOT_FOUND", "target routing "+targetID+" does not exist")
		}
		return RoutingDetail{}, err
	}
	return s.Routing(ctx, targetID)
}

// UpdateRouting replaces the routing model. The id and import metadata are
// immutable.
func (s *Service) UpdateRouting(ctx context.Context, id string, in RoutingPatchInput) (RoutingDetail, error) {
	record, err := s.Store.GetRouting(ctx, id)
	if err != nil {
		return RoutingDetail{}, err
	}
	if in.Model == nil {
		return RoutingDetail{}, badRequest("MODEL_REQUIRED", "model is required")
	}
	if _, _, err := s.validateRoutingModel(ctx, *in.Model); err != nil {
		return RoutingDetail{}, err
	}
	record.ModelYAML = *in.Model
	if err := s.Store.UpdateRouting(ctx, record); err != nil {
		return RoutingDetail{}, err
	}
	return s.Routing(ctx, id)
}

// DeleteRouting deletes a routing; profiles referencing it block deletion with
// a conflict.
func (s *Service) DeleteRouting(ctx context.Context, id string) error {
	return s.Store.DeleteRouting(ctx, id)
}

// PreviewImport converts one import request. Converted failures stay a
// successful preview with diagnostics and no import id, as documented.
func (s *Service) PreviewImport(ctx context.Context, req ImportRequest) (ImportPreview, error) {
	return s.previewImport(ctx, req)
}

// RefreshRouting re-fetches the saved INI source of one routing with the current
// settings (GitHub mirror, allow_private_sources) and returns an import preview
// diffed against the current model. It never modifies the routing: committing
// the returned import_id through CreateRouting remains the only write path, so a
// failed refresh leaves the stored model and import metadata untouched. A
// routing without a refreshable saved source is rejected with
// ROUTING_NOT_REFRESHABLE.
func (s *Service) RefreshRouting(ctx context.Context, id string) (ImportPreview, error) {
	routingID := strings.TrimSpace(id)
	record, err := s.Store.GetRouting(ctx, routingID)
	if errors.Is(err, store.ErrNotFound) {
		return ImportPreview{}, notFound("ROUTING_NOT_FOUND", "routing "+routingID+" does not exist")
	}
	if err != nil {
		return ImportPreview{}, err
	}
	source, imported := importSourceForRecord(record)
	if !imported || !source.Refreshable {
		reason := source.Reason
		if !imported {
			reason = "routing was not imported from an INI source; there is no saved source to sync"
		}
		return ImportPreview{}, conflict("ROUTING_NOT_REFRESHABLE", "routing cannot be refreshed: "+reason)
	}
	if s.Importer == nil {
		return ImportPreview{}, unavailable("IMPORT_UNAVAILABLE", "INI import engine is not wired")
	}
	ctx, cancel := s.operationContext(ctx)
	defer cancel()
	return s.previewImport(ctx, ImportRequest{
		Entry:           source.Entry,
		URLs:            append([]string(nil), source.URLs...),
		TargetRoutingID: routingID,
	})
}

// previewImport is the shared import preview use case behind both the import
// wizard and routing source synchronization.
func (s *Service) previewImport(ctx context.Context, req ImportRequest) (ImportPreview, error) {
	if s.Importer == nil {
		return ImportPreview{}, unavailable("IMPORT_UNAVAILABLE", "INI import engine is not wired")
	}
	settings, err := s.settingsSnapshot(ctx)
	if err != nil {
		return ImportPreview{}, err
	}
	// Remote import URLs obey the same private-network and GitHub mirror policy
	// as source pulls.
	req.AllowPrivate = settings.AllowPrivateSources
	req.GitHubMirrorPrefix = settings.GitHubMirrorPrefix
	req.GitHubMirrorTargets = settings.GitHubMirrorTargets
	result, err := s.Importer.Preview(ctx, req)
	if err != nil {
		diags := diagnosticsFromError(err)
		if len(diags) == 0 {
			var failure *Failure
			if errors.As(err, &failure) {
				return ImportPreview{}, failure
			}
			diags = domain.Diagnostics{errDiagnostic("INI_IMPORT", domain.ScopeRouting, err.Error())}
		}
		return ImportPreview{
			ImportID:    nil,
			Diagnostics: diags,
		}, nil
	}
	diags := append(domain.Diagnostics{}, result.Diagnostics...)
	if diags.HasErrors() {
		return ImportPreview{ImportID: nil, Diagnostics: diags}, nil
	}
	modelYAML, err := marshalRouting(result.Routing)
	if err != nil {
		return ImportPreview{}, err
	}
	source := deriveImportSource(req)
	importMetaJSON, err := json.Marshal(storedImportMeta{
		Tree:   result.Tree,
		Report: result.Report,
		Source: &source,
	})
	if err != nil {
		return ImportPreview{}, fmt.Errorf("app: encode import metadata: %w", err)
	}
	// A re-import diff needs the target routing; a missing target fails the
	// preview explicitly and leaves no pending import behind.
	diff, err := s.importPreviewDiff(ctx, req.TargetRoutingID, result.Routing)
	if err != nil {
		return ImportPreview{}, err
	}
	importID, err := newID("imp")
	if err != nil {
		return ImportPreview{}, err
	}
	s.imports.put(importID, pendingImport{
		routingYAML: modelYAML,
		importMeta:  string(importMetaJSON),
		name:        importDefaultName(req.Entry),
		createdAt:   s.now().UTC(),
	})
	id := importID
	summary := importPreviewRouting(result.Routing, modelYAML)
	return ImportPreview{
		ImportID:    &id,
		Routing:     &summary,
		Tree:        &result.Tree,
		Report:      &result.Report,
		Diff:        diff,
		Diagnostics: diags,
	}, nil
}

// importDefaultName derives a display name from the import entry point. For an
// HTTP(S) URL the base name comes from the path (falling back to the host when
// the path has none), so a saved access token or credential never becomes the
// default routing name.
func importDefaultName(entry string) string {
	base := strings.TrimSpace(entry)
	host := ""
	if parsed, err := url.Parse(base); err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Host != "" {
		base = parsed.Path
		host = parsed.Hostname()
	}
	if i := strings.LastIndexAny(base, `/\`); i >= 0 {
		base = base[i+1:]
	}
	base = strings.TrimSuffix(base, ".ini")
	if base == "" {
		base = host
	}
	if base == "" {
		return "imported"
	}
	return base
}

// TestGroup expands one routing group against a profile's node pool. It needs
// the source parser and the routing compiler; it never publishes.
func (s *Service) TestGroup(ctx context.Context, routingID string, in GroupTestInput) (GroupTestResult, error) {
	if s.GroupTester == nil {
		return GroupTestResult{}, unavailable("GROUP_TEST_UNAVAILABLE", "group test engine is not wired")
	}
	if strings.TrimSpace(in.ProfileID) == "" || strings.TrimSpace(in.Group) == "" {
		return GroupTestResult{}, badRequest("GROUP_TEST_INPUT", "profile_id and group are required")
	}
	profile, err := s.Store.GetProfile(ctx, in.ProfileID)
	if err != nil {
		return GroupTestResult{}, err
	}
	record, err := s.Store.GetRouting(ctx, routingID)
	if err != nil {
		return GroupTestResult{}, err
	}
	routing, err := s.parseRouting(ctx, record.ModelYAML)
	if err != nil {
		diag := errDiagnostic("RTE_INVALID", domain.ScopeRouting, err.Error())
		return GroupTestResult{}, invalid("ROUTING_INVALID", "routing model is invalid", diag)
	}
	ctx, cancel := s.operationContext(ctx)
	defer cancel()
	sources, sourceDefinitions, _, diags, err := s.loadProfileSources(ctx, profile)
	if err != nil {
		return GroupTestResult{}, err
	}
	if diags.HasErrors() {
		return GroupTestResult{}, diagnosticFailure("GEN_FAILED", "sources could not be resolved", diags)
	}
	result, err := s.GroupTester.TestGroup(ctx, GroupTestRequest{
		Profile:           profile,
		Routing:           routing,
		Sources:           sources,
		SourceDefinitions: sourceDefinitions,
		Group:             in.Group,
	})
	if err != nil {
		diags := diagnosticsFromError(err)
		if len(diags) > 0 {
			return GroupTestResult{}, diagnosticFailure("GROUP_TEST_FAILED", "group test failed", diags)
		}
		return GroupTestResult{}, Classify(err)
	}
	if result.Members == nil {
		result.Members = []GroupTestMember{}
	}
	if result.Nodes == nil {
		result.Nodes = []string{}
	}
	return result, nil
}

// ImportINI converts one INI import into the native routing model for CLI use.
// It creates no pending commit state: the returned preview never carries an
// import_id. Import failures stay a successful conversion with diagnostics; a
// missing importer seam is an explicit unavailable failure.
func ImportINI(ctx context.Context, importer Importer, req ImportRequest) (ImportPreview, error) {
	if importer == nil {
		return ImportPreview{}, unavailable("IMPORT_UNAVAILABLE", "INI import engine is not wired")
	}
	result, err := importer.Preview(ctx, req)
	if err != nil {
		diags := diagnosticsFromError(err)
		if len(diags) == 0 {
			return ImportPreview{}, Classify(err)
		}
		return ImportPreview{Diagnostics: diags}, nil
	}
	diags := append(domain.Diagnostics{}, result.Diagnostics...)
	if diags.HasErrors() {
		return ImportPreview{Diagnostics: diags}, nil
	}
	modelYAML, err := marshalRouting(result.Routing)
	if err != nil {
		return ImportPreview{}, err
	}
	summary := importPreviewRouting(result.Routing, modelYAML)
	return ImportPreview{
		Routing:     &summary,
		Tree:        &result.Tree,
		Report:      &result.Report,
		Diagnostics: diags,
	}, nil
}
