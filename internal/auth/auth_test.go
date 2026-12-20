package auth

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"nightshift/internal/store"
)

func TestRoleMapKeycloakRoles(t *testing.T) {
	rm := RoleMap{
		Claim:   "roles",
		Map:     ParseRoleMap("NIGHTSHIFTADMIN=admin,NightshiftUsers=member"),
		Default: RoleDeny,
	}
	if got := rm.Resolve([]string{"NightshiftUsers", "NIGHTSHIFTADMIN"}); got != RoleAdmin {
		t.Fatalf("admin should win, got %q", got)
	}
	if got := rm.Resolve([]string{"NightshiftUsers"}); got != RoleMember {
		t.Fatalf("expected member, got %q", got)
	}
	if got := rm.Resolve([]string{"other-role"}); got != RoleDeny {
		t.Fatalf("expected deny, got %q", got)
	}
	if got := rm.Resolve(nil); got != RoleDeny {
		t.Fatalf("expected deny for empty claims, got %q", got)
	}
}

func TestOIDCResolveDeniedAndGroups(t *testing.T) {
	o := &OIDC{
		roles: RoleMap{
			Claim:   "roles",
			Map:     ParseRoleMap("NIGHTSHIFTADMIN=admin,NightshiftUsers=member"),
			Default: RoleDeny,
		},
		groupsClaim: "groups",
	}
	_, err := o.resolve("sub-1", "idtok", map[string]any{
		"preferred_username": "bob",
		"email":              "bob@example.com",
		"roles":              []any{"something-else"},
	})
	var denied *AccessDeniedError
	if !errors.As(err, &denied) {
		t.Fatalf("expected AccessDeniedError, got %v", err)
	}

	res, err := o.resolve("sub-2", "idtok", map[string]any{
		"name":   "Alice",
		"email":  "alice@example.com",
		"roles":  "NightshiftUsers",
		"groups": []any{"team-core"},
	})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if res.Identity.Role != RoleMember || res.Claims.Groups == nil || len(*res.Claims.Groups) != 1 {
		t.Fatalf("unexpected resolve result: %+v", res)
	}
}

func TestSessionCookieAndRunToken(t *testing.T) {
	m := &Manager{Key: bytes.Repeat([]byte("k"), 32), Secure: false}
	rec := httptest.NewRecorder()
	want := Identity{Subject: "kc|1", Name: "Nikolaj", Email: "n@example.com", Role: RoleAdmin}
	if err := m.Issue(rec, want); err != nil {
		t.Fatalf("Issue: %v", err)
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	for _, c := range rec.Result().Cookies() {
		req.AddCookie(c)
	}
	got, err := m.Authenticate(req)
	if err != nil || got != want {
		t.Fatalf("Authenticate: got=%+v err=%v", got, err)
	}

	tok, err := m.MintRunToken("run-123", "core", 42, time.Minute)
	if err != nil {
		t.Fatalf("MintRunToken: %v", err)
	}
	claims, err := m.VerifyRunToken(tok)
	if err != nil || claims.RunID != "run-123" || claims.TeamID != "core" || claims.ItemNumber != 42 {
		t.Fatalf("VerifyRunToken: claims=%+v err=%v", claims, err)
	}
	if _, err := m.VerifyRunToken(tok + "x"); err == nil {
		t.Fatalf("tampered run token must fail")
	}
	expired := m.sign([]byte(`{"runId":"run-1","teamId":"core","itemNumber":1,"exp":1}`))
	if _, err := m.VerifyRunToken(expired); err == nil {
		t.Fatalf("expired run token must fail")
	}
}

func TestAPIKeyBearerAuth(t *testing.T) {
	ctx := context.Background()
	s := store.NewMemoryStore()
	_ = s.UpsertUser(ctx, &store.User{Subject: "u1", Name: "Alice", Email: "a@example.com", Role: store.GlobalRoleMember})
	raw, id, prefix, hash, err := GenerateAPIKey()
	if err != nil {
		t.Fatalf("GenerateAPIKey: %v", err)
	}
	_ = s.CreateAPIKey(ctx, &store.APIKey{ID: id, UserSub: "u1", Name: "test", Prefix: prefix, KeyHash: hash})

	got, err := AuthenticateBearer(ctx, s, "Bearer "+raw)
	if err != nil || got.Subject != "u1" {
		t.Fatalf("AuthenticateBearer failed: got=%+v err=%v", got, err)
	}
	if _, err := AuthenticateBearer(ctx, s, "Bearer "+raw+"bad"); err == nil {
		t.Fatalf("bad key should fail")
	}
	_ = s.RevokeAPIKey(ctx, "u1", id)
	if _, err := AuthenticateBearer(ctx, s, "Bearer "+raw); err == nil {
		t.Fatalf("revoked key should fail")
	}
}

func TestRenderDenied(t *testing.T) {
	rec := httptest.NewRecorder()
	renderDenied(rec, &AccessDeniedError{
		Username: "bob", Name: "Bob", Email: "bob@example.com", Subject: "kc|bob", Claim: "roles", Values: []string{"guest"},
	}, "https://auth.example/logout")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `data-theme="blue"`) || !strings.Contains(body, "bob@example.com") {
		t.Fatalf("unexpected denied html: %s", body)
	}
}
