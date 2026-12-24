package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"nightshift/internal/auth"
	"nightshift/internal/runner"
	"nightshift/internal/store"
)

func (s *Server) handleListWhiteboards(w http.ResponseWriter, r *http.Request) {
	wbs, err := s.Store.ListWhiteboards(r.Context(), r.PathValue("teamId"))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if wbs == nil {
		wbs = []*store.Whiteboard{}
	}
	writeJSON(w, http.StatusOK, wbs)
}

func (s *Server) handleCreateWhiteboard(w http.ResponseWriter, r *http.Request) {
	teamID := r.PathValue("teamId")
	var req struct {
		Name        string `json:"name"`
		Description string `json:"description"`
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
	me := currentUser(r)
	wb := &store.Whiteboard{
		ID:            store.NewID(6),
		TeamID:        teamID,
		Name:          req.Name,
		Description:   strings.TrimSpace(req.Description),
		CreatedBySub:  me.Subject,
		CreatedByName: me.Name,
		CreatedAt:     time.Now().UTC(),
	}
	if err := s.Store.CreateWhiteboard(r.Context(), wb); err != nil {
		handleStoreErr(w, err)
		return
	}
	s.Hub.PublishTeam(runner.TeamEvent{Type: "whiteboard_updated", TeamID: teamID, BoardID: wb.ID})
	writeJSON(w, http.StatusCreated, wb)
}

func (s *Server) handleUpdateWhiteboard(w http.ResponseWriter, r *http.Request) {
	teamID := r.PathValue("teamId")
	boardID := r.PathValue("boardId")
	wb, err := s.Store.GetWhiteboard(r.Context(), teamID, boardID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	var req struct {
		Name        *string `json:"name"`
		Description *string `json:"description"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if req.Name != nil && strings.TrimSpace(*req.Name) != "" {
		wb.Name = strings.TrimSpace(*req.Name)
	}
	if req.Description != nil {
		wb.Description = strings.TrimSpace(*req.Description)
	}
	if err := s.Store.UpdateWhiteboard(r.Context(), wb); err != nil {
		handleStoreErr(w, err)
		return
	}
	s.Hub.PublishTeam(runner.TeamEvent{Type: "whiteboard_updated", TeamID: teamID, BoardID: boardID})
	writeJSON(w, http.StatusOK, wb)
}

func (s *Server) handleDeleteWhiteboard(w http.ResponseWriter, r *http.Request) {
	teamID := r.PathValue("teamId")
	boardID := r.PathValue("boardId")
	if err := s.Store.DeleteWhiteboard(r.Context(), teamID, boardID); err != nil {
		handleStoreErr(w, err)
		return
	}
	s.Hub.PublishTeam(runner.TeamEvent{Type: "whiteboard_updated", TeamID: teamID, BoardID: boardID})
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (s *Server) handleListWhiteboardElements(w http.ResponseWriter, r *http.Request) {
	teamID := r.PathValue("teamId")
	boardID := r.PathValue("boardId")
	if _, err := s.Store.GetWhiteboard(r.Context(), teamID, boardID); err != nil {
		handleStoreErr(w, err)
		return
	}
	elems, err := s.Store.ListWhiteboardElements(r.Context(), teamID, boardID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if elems == nil {
		elems = []*store.WhiteboardElement{}
	}
	writeJSON(w, http.StatusOK, elems)
}

func (s *Server) handleCreateWhiteboardElement(w http.ResponseWriter, r *http.Request) {
	teamID := r.PathValue("teamId")
	boardID := r.PathValue("boardId")
	if _, err := s.Store.GetWhiteboard(r.Context(), teamID, boardID); err != nil {
		handleStoreErr(w, err)
		return
	}
	var req struct {
		Kind      string  `json:"kind"`
		GroupID   string  `json:"groupId"`
		Title     string  `json:"title"`
		Body      string  `json:"body"`
		Color     string  `json:"color"`
		X         float64 `json:"x"`
		Y         float64 `json:"y"`
		W         float64 `json:"w"`
		H         float64 `json:"h"`
		ZIndex    int64   `json:"zIndex"`
		Order     int64   `json:"order"`
		Collapsed bool    `json:"collapsed"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	kind := store.WhiteboardKindNote
	if req.Kind == store.WhiteboardKindGroup {
		kind = store.WhiteboardKindGroup
	}
	wVal, hVal := req.W, req.H
	if kind == store.WhiteboardKindGroup {
		if wVal < 400 {
			wVal = 480
		}
		if hVal < 220 {
			hVal = 340
		}
	} else {
		if wVal < 240 {
			wVal = 260
		}
		if hVal < 140 {
			hVal = 155
		}
	}
	groupID := strings.TrimSpace(req.GroupID)
	if kind == store.WhiteboardKindGroup {
		groupID = ""
	}
	me := currentUser(r)
	el := &store.WhiteboardElement{
		ID:            store.NewID(6),
		TeamID:        teamID,
		BoardID:       boardID,
		Kind:          kind,
		GroupID:       groupID,
		Title:         strings.TrimSpace(req.Title),
		Body:          strings.TrimSpace(req.Body),
		Color:         store.NormalizeWhiteboardColor(req.Color, kind),
		X:             req.X,
		Y:             req.Y,
		W:             wVal,
		H:             hVal,
		ZIndex:        req.ZIndex,
		Order:         req.Order,
		Collapsed:     kind == store.WhiteboardKindGroup && req.Collapsed,
		CreatedBySub:  me.Subject,
		CreatedByName: me.Name,
		CreatedAt:     time.Now().UTC(),
	}
	if err := s.Store.UpsertWhiteboardElement(r.Context(), el); err != nil {
		handleStoreErr(w, err)
		return
	}
	s.Hub.PublishTeam(runner.TeamEvent{Type: "whiteboard_updated", TeamID: teamID, BoardID: boardID})
	writeJSON(w, http.StatusCreated, el)
}

type wbElementPatch struct {
	ID        string   `json:"id"`
	Title     *string  `json:"title"`
	Body      *string  `json:"body"`
	Color     *string  `json:"color"`
	GroupID   *string  `json:"groupId"`
	X         *float64 `json:"x"`
	Y         *float64 `json:"y"`
	W         *float64 `json:"w"`
	H         *float64 `json:"h"`
	ZIndex    *int64   `json:"zIndex"`
	Order     *int64   `json:"order"`
	Collapsed *bool    `json:"collapsed"`
}

func applyWBElementPatch(el *store.WhiteboardElement, p wbElementPatch) {
	if p.Title != nil {
		el.Title = strings.TrimSpace(*p.Title)
	}
	if p.Body != nil {
		el.Body = strings.TrimSpace(*p.Body)
	}
	if p.Color != nil {
		el.Color = store.NormalizeWhiteboardColor(*p.Color, el.Kind)
	}
	if p.GroupID != nil && el.Kind == store.WhiteboardKindNote {
		el.GroupID = strings.TrimSpace(*p.GroupID)
	}
	if p.X != nil {
		el.X = *p.X
	}
	if p.Y != nil {
		el.Y = *p.Y
	}
	if p.W != nil {
		minW := 240.0
		if el.Kind == store.WhiteboardKindGroup {
			minW = 400.0
		}
		if *p.W >= minW {
			el.W = *p.W
		}
	}
	if p.H != nil {
		minH := 140.0
		if el.Kind == store.WhiteboardKindGroup {
			minH = 220.0
		}
		if *p.H >= minH {
			el.H = *p.H
		}
	}
	if p.ZIndex != nil {
		el.ZIndex = *p.ZIndex
	}
	if p.Order != nil {
		el.Order = *p.Order
	}
	if p.Collapsed != nil && el.Kind == store.WhiteboardKindGroup {
		el.Collapsed = *p.Collapsed
	}
}

func (s *Server) handleUpdateWhiteboardElement(w http.ResponseWriter, r *http.Request) {
	teamID := r.PathValue("teamId")
	boardID := r.PathValue("boardId")
	elemID := r.PathValue("elemId")
	el, err := s.Store.GetWhiteboardElement(r.Context(), teamID, boardID, elemID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	var patch wbElementPatch
	if err := decodeJSON(r, &patch); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	applyWBElementPatch(el, patch)
	if err := s.Store.UpsertWhiteboardElement(r.Context(), el); err != nil {
		handleStoreErr(w, err)
		return
	}
	s.Hub.PublishTeam(runner.TeamEvent{Type: "whiteboard_updated", TeamID: teamID, BoardID: boardID})
	writeJSON(w, http.StatusOK, el)
}

func (s *Server) handleBatchUpdateWhiteboardElements(w http.ResponseWriter, r *http.Request) {
	teamID := r.PathValue("teamId")
	boardID := r.PathValue("boardId")
	if _, err := s.Store.GetWhiteboard(r.Context(), teamID, boardID); err != nil {
		handleStoreErr(w, err)
		return
	}
	var req struct {
		Elements []wbElementPatch `json:"elements"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	updated := make([]*store.WhiteboardElement, 0, len(req.Elements))
	for _, p := range req.Elements {
		if strings.TrimSpace(p.ID) == "" {
			continue
		}
		el, err := s.Store.GetWhiteboardElement(r.Context(), teamID, boardID, p.ID)
		if err != nil {
			continue
		}
		applyWBElementPatch(el, p)
		if err := s.Store.UpsertWhiteboardElement(r.Context(), el); err != nil {
			handleStoreErr(w, err)
			return
		}
		updated = append(updated, el)
	}
	if len(updated) > 0 {
		s.Hub.PublishTeam(runner.TeamEvent{Type: "whiteboard_updated", TeamID: teamID, BoardID: boardID})
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteWhiteboardElement(w http.ResponseWriter, r *http.Request) {
	teamID := r.PathValue("teamId")
	boardID := r.PathValue("boardId")
	elemID := r.PathValue("elemId")
	el, err := s.Store.GetWhiteboardElement(r.Context(), teamID, boardID, elemID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	deleteChildren := r.URL.Query().Get("deleteChildren") == "true"
	if el.Kind == store.WhiteboardKindGroup {
		all, err := s.Store.ListWhiteboardElements(r.Context(), teamID, boardID)
		if err == nil {
			for _, other := range all {
				if other.Kind == store.WhiteboardKindNote && other.GroupID == elemID {
					if deleteChildren {
						_ = s.Store.DeleteWhiteboardElement(r.Context(), teamID, boardID, other.ID)
					} else {
						other.GroupID = ""
						_ = s.Store.UpsertWhiteboardElement(r.Context(), other)
					}
				}
			}
		}
	}
	if err := s.Store.DeleteWhiteboardElement(r.Context(), teamID, boardID, elemID); err != nil {
		handleStoreErr(w, err)
		return
	}
	s.Hub.PublishTeam(runner.TeamEvent{Type: "whiteboard_updated", TeamID: teamID, BoardID: boardID})
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

type convertItemSpec struct {
	SourceElementID    string   `json:"sourceElementId"`
	Type               string   `json:"type"`
	ParentNumber       int64    `json:"parentNumber"`
	SprintID           string   `json:"sprintId"`
	Title              string   `json:"title"`
	Description        string   `json:"description"`
	AcceptanceCriteria string   `json:"acceptanceCriteria"`
	Priority           string   `json:"priority"`
	KeepOpen           bool     `json:"keepOpen"`
	Repos              []string `json:"repos"`
	Labels             []string `json:"labels"`
}

func (s *Server) handleConvertWhiteboard(w http.ResponseWriter, r *http.Request) {
	teamID := r.PathValue("teamId")
	boardID := r.PathValue("boardId")
	wb, err := s.Store.GetWhiteboard(r.Context(), teamID, boardID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	var req struct {
		ExistingParentNumber int64             `json:"existingParentNumber"`
		Parent               *convertItemSpec  `json:"parent"`
		Children             []convertItemSpec `json:"children"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if req.Parent == nil && req.ExistingParentNumber <= 0 {
		writeError(w, http.StatusBadRequest, "parent or existingParentNumber is required")
		return
	}
	if req.Parent != nil && strings.TrimSpace(req.Parent.Title) == "" {
		writeError(w, http.StatusBadRequest, "parent title is required")
		return
	}
	if req.ExistingParentNumber > 0 {
		if _, err := s.Store.GetWorkItem(r.Context(), teamID, req.ExistingParentNumber); err != nil {
			handleStoreErr(w, err)
			return
		}
		if len(req.Children) == 0 {
			writeError(w, http.StatusBadRequest, "at least one child item is required")
			return
		}
	}
	for _, ch := range req.Children {
		if strings.TrimSpace(ch.Title) == "" {
			writeError(w, http.StatusBadRequest, "every child item requires a title")
			return
		}
	}

	me := currentUser(r)
	created := make([]*store.WorkItem, 0, 1+len(req.Children))
	updatedElems := make([]*store.WhiteboardElement, 0, 1+len(req.Children))

	createOne := func(ctx context.Context, spec convertItemSpec, parentNum int64, actor auth.Identity) (*store.WorkItem, error) {
		itemType := spec.Type
		switch itemType {
		case store.ItemTypeFeature, store.ItemTypeStory, store.ItemTypeTask, store.ItemTypeBug:
		default:
			itemType = store.ItemTypeTask
		}
		priority := spec.Priority
		switch priority {
		case store.PriorityLow, store.PriorityMedium, store.PriorityHigh, store.PriorityCritical:
		default:
			priority = store.PriorityMedium
		}
		num, err := s.Store.NextItemNumber(ctx, teamID)
		if err != nil {
			return nil, err
		}
		sprintID := strings.TrimSpace(spec.SprintID)
		ac := strings.TrimSpace(spec.AcceptanceCriteria)
		keepOpen := spec.KeepOpen
		if itemType == store.ItemTypeFeature {
			parentNum = 0
			sprintID = ""
			ac = ""
		} else {
			keepOpen = false
		}
		item := &store.WorkItem{
			TeamID:             teamID,
			Number:             num,
			Type:               itemType,
			ParentNumber:       parentNum,
			SprintID:           sprintID,
			Title:              strings.TrimSpace(spec.Title),
			Description:        strings.TrimSpace(spec.Description),
			AcceptanceCriteria: ac,
			Status:             store.StatusStart,
			Priority:           priority,
			Position:           num * 100,
			Repos:              spec.Repos,
			Labels:             spec.Labels,
			KeepOpen:           keepOpen,
			CreatedBySub:       actor.Subject,
			CreatedAt:          time.Now().UTC(),
		}
		store.AppendHistory(item, actor.Name, "created", `Created `+item.Type+` "`+item.Title+`" from whiteboard "`+wb.Name+`"`)
		if err := s.Store.CreateWorkItem(ctx, item); err != nil {
			return nil, err
		}
		if elemID := strings.TrimSpace(spec.SourceElementID); elemID != "" {
			if el, err := s.Store.GetWhiteboardElement(ctx, teamID, boardID, elemID); err == nil {
				el.LinkedItemNumber = item.Number
				el.LinkedItemType = item.Type
				if err := s.Store.UpsertWhiteboardElement(ctx, el); err == nil {
					updatedElems = append(updatedElems, el)
				}
			}
		}
		return item, nil
	}

	parentNum := req.ExistingParentNumber
	if req.Parent != nil {
		pItem, err := createOne(r.Context(), *req.Parent, req.Parent.ParentNumber, me)
		if err != nil {
			handleStoreErr(w, err)
			return
		}
		created = append(created, pItem)
		parentNum = pItem.Number
	}

	for _, ch := range req.Children {
		cItem, err := createOne(r.Context(), ch, parentNum, me)
		if err != nil {
			handleStoreErr(w, err)
			return
		}
		created = append(created, cItem)
	}

	for _, it := range created {
		s.Hub.PublishTeam(runner.TeamEvent{Type: "item_created", TeamID: teamID, ItemNumber: it.Number})
	}
	s.Hub.PublishTeam(runner.TeamEvent{Type: "whiteboard_updated", TeamID: teamID, BoardID: boardID})

	writeJSON(w, http.StatusCreated, map[string]any{
		"created":         created,
		"updatedElements": updatedElems,
	})
}
