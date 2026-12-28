package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"subfusion/internal/domain"
)

const (
	syncEntryURL = "https://raw.githubusercontent.com/o/r/main/main.ini"
	syncLayerURL = "https://raw.githubusercontent.com/o/r/main/override.ini"
)

// joinRefs renders a reference list for compact assertions.
func joinRefs(values []string) string { return strings.Join(values, "|") }

// TestSafeSourceReference pins the display form of one import reference:
// HTTP(S) URLs keep scheme://host/path so the imported INI file stays
// recognizable, while userinfo, query and fragment stay hidden and a query is
// marked as "?<redacted>".
func TestSafeSourceReference(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{name: "empty", raw: "  ", want: ""},
		{name: "plain URL keeps path", raw: syncEntryURL, want: syncEntryURL},
		{name: "trimmed URL keeps path", raw: " " + syncEntryURL + " ", want: syncEntryURL},
		{
			name: "uppercase scheme and host normalize, path case stays",
			raw:  "HTTPS://RAW.Example.TEST/O/R/Main.INI",
			want: "https://raw.example.test/O/R/Main.INI",
		},
		{
			name: "userinfo is dropped",
			raw:  "https://user:pass@raw.example.test/o/r/main.ini",
			want: "https://raw.example.test/o/r/main.ini",
		},
		{
			name: "query is marked redacted",
			raw:  "https://raw.example.test/o/r/main.ini?token=secret",
			want: "https://raw.example.test/o/r/main.ini?<redacted>",
		},
		{
			name: "userinfo and query are dropped together",
			raw:  "https://user:pass@raw.example.test/o/r/main.ini?token=secret",
			want: "https://raw.example.test/o/r/main.ini?<redacted>",
		},
		{
			name: "fragment is dropped",
			raw:  "https://raw.example.test/o/r/main.ini#section",
			want: "https://raw.example.test/o/r/main.ini",
		},
		{
			name: "query and fragment together",
			raw:  "https://user:pass@raw.example.test/o/r/main.ini?token=secret#section",
			want: "https://raw.example.test/o/r/main.ini?<redacted>",
		},
		{
			name: "empty query is not marked",
			raw:  "https://raw.example.test/o/r/main.ini?",
			want: "https://raw.example.test/o/r/main.ini",
		},
		{
			name: "empty query value is marked",
			raw:  "https://raw.example.test/o/r/main.ini?token=",
			want: "https://raw.example.test/o/r/main.ini?<redacted>",
		},
		{
			name: "query inside fragment is not a query",
			raw:  "https://raw.example.test/o/r/main.ini#?token=secret",
			want: "https://raw.example.test/o/r/main.ini",
		},
		{
			name: "host without path keeps the query marker",
			raw:  "https://raw.example.test?token=secret",
			want: "https://raw.example.test?<redacted>",
		},
		{
			name: "encoded path is preserved",
			raw:  "https://raw.example.test/o%20r/main.ini",
			want: "https://raw.example.test/o%20r/main.ini",
		},
		{
			name: "port is kept",
			raw:  "http://127.0.0.1:8080/imports/main.ini",
			want: "http://127.0.0.1:8080/imports/main.ini",
		},
		{
			name: "malformed URL with userinfo renders empty",
			raw:  "https://user:secret",
			want: "",
		},
		{
			name: "URL without host renders empty",
			raw:  "https://user:secret@",
			want: "",
		},
		{
			name: "URL with invalid port renders empty",
			raw:  "https://raw.example.test:badport/o/r/main.ini",
			want: "",
		},
		{name: "local path shows base name", raw: "/srv/imports/sub/main.ini", want: "main.ini"},
		{name: "windows path shows base name", raw: `C:\Users\me\main.ini`, want: "main.ini"},
		{name: "bare file name stays", raw: "override.ini", want: "override.ini"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := safeSourceReference(tc.raw); got != tc.want {
				t.Fatalf("safeSourceReference(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

// TestSafeSourceReferenceBoundsDisplayLength pins the 200-byte display bound:
// long URLs are cut without splitting a rune, and a redacted query marker is
// kept inside the bound so the UI still knows parameters were stripped.
func TestSafeSourceReferenceBoundsDisplayLength(t *testing.T) {
	longPath := "/" + strings.Repeat("a", 300) + "/main.ini"
	plain := safeSourceReference("https://raw.example.test" + longPath)
	if len(plain) > 200 {
		t.Fatalf("plain display length = %d, want <= 200", len(plain))
	}
	if !strings.HasPrefix(plain, "https://raw.example.test/") {
		t.Fatalf("plain display = %q, want the scheme, host and path prefix", plain)
	}
	if strings.Contains(plain, "?") {
		t.Fatalf("plain display = %q, want no query marker", plain)
	}

	marked := safeSourceReference("https://raw.example.test" + longPath + "?token=secret-value")
	if len(marked) > 200 {
		t.Fatalf("marked display length = %d, want <= 200", len(marked))
	}
	if len(marked) != 200 || !strings.HasSuffix(marked, "?<redacted>") {
		t.Fatalf("marked display = %q, want 200 bytes ending in the redacted marker", marked)
	}
	if strings.Contains(marked, "secret-value") || strings.Contains(marked, "token=") {
		t.Fatalf("marked display leaks the query: %q", marked)
	}
	if !utf8.ValidString(marked) {
		t.Fatalf("marked display is not valid UTF-8: %q", marked)
	}

	unicodeDisplay := safeSourceReference("https://" + strings.Repeat("中", 100) + ".example.test/main.ini")
	if len(unicodeDisplay) > 200 || !utf8.ValidString(unicodeDisplay) {
		t.Fatalf("unicode display length = %d valid=%v, want <= 200 valid UTF-8", len(unicodeDisplay), utf8.ValidString(unicodeDisplay))
	}
}

// TestDeriveImportSourceURLOnly pins the refreshable source shapes: a URL entry
// plus URL layers (including the URL-only first-URL-is-entry promotion) is
// re-fetchable and stores the raw fetch references.
func TestDeriveImportSourceURLOnly(t *testing.T) {
	cases := []struct {
		name      string
		req       ImportRequest
		wantEntry string
		wantURLs  string
	}{
		{
			name:      "single URL only",
			req:       ImportRequest{URLs: []string{" " + syncEntryURL + " "}},
			wantEntry: syncEntryURL,
			wantURLs:  "",
		},
		{
			name:      "URL only list keeps entry then layers",
			req:       ImportRequest{URLs: []string{syncEntryURL, syncLayerURL}},
			wantEntry: syncEntryURL,
			wantURLs:  syncLayerURL,
		},
		{
			name:      "explicit URL entry plus URL layer",
			req:       ImportRequest{Entry: syncEntryURL, URLs: []string{syncLayerURL}},
			wantEntry: syncEntryURL,
			wantURLs:  syncLayerURL,
		},
		{
			name:      "URL layers supplied as layer references",
			req:       ImportRequest{Entry: syncEntryURL, Layers: []ImportLayer{{Name: syncLayerURL}}},
			wantEntry: syncEntryURL,
			wantURLs:  syncLayerURL,
		},
		{
			name: "first URL layer becomes entry without an explicit entry",
			req: ImportRequest{
				Layers: []ImportLayer{{Name: syncEntryURL}, {Name: syncLayerURL}},
			},
			wantEntry: syncEntryURL,
			wantURLs:  syncLayerURL,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			source := deriveImportSource(tc.req)
			if !source.Refreshable {
				t.Fatalf("source = %+v, want refreshable", source)
			}
			if source.Entry != tc.wantEntry {
				t.Fatalf("entry = %q, want %q", source.Entry, tc.wantEntry)
			}
			if got := joinRefs(source.URLs); got != tc.wantURLs {
				t.Fatalf("urls = %q, want %q", got, tc.wantURLs)
			}
			if len(source.Layers) != 0 || source.Reason != "" {
				t.Fatalf("refreshable source carried snapshot fields: %+v", source)
			}
		})
	}
}

// TestDeriveImportSourceSnapshots pins the non-refreshable reasons: uploads,
// zip, local paths, inline content and non-URL layer references mark the import
// as a snapshot and store only display-safe references.
func TestDeriveImportSourceSnapshots(t *testing.T) {
	cases := []struct {
		name        string
		req         ImportRequest
		wantEntry   string
		wantURLs    string
		wantLayers  string
		wantReasons []string
	}{
		{
			name: "uploaded files",
			req: ImportRequest{
				Entry: "main.ini",
				Files: map[string][]byte{"main.ini": []byte("[custom]\n")},
			},
			wantEntry:   "main.ini",
			wantReasons: []string{"uploaded files (1)"},
		},
		{
			name:        "zip upload",
			req:         ImportRequest{Entry: "main.ini", Zip: []byte("PK\x03\x04")},
			wantEntry:   "main.ini",
			wantReasons: []string{"zip upload"},
		},
		{
			name:        "local import root",
			req:         ImportRequest{Entry: "main.ini", ImportRoot: "/srv/imports"},
			wantEntry:   "main.ini",
			wantReasons: []string{"local import_root"},
		},
		{
			name:        "inline entry layer",
			req:         ImportRequest{Layers: []ImportLayer{{Name: "base", Content: []byte("[custom]\n")}}},
			wantEntry:   "base",
			wantReasons: []string{"inline content"},
		},
		{
			name: "inline layer with URL entry",
			req: ImportRequest{
				Entry:  syncEntryURL,
				Layers: []ImportLayer{{Name: "override.ini", Content: []byte("[custom]\n")}},
			},
			wantEntry:   syncEntryURL,
			wantLayers:  "override.ini",
			wantReasons: []string{"inline layer content"},
		},
		{
			name:        "local entry path",
			req:         ImportRequest{Entry: "/srv/secrets/main.ini"},
			wantEntry:   "main.ini",
			wantReasons: []string{"entry is not an HTTP(S) URL"},
		},
		{
			name: "non-URL layer reference",
			req: ImportRequest{
				Entry:  syncEntryURL,
				Layers: []ImportLayer{{Name: "fragments/base.ini"}},
			},
			wantEntry:   syncEntryURL,
			wantLayers:  "base.ini",
			wantReasons: []string{"non-URL layer reference"},
		},
		{
			name: "URL entry with uploaded file",
			req: ImportRequest{
				Entry: syncEntryURL,
				Files: map[string][]byte{"fragments/base.ini": []byte("[custom]\n")},
			},
			wantEntry:   syncEntryURL,
			wantReasons: []string{"uploaded files (1)"},
		},
		{
			name: "URL layer and local layer",
			req: ImportRequest{
				Entry:  syncEntryURL,
				URLs:   []string{syncLayerURL},
				Layers: []ImportLayer{{Name: "local.ini"}},
			},
			wantEntry:   syncEntryURL,
			wantURLs:    syncLayerURL,
			wantLayers:  "local.ini",
			wantReasons: []string{"non-URL layer reference"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			source := deriveImportSource(tc.req)
			if source.Refreshable {
				t.Fatalf("source = %+v, want a snapshot", source)
			}
			if source.Entry != tc.wantEntry {
				t.Fatalf("entry = %q, want %q", source.Entry, tc.wantEntry)
			}
			if got := joinRefs(source.URLs); got != tc.wantURLs {
				t.Fatalf("urls = %q, want %q", got, tc.wantURLs)
			}
			if got := joinRefs(source.Layers); got != tc.wantLayers {
				t.Fatalf("layers = %q, want %q", got, tc.wantLayers)
			}
			for _, fragment := range tc.wantReasons {
				if !strings.Contains(source.Reason, fragment) {
					t.Fatalf("reason = %q, want it to contain %q", source.Reason, fragment)
				}
			}
			if !strings.Contains(source.Reason, "only a URL entry with URL layers can be refreshed") {
				t.Fatalf("reason = %q, want the refreshable constraint", source.Reason)
			}
			if strings.Contains(source.Reason, "http://") || strings.Contains(source.Reason, "https://") {
				t.Fatalf("reason leaks a URL: %q", source.Reason)
			}
		})
	}
}

// TestImportSourceLegacyInference pins compatibility with rows whose
// import_meta only carries tree/report: a URL entry (plus URL layer children)
// becomes a refreshable source, any non-URL layer or file entry does not.
func TestImportSourceLegacyInference(t *testing.T) {
	treeMeta := func(tree domain.ImportTree) string {
		data, err := json.Marshal(map[string]any{"tree": tree, "report": domain.ImportReport{}})
		if err != nil {
			t.Fatalf("marshal meta: %v", err)
		}
		return string(data)
	}
	layerNode := func(ref string) domain.ImportNode {
		return domain.ImportNode{Ref: ref, Kind: "layer", Source: "url"}
	}
	cases := []struct {
		name             string
		importMeta       string
		wantImported     bool
		wantRefreshable  bool
		wantEntry        string
		wantURLs         string
		wantLayers       string
		wantSummaryEntry string
		wantSummaryURLs  string
		wantReason       string
		forbiddenInJSON  []string
	}{
		{
			name:         "native routing has no import source",
			importMeta:   "",
			wantImported: false,
		},
		{
			name:             "legacy URL entry only",
			importMeta:       treeMeta(domain.ImportTree{Ref: syncEntryURL, Kind: "entry", Source: "url"}),
			wantImported:     true,
			wantRefreshable:  true,
			wantEntry:        syncEntryURL,
			wantSummaryEntry: syncEntryURL,
		},
		{
			name: "legacy URL entry with URL layers and relative imports",
			importMeta: treeMeta(domain.ImportTree{
				Ref: syncEntryURL, Kind: "entry", Source: "url",
				Children: []domain.ImportNode{
					layerNode(syncLayerURL),
					{Ref: "https://raw.githubusercontent.com/o/r/main/fragments/base.ini", Kind: "document", Source: "url"},
				},
			}),
			wantImported:     true,
			wantRefreshable:  true,
			wantEntry:        syncEntryURL,
			wantURLs:         syncLayerURL,
			wantSummaryEntry: syncEntryURL,
			wantSummaryURLs:  syncLayerURL,
		},
		{
			name: "legacy URL entry with a file layer is a snapshot",
			importMeta: treeMeta(domain.ImportTree{
				Ref: syncEntryURL, Kind: "entry", Source: "url",
				Children: []domain.ImportNode{{Ref: "override.ini", Kind: "layer", Source: "file"}},
			}),
			wantImported:     true,
			wantRefreshable:  false,
			wantEntry:        syncEntryURL,
			wantLayers:       "override.ini",
			wantSummaryEntry: syncEntryURL,
			wantReason:       "non-URL layer",
		},
		{
			name:             "legacy file entry is not refreshable",
			importMeta:       treeMeta(domain.ImportTree{Ref: "main.ini", Kind: "entry", Source: "file"}),
			wantImported:     true,
			wantRefreshable:  false,
			wantEntry:        "main.ini",
			wantSummaryEntry: "main.ini",
			wantReason:       "entry is not a URL",
		},
		{
			name:             "legacy redacted URL credentials are not refreshable",
			importMeta:       treeMeta(domain.ImportTree{Ref: "https://user:xxxxx@raw.example.test/o/r/main.ini", Kind: "entry", Source: "url"}),
			wantImported:     true,
			wantRefreshable:  false,
			wantEntry:        "https://raw.example.test/o/r/main.ini",
			wantSummaryEntry: "https://raw.example.test/o/r/main.ini",
			wantReason:       "credentials were redacted",
			forbiddenInJSON:  []string{"xxxxx", "user"},
		},
		{
			name:             "legacy URL with query token is refreshable but never displayed",
			importMeta:       treeMeta(domain.ImportTree{Ref: "https://raw.githubusercontent.com/o/r/main/main.ini?token=legacy-secret", Kind: "entry", Source: "url"}),
			wantImported:     true,
			wantRefreshable:  true,
			wantEntry:        syncEntryURL + "?token=legacy-secret",
			wantSummaryEntry: syncEntryURL + "?<redacted>",
			forbiddenInJSON:  []string{"legacy-secret", "token="},
		},
		{
			name:            "legacy empty metadata object has no source",
			importMeta:      "{}",
			wantImported:    true,
			wantRefreshable: false,
			wantReason:      "no saved import source",
		},
		{
			name:            "unreadable metadata is reported as not refreshable",
			importMeta:      "{not-json",
			wantImported:    true,
			wantRefreshable: false,
			wantReason:      "unreadable",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			record := domain.RoutingRecord{ID: "rt", Name: "rt", ModelYAML: testRoutingYAML, ImportMeta: tc.importMeta}
			source, imported := importSourceForRecord(record)
			if imported != tc.wantImported {
				t.Fatalf("imported = %v, want %v", imported, tc.wantImported)
			}
			if source.Refreshable != tc.wantRefreshable {
				t.Fatalf("refreshable = %v, want %v (source=%+v)", source.Refreshable, tc.wantRefreshable, source)
			}
			if tc.wantEntry != "" && source.Entry != tc.wantEntry {
				t.Fatalf("entry = %q, want %q", source.Entry, tc.wantEntry)
			}
			if got := joinRefs(source.URLs); got != tc.wantURLs {
				t.Fatalf("urls = %q, want %q", got, tc.wantURLs)
			}
			if got := joinRefs(source.Layers); got != tc.wantLayers {
				t.Fatalf("layers = %q, want %q", got, tc.wantLayers)
			}
			if tc.wantReason != "" && !strings.Contains(source.Reason, tc.wantReason) {
				t.Fatalf("reason = %q, want it to contain %q", source.Reason, tc.wantReason)
			}
			if !tc.wantImported {
				if summary := routingImportSourceForRecord(record); summary != nil {
					t.Fatalf("native routing summary = %+v, want nil", summary)
				}
				return
			}
			summary := routingImportSourceForRecord(record)
			if summary == nil {
				t.Fatalf("imported routing returned no import source summary")
			}
			if summary.Entry != tc.wantSummaryEntry {
				t.Fatalf("summary entry = %q, want %q", summary.Entry, tc.wantSummaryEntry)
			}
			if got := joinRefs(summary.URLs); got != tc.wantSummaryURLs {
				t.Fatalf("summary urls = %q, want %q", got, tc.wantSummaryURLs)
			}
			encoded, err := json.Marshal(summary)
			if err != nil {
				t.Fatalf("marshal summary: %v", err)
			}
			for _, forbidden := range tc.forbiddenInJSON {
				if strings.Contains(string(encoded), forbidden) {
					t.Fatalf("summary leaks %q: %s", forbidden, encoded)
				}
			}
		})
	}
}

// TestImportSourceStoredCredentialsAreRedacted pins safe display for a newly
// stored source that carries credentials, query tokens and fragments: the raw
// references stay in the fetchable descriptor, while the detail summary shows
// scheme://host/path with the query replaced by the redacted marker.
func TestImportSourceStoredCredentialsAreRedacted(t *testing.T) {
	entry := "https://user:supersecret@raw.example.test/o/r/main.ini?token=entry-secret#entry-fragment"
	layer := "https://layeruser:layersecret@gist.example.test/layers/override.ini?token=layer-secret#layer-fragment"
	meta := storedImportMeta{Source: &importSourceMeta{
		Refreshable: true,
		Entry:       entry,
		URLs:        []string{layer},
		Layers:      []string{},
	}}
	data, err := json.Marshal(meta)
	if err != nil {
		t.Fatalf("marshal meta: %v", err)
	}
	record := domain.RoutingRecord{ID: "rt", Name: "rt", ModelYAML: testRoutingYAML, ImportMeta: string(data)}
	source, imported := importSourceForRecord(record)
	if !imported || !source.Refreshable || source.Entry != entry || joinRefs(source.URLs) != layer {
		t.Fatalf("stored source was not preserved for refresh: imported=%v source=%+v", imported, source)
	}
	summary := routingImportSourceForRecord(record)
	encoded, err := json.Marshal(summary)
	if err != nil {
		t.Fatalf("marshal summary: %v", err)
	}
	for _, forbidden := range []string{
		"supersecret", "layersecret", "entry-secret", "layer-secret",
		"entry-fragment", "layer-fragment", "user:", "layeruser", "?token=",
	} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatalf("summary leaks %q: %s", forbidden, encoded)
		}
	}
	wantEntry := "https://raw.example.test/o/r/main.ini?<redacted>"
	wantLayer := "https://gist.example.test/layers/override.ini?<redacted>"
	if summary.Entry != wantEntry || joinRefs(summary.URLs) != wantLayer {
		t.Fatalf("summary = %+v, want %q with %q", summary, wantEntry, wantLayer)
	}
}

