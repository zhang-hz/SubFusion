package server

import (
	"net/http"

	"subfusion/internal/app"
	"subfusion/internal/auth"
)

// handleSettings serves GET/PUT /api/settings.
func (h *apiHandler) handleSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.withSession(h.getSettings)(w, r)
	case http.MethodPut:
		h.withCSRF(h.putSettings)(w, r)
	default:
		methodNotAllowed(w, http.MethodGet, http.MethodPut)
	}
}

func (h *apiHandler) getSettings(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	settings, err := h.service.Settings(r.Context())
	if err != nil {
		h.writeFailure(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, settings)
}

func (h *apiHandler) putSettings(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	var patch app.SettingsPatch
	if !h.decodeJSON(w, r, &patch, true) {
		return
	}
	settings, err := h.service.UpdateSettings(r.Context(), patch)
	if err != nil {
		h.writeFailure(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, settings)
}
