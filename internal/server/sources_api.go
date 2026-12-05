package server

import (
	"net/http"

	"subfusion/internal/app"
	"subfusion/internal/auth"
)

// handleSources serves /api/sources (list/create).
func (h *apiHandler) handleSources(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.withSession(h.listSources)(w, r)
	case http.MethodPost:
		h.withCSRF(h.createSource)(w, r)
	default:
		methodNotAllowed(w, http.MethodGet, http.MethodPost)
	}
}

// handleSource serves /api/sources/{id}.
func (h *apiHandler) handleSource(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	switch r.Method {
	case http.MethodGet:
		h.withSession(h.getSource(id))(w, r)
	case http.MethodPatch:
		h.withCSRF(h.updateSource(id))(w, r)
	case http.MethodDelete:
		h.withCSRF(h.deleteSource(id))(w, r)
	default:
		methodNotAllowed(w, http.MethodGet, http.MethodPatch, http.MethodDelete)
	}
}

// handleSourceTest serves POST /api/sources/test.
func (h *apiHandler) handleSourceTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, http.MethodPost)
		return
	}
	h.withCSRF(h.testSource)(w, r)
}

// handleSourceFetch serves POST /api/sources/{id}/fetch.
func (h *apiHandler) handleSourceFetch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, http.MethodPost)
		return
	}
	id := r.PathValue("id")
	h.withCSRF(func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
		result, err := h.service.FetchSource(r.Context(), id)
		if err != nil {
			h.writeFailure(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
	})(w, r)
}

func (h *apiHandler) listSources(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	sources, err := h.service.Sources(r.Context())
	if err != nil {
		h.writeFailure(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, sources)
}

func (h *apiHandler) createSource(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	var input app.SourceInput
	if !h.decodeJSON(w, r, &input, true) {
		return
	}
	source, err := h.service.CreateSource(r.Context(), input)
	if err != nil {
		h.writeFailure(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, source)
}

func (h *apiHandler) getSource(id string) authedFunc {
	return func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
		source, err := h.service.Source(r.Context(), id)
		if err != nil {
			h.writeFailure(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, source)
	}
}

func (h *apiHandler) updateSource(id string) authedFunc {
	return func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
		var input app.SourceInput
		if !h.decodeJSON(w, r, &input, true) {
			return
		}
		source, err := h.service.UpdateSource(r.Context(), id, input)
		if err != nil {
			h.writeFailure(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, source)
	}
}

func (h *apiHandler) deleteSource(id string) authedFunc {
	return func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
		if err := h.service.DeleteSource(r.Context(), id); err != nil {
			h.writeFailure(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *apiHandler) testSource(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	var input app.SourceInput
	if !h.decodeJSON(w, r, &input, true) {
		return
	}
	result, err := h.service.TestSource(r.Context(), input)
	if err != nil {
		h.writeFailure(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