// TestImportDefaultNameDropsURLSecrets pins the default routing name of a URL
// import: only the path base is used, never the query token, fragment or
// userinfo text.
func TestImportDefaultNameDropsURLSecrets(t *testing.T) {
	cases := []struct {
		entry string
		want  string
	}{
		{entry: syncEntryURL, want: "main"},
		{entry: syncEntryURL + "?token=legacy-secret#frag", want: "main"},
		{entry: "https://user:supersecret@raw.example.test?token=secret", want: "raw.example.test"},
		{entry: "https://raw.example.test/o/r/override", want: "override"},
		{entry: "main.ini", want: "main"},
		{entry: "/srv/imports/sub/main.ini", want: "main"},
	}
	for _, tc := range cases {
		if got := importDefaultName(tc.entry); got != tc.want {
			t.Fatalf("importDefaultName(%q) = %q, want %q", tc.entry, got, tc.want)
		}
	}
}

// TestImportPreviewTokenURLDefaultNameIsRedacted pins that committing a URL
// import without an explicit name never leaks credentials or query tokens
// through the default routing name or the source summary.
func TestImportPreviewTokenURLDefaultNameIsRedacted(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	const (
		user  = "name-user"
		pass  = "name-pass-secret"
		token = "name-token-secret"
		frag  = "name-fragment-secret"
	)
	secretEntry := "https://" + user + ":" + pass + "@raw.example.test/o/r/main.ini?token=" + token + "#" + frag
	env.service.Importer = &fakeImporter{result: ImportResult{
		Routing: newImportTestRouting(t),
		Tree:    domain.ImportTree{Ref: secretEntry, Kind: "entry", Source: "url"},
		Report:  domain.ImportReport{Groups: 1, Rules: 1},
	}}
	preview, err := env.service.PreviewImport(ctx, ImportRequest{Entry: secretEntry})
	if err != nil {
		t.Fatalf("PreviewImport: %v", err)
	}
	if preview.ImportID == nil {
		t.Fatalf("preview failed: %+v", preview.Diagnostics)
	}
	created, err := env.service.CreateRouting(ctx, RoutingCreateInput{ImportID: *preview.ImportID})
	if err != nil {
		t.Fatalf("CreateRouting: %v", err)
	}
	if created.Name != "main" {
		t.Fatalf("default name = %q, want main", created.Name)
	}
	detail, err := env.service.Routing(ctx, created.ID)
	if err != nil {
		t.Fatalf("Routing: %v", err)
	}
	if detail.ImportSource == nil || detail.ImportSource.Entry != "https://raw.example.test/o/r/main.ini?<redacted>" {
		t.Fatalf("detail import_source = %+v", detail.ImportSource)
	}
	encoded, err := json.Marshal(detail)
	if err != nil {
		t.Fatalf("marshal detail: %v", err)
	}
	for _, secret := range []string{user, pass, token, frag, "?token="} {
		if strings.Contains(string(encoded), secret) {
			t.Fatalf("detail leaks %q: %s", secret, encoded)
		}
	}
}

