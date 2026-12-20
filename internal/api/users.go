package api

import (
	"net/http"
	"strings"
)

func (s *Server) handleGetCredentials(w http.ResponseWriter, r *http.Request) {
	u, err := s.Store.GetUser(r.Context(), currentUser(r).Subject)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"hasClaudeToken": u.HasClaudeToken(),
		"hasGHToken":     u.HasGHToken(),
		"gitName":        u.GitName,
		"gitEmail":       u.GitEmail,
		"sessionLimit":   u.SessionLimit,
		"weekLimit":      u.WeekLimit,
		"lastUsage":      u.LastUsage,
	})
}

func (s *Server) handleUpdateCredentials(w http.ResponseWriter, r *http.Request) {
	u, err := s.Store.GetUser(r.Context(), currentUser(r).Subject)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	var req struct {
		ClaudeToken  *string  `json:"claudeToken"`
		GHToken      *string  `json:"ghToken"`
		GitName      *string  `json:"gitName"`
		GitEmail     *string  `json:"gitEmail"`
		SessionLimit *float64 `json:"sessionLimit"`
		WeekLimit    *float64 `json:"weekLimit"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if req.ClaudeToken != nil {
		tok := strings.TrimSpace(*req.ClaudeToken)
		if tok != "" {
			enc, err := s.Cipher.Seal(tok)
			if err != nil {
				writeError(w, http.StatusInternalServerError, "failed to encrypt token")
				return
			}
			u.ClaudeTokenEnc = enc
		}
	}
	if req.GHToken != nil {
		tok := strings.TrimSpace(*req.GHToken)
		if tok != "" {
			enc, err := s.Cipher.Seal(tok)
			if err != nil {
				writeError(w, http.StatusInternalServerError, "failed to encrypt token")
				return
			}
			u.GHTokenEnc = enc
		}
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
	writeJSON(w, http.StatusOK, map[string]any{
		"hasClaudeToken": u.HasClaudeToken(),
		"hasGHToken":     u.HasGHToken(),
		"gitName":        u.GitName,
		"gitEmail":       u.GitEmail,
		"sessionLimit":   u.SessionLimit,
		"weekLimit":      u.WeekLimit,
	})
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
	default:
		writeError(w, http.StatusBadRequest, "kind must be claude or github")
		return
	}
	if err := s.Store.UpsertUser(r.Context(), u); err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{
		"hasClaudeToken": u.HasClaudeToken(),
		"hasGHToken":     u.HasGHToken(),
	})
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
