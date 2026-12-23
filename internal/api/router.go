package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"nightshift/internal/auth"
	"nightshift/internal/config"
	"nightshift/internal/crypto"
	"nightshift/internal/runner"
	"nightshift/internal/store"
)

type ctxKey int

const identityKey ctxKey = 1

// Server bundles all dependencies for the REST API and internal container callbacks.
type Server struct {
	Cfg      *config.Config
	Store    store.Store
	Cipher   *crypto.Cipher
	Auth     *auth.Handler
	Sessions *auth.Manager
	Runner   *runner.Manager
	Hub      *runner.ActivityHub
	Version  string
}

// Register mounts all /api/*, /internal/*, /healthz, and /version routes onto mux.
func (s *Server) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("GET /version", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"version": s.Version})
	})

	// Teams & Admin
	mux.Handle("GET /api/teams", s.requireAuth(s.handleListTeams))
	mux.Handle("POST /api/teams", s.requireAdmin(s.handleCreateTeam))
	mux.Handle("PUT /api/teams/{teamId}", s.requireTeamLeadOrAdmin(s.handleUpdateTeam))
	mux.Handle("DELETE /api/teams/{teamId}", s.requireAdmin(s.handleDeleteTeam))
	mux.Handle("POST /api/teams/{teamId}/webhook/test", s.requireTeamLeadOrAdmin(s.handleTestWebhook))
	mux.Handle("GET /api/teams/{teamId}/members", s.requireTeamAccess(s.handleListTeamMembers))
	mux.Handle("POST /api/teams/{teamId}/members", s.requireTeamLeadOrAdmin(s.handleAddTeamMember))
	mux.Handle("PATCH /api/teams/{teamId}/members/{memberKey}", s.requireTeamLeadOrAdmin(s.handleUpdateTeamMember))
	mux.Handle("DELETE /api/teams/{teamId}/members/{memberKey}", s.requireTeamLeadOrAdmin(s.handleDeleteTeamMember))
	mux.Handle("GET /api/admin/users", s.requireAdmin(s.handleAdminListUsers))

	// Sprints
	mux.Handle("GET /api/teams/{teamId}/sprints", s.requireTeamAccess(s.handleListSprints))
	mux.Handle("POST /api/teams/{teamId}/sprints", s.requireTeamAccess(s.handleCreateSprint))
	mux.Handle("PATCH /api/teams/{teamId}/sprints/{sprintId}", s.requireTeamAccess(s.handleUpdateSprint))
	mux.Handle("DELETE /api/teams/{teamId}/sprints/{sprintId}", s.requireTeamAccess(s.handleDeleteSprint))

	// WorkItems
	mux.Handle("GET /api/teams/{teamId}/items", s.requireTeamAccess(s.handleListItems))
	mux.Handle("POST /api/teams/{teamId}/items", s.requireTeamAccess(s.handleCreateItem))
	mux.Handle("GET /api/teams/{teamId}/items/{num}", s.requireTeamAccess(s.handleGetItem))
	mux.Handle("PATCH /api/teams/{teamId}/items/{num}", s.requireTeamAccess(s.handleUpdateItem))
	mux.Handle("DELETE /api/teams/{teamId}/items/{num}", s.requireTeamAccess(s.handleDeleteItem))
	mux.Handle("POST /api/teams/{teamId}/items/{num}/notes", s.requireTeamAccess(s.handleAddNote))

	// Whiteboards
	mux.Handle("GET /api/teams/{teamId}/whiteboards", s.requireTeamAccess(s.handleListWhiteboards))
	mux.Handle("POST /api/teams/{teamId}/whiteboards", s.requireTeamAccess(s.handleCreateWhiteboard))
	mux.Handle("PATCH /api/teams/{teamId}/whiteboards/{boardId}", s.requireTeamAccess(s.handleUpdateWhiteboard))
	mux.Handle("DELETE /api/teams/{teamId}/whiteboards/{boardId}", s.requireTeamAccess(s.handleDeleteWhiteboard))
	mux.Handle("GET /api/teams/{teamId}/whiteboards/{boardId}/elements", s.requireTeamAccess(s.handleListWhiteboardElements))
	mux.Handle("POST /api/teams/{teamId}/whiteboards/{boardId}/elements", s.requireTeamAccess(s.handleCreateWhiteboardElement))
	mux.Handle("PATCH /api/teams/{teamId}/whiteboards/{boardId}/elements", s.requireTeamAccess(s.handleBatchUpdateWhiteboardElements))
	mux.Handle("PATCH /api/teams/{teamId}/whiteboards/{boardId}/elements/{elemId}", s.requireTeamAccess(s.handleUpdateWhiteboardElement))
	mux.Handle("DELETE /api/teams/{teamId}/whiteboards/{boardId}/elements/{elemId}", s.requireTeamAccess(s.handleDeleteWhiteboardElement))
	mux.Handle("POST /api/teams/{teamId}/whiteboards/{boardId}/convert", s.requireTeamAccess(s.handleConvertWhiteboard))

	// Runs & SSE
	mux.Handle("GET /api/teams/{teamId}/items/{num}/prompt", s.requireTeamAccess(s.handleItemPrompt))
	mux.Handle("POST /api/teams/{teamId}/items/{num}/start", s.requireTeamAccess(s.handleStartItem))
	mux.Handle("POST /api/teams/{teamId}/items/{num}/queue", s.requireTeamAccess(s.handleQueueItem))
	mux.Handle("GET /api/teams/{teamId}/events", s.requireTeamAccess(s.handleTeamEvents))
	mux.Handle("GET /api/runs", s.requireAuth(s.handleListRuns))
	mux.Handle("GET /api/runs/{runId}", s.requireAuth(s.handleGetRun))
	mux.Handle("GET /api/runs/{runId}/stream", s.requireAuth(s.handleStreamRun))
	mux.Handle("POST /api/runs/{runId}/stop", s.requireAuth(s.handleStopRun))

	// Personal credentials, usage & API keys
	mux.Handle("GET /api/me/credentials", s.requireAuth(s.handleGetCredentials))
	mux.Handle("PUT /api/me/credentials", s.requireAuth(s.handleUpdateCredentials))
	mux.Handle("DELETE /api/me/credentials/{kind}", s.requireAuth(s.handleDeleteCredential))
	mux.Handle("GET /api/me/usage", s.requireAuth(s.handleGetUsage))
	mux.Handle("POST /api/me/usage/refresh", s.requireAuth(s.handleRefreshUsage))
	mux.Handle("GET /api/me/apikeys", s.requireAuth(s.handleListAPIKeys))
	mux.Handle("POST /api/me/apikeys", s.requireAuth(s.handleCreateAPIKey))
	mux.Handle("DELETE /api/me/apikeys/{keyId}", s.requireAuth(s.handleDeleteAPIKey))

	// Container callbacks (scoped RunToken auth)
	mux.HandleFunc("GET /internal/runs/{runId}/bootstrap", s.handleInternalBootstrap)
	mux.HandleFunc("POST /internal/runs/{runId}/close", s.handleInternalClose)
}

