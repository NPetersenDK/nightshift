package api

import (
	"net/http"
	"strings"
	"time"

	"nightshift/internal/auth"
	"nightshift/internal/store"
	"nightshift/internal/webhook"
)

func (s *Server) handleListTeams(w http.ResponseWriter, r *http.Request) {
	id := currentUser(r)
	var teams []*store.Team
	var err error
	if id.Role == auth.RoleAdmin {
		teams, err = s.Store.ListTeams(r.Context())
	} else {
		teams, err = s.Store.ListUserTeams(r.Context(), id.Subject)
	}
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if teams == nil {
		teams = []*store.Team{}
	}
	writeJSON(w, http.StatusOK, teams)
}

type teamReq struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	Description   string            `json:"description"`
	OIDCGroups    []string          `json:"oidcGroups"`
	Repos         []store.TeamRepo  `json:"repos"`
	WebhookURL    string            `json:"webhookUrl"`
	WebhookFormat string            `json:"webhookFormat"`
	DefaultModel  string            `json:"defaultModel"`
	Models        map[string]string `json:"models"`
	AIDisabled    *bool             `json:"aiDisabled"`
	SkillsRepo    string            `json:"skillsRepo"`
	SkillsBranch  string            `json:"skillsBranch"`
}

func (s *Server) handleCreateTeam(w http.ResponseWriter, r *http.Request) {
	var req teamReq
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}
	slug := store.Slugify(req.ID)
	if slug == "" {
		slug = store.Slugify(req.Name)
	}
	if slug == "" {
		writeError(w, http.StatusBadRequest, "invalid team id")
		return
	}
	if req.Repos == nil {
		req.Repos = []store.TeamRepo{}
	}
	t := &store.Team{
		ID:            slug,
		Name:          req.Name,
		Description:   strings.TrimSpace(req.Description),
		OIDCGroups:    req.OIDCGroups,
		Repos:         req.Repos,
		WebhookURL:    strings.TrimSpace(req.WebhookURL),
		WebhookFormat: strings.TrimSpace(req.WebhookFormat),
		DefaultModel:  strings.TrimSpace(req.DefaultModel),
		Models:        req.Models,
		AIDisabled:    req.AIDisabled != nil && *req.AIDisabled,
		SkillsRepo:    strings.TrimSpace(req.SkillsRepo),
		SkillsBranch:  strings.TrimSpace(req.SkillsBranch),
		CreatedAt:     time.Now().UTC(),
	}
	if err := s.Store.CreateTeam(r.Context(), t); err != nil {
		handleStoreErr(w, err)
		return
	}
	// Automatically add the creating admin as team lead.
	me := currentUser(r)
	_ = s.Store.UpsertTeamMember(r.Context(), &store.TeamMember{
		TeamID:    t.ID,
		MemberKey: store.EncodeKey(me.Subject),
		UserSub:   me.Subject,
		UserName:  me.Name,
		UserEmail: me.Email,
		TeamRole:  store.TeamRoleLead,
		Source:    "manual",
	})
	writeJSON(w, http.StatusCreated, t)
}

