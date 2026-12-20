package api

import (
	"net/http"
	"strings"
	"time"

	"nightshift/internal/auth"
	"nightshift/internal/store"
)

func (s *Server) handleListAPIKeys(w http.ResponseWriter, r *http.Request) {
	keys, err := s.Store.ListAPIKeysByUser(r.Context(), currentUser(r).Subject)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if keys == nil {
		keys = []*store.APIKey{}
	}
	writeJSON(w, http.StatusOK, keys)
}

func (s *Server) handleCreateAPIKey(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}
	raw, id, prefix, hash, err := auth.GenerateAPIKey()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to generate API key")
		return
	}
	key := &store.APIKey{
		ID:        id,
		UserSub:   currentUser(r).Subject,
		Name:      req.Name,
		Prefix:    prefix,
		KeyHash:   hash,
		CreatedAt: time.Now().UTC(),
	}
	if err := s.Store.CreateAPIKey(r.Context(), key); err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"key":   key,
		"token": raw,
	})
}

func (s *Server) handleDeleteAPIKey(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.RevokeAPIKey(r.Context(), currentUser(r).Subject, r.PathValue("keyId")); err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "revoked"})
}
