package legacyini

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// zipWith builds an in-memory zip from name/content pairs.
func zipWith(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for name, content := range files {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatalf("create zip member %s: %v", name, err)
		}
		if _, err := entry.Write(content); err != nil {
			t.Fatalf("write zip member %s: %v", name, err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buffer.Bytes()
}

func TestResolveZipSlipMember(t *testing.T) {
	preview := importFailure(t, ImportRequest{
		Entry: "main.ini",
		Zip: zipWith(t, map[string][]byte{
			"main.ini":    []byte("[custom]\n"),
			"../evil.ini": []byte("[custom]\n"),
		}),
	})
	requireCode(t, preview.Diagnostics, CodeZipPath)
}

func TestResolveZipIllegalMember(t *testing.T) {
	for _, name := range []string{"/absolute.ini", "a/../../evil.ini", "./ok/../../evil.ini"} {
		preview := importFailure(t, ImportRequest{
			Entry: "main.ini",
			Zip:   zipWith(t, map[string][]byte{"main.ini": []byte("[custom]\n"), name: []byte("[custom]\n")}),
		})
		requireCode(t, preview.Diagnostics, CodeZipPath)
	}
}

func TestResolveZipDuplicateMember(t *testing.T) {
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for index := 0; index < 2; index++ {
		entry, err := writer.Create("main.ini")
		if err != nil {
			t.Fatalf("create zip member: %v", err)
		}
		if _, err := entry.Write([]byte("[custom]\n")); err != nil {
			t.Fatalf("write zip member: %v", err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	preview := importFailure(t, ImportRequest{Entry: "main.ini", Zip: buffer.Bytes()})
	requireCode(t, preview.Diagnostics, CodeZipPath)
}

func TestResolveZipSymlinkMember(t *testing.T) {
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	entry, err := writer.Create("main.ini")
	if err != nil {
		t.Fatalf("create zip member: %v", err)
	}
	if _, err := entry.Write([]byte("[custom]\n")); err != nil {
		t.Fatalf("write zip member: %v", err)
	}
	header := &zip.FileHeader{Name: "link.ini", Method: zip.Store}
	header.SetMode(os.ModeSymlink | 0o777)
	link, err := writer.CreateHeader(header)
	if err != nil {
		t.Fatalf("create zip symlink member: %v", err)
	}
	if _, err := link.Write([]byte("main.ini")); err != nil {
		t.Fatalf("write zip symlink member: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	preview := importFailure(t, ImportRequest{Entry: "main.ini", Zip: buffer.Bytes()})
	requireCode(t, preview.Diagnostics, CodeZipPath)
}

func TestResolveZipReferenceEscape(t *testing.T) {
	preview := importFailure(t, ImportRequest{
		Entry: "main.ini",
		Zip: zipWith(t, map[string][]byte{
			"main.ini":  []byte("[custom]\nimport=../secret.ini\n"),
			"other.ini": []byte("[custom]\n"),
		}),
	})
	requireCode(t, preview.Diagnostics, CodeEscape)
}

func TestResolveZipEntryMember(t *testing.T) {
	preview := importPreview(t, ImportRequest{
		Entry: "bundle/main.ini",
		Zip: zipWith(t, map[string][]byte{
			"bundle/main.ini": []byte("[custom]\n" +
				"custom_proxy_group=A`select`.*\n" +
				"custom_proxy_group=B`url-test`.*`https://cp.example.test/204`300\n" +
				"ruleset=B,[]FINAL\n"),
		}),
	})
	if got := groupNames(preview.Routing); strings.Join(got, "|") != "A|B" {
		t.Fatalf("groups = %v", got)
	}
}

func TestResolveLocalPathEscape(t *testing.T) {
	root := t.TempDir()
	writeImportFile(t, root, "main.ini", []byte("[custom]\nimport=../outside.ini\n"))
	writeImportFile(t, filepath.Dir(root), "outside.ini", []byte("[custom]\n"))
	preview := importFailure(t, ImportRequest{Entry: "main.ini", ImportRoot: root})
	requireCode(t, preview.Diagnostics, CodeEscape)
}

func TestResolveAbsolutePathRejected(t *testing.T) {
	root := t.TempDir()
	writeImportFile(t, root, "main.ini", []byte("[custom]\nimport=/etc/passwd\n"))
	preview := importFailure(t, ImportRequest{Entry: "main.ini", ImportRoot: root})
	requireCode(t, preview.Diagnostics, CodeEscape)
}

func TestResolveSymlinkEscape(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "root")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatalf("create root: %v", err)
	}
	secret := filepath.Join(parent, "secret.ini")
	if err := os.WriteFile(secret, []byte("[custom]\n"), 0o600); err != nil {
		t.Fatalf("write secret: %v", err)
	}
	if err := os.Symlink(secret, filepath.Join(root, "link.ini")); err != nil {
		t.Skipf("symlinks are not available: %v", err)
	}
	writeImportFile(t, root, "main.ini", []byte("[custom]\nimport=./link.ini\n"))
	preview := importFailure(t, ImportRequest{Entry: "main.ini", ImportRoot: root})
	diag := requireCode(t, preview.Diagnostics, CodeEscape)
	if !strings.Contains(diag.Message, "symlink") {
		t.Fatalf("diagnostic = %q", diag.Message)
	}
}

func TestResolveLocalReferenceRequiresImportRoot(t *testing.T) {
	preview := importFailure(t, ImportRequest{Entry: "main.ini"})
	requireCode(t, preview.Diagnostics, CodeEscape)
}

func TestResolveCycleWholeFile(t *testing.T) {
	root := t.TempDir()
	writeImportFile(t, root, "a.ini", []byte("[custom]\nimport=./b.ini\n"))
	writeImportFile(t, root, "b.ini", []byte("[custom]\nimport=./a.ini\n"))
	preview := importFailure(t, ImportRequest{Entry: "a.ini", ImportRoot: root})
	requireCode(t, preview.Diagnostics, CodeCycle)
}

func TestResolveCycleFragment(t *testing.T) {
	root := t.TempDir()
	writeImportFile(t, root, "main.ini", []byte("[custom]\ncustom_proxy_group=!!import:a.txt\n"))
	writeImportFile(t, root, "a.txt", []byte("!!import:b.txt\n"))
	writeImportFile(t, root, "b.txt", []byte("!!import:a.txt\n"))
	preview := importFailure(t, ImportRequest{Entry: "main.ini", ImportRoot: root})
	requireCode(t, preview.Diagnostics, CodeCycle)
}

func TestResolveDepthLimit(t *testing.T) {
	root := t.TempDir()
	writeImportFile(t, root, "main.ini", []byte("[custom]\nimport=./f1.ini\n"))
	for index := 1; index <= MaxImportDepth+1; index++ {
		content := "[custom]\n"
		if index < MaxImportDepth+1 {
			content += "import=./f" + string(rune('0'+index+1)) + ".ini\n"
		}
		writeImportFile(t, root, "f"+string(rune('0'+index))+".ini", []byte(content))
	}
	preview := importFailure(t, ImportRequest{Entry: "main.ini", ImportRoot: root})
	requireCode(t, preview.Diagnostics, CodeLimit)
}

func TestResolveSingleFileSizeLimit(t *testing.T) {
	root := t.TempDir()
	writeImportFile(t, root, "main.ini", []byte("[custom]\nimport=./big.ini\n"))
	writeImportFile(t, root, "big.ini", bytes.Repeat([]byte("; padding\n"), MaxImportFileBytes/10+1))
	preview := importFailure(t, ImportRequest{Entry: "main.ini", ImportRoot: root})
	requireCode(t, preview.Diagnostics, CodeLimit)
}

func TestResolveItemLimitFragment(t *testing.T) {
	dir := t.TempDir()
	var fragment strings.Builder
	for index := 0; index < MaxImportItems+1; index++ {
		fragment.WriteString("Direct`select`[]DIRECT\n")
	}
	writeImportFile(t, dir, "main.ini", []byte("[custom]\ncustom_proxy_group=!!import:items.txt\n"))
	writeImportFile(t, dir, "items.txt", []byte(fragment.String()))
	preview := importFailure(t, ImportRequest{Entry: "main.ini", ImportRoot: dir})
	requireCode(t, preview.Diagnostics, CodeLimit)
}

func TestResolveZipEntryLimit(t *testing.T) {
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for index := 0; index < MaxZipEntries+1; index++ {
		entry, err := writer.Create("file" + strings.Repeat("x", 8) + string(rune('a'+index%26)) + ".ini")
		if err != nil {
			t.Fatalf("create zip member: %v", err)
		}
		if _, err := entry.Write([]byte("[custom]\n")); err != nil {
			t.Fatalf("write zip member: %v", err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	preview := importFailure(t, ImportRequest{Entry: "main.ini", Zip: buffer.Bytes()})
	requireCode(t, preview.Diagnostics, CodeLimit)
}

func TestResolveTotalSizeLimit(t *testing.T) {
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	header, err := writer.Create("main.ini")
	if err != nil {
		t.Fatalf("create zip member: %v", err)
	}
	if _, err := header.Write([]byte("[custom]\n")); err != nil {
		t.Fatalf("write zip member: %v", err)
	}
	member := bytes.Repeat([]byte("; padding\n"), MaxImportFileBytes/10+1)[:MaxImportFileBytes]
	for index := 0; index < 5; index++ {
		entry, err := writer.Create("big" + string(rune('0'+index)) + ".ini")
		if err != nil {
			t.Fatalf("create zip member: %v", err)
		}
		if _, err := entry.Write(member); err != nil {
			t.Fatalf("write zip member: %v", err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	preview := importFailure(t, ImportRequest{Entry: "main.ini", Zip: buffer.Bytes()})
	requireCode(t, preview.Diagnostics, CodeLimit)
}

func TestResolveBareImportDirective(t *testing.T) {
	dir := t.TempDir()
	writeImportFile(t, dir, "main.ini", []byte("[custom]\n"+
		"custom_proxy_group=A`select`.*\n"+
		"!!import:./extra.ini\n"+
		"ruleset=A,[]FINAL\n"))
	writeImportFile(t, dir, "extra.ini", []byte("[custom]\n"+
		"custom_proxy_group=B`select`[]DIRECT\n"+
		"rename=extra@e\n"))
	preview := importPreview(t, ImportRequest{Entry: "main.ini", ImportRoot: dir})
	if got := groupNames(preview.Routing); strings.Join(got, "|") != "A|B" {
		t.Fatalf("groups = %v", got)
	}
	if len(preview.Routing.NodeOps.Rename) != 1 {
		t.Fatalf("rename = %+v", preview.Routing.NodeOps.Rename)
	}
}

func TestResolveMissingReferences(t *testing.T) {
	dir := t.TempDir()
	writeImportFile(t, dir, "main.ini", []byte("[custom]\nimport=./missing.ini\n"))
	preview := importFailure(t, ImportRequest{Entry: "main.ini", ImportRoot: dir})
	requireCode(t, preview.Diagnostics, CodeMissingRef)

	preview = importFailure(t, ImportRequest{Entry: "missing.ini", ImportRoot: dir})
	requireCode(t, preview.Diagnostics, CodeMissingRef)

	preview = importFailure(t, ImportRequest{Entry: "main.ini", Files: map[string][]byte{
		"main.ini": []byte("[custom]\ncustom_proxy_group=!!import:missing.txt\n"),
	}})
	requireCode(t, preview.Diagnostics, CodeMissingRef)
}

func TestResolveURLFailure(t *testing.T) {
	fetcher := &fakeFetcher{errs: map[string]error{
		"https://cfg.example.test/main.ini": errors.New("network unreachable"),
	}}
	preview, err := Importer{Fetcher: fetcher}.Preview(context.Background(), ImportRequest{
		Entry: "https://cfg.example.test/main.ini",
	})
	if err == nil {
		t.Fatalf("Preview succeeded, want a fetch failure")
	}
	requireCode(t, preview.Diagnostics, CodeFetch)
}

func TestResolveUnsupportedScheme(t *testing.T) {
	preview := importFailure(t, ImportRequest{
		Entry: "main.ini",
		Files: map[string][]byte{
			"main.ini": []byte("[custom]\nimport=ftp://example.test/base.ini\n"),
		},
	})
	requireCode(t, preview.Diagnostics, CodeMissingRef)
}

func TestResolveVirtualFilesFallBackToLocalRoot(t *testing.T) {
	dir := t.TempDir()
	writeImportFile(t, dir, "base.ini", []byte("[custom]\n"+
		"custom_proxy_group=A`select`.*\n"))
	preview := importPreview(t, ImportRequest{
		Entry: "main.ini",
		Files: map[string][]byte{
			"main.ini": []byte("[custom]\nimport=./base.ini\ncustom_proxy_group=B`select`[]DIRECT\nruleset=B,[]FINAL\n"),
		},
		ImportRoot: dir,
	})
	if got := groupNames(preview.Routing); strings.Join(got, "|") != "A|B" {
		t.Fatalf("groups = %v", got)
	}
}

func TestResolveItemLayerNumbering(t *testing.T) {
	resolved, err := newResolver(fixtureMultiLayerRequest(t), NewHTTPFetcher()).resolve(context.Background())
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	layers := map[int]bool{}
	for _, segment := range resolved.Segments {
		for _, item := range segment.Items {
			layers[item.Origin.Layer] = true
			if item.Origin.Line <= 0 {
				t.Fatalf("item %+v has no line number", item)
			}
			if item.Origin.Kind != sourceFile && item.Origin.Kind != sourceURL && item.Origin.Kind != sourceZip {
				t.Fatalf("item %+v has an unknown source kind", item)
			}
		}
	}
	for _, layer := range []int{0, 1, 2} {
		if !layers[layer] {
			t.Fatalf("items do not report layer %d: %v", layer, layers)
		}
	}
}