// TestImportSourceStoredDescriptorValidation pins that a corrupted stored
// descriptor degrades to a diagnosable snapshot instead of offering a refresh
// that could not be re-fetched.
func TestImportSourceStoredDescriptorValidation(t *testing.T) {
	cases := []struct {
		name       string
		source     importSourceMeta
		wantReason string
	}{
		{
			name:       "non-URL entry",
			source:     importSourceMeta{Refreshable: true, Entry: "main.ini", URLs: []string{}, Layers: []string{}},
			wantReason: "no refreshable URL entry",
		},
		{
			name:       "non-URL layer",
			source:     importSourceMeta{Refreshable: true, Entry: syncEntryURL, URLs: []string{"base.ini"}, Layers: []string{}},
			wantReason: "non-URL layer",
		},
		{
			name:       "non-URL layers carry a snapshot",
			source:     importSourceMeta{Refreshable: true, Entry: syncEntryURL, URLs: []string{}, Layers: []string{"base.ini"}},
			wantReason: "non-URL layers",
		},
		{
			name:       "snapshot without a reason gets a default",
			source:     importSourceMeta{Refreshable: false, Entry: "main.ini", URLs: []string{}, Layers: []string{"base.ini"}},
			wantReason: "not refreshable",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			meta, err := json.Marshal(storedImportMeta{Source: &tc.source})
			if err != nil {
				t.Fatalf("marshal meta: %v", err)
			}
			record := domain.RoutingRecord{ID: "rt", Name: "rt", ModelYAML: testRoutingYAML, ImportMeta: string(meta)}
			source, imported := importSourceForRecord(record)
			if !imported {
				t.Fatalf("stored source reported as native")
			}
			if source.Refreshable {
				t.Fatalf("source = %+v, want a snapshot", source)
			}
			if !strings.Contains(source.Reason, tc.wantReason) {
				t.Fatalf("reason = %q, want it to contain %q", source.Reason, tc.wantReason)
			}
			if summary := routingImportSourceForRecord(record); summary == nil || summary.Refreshable || summary.Reason != source.Reason {
				t.Fatalf("summary = %+v, want a non-refreshable summary with the same reason", summary)
			}
			if routingRefreshable(record) {
				t.Fatalf("routingRefreshable = true for invalid source %+v", tc.source)
			}
		})
	}
}

