package api

import (
	"net/http"
	"strings"
	"time"

	"nightshift/internal/runner"
	"nightshift/internal/store"
)

func (s *Server) handleListItems(w http.ResponseWriter, r *http.Request) {
	teamID := r.PathValue("teamId")
	items, err := s.Store.ListWorkItems(r.Context(), teamID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	q := r.URL.Query()
	typ := q.Get("type")
	status := q.Get("status")
	sprintID := q.Get("sprintId")
	parent := q.Get("parent")

	out := make([]*store.WorkItem, 0, len(items))
	for _, it := range items {
		if typ != "" && it.Type != typ {
			continue
		}
		if status != "" && it.Status != status {
			continue
		}
		if sprintID != "" {
			if sprintID == "none" && it.SprintID != "" {
				continue
			} else if sprintID != "none" && it.SprintID != sprintID {
				continue
			}
		}
		if parent != "" && strings.TrimSpace(parent) != "" {
			var pNum int64
			for _, ch := range parent {
				if ch >= '0' && ch <= '9' {
					pNum = pNum*10 + int64(ch-'0')
				}
			}
			if it.ParentNumber != pNum {
				continue
			}
		}
		out = append(out, it)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleCreateItem(w http.ResponseWriter, r *http.Request) {
	teamID := r.PathValue("teamId")
	var req struct {
		Type               string   `json:"type"`
		ParentNumber       int64    `json:"parentNumber"`
		SprintID           string   `json:"sprintId"`
		Title              string   `json:"title"`
		Description        string   `json:"description"`
		AcceptanceCriteria string   `json:"acceptanceCriteria"`
		Status             string   `json:"status"`
		Priority           string   `json:"priority"`
		Repos              []string `json:"repos"`
		Labels             []string `json:"labels"`
		BlockedBy          []int64  `json:"blockedBy"`
		KeepOpen           bool     `json:"keepOpen"`
		AssigneeSub        string   `json:"assigneeSub"`
		AssigneeName       string   `json:"assigneeName"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	req.Title = strings.TrimSpace(req.Title)
	if req.Title == "" {
		writeError(w, http.StatusBadRequest, "title is required")
		return
	}
	switch req.Type {
	case store.ItemTypeFeature, store.ItemTypeStory, store.ItemTypeTask, store.ItemTypeBug:
	default:
		req.Type = store.ItemTypeTask
	}
	switch req.Status {
	case store.StatusStart, store.StatusInProgress, store.StatusDone:
	default:
		req.Status = store.StatusStart
	}
	switch req.Priority {
	case store.PriorityLow, store.PriorityMedium, store.PriorityHigh, store.PriorityCritical:
	default:
		req.Priority = store.PriorityMedium
	}

	num, err := s.Store.NextItemNumber(r.Context(), teamID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	me := currentUser(r)
	item := &store.WorkItem{
		TeamID:             teamID,
		Number:             num,
		Type:               req.Type,
		ParentNumber:       req.ParentNumber,
		SprintID:           strings.TrimSpace(req.SprintID),
		Title:              req.Title,
		Description:        strings.TrimSpace(req.Description),
		AcceptanceCriteria: strings.TrimSpace(req.AcceptanceCriteria),
		Status:             req.Status,
		Priority:           req.Priority,
		Position:           num * 100,
		Repos:              req.Repos,
		Labels:             req.Labels,
		BlockedBy:          req.BlockedBy,
		KeepOpen:           req.KeepOpen,
		AssigneeSub:        req.AssigneeSub,
		AssigneeName:       req.AssigneeName,
		CreatedBySub:       me.Subject,
		CreatedAt:          time.Now().UTC(),
	}
	store.AppendHistory(item, me.Name, "created", "Created "+item.Type+" \""+item.Title+"\"")
	if err := s.Store.CreateWorkItem(r.Context(), item); err != nil {
		handleStoreErr(w, err)
		return
	}
	s.Hub.PublishTeam(runner.TeamEvent{Type: "item_created", TeamID: teamID, ItemNumber: item.Number})
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) handleGetItem(w http.ResponseWriter, r *http.Request) {
	num, err := parseItemNum(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid item number")
		return
	}
	it, err := s.Store.GetWorkItem(r.Context(), r.PathValue("teamId"), num)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, it)
}

func (s *Server) handleUpdateItem(w http.ResponseWriter, r *http.Request) {
	teamID := r.PathValue("teamId")
	num, err := parseItemNum(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid item number")
		return
	}
	it, err := s.Store.GetWorkItem(r.Context(), teamID, num)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	var req struct {
		Title              *string   `json:"title"`
		Description        *string   `json:"description"`
		AcceptanceCriteria *string   `json:"acceptanceCriteria"`
		Status             *string   `json:"status"`
		Priority           *string   `json:"priority"`
		Position           *int64    `json:"position"`
		ParentNumber       *int64    `json:"parentNumber"`
		SprintID           *string   `json:"sprintId"`
		Repos              *[]string `json:"repos"`
		Labels             *[]string `json:"labels"`
		BlockedBy          *[]int64  `json:"blockedBy"`
		KeepOpen           *bool     `json:"keepOpen"`
		AssigneeSub        *string   `json:"assigneeSub"`
		AssigneeName       *string   `json:"assigneeName"`
		QueuedForAuto      *bool     `json:"queuedForAuto"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	var changes []string
	if req.Title != nil && strings.TrimSpace(*req.Title) != "" {
		next := strings.TrimSpace(*req.Title)
		if next != it.Title {
			changes = append(changes, "title")
		}
		it.Title = next
	}
	if req.Description != nil {
		next := strings.TrimSpace(*req.Description)
		if next != it.Description {
			changes = append(changes, "description")
		}
		it.Description = next
	}
	if req.AcceptanceCriteria != nil {
		next := strings.TrimSpace(*req.AcceptanceCriteria)
		if next != it.AcceptanceCriteria {
			changes = append(changes, "acceptance criteria")
		}
		it.AcceptanceCriteria = next
	}
	if req.Status != nil {
		switch *req.Status {
		case store.StatusStart, store.StatusInProgress, store.StatusDone:
			if *req.Status != it.Status {
				changes = append(changes, "status: "+it.Status+" -> "+*req.Status)
			}
			it.Status = *req.Status
			if *req.Status == store.StatusDone {
				it.QueuedForAuto = false
			}
		}
	}
	if req.Priority != nil {
		switch *req.Priority {
		case store.PriorityLow, store.PriorityMedium, store.PriorityHigh, store.PriorityCritical:
			if *req.Priority != it.Priority {
				changes = append(changes, "priority: "+it.Priority+" -> "+*req.Priority)
			}
			it.Priority = *req.Priority
		}
	}
	if req.Position != nil {
		it.Position = *req.Position
	}
	if req.ParentNumber != nil {
		if *req.ParentNumber != it.ParentNumber {
			changes = append(changes, "parent changed")
		}
		it.ParentNumber = *req.ParentNumber
	}
	if req.SprintID != nil {
		next := strings.TrimSpace(*req.SprintID)
		if next != it.SprintID {
			changes = append(changes, "sprint changed")
		}
		it.SprintID = next
	}
	if req.Repos != nil {
		it.Repos = *req.Repos
		changes = append(changes, "repositories updated")
	}
	if req.Labels != nil {
		it.Labels = *req.Labels
		changes = append(changes, "tags updated")
	}
	if req.BlockedBy != nil {
		var clean []int64
		for _, b := range *req.BlockedBy {
			if b > 0 && b != it.Number {
				clean = append(clean, b)
			}
		}
		it.BlockedBy = clean
		changes = append(changes, "dependencies updated")
	}
	if req.KeepOpen != nil {
		if *req.KeepOpen != it.KeepOpen {
			changes = append(changes, "keep open toggled")
		}
		it.KeepOpen = *req.KeepOpen
	}
	if req.AssigneeSub != nil {
		it.AssigneeSub = *req.AssigneeSub
	}
	if req.AssigneeName != nil {
		it.AssigneeName = *req.AssigneeName
	}
	if req.QueuedForAuto != nil {
		if *req.QueuedForAuto {
			me := currentUser(r)
			now := time.Now().UTC()
			it.QueuedForAuto = true
			it.QueuedBySub = me.Subject
			it.QueuedByName = me.Name
			it.QueuedAt = &now
			changes = append(changes, "queued for auto-run")
		} else {
			it.QueuedForAuto = false
			it.QueuedBySub = ""
			it.QueuedByName = ""
			it.QueuedAt = nil
			changes = append(changes, "removed from queue")
		}
	}
	if len(changes) > 0 {
		store.AppendHistory(it, currentUser(r).Name, "updated", strings.Join(changes, ", "))
	}
	if err := s.Store.UpdateWorkItem(r.Context(), it); err != nil {
		handleStoreErr(w, err)
		return
	}
	s.Hub.PublishTeam(runner.TeamEvent{Type: "item_updated", TeamID: teamID, ItemNumber: it.Number})
	writeJSON(w, http.StatusOK, it)
}

func (s *Server) handleDeleteItem(w http.ResponseWriter, r *http.Request) {
	teamID := r.PathValue("teamId")
	num, err := parseItemNum(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid item number")
		return
	}
	if err := s.Store.DeleteWorkItem(r.Context(), teamID, num); err != nil {
		handleStoreErr(w, err)
		return
	}
	s.Hub.PublishTeam(runner.TeamEvent{Type: "item_deleted", TeamID: teamID, ItemNumber: num})
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (s *Server) handleAddNote(w http.ResponseWriter, r *http.Request) {
	teamID := r.PathValue("teamId")
	num, err := parseItemNum(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid item number")
		return
	}
	var req struct {
		Text string `json:"text"`
	}
	if err := decodeJSON(r, &req); err != nil || strings.TrimSpace(req.Text) == "" {
		writeError(w, http.StatusBadRequest, "text is required")
		return
	}
	it, err := s.Store.GetWorkItem(r.Context(), teamID, num)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	store.AppendNote(it, currentUser(r).Name, req.Text)
	store.AppendHistory(it, currentUser(r).Name, "note", "Added comment")
	if err := s.Store.UpdateWorkItem(r.Context(), it); err != nil {
		handleStoreErr(w, err)
		return
	}
	s.Hub.PublishTeam(runner.TeamEvent{Type: "item_updated", TeamID: teamID, ItemNumber: it.Number})
	writeJSON(w, http.StatusOK, it)
}
