package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"nightshift/internal/auth"
	"nightshift/internal/runner"
	"nightshift/internal/store"
)

func (s *Server) handleItemPrompt(w http.ResponseWriter, r *http.Request) {
	teamID := r.PathValue("teamId")
	num, err := parseItemNum(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid item number")
		return
	}
	branch, repos, prompt, err := s.Runner.PreviewPrompt(r.Context(), teamID, num)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if repos == nil {
		repos = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"branch": branch,
		"repos":  repos,
		"prompt": prompt,
	})
}

func (s *Server) handleStartItem(w http.ResponseWriter, r *http.Request) {
	teamID := r.PathValue("teamId")
	num, err := parseItemNum(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid item number")
		return
	}
	var req struct {
		Agent string `json:"agent"`
		Model string `json:"model"`
	}
	_ = decodeJSON(r, &req)
	run, err := s.Runner.StartTaskWithOptions(r.Context(), teamID, num, currentUser(r).Subject, store.TriggerManual, runner.StartOptions{
		Agent: req.Agent,
		Model: req.Model,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, run)
}

func (s *Server) handleQueueItem(w http.ResponseWriter, r *http.Request) {
	teamID := r.PathValue("teamId")
	num, err := parseItemNum(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid item number")
		return
	}
	var req struct {
		Queued *bool `json:"queued"`
	}
	_ = decodeJSON(r, &req)
	it, err := s.Store.GetWorkItem(r.Context(), teamID, num)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	me := currentUser(r)
	target := !it.QueuedForAuto
	if req.Queued != nil {
		target = *req.Queued
	}
	if target {
		team, err := s.Store.GetTeam(r.Context(), teamID)
		if err != nil {
			handleStoreErr(w, err)
			return
		}
		if team.AIDisabled {
			writeError(w, http.StatusBadRequest, "AI agents are disabled for this team")
			return
		}
		u, err := s.Store.GetUser(r.Context(), me.Subject)
		if err != nil || !u.HasGHToken() {
			writeError(w, http.StatusBadRequest, "Configure your GitHub token in Credentials before queueing")
			return
		}
		agent := u.PreferredAgent()
		if agent == store.AgentClaude && !u.HasClaudeToken() {
			writeError(w, http.StatusBadRequest, "Configure your Claude OAuth token in Credentials before queueing")
			return
		}
		if agent == store.AgentAntigravity && !u.HasAntigravityToken() {
			writeError(w, http.StatusBadRequest, "Configure your Antigravity CLI token in Credentials before queueing")
			return
		}
		now := time.Now().UTC()
		it.QueuedForAuto = true
		it.QueuedBySub = me.Subject
		it.QueuedByName = me.Name
		it.QueuedAt = &now
		store.AppendHistory(it, me.Name, "queued", "Queued for auto-run ("+agent+")")
	} else {
		it.QueuedForAuto = false
		it.QueuedBySub = ""
		it.QueuedByName = ""
		it.QueuedAt = nil
		store.AppendHistory(it, me.Name, "queued", "Removed from queue")
	}
	if err := s.Store.UpdateWorkItem(r.Context(), it); err != nil {
		handleStoreErr(w, err)
		return
	}
	s.Hub.PublishTeam(runner.TeamEvent{Type: "item_updated", TeamID: teamID, ItemNumber: it.Number})
	writeJSON(w, http.StatusOK, it)
}

func (s *Server) handleListRuns(w http.ResponseWriter, r *http.Request) {
	id := currentUser(r)
	teamID := r.URL.Query().Get("teamId")
	status := r.URL.Query().Get("status")
	limit := 100
	if l, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && l > 0 && l <= 500 {
		limit = l
	}

	if teamID != "" && !s.canAccessTeam(r.Context(), id, teamID) {
		writeError(w, http.StatusForbidden, "not a member of this team")
		return
	}
	runs, err := s.Store.ListRuns(r.Context(), teamID, limit)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	allowed := map[string]bool{}
	if id.Role != auth.RoleAdmin && teamID == "" {
		teams, _ := s.Store.ListUserTeams(r.Context(), id.Subject)
		for _, t := range teams {
			allowed[t.ID] = true
		}
	}
	out := make([]*store.Run, 0, len(runs))
	for _, run := range runs {
		if id.Role != auth.RoleAdmin && teamID == "" && !allowed[run.TeamID] {
			continue
		}
		if status != "" && run.Status != status {
			continue
		}
		out = append(out, run)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleGetRun(w http.ResponseWriter, r *http.Request) {
	run, err := s.Store.FindRunByID(r.Context(), r.PathValue("runId"))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if !s.canAccessTeam(r.Context(), currentUser(r), run.TeamID) {
		writeError(w, http.StatusForbidden, "not a member of this team")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"run":      run,
		"activity": s.Hub.Recent(run.RunID),
	})
}

func (s *Server) handleStopRun(w http.ResponseWriter, r *http.Request) {
	run, err := s.Store.FindRunByID(r.Context(), r.PathValue("runId"))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if !s.canAccessTeam(r.Context(), currentUser(r), run.TeamID) {
		writeError(w, http.StatusForbidden, "not a member of this team")
		return
	}
	stopped, err := s.Runner.StopRun(r.Context(), run.RunID, currentUser(r).Name)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, stopped)
}

func (s *Server) handleStreamRun(w http.ResponseWriter, r *http.Request) {
	run, err := s.Store.FindRunByID(r.Context(), r.PathValue("runId"))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if !s.canAccessTeam(r.Context(), currentUser(r), run.TeamID) {
		writeError(w, http.StatusForbidden, "not a member of this team")
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	history, ch, unsub := s.Hub.SubscribeRun(run.RunID)
	defer unsub()

	send := func(ev runner.ActivityEvent) {
		b, _ := json.Marshal(ev)
		_, _ = fmt.Fprintf(w, "data: %s\n\n", b)
		flusher.Flush()
	}
	for _, ev := range history {
		send(ev)
	}
	keepalive := time.NewTicker(20 * time.Second)
	defer keepalive.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case ev := <-ch:
			send(ev)
		case <-keepalive.C:
			_, _ = fmt.Fprint(w, ": keepalive\n\n")
			flusher.Flush()
		}
	}
}

func (s *Server) handleTeamEvents(w http.ResponseWriter, r *http.Request) {
	teamID := r.PathValue("teamId")
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	ch, unsub := s.Hub.SubscribeTeam(teamID)
	defer unsub()

	_, _ = fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()

	keepalive := time.NewTicker(20 * time.Second)
	defer keepalive.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case ev := <-ch:
			b, _ := json.Marshal(ev)
			_, _ = fmt.Fprintf(w, "data: %s\n\n", b)
			flusher.Flush()
		case <-keepalive.C:
			_, _ = fmt.Fprint(w, ": keepalive\n\n")
			flusher.Flush()
		}
	}
}