// TestImportPreviewStoresSourceAndCommitExposesSummary pins the persistence
// path: the preview request source lands in import_meta.source when the import
// is committed, the detail exposes a safe summary and the list exposes
// refreshable.
func TestImportPreviewStoresSourceAndCommitExposesSummary(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	env.service.Importer = &fakeImporter{result: ImportResult{
		Routing: newImportTestRouting(t),
		Tree: domain.ImportTree{
			Ref: syncEntryURL, Kind: "entry", Source: "url",
			Children: []domain.ImportNode{{Ref: syncLayerURL, Kind: "layer", Source: "url"}},
		},
		Report: domain.ImportReport{Groups: 1, Rulesets: 0, Rules: 1},
	}}
	preview, err := env.service.PreviewImport(ctx, ImportRequest{URLs: []string{syncEntryURL, syncLayerURL}})
	if err != nil {
		t.Fatalf("PreviewImport: %v", err)
	}
	if preview.ImportID == nil {
		t.Fatalf("preview failed: %+v", preview.Diagnostics)
	}
	created, err := env.service.CreateRouting(ctx, RoutingCreateInput{ImportID: *preview.ImportID, Name: "同步路由"})
	if err != nil {
		t.Fatalf("CreateRouting: %v", err)
	}
	record, err := env.store.GetRouting(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetRouting: %v", err)
	}
	var meta storedImportMeta
	if err := json.Unmarshal([]byte(record.ImportMeta), &meta); err != nil {
		t.Fatalf("decode import_meta: %v (%s)", err, record.ImportMeta)
	}
	if meta.Source == nil {
		t.Fatalf("import_meta did not store a source: %s", record.ImportMeta)
	}
	if !meta.Source.Refreshable || meta.Source.Entry != syncEntryURL || joinRefs(meta.Source.URLs) != syncLayerURL {
		t.Fatalf("stored source = %+v", meta.Source)
	}
	if meta.Tree.Ref != syncEntryURL || meta.Report.Groups != 1 {
		t.Fatalf("import_meta lost tree/report: %+v", meta)
	}

	detail, err := env.service.Routing(ctx, created.ID)
	if err != nil {
		t.Fatalf("Routing: %v", err)
	}
	if !detail.Refreshable {
		t.Fatalf("detail refreshable = false, want true")
	}
	if detail.ImportSource == nil || !detail.ImportSource.Refreshable ||
		detail.ImportSource.Entry != syncEntryURL ||
		joinRefs(detail.ImportSource.URLs) != syncLayerURL ||
		detail.ImportSource.Reason != "" {
		t.Fatalf("detail import_source = %+v", detail.ImportSource)
	}
	summaries, err := env.service.Routings(ctx)
	if err != nil {
		t.Fatalf("Routings: %v", err)
	}
	if len(summaries) != 1 || !summaries[0].Refreshable {
		t.Fatalf("summaries = %+v, want refreshable=true", summaries)
	}
}

