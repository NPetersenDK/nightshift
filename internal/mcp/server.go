package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"nightshift/internal/auth"
	"nightshift/internal/runner"
	"nightshift/internal/store"
)

type ctxKey int

const userKey ctxKey = 1

func userFromCtx(ctx context.Context) auth.Identity {
	id, _ := ctx.Value(userKey).(auth.Identity)
	return id
}

// Service bundles the dependencies exposed through Nightshift's MCP Streamable HTTP endpoint.
type Service struct {
	Store     store.Store
	Runner    *runner.Manager
	Hub       *runner.ActivityHub
	Sessions  *auth.Manager
	PublicURL string
}

// Handler returns an http.Handler serving MCP over Streamable HTTP, authenticated by
// OAuth 2.1 access tokens (ns_oat_...) or Personal API Keys (ns_...).
func (svc *Service) Handler() http.Handler {
	server := svc.buildServer()
	mcpHandler := mcp.NewStreamableHTTPHandler(func(_ *http.Request) *mcp.Server {
		return server
	}, &mcp.StreamableHTTPOptions{Stateless: true})

	base := strings.TrimRight(svc.PublicURL, "/")
	metaURL := base + "/.well-known/oauth-protected-resource"

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, err := svc.authenticate(r)
		if err != nil {
			if base != "" {
				w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer realm="nightshift", resource_metadata="%s"`, metaURL))
			} else {
				w.Header().Set("WWW-Authenticate", `Bearer realm="nightshift"`)
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "valid OAuth access token or Bearer Personal API Key required"})
			return
		}
		ctx := context.WithValue(r.Context(), userKey, id)
		mcpHandler.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (svc *Service) authenticate(r *http.Request) (auth.Identity, error) {
	authz := strings.TrimSpace(r.Header.Get("Authorization"))
	scheme, token, ok := strings.Cut(authz, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return auth.Identity{}, auth.ErrUnauthenticated
	}
	token = strings.TrimSpace(token)
	if strings.HasPrefix(token, "ns_oat_") {
		if svc.Sessions == nil {
			return auth.Identity{}, auth.ErrUnauthenticated
		}
		expected := ""
		if base := strings.TrimRight(svc.PublicURL, "/"); base != "" {
			expected = base + "/mcp"
		}
		claims, err := svc.Sessions.VerifyOAuthAccessToken(token, expected)
		if err != nil {
			return auth.Identity{}, err
		}
		u, err := svc.Store.GetUser(r.Context(), claims.Sub)
		if err != nil {
			return auth.Identity{}, auth.ErrUnauthenticated
		}
		return auth.Identity{
			Subject: u.Subject,
			Name:    u.Name,
			Email:   u.Email,
			Role:    auth.Role(u.Role),
		}, nil
	}
	return auth.AuthenticateBearer(r.Context(), svc.Store, authz)
}

func (svc *Service) canAccess(ctx context.Context, id auth.Identity, teamID string) error {
	if id.Role == auth.RoleAdmin {
		return nil
	}
	_, ok, err := svc.Store.IsTeamMember(ctx, teamID, id.Subject)
	if err != nil || !ok {
		return fmt.Errorf("access denied for team %q", teamID)
	}
	return nil
}

func jsonResult(v any) (*mcp.CallToolResult, any, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: string(b)}},
	}, nil, nil
}

func (svc *Service) buildServer() *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{
		Name:    "nightshift",
		Version: "2.0.0",
	}, nil)

	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_teams",
		Description: "List Nightshift teams accessible to the authenticated user and their configured repositories.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
		id := userFromCtx(ctx)
		var teams []*store.Team
		var err error
		if id.Role == auth.RoleAdmin {
			teams, err = svc.Store.ListTeams(ctx)
		} else {
			teams, err = svc.Store.ListUserTeams(ctx, id.Subject)
		}
		if err != nil {
			return nil, nil, err
		}
		return jsonResult(teams)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_sprints",
		Description: "List sprints for a team.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		TeamID string `json:"teamId" jsonschema:"team slug"`
	}) (*mcp.CallToolResult, any, error) {
		if err := svc.canAccess(ctx, userFromCtx(ctx), in.TeamID); err != nil {
			return nil, nil, err
		}
		sp, err := svc.Store.ListSprints(ctx, in.TeamID)
		if err != nil {
			return nil, nil, err
		}
		return jsonResult(sp)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "create_sprint",
		Description: "Create a new sprint in a team.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		TeamID    string `json:"teamId" jsonschema:"team slug"`
		Name      string `json:"name" jsonschema:"sprint name"`
		Goal      string `json:"goal,omitempty" jsonschema:"sprint goal"`
		StartDate string `json:"startDate,omitempty" jsonschema:"YYYY-MM-DD"`
		EndDate   string `json:"endDate,omitempty" jsonschema:"YYYY-MM-DD"`
	}) (*mcp.CallToolResult, any, error) {
		if err := svc.canAccess(ctx, userFromCtx(ctx), in.TeamID); err != nil {
			return nil, nil, err
		}
		sp := &store.Sprint{
			ID: store.NewID(6), TeamID: in.TeamID, Name: in.Name, Goal: in.Goal,
			StartDate: in.StartDate, EndDate: in.EndDate, Status: store.SprintPlanned, CreatedAt: time.Now().UTC(),
		}
		if err := svc.Store.CreateSprint(ctx, sp); err != nil {
			return nil, nil, err
		}
		return jsonResult(sp)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_work_items",
		Description: "List Features, User Stories, and Tasks on a team board with optional filters.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		TeamID   string `json:"teamId" jsonschema:"team slug"`
		Type     string `json:"type,omitempty" jsonschema:"feature, story, or task"`
		Status   string `json:"status,omitempty" jsonschema:"start, in_progress, or done"`
		SprintID string `json:"sprintId,omitempty" jsonschema:"filter by sprint ID"`
	}) (*mcp.CallToolResult, any, error) {
		if err := svc.canAccess(ctx, userFromCtx(ctx), in.TeamID); err != nil {
			return nil, nil, err
		}
		all, err := svc.Store.ListWorkItems(ctx, in.TeamID)
		if err != nil {
			return nil, nil, err
		}
		out := make([]*store.WorkItem, 0, len(all))
		for _, it := range all {
			if in.Type != "" && it.Type != in.Type {
				continue
			}
			if in.Status != "" && it.Status != in.Status {
				continue
			}
			if in.SprintID != "" && it.SprintID != in.SprintID {
				continue
			}
			out = append(out, it)
		}
		return jsonResult(out)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "get_work_item",
		Description: "Get full details of a work item including its children, notes, and PR links.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		TeamID string `json:"teamId"`
		Number int64  `json:"number"`
	}) (*mcp.CallToolResult, any, error) {
		if err := svc.canAccess(ctx, userFromCtx(ctx), in.TeamID); err != nil {
			return nil, nil, err
		}
		it, err := svc.Store.GetWorkItem(ctx, in.TeamID, in.Number)
		if err != nil {
			return nil, nil, err
		}
		all, _ := svc.Store.ListWorkItems(ctx, in.TeamID)
		var children []*store.WorkItem
		for _, c := range all {
			if c.ParentNumber == it.Number {
				children = append(children, c)
			}
		}
		return jsonResult(map[string]any{"item": it, "children": children})
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "create_work_item",
		Description: "Create a Feature, User Story, or Task on a team board.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		TeamID             string   `json:"teamId"`
		Type               string   `json:"type" jsonschema:"feature, story, or task"`
		ParentNumber       int64    `json:"parentNumber,omitempty"`
		SprintID           string   `json:"sprintId,omitempty"`
		Title              string   `json:"title"`
		Description        string   `json:"description,omitempty"`
		AcceptanceCriteria string   `json:"acceptanceCriteria,omitempty"`
		Priority           string   `json:"priority,omitempty" jsonschema:"low, medium, high, or critical"`
		Repos              []string `json:"repos,omitempty"`
		KeepOpen           bool     `json:"keepOpen,omitempty"`
	}) (*mcp.CallToolResult, any, error) {
		id := userFromCtx(ctx)
		if err := svc.canAccess(ctx, id, in.TeamID); err != nil {
			return nil, nil, err
		}
		num, err := svc.Store.NextItemNumber(ctx, in.TeamID)
		if err != nil {
			return nil, nil, err
		}
		typ := in.Type
		if typ != store.ItemTypeFeature && typ != store.ItemTypeStory {
			typ = store.ItemTypeTask
		}
		prio := in.Priority
		if prio == "" {
			prio = store.PriorityMedium
		}
		it := &store.WorkItem{
			TeamID: in.TeamID, Number: num, Type: typ, ParentNumber: in.ParentNumber, SprintID: in.SprintID,
			Title: strings.TrimSpace(in.Title), Description: in.Description, AcceptanceCriteria: in.AcceptanceCriteria,
			Status: store.StatusStart, Priority: prio, Position: num * 100, Repos: in.Repos, KeepOpen: in.KeepOpen,
			CreatedBySub: id.Subject, CreatedAt: time.Now().UTC(),
		}
		if err := svc.Store.CreateWorkItem(ctx, it); err != nil {
			return nil, nil, err
		}
		svc.Hub.PublishTeam(runner.TeamEvent{Type: "item_created", TeamID: in.TeamID, ItemNumber: num})
		return jsonResult(it)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "update_work_item",
		Description: "Update a work item's fields or move its status between start, in_progress, and done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		TeamID             string   `json:"teamId"`
		Number             int64    `json:"number"`
		Title              *string  `json:"title,omitempty"`
		Description        *string  `json:"description,omitempty"`
		AcceptanceCriteria *string  `json:"acceptanceCriteria,omitempty"`
		Status             *string  `json:"status,omitempty" jsonschema:"start, in_progress, or done"`
		Priority           *string  `json:"priority,omitempty"`
		SprintID           *string  `json:"sprintId,omitempty"`
		Repos              []string `json:"repos,omitempty"`
	}) (*mcp.CallToolResult, any, error) {
		if err := svc.canAccess(ctx, userFromCtx(ctx), in.TeamID); err != nil {
			return nil, nil, err
		}
		it, err := svc.Store.GetWorkItem(ctx, in.TeamID, in.Number)
		if err != nil {
			return nil, nil, err
		}
		if in.Title != nil {
			it.Title = strings.TrimSpace(*in.Title)
		}
		if in.Description != nil {
			it.Description = *in.Description
		}
		if in.AcceptanceCriteria != nil {
			it.AcceptanceCriteria = *in.AcceptanceCriteria
		}
		if in.Status != nil {
			switch *in.Status {
			case store.StatusStart, store.StatusInProgress, store.StatusDone:
				it.Status = *in.Status
			}
		}
		if in.Priority != nil {
			it.Priority = *in.Priority
		}
		if in.SprintID != nil {
			it.SprintID = *in.SprintID
		}
		if in.Repos != nil {
			it.Repos = in.Repos
		}
		if err := svc.Store.UpdateWorkItem(ctx, it); err != nil {
			return nil, nil, err
		}
		svc.Hub.PublishTeam(runner.TeamEvent{Type: "item_updated", TeamID: in.TeamID, ItemNumber: it.Number})
		return jsonResult(it)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "delete_work_item",
		Description: "Delete a work item from a team board.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		TeamID string `json:"teamId"`
		Number int64  `json:"number"`
	}) (*mcp.CallToolResult, any, error) {
		if err := svc.canAccess(ctx, userFromCtx(ctx), in.TeamID); err != nil {
			return nil, nil, err
		}
		if err := svc.Store.DeleteWorkItem(ctx, in.TeamID, in.Number); err != nil {
			return nil, nil, err
		}
		svc.Hub.PublishTeam(runner.TeamEvent{Type: "item_deleted", TeamID: in.TeamID, ItemNumber: in.Number})
		return jsonResult(map[string]string{"status": "deleted"})
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "add_work_item_note",
		Description: "Append a short status note or blocker to a work item.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		TeamID string `json:"teamId"`
		Number int64  `json:"number"`
		Text   string `json:"text"`
	}) (*mcp.CallToolResult, any, error) {
		id := userFromCtx(ctx)
		if err := svc.canAccess(ctx, id, in.TeamID); err != nil {
			return nil, nil, err
		}
		it, err := svc.Store.GetWorkItem(ctx, in.TeamID, in.Number)
		if err != nil {
			return nil, nil, err
		}
		store.AppendNote(it, id.Name, in.Text)
		store.AppendHistory(it, id.Name, "note", "Added comment via MCP")
		if err := svc.Store.UpdateWorkItem(ctx, it); err != nil {
			return nil, nil, err
		}
		return jsonResult(it)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "get_item_history",
		Description: "Read the change and run history log of a Feature, User Story, or Task.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		TeamID string `json:"teamId"`
		Number int64  `json:"number"`
	}) (*mcp.CallToolResult, any, error) {
		if err := svc.canAccess(ctx, userFromCtx(ctx), in.TeamID); err != nil {
			return nil, nil, err
		}
		it, err := svc.Store.GetWorkItem(ctx, in.TeamID, in.Number)
		if err != nil {
			return nil, nil, err
		}
		return jsonResult(it.History)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "get_item_prompt",
		Description: "Preview the exact branch, resolved repositories, and generated prompt for a task.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		TeamID string `json:"teamId"`
		Number int64  `json:"number"`
	}) (*mcp.CallToolResult, any, error) {
		if err := svc.canAccess(ctx, userFromCtx(ctx), in.TeamID); err != nil {
			return nil, nil, err
		}
		branch, repos, prompt, err := svc.Runner.PreviewPrompt(ctx, in.TeamID, in.Number)
		if err != nil {
			return nil, nil, err
		}
		return jsonResult(map[string]any{"branch": branch, "repos": repos, "prompt": prompt})
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "start_task_with_claude",
		Description: "Immediately start an agent container run (claude, copilot, or antigravity) on a task using the authenticated user's tokens.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		TeamID string `json:"teamId"`
		Number int64  `json:"number"`
		Agent  string `json:"agent,omitempty" jsonschema:"claude, copilot, or antigravity"`
		Model  string `json:"model,omitempty" jsonschema:"optional model override"`
	}) (*mcp.CallToolResult, any, error) {
		id := userFromCtx(ctx)
		if err := svc.canAccess(ctx, id, in.TeamID); err != nil {
			return nil, nil, err
		}
		run, err := svc.Runner.StartTaskWithOptions(ctx, in.TeamID, in.Number, id.Subject, store.TriggerMCP, runner.StartOptions{
			Agent: in.Agent,
			Model: in.Model,
		})
		if err != nil {
			return nil, nil, err
		}
		return jsonResult(run)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "queue_task_for_nightshift",
		Description: "Toggle whether a task is queued to start automatically when the user has free Claude usage.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		TeamID string `json:"teamId"`
		Number int64  `json:"number"`
		Queued bool   `json:"queued"`
	}) (*mcp.CallToolResult, any, error) {
		id := userFromCtx(ctx)
		if err := svc.canAccess(ctx, id, in.TeamID); err != nil {
			return nil, nil, err
		}
		it, err := svc.Store.GetWorkItem(ctx, in.TeamID, in.Number)
		if err != nil {
			return nil, nil, err
		}
		if in.Queued {
			now := time.Now().UTC()
			it.QueuedForAuto = true
			it.QueuedBySub = id.Subject
			it.QueuedByName = id.Name
			it.QueuedAt = &now
		} else {
			it.QueuedForAuto = false
			it.QueuedBySub = ""
			it.QueuedByName = ""
			it.QueuedAt = nil
		}
		if err := svc.Store.UpdateWorkItem(ctx, it); err != nil {
			return nil, nil, err
		}
		svc.Hub.PublishTeam(runner.TeamEvent{Type: "item_updated", TeamID: in.TeamID, ItemNumber: it.Number})
		return jsonResult(it)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "stop_run",
		Description: "Stop a running Claude container.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		RunID string `json:"runId"`
	}) (*mcp.CallToolResult, any, error) {
		id := userFromCtx(ctx)
		run, err := svc.Store.FindRunByID(ctx, in.RunID)
		if err != nil {
			return nil, nil, err
		}
		if err := svc.canAccess(ctx, id, run.TeamID); err != nil {
			return nil, nil, err
		}
		stopped, err := svc.Runner.StopRun(ctx, run.RunID, id.Name)
		if err != nil {
			return nil, nil, err
		}
		return jsonResult(stopped)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_runs",
		Description: "List active and recent Claude container runs.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		TeamID string `json:"teamId,omitempty"`
		Limit  int    `json:"limit,omitempty"`
	}) (*mcp.CallToolResult, any, error) {
		id := userFromCtx(ctx)
		if in.TeamID != "" {
			if err := svc.canAccess(ctx, id, in.TeamID); err != nil {
				return nil, nil, err
			}
		}
		limit := in.Limit
		if limit <= 0 || limit > 100 {
			limit = 30
		}
		runs, err := svc.Store.ListRuns(ctx, in.TeamID, limit)
		if err != nil {
			return nil, nil, err
		}
		if id.Role != auth.RoleAdmin && in.TeamID == "" {
			teams, _ := svc.Store.ListUserTeams(ctx, id.Subject)
			allowed := map[string]bool{}
			for _, t := range teams {
				allowed[t.ID] = true
			}
			filtered := make([]*store.Run, 0, len(runs))
			for _, r := range runs {
				if allowed[r.TeamID] {
					filtered = append(filtered, r)
				}
			}
			runs = filtered
		}
		return jsonResult(runs)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "get_run_activity",
		Description: "Read recent live activity events from the in-memory buffer for a run.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		RunID string `json:"runId"`
	}) (*mcp.CallToolResult, any, error) {
		id := userFromCtx(ctx)
		run, err := svc.Store.FindRunByID(ctx, in.RunID)
		if err != nil {
			return nil, nil, err
		}
		if err := svc.canAccess(ctx, id, run.TeamID); err != nil {
			return nil, nil, err
		}
		return jsonResult(map[string]any{"run": run, "activity": svc.Hub.Recent(run.RunID)})
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "get_claude_usage",
		Description: "Get the authenticated user's cached Claude usage windows and auto-queue thresholds.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
		u, err := svc.Store.GetUser(ctx, userFromCtx(ctx).Subject)
		if err != nil {
			return nil, nil, err
		}
		return jsonResult(map[string]any{
			"usage":        u.LastUsage,
			"sessionLimit": u.SessionLimit,
			"weekLimit":    u.WeekLimit,
		})
	})

	return s
}