func (s *Server) handleUpdateTeam(w http.ResponseWriter, r *http.Request) {
	teamID := r.PathValue("teamId")
	t, err := s.Store.GetTeam(r.Context(), teamID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	var req teamReq
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if name := strings.TrimSpace(req.Name); name != "" {
		t.Name = name
	}
	t.Description = strings.TrimSpace(req.Description)
	if req.OIDCGroups != nil {
		t.OIDCGroups = req.OIDCGroups
	}
	if req.Repos != nil {
		t.Repos = req.Repos
	}
	t.WebhookURL = strings.TrimSpace(req.WebhookURL)
	t.WebhookFormat = strings.TrimSpace(req.WebhookFormat)
	t.DefaultModel = strings.TrimSpace(req.DefaultModel)
	if req.Models != nil {
		t.Models = req.Models
	}
	if req.AIDisabled != nil {
		t.AIDisabled = *req.AIDisabled
	}
	t.SkillsRepo = strings.TrimSpace(req.SkillsRepo)
	t.SkillsBranch = strings.TrimSpace(req.SkillsBranch)
	if err := s.Store.UpdateTeam(r.Context(), t); err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func (s *Server) handleDeleteTeam(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.DeleteTeam(r.Context(), r.PathValue("teamId")); err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (s *Server) handleTestWebhook(w http.ResponseWriter, r *http.Request) {
	t, err := s.Store.GetTeam(r.Context(), r.PathValue("teamId"))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if strings.TrimSpace(t.WebhookURL) == "" {
		writeError(w, http.StatusBadRequest, "webhook URL is not configured for this team")
		return
	}
	wh := webhook.Webhook{URL: t.WebhookURL, Format: t.WebhookFormat}
	if err := wh.Send(0, "Test notification from Nightshift ("+t.Name+")", s.Cfg.PublicURL, nil); err != nil {
		writeError(w, http.StatusBadGateway, "webhook delivery failed: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "sent"})
}

func (s *Server) handleListTeamMembers(w http.ResponseWriter, r *http.Request) {
	members, err := s.Store.ListTeamMembers(r.Context(), r.PathValue("teamId"))
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	if members == nil {
		members = []*store.TeamMember{}
	}
	writeJSON(w, http.StatusOK, members)
}

func (s *Server) handleAddTeamMember(w http.ResponseWriter, r *http.Request) {
	teamID := r.PathValue("teamId")
	var req struct {
		UserSub    string `json:"userSub"`
		Identifier string `json:"identifier"`
		TeamRole   string `json:"teamRole"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	role := strings.ToLower(strings.TrimSpace(req.TeamRole))
	if role != store.TeamRoleLead {
		role = store.TeamRoleMember
	}
	mem := &store.TeamMember{
		TeamID:   teamID,
		TeamRole: role,
		Source:   "manual",
		AddedAt:  time.Now().UTC(),
	}
	if sub := strings.TrimSpace(req.UserSub); sub != "" {
		u, err := s.Store.GetUser(r.Context(), sub)
		if err != nil {
			writeError(w, http.StatusNotFound, "user not found")
			return
		}
		mem.MemberKey = store.EncodeKey(u.Subject)
		mem.UserSub = u.Subject
		mem.UserName = u.Name
		mem.UserEmail = u.Email
	} else if ident := strings.ToLower(strings.TrimSpace(req.Identifier)); ident != "" {
		// Check if a known user already matches this email/username.
		users, _ := s.Store.ListUsers(r.Context())
		var matched *store.User
		for _, u := range users {
			if strings.ToLower(u.Email) == ident || strings.ToLower(u.PreferredUsername) == ident {
				matched = u
				break
			}
		}
		if matched != nil {
			mem.MemberKey = store.EncodeKey(matched.Subject)
			mem.UserSub = matched.Subject
			mem.UserName = matched.Name
			mem.UserEmail = matched.Email
		} else {
			mem.MemberKey = store.PendingMemberKey(ident)
			mem.PendingIdentifier = ident
		}
	} else {
		writeError(w, http.StatusBadRequest, "userSub or identifier (email/username) is required")
		return
	}
	if err := s.Store.UpsertTeamMember(r.Context(), mem); err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, mem)
}

func (s *Server) handleUpdateTeamMember(w http.ResponseWriter, r *http.Request) {
	teamID := r.PathValue("teamId")
	memberKey := r.PathValue("memberKey")
	var req struct {
		TeamRole string `json:"teamRole"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	members, err := s.Store.ListTeamMembers(r.Context(), teamID)
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	var target *store.TeamMember
	for _, m := range members {
		if m.MemberKey == memberKey {
			target = m
			break
		}
	}
	if target == nil {
		writeError(w, http.StatusNotFound, "member not found")
		return
	}
	if req.TeamRole == store.TeamRoleLead {
		target.TeamRole = store.TeamRoleLead
	} else {
		target.TeamRole = store.TeamRoleMember
	}
	if err := s.Store.UpsertTeamMember(r.Context(), target); err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, target)
}

func (s *Server) handleDeleteTeamMember(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.DeleteTeamMember(r.Context(), r.PathValue("teamId"), r.PathValue("memberKey")); err != nil {
		handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "removed"})
}

func (s *Server) handleAdminListUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.Store.ListUsers(r.Context())
	if err != nil {
		handleStoreErr(w, err)
		return
	}
	teams, _ := s.Store.ListTeams(r.Context())
	type userView struct {
		Subject             string    `json:"subject"`
		Name                string    `json:"name"`
		Email               string    `json:"email"`
		PreferredUsername   string    `json:"preferredUsername"`
		Role                string    `json:"role"`
		HasClaudeToken      bool      `json:"hasClaudeToken"`
		HasGHToken          bool      `json:"hasGHToken"`
		HasCopilotToken     bool      `json:"hasCopilotToken"`
		HasAntigravityToken bool      `json:"hasAntigravityToken"`
		TeamIDs             []string  `json:"teamIds"`
		LastSeenAt          time.Time `json:"lastSeenAt"`
	}
	out := make([]userView, 0, len(users))
	for _, u := range users {
		var tIDs []string
		for _, t := range teams {
			if _, ok, _ := s.Store.IsTeamMember(r.Context(), t.ID, u.Subject); ok {
				tIDs = append(tIDs, t.ID)
			}
		}
		if tIDs == nil {
			tIDs = []string{}
		}
		out = append(out, userView{
			Subject:             u.Subject,
			Name:                u.Name,
			Email:               u.Email,
			PreferredUsername:   u.PreferredUsername,
			Role:                u.Role,
			HasClaudeToken:      u.HasClaudeToken(),
			HasGHToken:          u.HasGHToken(),
			HasCopilotToken:     u.HasCopilotToken(),
			HasAntigravityToken: u.HasAntigravityToken(),
			TeamIDs:             tIDs,
			LastSeenAt:          u.LastSeenAt,
		})
	}
	writeJSON(w, http.StatusOK, out)
}
