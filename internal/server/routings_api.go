package server

import (
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"path"
	"strings"

	"subfusion/internal/app"
	"subfusion/internal/auth"
)

// handleRoutings serves /api/routings (list/create).
func (h *apiHandler) handleRoutings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.withSession(h.listRoutings)(w, r)
	case http.MethodPost:
		h.withCSRF(h.createRouting)(w, r)
	default:
		methodNotAllowed(w, http.MethodGet, http.MethodPost)
	}
}

// handleRouting serves /api/routings/{id}.
func (h *apiHandler) handleRouting(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	switch r.Method {
	case http.MethodGet:
		h.withSession(h.getRouting(id))(w, r)
	case http.MethodPatch:
		h.withCSRF(h.updateRouting(id))(w, r)
	case http.MethodDelete:
		h.withCSRF(h.deleteRouting(id))(w, r)
	default:
		methodNotAllowed(w, http.MethodGet, http.MethodPatch, http.MethodDelete)
	}
}

// handleGroupTest serves POST /api/routings/{id}/test-group.
func (h *apiHandler) handleGroupTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, http.MethodPost)
		return
	}
	id := r.PathValue("id")
	h.withCSRF(func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
		var input app.GroupTestInput
		if !h.decodeJSON(w, r, &input, true) {
			return
		}
		result, err := h.service.TestGroup(r.Context(), id, input)
		if err != nil {
			h.writeFailure(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
	})(w, r)
}

// handleRoutingRefresh serves POST /api/routings/{id}/refresh: it re-fetches
// the saved INI source and returns a preview diffed against the stored model.
// It never modifies the routing; confirmation reuses POST /api/routings.
func (h *apiHandler) handleRoutingRefresh(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, http.MethodPost)
		return
	}
	id := r.PathValue("id")
	h.withCSRF(func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
		preview, err := h.service.RefreshRouting(r.Context(), id)
		if err != nil {
			h.writeFailure(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, preview)
	})(w, r)
}

func (h *apiHandler) listRoutings(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	routings, err := h.service.Routings(r.Context())
	if err != nil {
		h.writeFailure(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, routings)
}

func (h *apiHandler) createRouting(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	var input app.RoutingCreateInput
	if !h.decodeJSON(w, r, &input, true) {
		return
	}
	routing, err := h.service.CreateRouting(r.Context(), input)
	if err != nil {
		h.writeFailure(w, r, err)
		return
	}
	status := http.StatusCreated
	if strings.TrimSpace(input.RoutingID) != "" {
		status = http.StatusOK
	}
	writeJSON(w, status, routing)
}

func (h *apiHandler) getRouting(id string) authedFunc {
	return func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
		routing, err := h.service.Routing(r.Context(), id)
		if err != nil {
			h.writeFailure(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, routing)
	}
}

func (h *apiHandler) updateRouting(id string) authedFunc {
	return func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
		var input app.RoutingPatchInput
		if !h.decodeJSON(w, r, &input, true) {
			return
		}
		routing, err := h.service.UpdateRouting(r.Context(), id, input)
		if err != nil {
			h.writeFailure(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, routing)
	}
}

func (h *apiHandler) deleteRouting(id string) authedFunc {
	return func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
		if err := h.service.DeleteRouting(r.Context(), id); err != nil {
			h.writeFailure(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// importPreviewJSON is the documented JSON form of the INI import preview body.
type importPreviewJSON struct {
	Entry  *string `json:"entry"`
	Layers []struct {
		Name    string  `json:"name"`
		Content *string `json:"content"`
	} `json:"layers"`
	Files           map[string]string `json:"files"`
	URLs            []string          `json:"urls"`
	ImportRoot      *string           `json:"import_root"`
	TargetRoutingID *string           `json:"target_routing_id"`
}

// handleImportPreview parses either the JSON or multipart import request and
// converts it into the importer input. Zip extraction and reference resolution
// are the importer's responsibility; this layer only transports bytes.
func (h *apiHandler) handleImportPreview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, http.MethodPost)
		return
	}
	h.withCSRF(func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
		mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil {
			mediaType = ""
		}
		var request app.ImportRequest
		switch {
		case mediaType == "multipart/form-data":
			if !h.decodeMultipartImport(w, r, &request) {
				return
			}
		default:
			var body importPreviewJSON
			if !h.decodeJSON(w, r, &body, true) {
				return
			}
			request = importRequestFromJSON(body)
		}
		preview, err := h.service.PreviewImport(r.Context(), request)
		if err != nil {
			h.writeFailure(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, preview)
	})(w, r)
}

// importRequestFromJSON converts the JSON body into the importer input.
func importRequestFromJSON(body importPreviewJSON) app.ImportRequest {
	request := app.ImportRequest{}
	if body.Entry != nil {
		request.Entry = *body.Entry
	}
	for _, layer := range body.Layers {
		content := ""
		if layer.Content != nil {
			content = *layer.Content
		}
		request.Layers = append(request.Layers, app.ImportLayer{Name: layer.Name, Content: []byte(content)})
	}
	if len(body.Files) > 0 {
		request.Files = make(map[string][]byte, len(body.Files))
		for name, content := range body.Files {
			request.Files[name] = []byte(content)
		}
	}
	request.URLs = append(request.URLs, body.URLs...)
	if body.ImportRoot != nil {
		request.ImportRoot = *body.ImportRoot
	}
	if body.TargetRoutingID != nil {
		request.TargetRoutingID = *body.TargetRoutingID
	}
	return request
}

// decodeMultipartImport reads the documented multipart form: entry, file[],
// zip, layer[] and url[].
func (h *apiHandler) decodeMultipartImport(w http.ResponseWriter, r *http.Request, request *app.ImportRequest) bool {
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, http.StatusRequestEntityTooLarge, CodePayloadTooLarge, "request body is too large")
			return false
		}
		writeError(w, http.StatusBadRequest, CodeBadRequest, "invalid multipart body")
		return false
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	request.Entry = r.FormValue("entry")
	request.ImportRoot = r.FormValue("import_root")
	request.TargetRoutingID = r.FormValue("target_routing_id")
	request.URLs = append(request.URLs, r.MultipartForm.Value["url"]...)
	for index, content := range r.MultipartForm.Value["layer"] {
		name := "layer-" + itoa(index+1) + ".ini"
		request.Layers = append(request.Layers, app.ImportLayer{Name: name, Content: []byte(content)})
	}
	request.Files = map[string][]byte{}
	for _, fileHeader := range r.MultipartForm.File["file"] {
		content, err := readMultipartFile(fileHeader)
		if err != nil {
			writeError(w, http.StatusBadRequest, CodeBadRequest, "invalid file upload")
			return false
		}
		request.Files[safeUploadName(fileHeader.Filename)] = content
	}
	if zipHeaders := r.MultipartForm.File["zip"]; len(zipHeaders) > 0 {
		content, err := readMultipartFile(zipHeaders[0])
		if err != nil {
			writeError(w, http.StatusBadRequest, CodeBadRequest, "invalid zip upload")
			return false
		}
		request.Zip = content
	}
	return true
}

// readMultipartFile reads one uploaded file body.
func readMultipartFile(header *multipart.FileHeader) ([]byte, error) {
	file, err := header.Open()
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(file)
}

// safeUploadName strips any directory components from an uploaded file name so
// the importer only sees a flat, relative reference name.
func safeUploadName(name string) string {
	cleaned := path.Base(strings.ReplaceAll(name, `\`, "/"))
	if cleaned == "." || cleaned == "/" || cleaned == "" {
		return "upload.ini"
	}
	return cleaned
}