// TestImportPreviewSnapshotCommitIsNotRefreshable pins that an upload snapshot
// persists a source with a reason and is advertised as non-refreshable.
func TestImportPreviewSnapshotCommitIsNotRefreshable(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	env.service.Importer = &fakeImporter{result: ImportResult{
		Routing: newImportTestRouting(t),
		Tree:    domain.ImportTree{Ref: "main.ini", Kind: "entry", Source: "file"},
		Report:  domain.ImportReport{Groups: 1, Rules: 1},
	}}
	preview, err := env.service.PreviewImport(ctx, ImportRequest{
		Entry: "main.ini",
		Files: map[string][]byte{"main.ini": []byte("[custom]\n")},
	})
	if err != nil {
		t.Fatalf("PreviewImport: %v", err)
	}
	created, err := env.service.CreateRouting(ctx, RoutingCreateInput{ImportID: *preview.ImportID, Name: "快照路由"})
	if err != nil {
		t.Fatalf("CreateRouting: %v", err)
	}
	record, err := env.store.GetRouting(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetRouting: %v", err)
	}
	if strings.Contains(record.ImportMeta, "[custom]") {
		t.Fatalf("import_meta embedded the uploaded INI body: %s", record.ImportMeta)
	}
	detail, err := env.service.Routing(ctx, created.ID)
	if err != nil {
		t.Fatalf("Routing: %v", err)
	}
	if detail.Refreshable {
		t.Fatalf("snapshot routing reported refreshable=true")
	}
	if detail.ImportSource == nil || detail.ImportSource.Refreshable ||
		detail.ImportSource.Entry != "main.ini" ||
		!strings.Contains(detail.ImportSource.Reason, "uploaded files") {
		t.Fatalf("detail import_source = %+v", detail.ImportSource)
	}
	summaries, err := env.service.Routings(ctx)
	if err != nil {
		t.Fatalf("Routings: %v", err)
	}
	if len(summaries) != 1 || summaries[0].Refreshable {
		t.Fatalf("summaries = %+v, want refreshable=false", summaries)
	}
}