func currentUser(r *http.Request) auth.Identity {
	id, _ := r.Context().Value(identityKey).(auth.Identity)
	return id
}

func (s *Server) requireAuth(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, err := s.Auth.AuthenticateRequest(r)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "unauthenticated")
			return
		}
		ctx := context.WithValue(r.Context(), identityKey, id)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) requireAdmin(next http.HandlerFunc) http.Handler {
	return s.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if currentUser(r).Role != auth.RoleAdmin {
			writeError(w, http.StatusForbidden, "admin role required")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) canAccessTeam(ctx context.Context, id auth.Identity, teamID string) bool {
	if id.Role == auth.RoleAdmin {
		return true
	}
	_, ok, err := s.Store.IsTeamMember(ctx, teamID, id.Subject)
	return err == nil && ok
}

func (s *Server) isTeamLeadOrAdmin(ctx context.Context, id auth.Identity, teamID string) bool {
	if id.Role == auth.RoleAdmin {
		return true
	}
	m, ok, err := s.Store.IsTeamMember(ctx, teamID, id.Subject)
	return err == nil && ok && m.TeamRole == store.TeamRoleLead
}

func (s *Server) requireTeamAccess(next http.HandlerFunc) http.Handler {
	return s.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		teamID := r.PathValue("teamId")
		if !s.canAccessTeam(r.Context(), currentUser(r), teamID) {
			writeError(w, http.StatusForbidden, "not a member of this team")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) requireTeamLeadOrAdmin(next http.HandlerFunc) http.Handler {
	return s.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		teamID := r.PathValue("teamId")
		if !s.isTeamLeadOrAdmin(r.Context(), currentUser(r), teamID) {
			writeError(w, http.StatusForbidden, "team lead or admin role required")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func parseItemNum(r *http.Request) (int64, error) {
	return strconv.ParseInt(r.PathValue("num"), 10, 64)
}

func decodeJSON(r *http.Request, dst any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20))
	return dec.Decode(dst)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func handleStoreErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, "already exists")
	default:
		writeError(w, http.StatusInternalServerError, err.Error())
	}
}
