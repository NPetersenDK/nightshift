package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"nightshift/internal/auth"
	"nightshift/internal/config"
	"nightshift/internal/crypto"
	"nightshift/internal/runner"
	"nightshift/internal/store"
)

func newTestAPI(t *testing.T) (*Server, *http.ServeMux) {
	t.Helper()
	st := store.NewMemoryStore()
	key := bytes.Repeat([]byte("k"), 32)
	c, _ := crypto.New(key)
	sessions := &auth.Manager{Key: key, Secure: false}
	hub := runner.NewActivityHub()
	cfg := &config.Config{PublicURL: "http://localhost:8080", InternalURL: "http://localhost:8080", TaskTimeoutMinutes: 60, MaxUserRuns: 2}
	srv := &Server{
		Cfg:      cfg,
		Store:    st,
		Cipher:   c,
		Auth:     &auth.Handler{Sessions: sessions, Store: st},
		Sessions: sessions,
		Runner:   runner.NewManager(cfg, st, c, sessions, nil, hub),
		Hub:      hub,
		Version:  "test",
	}
	mux := http.NewServeMux()
	srv.Register(mux)
	return srv, mux
}

func issueCookie(t *testing.T, m *auth.Manager, id auth.Identity) *http.Cookie {
	t.Helper()
	rec := httptest.NewRecorder()
	if err := m.Issue(rec, id); err != nil {
		t.Fatal(err)
	}
	return rec.Result().Cookies()[0]
}

func TestTeamIsolationAndAdminGuard(t *testing.T) {
	srv, mux := newTestAPI(t)
	ctx := context.Background()
	_ = srv.Store.UpsertUser(ctx, &store.User{Subject: "admin", Name: "Admin", Email: "a@x", Role: store.GlobalRoleAdmin})
	_ = srv.Store.UpsertUser(ctx, &store.User{Subject: "u1", Name: "User1", Email: "u1@x", Role: store.GlobalRoleMember})
	adminCookie := issueCookie(t, srv.Sessions, auth.Identity{Subject: "admin", Name: "Admin", Role: auth.RoleAdmin})
	userCookie := issueCookie(t, srv.Sessions, auth.Identity{Subject: "u1", Name: "User1", Role: auth.RoleMember})

	// Member cannot create team.
	req := httptest.NewRequest(http.MethodPost, "/api/teams", strings.NewReader(`{"name":"Team A"}`))
	req.AddCookie(userCookie)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for member creating team, got %d", rec.Code)
	}

	// Admin creates Team A.
	req = httptest.NewRequest(http.MethodPost, "/api/teams", strings.NewReader(`{"name":"Team A","repos":[{"alias":"api","url":"https://github.com/o/api.git"}]}`))
	req.AddCookie(adminCookie)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}

	// Non-member cannot list Team A items.
	req = httptest.NewRequest(http.MethodGet, "/api/teams/team-a/items", nil)
	req.AddCookie(userCookie)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-member, got %d", rec.Code)
	}

	// Admin adds member by email, member can now create & move a task.
	req = httptest.NewRequest(http.MethodPost, "/api/teams/team-a/members", strings.NewReader(`{"identifier":"u1@x","teamRole":"member"}`))
	req.AddCookie(adminCookie)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 adding member, got %d: %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, "/api/teams/team-a/items", strings.NewReader(`{"type":"task","title":"Build login"}`))
	req.AddCookie(userCookie)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating task, got %d: %s", rec.Code, rec.Body.String())
	}
	var item store.WorkItem
	_ = json.Unmarshal(rec.Body.Bytes(), &item)
	if item.Number != 1 || item.Status != store.StatusStart {
		t.Fatalf("unexpected item: %+v", item)
	}

	// Drag task to in_progress.
	req = httptest.NewRequest(http.MethodPatch, "/api/teams/team-a/items/1", strings.NewReader(`{"status":"in_progress"}`))
	req.AddCookie(userCookie)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 moving task, got %d", rec.Code)
	}
}

