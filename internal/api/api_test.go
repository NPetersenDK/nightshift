package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
