package api

import (
	"net/http"
	"strings"
	"time"

	"nightshift/internal/runner"
	"nightshift/internal/store"
)

func (s *Server) handleListSprints(w http.ResponseWriter, r *http.Request) {
	sprints, err := s.Store.ListSprints(r.Context(), r.PathValue("teamId"))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if sprints == nil {
		sprints = []*store.Sprint{}
	}
	writeJSON(w, http.StatusOK, sprints)
}

func (s *Server) handleCreateSprint(w http.ResponseWriter, r *http.Request) {
	teamID := r.PathValue("teamId")
	var req struct {
		Name      string `json:"name"`
		Goal      string `json:"goal"`
		StartDate string `json:"startDate"`
		EndDate   string `json:"endDate"`
		Status    string `json:"status"`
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
	status := req.Status
	if status != store.SprintActive && status != store.SprintCompleted {
		status = store.SprintPlanned
	}
	sp := &store.Sprint{
		ID:        store.NewID(6),
		TeamID:    teamID,
		Name:      req.Name,
		Goal:      strings.TrimSpace(req.Goal),
		StartDate: strings.TrimSpace(req.StartDate),
		EndDate:   strings.TrimSpace(req.EndDate),
		Status:    status,
		CreatedAt: time.Now().UTC(),
	}
	if err := s.Store.CreateSprint(r.Context(), sp); err != nil {
		handleStoreErr(w, err)
		return
	}
	s.Hub.PublishTeam(runner.TeamEvent{Type: "sprint_updated", TeamID: teamID})
	writeJSON(w, http.StatusCreated, sp)
}

func (s *Server) handleUpdateSprint(w http.ResponseWriter, r *http.Request) {
	teamID := r.PathValue("teamId")
	sp, err := s.Store.GetSprint(r.Context(), teamID, r.PathValue("sprintId"))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	var req struct {
		Name      *string `json:"name"`
		Goal      *string `json:"goal"`
		StartDate *string `json:"startDate"`
		EndDate   *string `json:"endDate"`
		Status    *string `json:"status"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if req.Name != nil && strings.TrimSpace(*req.Name) != "" {
		sp.Name = strings.TrimSpace(*req.Name)
	}
	if req.Goal != nil {
		sp.Goal = strings.TrimSpace(*req.Goal)
	}
	if req.StartDate != nil {
		sp.StartDate = strings.TrimSpace(*req.StartDate)
	}
	if req.EndDate != nil {
		sp.EndDate = strings.TrimSpace(*req.EndDate)
	}
	if req.Status != nil {
		switch *req.Status {
		case store.SprintPlanned, store.SprintActive, store.SprintCompleted:
			sp.Status = *req.Status
		}
	}
	if err := s.Store.UpdateSprint(r.Context(), sp); err != nil {
		handleStoreErr(w, err)
		return
	}
	s.Hub.PublishTeam(runner.TeamEvent{Type: "sprint_updated", TeamID: teamID})
	writeJSON(w, http.StatusOK, sp)
}

func (s *Server) handleDeleteSprint(w http.ResponseWriter, r *http.Request) {
	teamID := r.PathValue("teamId")
	if err := s.Store.DeleteSprint(r.Context(), teamID, r.PathValue("sprintId")); err != nil {
		handleStoreErr(w, err)
		return
	}
	s.Hub.PublishTeam(runner.TeamEvent{Type: "sprint_updated", TeamID: teamID})
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}
