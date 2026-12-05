package server

import (
	"net/http"

	"subfusion/internal/app"
	"subfusion/internal/auth"
)

// rulesetPendingResponse is the documented pending list envelope.
type rulesetPendingResponse struct {
	Items []app.RulesetPendingItem `json:"items"`
}

// rulesetActionResponse is the small success body of approve/reject.
type rulesetActionResponse struct {
	RulesetID string `json:"ruleset_id"`
	Status    string `json:"status"`
}

// handleRulesetPending serves GET /api/rulesets/pending.
func (h *apiHandler) handleRulesetPending(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return
	}
	h.withSession(func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
		items, err := h.service.PendingRulesets(r.Context())
		if err != nil {
			h.writeFailure(w, r, err)
			return
		}
		if items == nil {
			items = []app.RulesetPendingItem{}
		}
		writeJSON(w, http.StatusOK, rulesetPendingResponse{Items: items})
	})(w, r)
}

// handleRulesetDiff serves GET /api/rulesets/{rulesetId}/diff.
func (h *apiHandler) handleRulesetDiff(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return
	}
	rulesetID := r.PathValue("rulesetId")
	h.withSession(func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
		diff, err := h.service.RulesetDiff(r.Context(), rulesetID)
		if err != nil {
			h.writeFailure(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, diff)
	})(w, r)
}

// handleRulesetApprove serves POST /api/rulesets/{rulesetId}/approve.
func (h *apiHandler) handleRulesetApprove(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, http.MethodPost)
		return
	}
	rulesetID := r.PathValue("rulesetId")
	h.withCSRF(func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
		if err := h.service.ApproveRuleset(r.Context(), rulesetID); err != nil {
			h.writeFailure(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, rulesetActionResponse{RulesetID: rulesetID, Status: "approved"})
	})(w, r)
}

// handleRulesetReject serves POST /api/rulesets/{rulesetId}/reject.
func (h *apiHandler) handleRulesetReject(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, http.MethodPost)
		return
	}
	rulesetID := r.PathValue("rulesetId")
	h.withCSRF(func(w http.ResponseWriter, r *http.Request, _ auth.Session) {
		if err := h.service.RejectRuleset(r.Context(), rulesetID); err != nil {
			h.writeFailure(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, rulesetActionResponse{RulesetID: rulesetID, Status: "rejected"})
	})(w, r)
}