// seedImportedRouting stores one routing whose import metadata is the canonical
// source descriptor for the given entry and URL layers.
func seedImportedRouting(t *testing.T, env *testEnv, id, model, entry string, urls []string) {
	t.Helper()
	meta, err := json.Marshal(storedImportMeta{
		Tree:   domain.ImportTree{Ref: entry, Kind: "entry", Source: "url"},
		Report: domain.ImportReport{},
		Source: &importSourceMeta{Refreshable: true, Entry: entry, URLs: urls, Layers: []string{}},
	})
	if err != nil {
		t.Fatalf("marshal import meta: %v", err)
	}
	if err := env.store.CreateRouting(context.Background(), domain.RoutingRecord{
		ID: id, Name: id, ModelYAML: model, ImportMeta: string(meta),
	}); err != nil {
		t.Fatalf("CreateRouting: %v", err)
	}
}

// TestRefreshRoutingURLOnlyDiffAndCommit pins the refresh contract: the saved
// source is rebuilt into an import request with the current settings, the diff
// is computed against the stored model, the routing is untouched until the
// import_id is committed, and the replacement stores the new source.
func TestRefreshRoutingURLOnlyDiffAndCommit(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	seedImportedRouting(t, env, "rt", importTargetRoutingYAML, syncEntryURL, []string{syncLayerURL})
	env.seedSettings(t, func(settings *domain.Settings) {
		settings.AllowPrivateSources = true
		settings.GitHubMirrorPrefix = "https://ghproxy.example/"
		settings.GitHubMirrorTargets = []string{"raw.githubusercontent.com", "gist.githubusercontent.com"}
	})
	importer := &fakeImporter{result: ImportResult{
		Routing: mustParseRoutingYAML(t, importSourceRoutingYAML),
		Tree:    domain.ImportTree{Ref: syncEntryURL, Kind: "entry", Source: "url"},
		Report:  domain.ImportReport{Groups: 2, Rulesets: 2, Rules: 3},
	}}
	env.service.Importer = importer
	before, err := env.store.GetRouting(ctx, "rt")
	if err != nil {
		t.Fatalf("GetRouting: %v", err)
	}

	preview, err := env.service.RefreshRouting(ctx, "rt")
	if err != nil {
		t.Fatalf("RefreshRouting: %v", err)
	}
	if preview.ImportID == nil {
		t.Fatalf("refresh did not return an import id: %+v", preview.Diagnostics)
	}
	if preview.Diff == nil || !preview.Diff.Changed || preview.Diff.TargetRoutingID != "rt" {
		t.Fatalf("diff = %+v, want a changed diff against rt", preview.Diff)
	}
	if preview.Tree == nil || preview.Tree.Ref != syncEntryURL || preview.Routing == nil {
		t.Fatalf("preview = %+v, want tree and routing summary", preview)
	}
	if importer.calls != 1 {
		t.Fatalf("importer calls = %d, want 1", importer.calls)
	}
	if importer.last.Entry != syncEntryURL || joinRefs(importer.last.URLs) != syncLayerURL {
		t.Fatalf("refresh import request = %+v, want the saved entry and URL layers", importer.last)
	}
	if importer.last.TargetRoutingID != "rt" {
		t.Fatalf("refresh import target = %q, want rt", importer.last.TargetRoutingID)
	}
	if !importer.last.AllowPrivate {
		t.Fatalf("refresh did not use the current allow_private_sources setting: %+v", importer.last)
	}
	if importer.last.GitHubMirrorPrefix != "https://ghproxy.example/" ||
		joinRefs(importer.last.GitHubMirrorTargets) != "raw.githubusercontent.com|gist.githubusercontent.com" {
		t.Fatalf("refresh did not use the current GitHub mirror settings: %+v", importer.last)
	}

	// Refresh itself never writes the routing.
	afterRefresh, err := env.store.GetRouting(ctx, "rt")
	if err != nil {
		t.Fatalf("GetRouting after refresh: %v", err)
	}
	if afterRefresh.ModelYAML != before.ModelYAML || afterRefresh.ImportMeta != before.ImportMeta ||
		!afterRefresh.UpdatedAt.Equal(before.UpdatedAt) {
		t.Fatalf("refresh modified the routing before confirmation")
	}

	replaced, err := env.service.CreateRouting(ctx, RoutingCreateInput{ImportID: *preview.ImportID, RoutingID: "rt"})
	if err != nil {
		t.Fatalf("commit refresh: %v", err)
	}
	if replaced.ID != "rt" || replaced.Model != preview.Routing.Model {
		t.Fatalf("replacement = %+v, want the refreshed model", replaced)
	}
	afterCommit, err := env.store.GetRouting(ctx, "rt")
	if err != nil {
		t.Fatalf("GetRouting after commit: %v", err)
	}
	var meta storedImportMeta
	if err := json.Unmarshal([]byte(afterCommit.ImportMeta), &meta); err != nil {
		t.Fatalf("decode replacement import_meta: %v", err)
	}
	if meta.Source == nil || !meta.Source.Refreshable || meta.Source.Entry != syncEntryURL {
		t.Fatalf("replacement did not store the refresh source: %+v", meta.Source)
	}
}