func TestCredentialsNeverLeaked(t *testing.T) {
	srv, mux := newTestAPI(t)
	ctx := context.Background()
	_ = srv.Store.UpsertUser(ctx, &store.User{Subject: "u1", Name: "Alice", Email: "a@x", Role: store.GlobalRoleMember})
	_ = srv.Store.UpsertUser(ctx, &store.User{Subject: "admin", Name: "Admin", Email: "adm@x", Role: store.GlobalRoleAdmin})
	u1Cookie := issueCookie(t, srv.Sessions, auth.Identity{Subject: "u1", Name: "Alice", Role: auth.RoleMember})
	adminCookie := issueCookie(t, srv.Sessions, auth.Identity{Subject: "admin", Name: "Admin", Role: auth.RoleAdmin})

	const secretClaude = "sk-ant-oat01-super-secret-value"
	const secretGH = "ghp_super_secret_token_value"
	req := httptest.NewRequest(http.MethodPut, "/api/me/credentials", strings.NewReader(`{"claudeToken":"`+secretClaude+`","ghToken":"`+secretGH+`"}`))
	req.AddCookie(u1Cookie)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), secretClaude) || strings.Contains(rec.Body.String(), secretGH) {
		t.Fatalf("secrets must never be echoed in response")
	}

	req = httptest.NewRequest(http.MethodGet, "/api/admin/users", nil)
	req.AddCookie(adminCookie)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if strings.Contains(rec.Body.String(), secretClaude) || strings.Contains(rec.Body.String(), secretGH) {
		t.Fatalf("secrets must never appear in admin user list")
	}
	if !strings.Contains(rec.Body.String(), `"hasClaudeToken":true`) {
		t.Fatalf("expected hasClaudeToken true: %s", rec.Body.String())
	}
}

func TestInternalCloseCallbackScoped(t *testing.T) {
	srv, mux := newTestAPI(t)
	ctx := context.Background()
	_ = srv.Store.CreateTeam(ctx, &store.Team{ID: "core", Name: "Core"})
	_ = srv.Store.CreateWorkItem(ctx, &store.WorkItem{TeamID: "core", Number: 10, Type: store.ItemTypeTask, Title: "Test Task"})
	_ = srv.Store.SaveRun(ctx, &store.Run{RunID: "run-abc", TeamID: "core", ItemNumber: 10, Status: store.RunRunning})

	tok, _ := srv.Sessions.MintRunToken("run-abc", "core", 10, time.Minute)
	req := httptest.NewRequest(http.MethodPost, "/internal/runs/run-abc/close", strings.NewReader(`{"itemNumber":10,"comment":"Fixed https://github.com/org/repo/pull/7"}`))
	req.Header.Set("Authorization", "Bearer "+tok)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	it, _ := srv.Store.GetWorkItem(ctx, "core", 10)
	if it.Status != store.StatusDone || len(it.PRLinks) != 1 {
		t.Fatalf("expected item done with PR link, got %+v", it)
	}
}

