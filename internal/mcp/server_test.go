package mcpserver

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"nightshift/internal/auth"
	"nightshift/internal/runner"
	"nightshift/internal/store"
)

func TestMCPAuthAndTools(t *testing.T) {
	ctx := context.Background()
	st := store.NewMemoryStore()
	hub := runner.NewActivityHub()
	_ = st.UpsertUser(ctx, &store.User{Subject: "u1", Name: "Alice", Email: "a@x", Role: store.GlobalRoleMember})
	_ = st.CreateTeam(ctx, &store.Team{ID: "core", Name: "Core"})
	_ = st.UpsertTeamMember(ctx, &store.TeamMember{TeamID: "core", UserSub: "u1", UserName: "Alice", TeamRole: store.TeamRoleLead, Source: "manual"})

	rawKey, keyID, prefix, hash, err := auth.GenerateAPIKey()
	if err != nil {
		t.Fatal(err)
	}
	_ = st.CreateAPIKey(ctx, &store.APIKey{ID: keyID, UserSub: "u1", Name: "dev", Prefix: prefix, KeyHash: hash})

	sessions := &auth.Manager{Key: bytes.Repeat([]byte("m"), 32), Secure: false}
	const pubURL = "https://nightshift.example.com"
	h := (&Service{Store: st, Hub: hub, Sessions: sessions, PublicURL: pubURL}).Handler()

	// Unauthorized without key: must advertise RFC 9728 resource metadata.
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without key, got %d", rec.Code)
	}
	if www := rec.Header().Get("WWW-Authenticate"); !strings.Contains(www, `resource_metadata="`+pubURL+`/.well-known/oauth-protected-resource"`) {
		t.Fatalf("expected WWW-Authenticate resource_metadata header, got %q", www)
	}

	// Authorized via OAuth 2.1 access token (ns_oat_...).
	oauthTok, _, err := sessions.MintOAuthAccessToken("u1", "cid", pubURL+"/mcp", "mcp")
	if err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+oauthTok)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "create_work_item") {
		t.Fatalf("OAuth access token failed: code=%d body=%s", rec.Code, rec.Body.String())
	}

	// Authorized tools/list.
	req = httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+rawKey)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, tool := range []string{"list_teams", "create_work_item", "start_task_with_claude", "queue_task_for_nightshift"} {
		if !strings.Contains(body, tool) {
			t.Fatalf("expected tool %q in response: %s", tool, body)
		}
	}

	// Create a work item via MCP.
	req = httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"create_work_item","arguments":{"teamId":"core","type":"task","title":"MCP Task"}}}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+rawKey)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "MCP Task") {
		t.Fatalf("create_work_item failed: code=%d body=%s", rec.Code, rec.Body.String())
	}
}
