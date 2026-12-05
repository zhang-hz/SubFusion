package server

import (
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// serveStatic delivers the built SPA directory: existing files are served
// directly, unknown paths fall back to index.html for client-side routing. The
// admin UI being absent disables static serving only; API and subscription
// routes are registered before this handler and keep working.
func (s *Server) serveStatic(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeError(w, http.StatusMethodNotAllowed, CodeMethodNotAllowed, "method not allowed")
		return
	}
	root := strings.TrimSpace(s.WebDir)
	if root == "" {
		writeError(w, http.StatusNotFound, CodeNotFound, "not found")
		return
	}
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		writeError(w, http.StatusNotFound, CodeNotFound, "not found")
		return
	}
	cleaned, ok := cleanURLPath(r.URL.Path)
	if !ok {
		writeError(w, http.StatusBadRequest, CodeNotFound, "invalid path")
		return
	}
	relative := strings.TrimPrefix(cleaned, "/")
	target := filepath.Join(root, filepath.FromSlash(relative))
	if !withinDir(root, target) {
		writeError(w, http.StatusNotFound, CodeNotFound, "not found")
		return
	}
	if serveFile(w, r, target) {
		return
	}
	// Directory request: serve its index.html when present.
	if info, err := os.Stat(target); err == nil && info.IsDir() {
		if serveFile(w, r, filepath.Join(target, "index.html")) {
			return
		}
	}
	// SPA fallback.
	if serveFile(w, r, filepath.Join(root, "index.html")) {
		return
	}
	writeError(w, http.StatusNotFound, CodeNotFound, "not found")
}

// serveFile writes a regular file with http.ServeContent semantics (range,
// conditional requests, MIME type from the file name). Directories and missing
// files are reported as not served.
func serveFile(w http.ResponseWriter, r *http.Request, name string) bool {
	file, err := os.Open(name)
	if err != nil {
		return false
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.IsDir() {
		return false
	}
	http.ServeContent(w, r, info.Name(), info.ModTime(), file)
	return true
}

// withinDir reports whether target stays inside root after path resolution.
func withinDir(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// pathClean normalizes a URL path. It is a tiny wrapper so the server package
// has a single place to change normalization.
func pathClean(p string) string { return path.Clean(p) }
