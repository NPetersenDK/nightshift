package auth

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"nightshift/internal/store"
)

func pkcePair() (verifier, challenge string) {
	verifier = "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	sum := sha256.Sum256([]byte(verifier))
	challenge = base64.RawURLEncoding.EncodeToString(sum[:])
	return verifier, challenge
}

func TestMCPOAuthDiscoveryAndRegistration(t *testing.T) {
	st := store.NewMemoryStore()
	mgr := &Manager{Key: bytes.Repeat([]byte("k"), 32), Secure: false}
	h := &MCPOAuthHandler{Sessions: mgr, Store: st, PublicURL: "https://nightshift.example.com", Secure: false}
	mux := http.NewServeMux()
	h.Register(mux)

	for _, path := range []string{
		"/.well-known/oauth-protected-resource",
		"/.well-known/oauth-protected-resource/mcp",
		"/.well-known/oauth-authorization-server",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s returned %d: %s", path, rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "https://nightshift.example.com") {
			t.Fatalf("%s missing public URL: %s", path, rec.Body.String())
		}
	}

	// Reject non-loopback http redirect URI.
	req := httptest.NewRequest(http.MethodPost, "/oauth/register", strings.NewReader(`{"client_name":"Bad","redirect_uris":["http://evil.example/cb"]}`))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for non-loopback http redirect URI, got %d", rec.Code)
	}

	// Accept loopback and custom desktop scheme.
	req = httptest.NewRequest(http.MethodPost, "/oauth/register", strings.NewReader(`{"client_name":"Claude","redirect_uris":["http://127.0.0.1:4000/callback","cursor://oauth/callback"]}`))
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var reg map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &reg)
	if !strings.HasPrefix(reg["client_id"].(string), prefixClientID) {
		t.Fatalf("unexpected client_id: %v", reg["client_id"])
	}
}

func TestMCPOAuthFullPKCEFlow(t *testing.T) {
	ctx := context.Background()
	st := store.NewMemoryStore()
	_ = st.UpsertUser(ctx, &store.User{Subject: "u1", Name: "Alice", Email: "a@example.com", Role: store.GlobalRoleMember})
	mgr := &Manager{Key: bytes.Repeat([]byte("s"), 32), Secure: false}
	h := &MCPOAuthHandler{Sessions: mgr, Store: st, PublicURL: "https://nightshift.example.com", Secure: false}
	mux := http.NewServeMux()
	h.Register(mux)

	// Register client.
	clientID, _, err := mgr.MintClientID("Claude Code", []string{"http://127.0.0.1:5000/cb"})
	if err != nil {
		t.Fatal(err)
	}
	verifier, challenge := pkcePair()

	authPath := "/oauth/authorize?" + url.Values{
		"response_type":         {"code"},
		"client_id":             {clientID},
		"redirect_uri":          {"http://127.0.0.1:54321/cb"}, // ephemeral loopback port per RFC 8252
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"state":                 {"xyz"},
		"resource":              {"https://nightshift.example.com/mcp"},
	}.Encode()

	// 1. Unauthenticated -> redirects to /auth/oidc/login with ns_post_login_next cookie.
	req := httptest.NewRequest(http.MethodGet, authPath, nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/auth/oidc/login" {
		t.Fatalf("expected redirect to /auth/oidc/login, got %d loc=%q", rec.Code, rec.Header().Get("Location"))
	}
	var hasNext bool
	for _, c := range rec.Result().Cookies() {
		if c.Name == postLoginNextCookieName {
			hasNext = true
		}
	}
	if !hasNext {
		t.Fatalf("expected %s cookie", postLoginNextCookieName)
	}

	// 2. Authenticated GET renders consent page with CSRF token.
	sessRec := httptest.NewRecorder()
	_ = mgr.Issue(sessRec, Identity{Subject: "u1", Name: "Alice", Email: "a@example.com", Role: RoleMember})
	sessCookie := sessRec.Result().Cookies()[0]

	req = httptest.NewRequest(http.MethodGet, authPath, nil)
	req.AddCookie(sessCookie)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Claude Code") {
		t.Fatalf("expected consent page, got %d", rec.Code)
	}
	csrfMatch := regexp.MustCompile(`name="csrf" value="([^"]+)"`).FindStringSubmatch(rec.Body.String())
	if len(csrfMatch) < 2 {
		t.Fatalf("missing csrf hidden input")
	}
	csrfCookie := rec.Result().Cookies()[0]

	// 3. POST approve returns authorization code on redirect_uri.
	form := url.Values{
		"csrf":                  {csrfMatch[1]},
		"client_id":             {clientID},
		"redirect_uri":          {"http://127.0.0.1:54321/cb"},
		"state":                 {"xyz"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"resource":              {"https://nightshift.example.com/mcp"},
		"scope":                 {"mcp"},
		"decision":              {"approve"},
	}
	req = httptest.NewRequest(http.MethodPost, "/oauth/authorize", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(sessCookie)
	req.AddCookie(csrfCookie)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusFound {
		t.Fatalf("expected 302 after approve, got %d: %s", rec.Code, rec.Body.String())
	}
	loc, _ := url.Parse(rec.Header().Get("Location"))
	code := loc.Query().Get("code")
	if code == "" || loc.Query().Get("state") != "xyz" {
		t.Fatalf("unexpected redirect location: %s", loc.String())
	}

	// 4. Bad PKCE verifier fails without consuming code.
	badTok := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"client_id":     {clientID},
		"redirect_uri":  {"http://127.0.0.1:54321/cb"},
		"code_verifier": {"wrong-verifier-0000000000000000000000000000000000"},
	}
	req = httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(badTok.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on bad PKCE verifier, got %d", rec.Code)
	}

	// 5. Valid PKCE exchange returns access + refresh tokens.
	tokForm := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"client_id":     {clientID},
		"redirect_uri":  {"http://127.0.0.1:54321/cb"},
		"code_verifier": {verifier},
	}
	req = httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(tokForm.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 exchanging code, got %d: %s", rec.Code, rec.Body.String())
	}
	var tokResp map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &tokResp)
	accessTok := tokResp["access_token"].(string)
	refreshTok := tokResp["refresh_token"].(string)

	if _, err := mgr.VerifyOAuthAccessToken(accessTok, "https://nightshift.example.com/mcp"); err != nil {
		t.Fatalf("VerifyOAuthAccessToken: %v", err)
	}
	if _, err := mgr.VerifyOAuthAccessToken(accessTok, "https://other.example/mcp"); err == nil {
		t.Fatalf("expected wrong resource audience rejection")
	}

	// 6. Code replay must fail.
	req = httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(tokForm.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected replay rejection (400), got %d", rec.Code)
	}

	// 7. Refresh token issues fresh access token.
	refForm := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refreshTok},
		"client_id":     {clientID},
	}
	req = httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(refForm.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on refresh, got %d: %s", rec.Code, rec.Body.String())
	}
}