func TestWhiteboardWorkflowAndConversion(t *testing.T) {
	srv, mux := newTestAPI(t)
	ctx := context.Background()
	_ = srv.Store.UpsertUser(ctx, &store.User{Subject: "u1", Name: "Alice", Email: "alice@x", Role: store.GlobalRoleMember})
	_ = srv.Store.UpsertUser(ctx, &store.User{Subject: "u2", Name: "Bob", Email: "bob@x", Role: store.GlobalRoleMember})
	_ = srv.Store.CreateTeam(ctx, &store.Team{ID: "core", Name: "Core", Repos: []store.TeamRepo{{Alias: "web", URL: "https://github.com/o/web.git"}}})
	_ = srv.Store.UpsertTeamMember(ctx, &store.TeamMember{TeamID: "core", UserSub: "u1", UserName: "Alice", TeamRole: store.TeamRoleMember, Source: "manual"})
	_ = srv.Store.CreateSprint(ctx, &store.Sprint{ID: "sp1", TeamID: "core", Name: "Sprint 1", Status: store.SprintActive})

	aliceCookie := issueCookie(t, srv.Sessions, auth.Identity{Subject: "u1", Name: "Alice", Role: auth.RoleMember})
	bobCookie := issueCookie(t, srv.Sessions, auth.Identity{Subject: "u2", Name: "Bob", Role: auth.RoleMember})

	// Non-member cannot access team whiteboards.
	req := httptest.NewRequest(http.MethodGet, "/api/teams/core/whiteboards", nil)
	req.AddCookie(bobCookie)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-member, got %d", rec.Code)
	}

	// Create whiteboard.
	req = httptest.NewRequest(http.MethodPost, "/api/teams/core/whiteboards", strings.NewReader(`{"name":"Checkout Brainstorm","description":"Q2 ideas"}`))
	req.AddCookie(aliceCookie)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating whiteboard, got %d: %s", rec.Code, rec.Body.String())
	}
	var wb store.Whiteboard
	_ = json.Unmarshal(rec.Body.Bytes(), &wb)

	// Create group and 3 sticky notes.
	createElem := func(body string) store.WhiteboardElement {
		r := httptest.NewRequest(http.MethodPost, "/api/teams/core/whiteboards/"+wb.ID+"/elements", strings.NewReader(body))
		r.AddCookie(aliceCookie)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != http.StatusCreated {
			t.Fatalf("expected 201 creating element, got %d: %s", w.Code, w.Body.String())
		}
		var el store.WhiteboardElement
		_ = json.Unmarshal(w.Body.Bytes(), &el)
		return el
	}
	grp := createElem(`{"kind":"group","title":"Payment Flow","x":100,"y":100,"w":500,"h":350,"color":"blue"}`)
	n1 := createElem(`{"kind":"note","title":"Add Apple Pay","body":"Support Express Checkout","x":120,"y":180,"color":"amber"}`)
	n2 := createElem(`{"kind":"note","title":"Retry failed webhooks","x":380,"y":180,"color":"green"}`)
	n3 := createElem(`{"kind":"note","title":"Receipt PDF export","x":120,"y":360,"color":"purple"}`)

	// Batch assign notes to group with order and toggle group collapsed state.
	batchBody := `{"elements":[{"id":"` + grp.ID + `","collapsed":true},{"id":"` + n1.ID + `","groupId":"` + grp.ID + `","order":2,"x":140},{"id":"` + n2.ID + `","groupId":"` + grp.ID + `","order":1},{"id":"` + n3.ID + `","groupId":"` + grp.ID + `","order":3}]}`
	req = httptest.NewRequest(http.MethodPatch, "/api/teams/core/whiteboards/"+wb.ID+"/elements", strings.NewReader(batchBody))
	req.AddCookie(aliceCookie)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 batch updating elements, got %d: %s", rec.Code, rec.Body.String())
	}
	if chkGrp, err := srv.Store.GetWhiteboardElement(ctx, "core", wb.ID, grp.ID); err != nil || !chkGrp.Collapsed {
		t.Fatalf("expected group collapsed=true, got %+v (%v)", chkGrp, err)
	}
	if chkN1, err := srv.Store.GetWhiteboardElement(ctx, "core", wb.ID, n1.ID); err != nil || chkN1.Order != 2 {
		t.Fatalf("expected n1 order=2, got %+v (%v)", chkN1, err)
	}

	// Convert group to Feature + 2 child items (1 story, 1 task), leaving n3 unlinked for now.
	convBody := `{
		"parent": {
			"sourceElementId": "` + grp.ID + `",
			"type": "feature",
			"title": "Payment Flow",
			"description": "End-to-end payment improvements",
			"priority": "high",
			"keepOpen": true,
			"repos": ["web"]
		},
		"children": [
			{"sourceElementId": "` + n1.ID + `", "type": "story", "title": "Add Apple Pay", "description": "Support Express Checkout", "priority": "high", "sprintId": "sp1"},
			{"sourceElementId": "` + n2.ID + `", "type": "task", "title": "Retry failed webhooks", "priority": "medium", "sprintId": "sp1"}
		]
	}`
	req = httptest.NewRequest(http.MethodPost, "/api/teams/core/whiteboards/"+wb.ID+"/convert", strings.NewReader(convBody))
	req.AddCookie(aliceCookie)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 converting group, got %d: %s", rec.Code, rec.Body.String())
	}
	var convResp struct {
		Created         []*store.WorkItem          `json:"created"`
		UpdatedElements []*store.WhiteboardElement `json:"updatedElements"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &convResp)
	if len(convResp.Created) != 3 {
		t.Fatalf("expected 3 created work items, got %d", len(convResp.Created))
	}
	feat := convResp.Created[0]
	if feat.Type != store.ItemTypeFeature || !feat.KeepOpen || feat.SprintID != "" {
		t.Fatalf("unexpected feature: %+v", feat)
	}
	if convResp.Created[1].ParentNumber != feat.Number || convResp.Created[1].Type != store.ItemTypeStory {
		t.Fatalf("unexpected child 1: %+v", convResp.Created[1])
	}
	if convResp.Created[2].ParentNumber != feat.Number || convResp.Created[2].Type != store.ItemTypeTask {
		t.Fatalf("unexpected child 2: %+v", convResp.Created[2])
	}
	if len(convResp.UpdatedElements) != 3 {
		t.Fatalf("expected 3 linked whiteboard elements, got %d", len(convResp.UpdatedElements))
	}

	// Verify linkedItemNumber persisted on group.
	gotGrp, err := srv.Store.GetWhiteboardElement(ctx, "core", wb.ID, grp.ID)
	if err != nil || gotGrp.LinkedItemNumber != feat.Number || gotGrp.LinkedItemType != store.ItemTypeFeature {
		t.Fatalf("expected group linked to feature #%d, got %+v (%v)", feat.Number, gotGrp, err)
	}

	// Attach n3 under the existing feature via existingParentNumber.
	attachBody := `{
		"existingParentNumber": ` + strconv.FormatInt(feat.Number, 10) + `,
		"children": [
			{"sourceElementId": "` + n3.ID + `", "type": "task", "title": "Receipt PDF export", "priority": "low", "sprintId": "sp1"}
		]
	}`
	req = httptest.NewRequest(http.MethodPost, "/api/teams/core/whiteboards/"+wb.ID+"/convert", strings.NewReader(attachBody))
	req.AddCookie(aliceCookie)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 attaching child to existing parent, got %d: %s", rec.Code, rec.Body.String())
	}
	gotN3, _ := srv.Store.GetWhiteboardElement(ctx, "core", wb.ID, n3.ID)
	if gotN3.LinkedItemNumber == 0 {
		t.Fatalf("expected n3 to be linked after attach")
	}

	// Ungroup (DELETE group without deleteChildren=true) must keep notes and clear groupId.
	req = httptest.NewRequest(http.MethodDelete, "/api/teams/core/whiteboards/"+wb.ID+"/elements/"+grp.ID, nil)
	req.AddCookie(aliceCookie)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 ungrouping, got %d", rec.Code)
	}
	gotN1, err := srv.Store.GetWhiteboardElement(ctx, "core", wb.ID, n1.ID)
	if err != nil || gotN1.GroupID != "" {
		t.Fatalf("expected n1 preserved with empty groupId, got %+v (%v)", gotN1, err)
	}

	// Delete group with deleteChildren=true removes member notes as well.
	grp2 := createElem(`{"kind":"group","title":"Temp","x":0,"y":0}`)
	n4 := createElem(`{"kind":"note","groupId":"` + grp2.ID + `","title":"Ephemeral","x":10,"y":60}`)
	req = httptest.NewRequest(http.MethodDelete, "/api/teams/core/whiteboards/"+wb.ID+"/elements/"+grp2.ID+"?deleteChildren=true", nil)
	req.AddCookie(aliceCookie)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 deleting group with children, got %d", rec.Code)
	}
	if _, err := srv.Store.GetWhiteboardElement(ctx, "core", wb.ID, n4.ID); err != store.ErrNotFound {
		t.Fatalf("expected n4 deleted with group, got err=%v", err)
	}
}