// TestRefreshRoutingUnchanged pins that an identical upstream model yields
// diff.changed=false while still returning a committable import preview.
func TestRefreshRoutingUnchanged(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	target := mustParseRoutingYAML(t, importTargetRoutingYAML)
	seedImportedRouting(t, env, "rt", importTargetRoutingYAML, syncEntryURL, nil)
	env.service.Importer = &fakeImporter{result: ImportResult{
		Routing: target,
		Tree:    domain.ImportTree{Ref: syncEntryURL, Kind: "entry", Source: "url"},
		Report:  domain.ImportReport{Groups: 2, Rulesets: 2, Rules: 3},
	}}
	preview, err := env.service.RefreshRouting(ctx, "rt")
	if err != nil {
		t.Fatalf("RefreshRouting: %v", err)
	}
	if preview.ImportID == nil {
		t.Fatalf("refresh failed: %+v", preview.Diagnostics)
	}
	if preview.Diff == nil || preview.Diff.Changed {
		t.Fatalf("diff = %+v, want changed=false", preview.Diff)
	}
}

// TestRefreshRoutingRejectsNonRefreshable pins the explicit
// ROUTING_NOT_REFRESHABLE failure for native routings and snapshot imports,
// without touching the stored routing.
func TestRefreshRoutingRejectsNonRefreshable(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	if err := env.store.CreateRouting(ctx, domain.RoutingRecord{ID: "native", Name: "native", ModelYAML: testRoutingYAML}); err != nil {
		t.Fatalf("CreateRouting: %v", err)
	}
	snapshotMeta, err := json.Marshal(storedImportMeta{
		Tree: domain.ImportTree{Ref: "main.ini", Kind: "entry", Source: "file"},
		Source: &importSourceMeta{
			Refreshable: false,
			Entry:       "main.ini",
			URLs:        []string{},
			Layers:      []string{"base.ini"},
			Reason:      "import includes uploaded files (2); " + nonRefreshableHint,
		},
	})
	if err != nil {
		t.Fatalf("marshal snapshot meta: %v", err)
	}
	if err := env.store.CreateRouting(ctx, domain.RoutingRecord{
		ID: "snapshot", Name: "snapshot", ModelYAML: testRoutingYAML, ImportMeta: string(snapshotMeta),
	}); err != nil {
		t.Fatalf("CreateRouting snapshot: %v", err)
	}

	env.service.Importer = &fakeImporter{result: ImportResult{Routing: newImportTestRouting(t)}}
	cases := []struct {
		id         string
		wantReason string
	}{
		{id: "native", wantReason: "not imported from an INI source"},
		{id: "snapshot", wantReason: "uploaded files"},
	}
	for _, tc := range cases {
		before, err := env.store.GetRouting(ctx, tc.id)
		if err != nil {
			t.Fatalf("GetRouting(%s): %v", tc.id, err)
		}
		_, err = env.service.RefreshRouting(ctx, tc.id)
		failure := assertKind(t, err, KindConflict)
		if failure.Code != "ROUTING_NOT_REFRESHABLE" {
			t.Fatalf("%s failure = %+v, want ROUTING_NOT_REFRESHABLE", tc.id, failure)
		}
		if !strings.Contains(failure.Message, tc.wantReason) {
			t.Fatalf("%s message = %q, want it to contain %q", tc.id, failure.Message, tc.wantReason)
		}
		if env.service.Importer.(*fakeImporter).calls != 0 {
			t.Fatalf("%s non-refreshable call invoked the importer", tc.id)
		}
		after, err := env.store.GetRouting(ctx, tc.id)
		if err != nil {
			t.Fatalf("GetRouting after failure(%s): %v", tc.id, err)
		}
		if after.ModelYAML != before.ModelYAML || after.ImportMeta != before.ImportMeta ||
			!after.UpdatedAt.Equal(before.UpdatedAt) {
			t.Fatalf("%s failed refresh modified the routing", tc.id)
		}
	}
}

