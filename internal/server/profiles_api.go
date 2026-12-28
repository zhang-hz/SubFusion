package server

import (
	"net/http"

	"subfusion/internal/app"
	"subfusion/internal/auth"
)

// handleProfiles serves /api/profiles (list/create).
func (h *apiHandler) handleProfiles(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.withSession(h.listProfiles)(w, r)
	case http.MethodPost:
		h.withCSRF(h.createProfile)(w, r)
	default:
		methodNotAllowed(w, http.MethodGet, http.MethodPost)
	}
}

// handleProfile serves /api/profiles/{id}.
func (h *apiHandler) handleProfile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	switch r.Method {
	case http.MethodGet:
		h.withSession(h.getProfile(id))(w, r)
	case http.MethodPatch:
		h.withCSRF(h.updateProfile(id))(w, r)
	case http.MethodDelete:
		h.withCSRF(h.deleteProfile(id))(w, r)
	default:
		methodNotAllowed(w, http.MethodGet, http.MethodPatch, http.MethodDelete)
	}
}

// handleProfileBase serves GET/PATCH /api/profiles/{id}/base. GET returns the
// raw base plus effective DNS/GeoIP configuration; PATCH applies a structured
// DNS/GeoIP update. System-generated proxy-server DNS fields are rejected.
func (h *apiHandler) handleProfileBase(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	switch r.Method {
	case http.MethodGet:
		h.withSession(func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
			view, err := h.service.ProfileBase(r.Context(), id)
			if err != nil {
				h.writeFailure(w, r, err)
				return
			}
			writeJSON(w, http.StatusOK, view)
		})(w, r)
	case http.MethodPatch:
		h.withCSRF(func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
			var patch app.ProfileBasePatch
			if !h.decodeJSON(w, r, &patch, true) {
				return
			}
			view, err := h.service.UpdateProfileBase(r.Context(), id, patch)
			if err != nil {
				h.writeFailure(w, r, err)
				return
			}
			writeJSON(w, http.StatusOK, view)
		})(w, r)
	default:
		methodNotAllowed(w, http.MethodGet, http.MethodPatch)
	}
}

// handleProfileDNS serves GET/PUT /api/profiles/{id}/dns. GET returns the stored
// DNS model (or a read-only model derived from the Base) with effective
// advanced fields; PUT validates and persists the complete model plus optional
// advanced DNS edits in one profile update.
func (h *apiHandler) handleProfileDNS(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	switch r.Method {
	case http.MethodGet:
		h.withSession(func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
			view, err := h.service.ProfileDNS(r.Context(), id)
			if err != nil {
				h.writeFailure(w, r, err)
				return
			}
			writeJSON(w, http.StatusOK, view)
		})(w, r)
	case http.MethodPut:
		h.withCSRF(func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
			var update app.ProfileDNSUpdate
			if !h.decodeJSON(w, r, &update, true) {
				return
			}
			view, err := h.service.UpdateProfileDNS(r.Context(), id, update)
			if err != nil {
				h.writeFailure(w, r, err)
				return
			}
			writeJSON(w, http.StatusOK, view)
		})(w, r)
	default:
		methodNotAllowed(w, http.MethodGet, http.MethodPut)
	}
}

// handleProfilePreview serves POST /api/profiles/{id}/preview. The body is
// optional; a supplied draft profile subset overrides the stored definition.
func (h *apiHandler) handleProfilePreview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, http.MethodPost)
		return
	}
	id := r.PathValue("id")
	h.withCSRF(func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
		var request app.PreviewRequest
		if !h.decodeJSON(w, r, &request, false) {
			return
		}
		preview, err := h.service.PreviewProfile(r.Context(), id, request.Profile)
		if err != nil {
			h.writeFailure(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, preview)
	})(w, r)
}

// handleProfileRefresh serves POST /api/profiles/{id}/refresh.
func (h *apiHandler) handleProfileRefresh(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, http.MethodPost)
		return
	}
	id := r.PathValue("id")
	h.withCSRF(func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
		result, err := h.service.RefreshProfile(r.Context(), id)
		if err != nil {
			h.writeFailure(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
	})(w, r)
}

func (h *apiHandler) listProfiles(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	profiles, err := h.service.Profiles(r.Context())
	if err != nil {
		h.writeFailure(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, profiles)
}

func (h *apiHandler) createProfile(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	var input app.ProfileInput
	if !h.decodeJSON(w, r, &input, true) {
		return
	}
	profile, err := h.service.CreateProfile(r.Context(), input)
	if err != nil {
		h.writeFailure(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, profile)
}

func (h *apiHandler) getProfile(id string) authedFunc {
	return func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
		profile, err := h.service.Profile(r.Context(), id)
		if err != nil {
			h.writeFailure(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, profile)
	}
}

func (h *apiHandler) updateProfile(id string) authedFunc {
	return func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
		var input app.ProfileInput
		if !h.decodeJSON(w, r, &input, true) {
			return
		}
		profile, err := h.service.UpdateProfile(r.Context(), id, input)
		if err != nil {
			h.writeFailure(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, profile)
	}
}

func (h *apiHandler) deleteProfile(id string) authedFunc {
	return func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
		if err := h.service.DeleteProfile(r.Context(), id); err != nil {
			h.writeFailure(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
