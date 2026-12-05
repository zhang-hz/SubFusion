package server

import (
	"net/http"
	"time"

	"subfusion/internal/auth"
)

// authSessionResponse is the documented AuthSession payload. It contains no
// password, token hash or internal path.
type authSessionResponse struct {
	Authenticated bool   `json:"authenticated"`
	CSRFToken     string `json:"csrf_token"`
	ExpiresAt     string `json:"expires_at"`
}

// loginRequest is the documented login body.
type loginRequest struct {
	Password *string `json:"password"`
}

// passwordChangeRequest is the documented password-change body.
type passwordChangeRequest struct {
	CurrentPassword *string `json:"current_password"`
	NewPassword     *string `json:"new_password"`
}

// tokenRotationResponse is the documented rotation response.
type tokenRotationResponse struct {
	SubscriptionToken string `json:"subscription_token"`
}

// handleLogin verifies the admin password, sets the session cookie and returns
// the CSRF token. Login is rate limited by the auth package.
func (h *apiHandler) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, http.MethodPost)
		return
	}
	var request loginRequest
	if !h.decodeJSON(w, r, &request, true) {
		return
	}
	if request.Password == nil || *request.Password == "" {
		writeError(w, http.StatusBadRequest, CodeBadRequest, "password is required")
		return
	}
	session, err := h.service.Login(r.Context(), *request.Password)
	if err != nil {
		h.writeFailure(w, r, err)
		return
	}
	http.SetCookie(w, auth.NewSessionCookie(session.Token, session.ExpiresAt))
	writeJSON(w, http.StatusOK, authSessionResponse{
		Authenticated: true,
		CSRFToken:     session.CSRFToken,
		ExpiresAt:     session.ExpiresAt.UTC().Format(time.RFC3339),
	})
}

// handleLogout deletes the current session and clears the cookie.
func (h *apiHandler) handleLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, http.MethodPost)
		return
	}
	h.withCSRF(func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
		token, _ := auth.SessionToken(r)
		if err := h.service.Logout(r.Context(), token); err != nil {
			h.writeFailure(w, r, err)
			return
		}
		http.SetCookie(w, auth.ClearSessionCookie())
		w.WriteHeader(http.StatusNoContent)
	})(w, r)
}

// handleMe returns the current session with its CSRF token.
func (h *apiHandler) handleMe(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return
	}
	h.withSession(func(w http.ResponseWriter, r *http.Request, session auth.Session) {
		writeJSON(w, http.StatusOK, authSessionResponse{
			Authenticated: true,
			CSRFToken:     session.CSRFToken,
			ExpiresAt:     session.ExpiresAt.UTC().Format(time.RFC3339),
		})
	})(w, r)
}

// handlePassword changes the admin password and invalidates every session.
func (h *apiHandler) handlePassword(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, http.MethodPost)
		return
	}
	h.withCSRF(func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
		var request passwordChangeRequest
		if !h.decodeJSON(w, r, &request, true) {
			return
		}
		if request.CurrentPassword == nil || request.NewPassword == nil {
			writeError(w, http.StatusBadRequest, CodeBadRequest, "current_password and new_password are required")
			return
		}
		if err := h.service.ChangePassword(r.Context(), *request.CurrentPassword, *request.NewPassword); err != nil {
			h.writeFailure(w, r, err)
			return
		}
		http.SetCookie(w, auth.ClearSessionCookie())
		w.WriteHeader(http.StatusNoContent)
	})(w, r)
}

// handleRotateToken rotates the instance-wide subscription token.
func (h *apiHandler) handleRotateToken(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, http.MethodPost)
		return
	}
	h.withCSRF(func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
		token, err := h.service.RotateSubscriptionToken(r.Context())
		if err != nil {
			h.writeFailure(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, tokenRotationResponse{SubscriptionToken: string(token)})
	})(w, r)
}