// TestRefreshRoutingFailuresReturnDiagnosticsWithoutWrites pins the failure
// semantics: upstream/parse diagnostics travel in a 200-style preview with no
// import id and the stored routing stays byte-for-byte unchanged.
func TestRefreshRoutingFailuresReturnDiagnosticsWithoutWrites(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	env.seedSettings(t, func(settings *domain.Settings) { settings.AllowPrivateSources = true })
	seedImportedRouting(t, env, "rt", importTargetRoutingYAML, syncEntryURL, nil)
	before, err := env.store.GetRouting(ctx, "rt")
	if err != nil {
		t.Fatalf("GetRouting: %v", err)
	}
	env.service.Importer = &fakeImporter{err: errorFromDiagnostics(domain.Diagnostics{{
		Severity: domain.SeverityError,
		Code:     "INI009",
		Scope:    domain.ScopeRouting,
		Message:  "fetch http://127.0.0.1:9/main.ini: upstream unavailable",
	}})}

	preview, err := env.service.RefreshRouting(ctx, "rt")
	if err != nil {
		t.Fatalf("RefreshRouting returned an error for a conversion failure: %v", err)
	}
	if preview.ImportID != nil {
		t.Fatalf("failed refresh fabricated an import id: %q", *preview.ImportID)
	}
	if len(preview.Diagnostics) != 1 || preview.Diagnostics[0].Code != "INI009" {
		t.Fatalf("diagnostics = %+v, want INI009", preview.Diagnostics)
	}
	if preview.Routing != nil || preview.Tree != nil || preview.Report != nil || preview.Diff != nil {
		t.Fatalf("failed refresh fabricated a preview: %+v", preview)
	}
	if len(env.service.imports.entries) != 0 {
		t.Fatalf("failed refresh left a pending import behind")
	}
	after, err := env.store.GetRouting(ctx, "rt")
	if err != nil {
		t.Fatalf("GetRouting after failure: %v", err)
	}
	if after.ModelYAML != before.ModelYAML || after.ImportMeta != before.ImportMeta ||
		!after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Fatalf("failed refresh modified the routing")
	}
}

// TestRefreshRoutingLegacyTreeInference pins the compatibility path end to end:
// a row carrying only a URL tree is refreshable, the refreshed import commits a
// new source descriptor, and a non-URL legacy tree is rejected.
func TestRefreshRoutingLegacyTreeInference(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	legacyMeta, err := json.Marshal(map[string]any{
		"tree": domain.ImportTree{
			Ref: syncEntryURL, Kind: "entry", Source: "url",
			Children: []domain.ImportNode{{Ref: syncLayerURL, Kind: "layer", Source: "url"}},
		},
		"report": domain.ImportReport{},
	})
	if err != nil {
		t.Fatalf("marshal legacy meta: %v", err)
	}
	if err := env.store.CreateRouting(ctx, domain.RoutingRecord{
		ID: "legacy", Name: "legacy", ModelYAML: importTargetRoutingYAML, ImportMeta: string(legacyMeta),
	}); err != nil {
		t.Fatalf("CreateRouting: %v", err)
	}
	importer := &fakeImporter{result: ImportResult{
		Routing: mustParseRoutingYAML(t, importSourceRoutingYAML),
		Tree:    domain.ImportTree{Ref: syncEntryURL, Kind: "entry", Source: "url"},
		Report:  domain.ImportReport{Groups: 2, Rulesets: 2, Rules: 3},
	}}
	env.service.Importer = importer
	preview, err := env.service.RefreshRouting(ctx, "legacy")
	if err != nil {
		t.Fatalf("RefreshRouting legacy tree: %v", err)
	}
	if preview.ImportID == nil || preview.Diff == nil || !preview.Diff.Changed {
		t.Fatalf("legacy refresh preview = %+v", preview)
	}
	if importer.last.Entry != syncEntryURL || joinRefs(importer.last.URLs) != syncLayerURL {
		t.Fatalf("legacy refresh request = %+v, want entry and URL layer recovered from the tree", importer.last)
	}
	if _, err := env.service.CreateRouting(ctx, RoutingCreateInput{ImportID: *preview.ImportID, RoutingID: "legacy"}); err != nil {
		t.Fatalf("commit legacy refresh: %v", err)
	}
	record, err := env.store.GetRouting(ctx, "legacy")
	if err != nil {
		t.Fatalf("GetRouting after commit: %v", err)
	}
	var meta storedImportMeta
	if err := json.Unmarshal([]byte(record.ImportMeta), &meta); err != nil {
		t.Fatalf("decode refreshed meta: %v", err)
	}
	if meta.Source == nil || !meta.Source.Refreshable || meta.Source.Entry != syncEntryURL {
		t.Fatalf("refreshed legacy routing did not store a source: %+v", meta.Source)
	}

	// A legacy tree rooted at a local file stays a snapshot.
	fileMeta, err := json.Marshal(map[string]any{
		"tree":   domain.ImportTree{Ref: "main.ini", Kind: "entry", Source: "file"},
		"report": domain.ImportReport{},
	})
	if err != nil {
		t.Fatalf("marshal file meta: %v", err)
	}
	if err := env.store.CreateRouting(ctx, domain.RoutingRecord{
		ID: "legacy-file", Name: "legacy-file", ModelYAML: testRoutingYAML, ImportMeta: string(fileMeta),
	}); err != nil {
		t.Fatalf("CreateRouting legacy-file: %v", err)
	}
	_, err = env.service.RefreshRouting(ctx, "legacy-file")
	failure := assertKind(t, err, KindConflict)
	if failure.Code != "ROUTING_NOT_REFRESHABLE" || !strings.Contains(failure.Message, "not a URL") {
		t.Fatalf("legacy file failure = %+v", failure)
	}
}

// TestRefreshRoutingMissingTarget pins the not-found failure.
func TestRefreshRoutingMissingTarget(t *testing.T) {
	env := newTestEnv(t)
	_, err := env.service.RefreshRouting(context.Background(), "absent")
	failure := assertKind(t, err, KindNotFound)
	if failure.Code != "ROUTING_NOT_FOUND" {
		t.Fatalf("failure = %+v", failure)
	}
}
