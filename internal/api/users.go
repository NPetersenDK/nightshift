package api

import (
	"net/http"
	"strings"

	"nightshift/internal/store"
)

func credView(u *store.User) map[string]any {
	return map[string]any{
		"hasClaudeToken":      u.HasClaudeToken(),
		"hasGHToken":          u.HasGHToken(),
		"hasCopilotToken":     u.HasCopilotToken(),
		"hasAntigravityToken": u.HasAntigravityToken(),
		"defaultAgent":        u.PreferredAgent(),
		"defaultModel":        u.DefaultModel,
		"gitName":             u.GitName,
		"gitEmail":            u.GitEmail,
		"sessionLimit":        u.SessionLimit,
		"weekLimit":           u.WeekLimit,
		"lastUsage":           u.LastUsage,
	}
}

func (s *Server) handleGetCredentials(w http.ResponseWriter, r *http.Request) {
	u, err := s.Store.GetUser(r.Context(), currentUser(r).Subject)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, credView(u))
}

func (s *Server) handleUpdateCredentials(w http.ResponseWriter, r *http.Request) {
	u, err := s.Store.GetUser(r.Context(), currentUser(r).Subject)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	var req struct {
		ClaudeToken      *string  `json:"claudeToken"`
		GHToken          *string  `json:"ghToken"`
		CopilotToken     *string  `json:"copilotToken"`
		AntigravityToken *string  `json:"antigravityToken"`
		DefaultAgent     *string  `json:"defaultAgent"`
		DefaultModel     *string  `json:"defaultModel"`
		GitName          *string  `json:"gitName"`
		GitEmail         *string  `json:"gitEmail"`
		SessionLimit     *float64 `json:"sessionLimit"`
		WeekLimit        *float64 `json:"weekLimit"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	seal := func(dst *string, val *string) bool {
		if val == nil {
			return true
		}
		tok := strings.TrimSpace(*val)
		if tok == "" {
			return true
		}
		enc, err := s.Cipher.Seal(tok)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to encrypt token")
			return false
		}
		*dst = enc
		return true
	}
	if !seal(&u.ClaudeTokenEnc, req.ClaudeToken) ||
		!seal(&u.GHTokenEnc, req.GHToken) ||
		!seal(&u.CopilotTokenEnc, req.CopilotToken) ||
		!seal(&u.AntigravityTokenEnc, req.AntigravityToken) {
		return
	}
	if req.DefaultAgent != nil {
		switch strings.ToLower(strings.TrimSpace(*req.DefaultAgent)) {
		case store.AgentClaude, store.AgentCopilot, store.AgentAntigravity:
			u.DefaultAgent = strings.ToLower(strings.TrimSpace(*req.DefaultAgent))
		}
	}
	if req.DefaultModel != nil {
		u.DefaultModel = strings.TrimSpace(*req.DefaultModel)
	}
	if req.GitName != nil {
		u.GitName = strings.TrimSpace(*req.GitName)
	}
	if req.GitEmail != nil {
		u.GitEmail = strings.TrimSpace(*req.GitEmail)
	}
	if req.SessionLimit != nil && *req.SessionLimit > 0 && *req.SessionLimit <= 1 {
		u.SessionLimit = *req.SessionLimit
	}
	if req.WeekLimit != nil && *req.WeekLimit > 0 && *req.WeekLimit <= 1 {
		u.WeekLimit = *req.WeekLimit
	}
	if err := s.Store.UpsertUser(r.Context(), u); err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, credView(u))
}

func (s *Server) handleDeleteCredential(w http.ResponseWriter, r *http.Request) {
	u, err := s.Store.GetUser(r.Context(), currentUser(r).Subject)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	switch strings.ToLower(r.PathValue("kind")) {
	case "claude":
		u.ClaudeTokenEnc = ""
		u.LastUsage = nil
	case "github", "gh":
		u.GHTokenEnc = ""
	case "copilot":
		u.CopilotTokenEnc = ""
	case "antigravity", "agy":
		u.AntigravityTokenEnc = ""
	default:
		writeError(w, http.StatusBadRequest, "kind must be claude, github, copilot, or antigravity")
		return
	}
	if err := s.Store.UpsertUser(r.Context(), u); err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, credView(u))
}

func (s *Server) handleGetUsage(w http.ResponseWriter, r *http.Request) {
	u, err := s.Store.GetUser(r.Context(), currentUser(r).Subject)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"usage":        u.LastUsage,
		"sessionLimit": u.SessionLimit,
		"weekLimit":    u.WeekLimit,
	})
}

func (s *Server) handleRefreshUsage(w http.ResponseWriter, r *http.Request) {
	snap, err := s.Runner.CheckUserUsage(r.Context(), currentUser(r).Subject)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, snap)
}
