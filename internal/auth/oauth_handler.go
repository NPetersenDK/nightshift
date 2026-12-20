package auth

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"html/template"
	"net/http"
	"net/url"
	"strings"

	mcpauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"

	"nightshift/internal/store"
)

const (
	postLoginNextCookieName = "ns_post_login_next"
	oauthCSRFCookieName     = "ns_oauth_csrf"
)

//go:embed authorize.html
var authorizeHTML string

var authorizeTmpl = template.Must(template.New("authorize").Parse(authorizeHTML))

// MCPOAuthHandler bridges MCP OAuth 2.1 (RFC 9728 / 8414 / 7591 + PKCE S256)
// onto Nightshift's existing Keycloak OIDC session.
type MCPOAuthHandler struct {
	Sessions  *Manager
	Store     store.Store
	PublicURL string
	Secure    bool
	replay    *codeReplayGuard
}

func (h *MCPOAuthHandler) baseURL() string {
	return strings.TrimRight(h.PublicURL, "/")
}

func (h *MCPOAuthHandler) ensureReplay() *codeReplayGuard {
	if h.replay == nil {
		h.replay = newCodeReplayGuard()
	}
	return h.replay
}

// Register mounts RFC 9728, RFC 8414, RFC 7591, authorize, and token endpoints.
func (h *MCPOAuthHandler) Register(mux *http.ServeMux) {
	base := h.baseURL()
	prm := &oauthex.ProtectedResourceMetadata{
		Resource:               base + "/mcp",
		AuthorizationServers:   []string{base},
		ScopesSupported:        []string{"mcp"},
		BearerMethodsSupported: []string{"header"},
		ResourceName:           "Nightshift",
	}
	prmHandler := withCORS(mcpauth.ProtectedResourceMetadataHandler(prm))
	mux.Handle("GET /.well-known/oauth-protected-resource", prmHandler)
	mux.Handle("OPTIONS /.well-known/oauth-protected-resource", prmHandler)
	mux.Handle("GET /.well-known/oauth-protected-resource/mcp", prmHandler)
	mux.Handle("OPTIONS /.well-known/oauth-protected-resource/mcp", prmHandler)

	mux.Handle("GET /.well-known/oauth-authorization-server", withCORS(http.HandlerFunc(h.handleAuthServerMetadata)))
	mux.Handle("OPTIONS /.well-known/oauth-authorization-server", withCORS(http.HandlerFunc(noopCORS)))

	mux.Handle("POST /oauth/register", withCORS(http.HandlerFunc(h.handleRegister)))
	mux.Handle("OPTIONS /oauth/register", withCORS(http.HandlerFunc(noopCORS)))

	mux.HandleFunc("GET /oauth/authorize", h.handleAuthorizeGet)
	mux.HandleFunc("POST /oauth/authorize", h.handleAuthorizePost)

	mux.Handle("POST /oauth/token", withCORS(http.HandlerFunc(h.handleToken)))
	mux.Handle("OPTIONS /oauth/token", withCORS(http.HandlerFunc(noopCORS)))
}

func noopCORS(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusNoContent)
}

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Accept")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (h *MCPOAuthHandler) handleAuthServerMetadata(w http.ResponseWriter, _ *http.Request) {
	base := h.baseURL()
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                base,
		"authorization_endpoint":                base + "/oauth/authorize",
		"token_endpoint":                        base + "/oauth/token",
		"registration_endpoint":                 base + "/oauth/register",
		"response_types_supported":              []string{"code"},
		"grant_types_supported":                 []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":      []string{"S256"},
		"token_endpoint_auth_methods_supported": []string{"none"},
		"scopes_supported":                      []string{"mcp"},
	})
}

func (h *MCPOAuthHandler) handleRegister(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ClientName   string   `json:"client_name"`
		RedirectURIs []string `json:"redirect_uris"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<16)).Decode(&req); err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_client_metadata", "invalid JSON body")
		return
	}
	if len(req.RedirectURIs) == 0 {
		writeOAuthError(w, http.StatusBadRequest, "invalid_redirect_uri", "redirect_uris is required")
		return
	}
	for _, u := range req.RedirectURIs {
		if err := ValidateRedirectURI(u); err != nil {
			writeOAuthError(w, http.StatusBadRequest, "invalid_redirect_uri", err.Error())
			return
		}
	}
	name := strings.TrimSpace(req.ClientName)
	if name == "" {
		name = "MCP Client"
	}
	clientID, iat, err := h.Sessions.MintClientID(name, req.RedirectURIs)
	if err != nil {
		writeOAuthError(w, http.StatusInternalServerError, "server_error", "failed to register client")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"client_id":                  clientID,
		"client_name":                name,
		"redirect_uris":              req.RedirectURIs,
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
		"client_id_issued_at":        iat,
	})
}

func (h *MCPOAuthHandler) validateAuthorizeParams(q url.Values) (client *RegisteredClientClaims, errMsg string) {
	if q.Get("response_type") != "code" {
		return nil, "response_type must be code"
	}
	clientID := q.Get("client_id")
	c, err := h.Sessions.VerifyClientID(clientID)
	if err != nil {
		return nil, "invalid client_id"
	}
	redirectURI := q.Get("redirect_uri")
	if redirectURI == "" {
		return nil, "redirect_uri is required"
	}
	if !MatchRedirectURI(c.RedirectURIs, redirectURI) {
		return nil, "redirect_uri does not match registered client"
	}
	if q.Get("code_challenge") == "" || q.Get("code_challenge_method") != "S256" {
		return nil, "PKCE S256 code_challenge is required"
	}
	return c, ""
}

func (h *MCPOAuthHandler) handleAuthorizeGet(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	client, errMsg := h.validateAuthorizeParams(q)
	if errMsg != "" {
		http.Error(w, errMsg, http.StatusBadRequest)
		return
	}

	id, err := h.Sessions.Authenticate(r)
	if err != nil {
		// Save relative authorize URL and bounce through Keycloak SSO.
		next := "/oauth/authorize?" + r.URL.RawQuery
		http.SetCookie(w, &http.Cookie{
			Name:     postLoginNextCookieName,
			Value:    url.QueryEscape(next),
			Path:     "/auth/oidc/callback",
			HttpOnly: true,
			Secure:   h.Secure,
			SameSite: http.SameSiteLaxMode,
			MaxAge:   600,
		})
		http.Redirect(w, r, "/auth/oidc/login", http.StatusFound)
		return
	}

	csrf := randomToken(24)
	http.SetCookie(w, &http.Cookie{
		Name:     oauthCSRFCookieName,
		Value:    csrf,
		Path:     "/oauth/authorize",
		HttpOnly: true,
		Secure:   h.Secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   600,
	})
	scope := strings.TrimSpace(q.Get("scope"))
	if scope == "" {
		scope = "mcp"
	}
	view := struct {
		ClientName    string
		UserName      string
		UserEmail     string
		UserRole      string
		Scope         string
		CSRF          string
		ClientID      string
		RedirectURI   string
		State         string
		CodeChallenge string
		Resource      string
	}{
		ClientName:    client.Name,
		UserName:      id.Name,
		UserEmail:     id.Email,
		UserRole:      string(id.Role),
		Scope:         scope,
		CSRF:          csrf,
		ClientID:      q.Get("client_id"),
		RedirectURI:   q.Get("redirect_uri"),
		State:         q.Get("state"),
		CodeChallenge: q.Get("code_challenge"),
		Resource:      q.Get("resource"),
	}
	var buf bytes.Buffer
	if err := authorizeTmpl.Execute(&buf, view); err != nil {
		http.Error(w, "failed to render consent page", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = buf.WriteTo(w)
}

func (h *MCPOAuthHandler) handleAuthorizePost(w http.ResponseWriter, r *http.Request) {
	id, err := h.Sessions.Authenticate(r)
	if err != nil {
		http.Error(w, "unauthenticated", http.StatusUnauthorized)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form", http.StatusBadRequest)
		return
	}
	csrfCookie, err := r.Cookie(oauthCSRFCookieName)
	http.SetCookie(w, &http.Cookie{
		Name:     oauthCSRFCookieName,
		Value:    "",
		Path:     "/oauth/authorize",
		HttpOnly: true,
		Secure:   h.Secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
	if err != nil || csrfCookie.Value == "" || r.FormValue("csrf") != csrfCookie.Value {
		http.Error(w, "invalid CSRF token", http.StatusForbidden)
		return
	}

	clientID := r.FormValue("client_id")
	redirectURI := r.FormValue("redirect_uri")
	state := r.FormValue("state")
	codeChallenge := r.FormValue("code_challenge")
	resource := r.FormValue("resource")
	scope := strings.TrimSpace(r.FormValue("scope"))
	if scope == "" {
		scope = "mcp"
	}

	client, err := h.Sessions.VerifyClientID(clientID)
	if err != nil || !MatchRedirectURI(client.RedirectURIs, redirectURI) || codeChallenge == "" {
		http.Error(w, "invalid authorization request", http.StatusBadRequest)
		return
	}

	dest, err := url.Parse(redirectURI)
	if err != nil {
		http.Error(w, "invalid redirect_uri", http.StatusBadRequest)
		return
	}
	rq := dest.Query()
	if state != "" {
		rq.Set("state", state)
	}

	if r.FormValue("decision") != "approve" {
		rq.Set("error", "access_denied")
		dest.RawQuery = rq.Encode()
		http.Redirect(w, r, dest.String(), http.StatusFound)
		return
	}

	code, err := h.Sessions.MintAuthCode(AuthCodeClaims{
		Sub:           id.Subject,
		ClientID:      clientID,
		RedirectURI:   redirectURI,
		CodeChallenge: codeChallenge,
		Resource:      resource,
		Scope:         scope,
	})
	if err != nil {
		http.Error(w, "failed to mint authorization code", http.StatusInternalServerError)
		return
	}
	rq.Set("code", code)
	dest.RawQuery = rq.Encode()
	http.Redirect(w, r, dest.String(), http.StatusFound)
}

func (h *MCPOAuthHandler) handleToken(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Pragma", "no-cache")
	params := make(map[string]string)
	if strings.Contains(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
		_ = json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<16)).Decode(&params)
	} else {
		if err := r.ParseForm(); err != nil {
			writeOAuthError(w, http.StatusBadRequest, "invalid_request", "invalid form body")
			return
		}
		for k, v := range r.PostForm {
			if len(v) > 0 {
				params[k] = v[0]
			}
		}
	}

	switch params["grant_type"] {
	case "authorization_code":
		code := params["code"]
		clientID := params["client_id"]
		redirectURI := params["redirect_uri"]
		verifier := params["code_verifier"]

		claims, err := h.Sessions.VerifyAuthCode(code)
		if err != nil {
			writeOAuthError(w, http.StatusBadRequest, "invalid_grant", err.Error())
			return
		}
		if claims.ClientID != clientID || (redirectURI != "" && claims.RedirectURI != redirectURI) {
			writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "client_id or redirect_uri mismatch")
			return
		}
		if !VerifyPKCES256(verifier, claims.CodeChallenge) {
			writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "PKCE verification failed")
			return
		}
		if !h.ensureReplay().consume(claims.JTI, claims.Exp) {
			writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "authorization code already used")
			return
		}
		if _, err := h.Store.GetUser(r.Context(), claims.Sub); err != nil {
			writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "user no longer exists")
			return
		}
		h.issueTokenResponse(w, claims.Sub, claims.ClientID, claims.Resource, claims.Scope)

	case "refresh_token":
		rt := params["refresh_token"]
		clientID := params["client_id"]
		claims, err := h.Sessions.VerifyOAuthRefreshToken(rt, clientID)
		if err != nil {
			writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "invalid or expired refresh token")
			return
		}
		if _, err := h.Store.GetUser(r.Context(), claims.Sub); err != nil {
			writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "user no longer exists")
			return
		}
		h.issueTokenResponse(w, claims.Sub, claims.ClientID, claims.Resource, claims.Scope)

	default:
		writeOAuthError(w, http.StatusBadRequest, "unsupported_grant_type", "supported: authorization_code, refresh_token")
	}
}

func (h *MCPOAuthHandler) issueTokenResponse(w http.ResponseWriter, sub, clientID, resource, scope string) {
	if scope == "" {
		scope = "mcp"
	}
	access, _, err := h.Sessions.MintOAuthAccessToken(sub, clientID, resource, scope)
	if err != nil {
		writeOAuthError(w, http.StatusInternalServerError, "server_error", "failed to issue access token")
		return
	}
	refresh, err := h.Sessions.MintOAuthRefreshToken(sub, clientID, resource, scope)
	if err != nil {
		writeOAuthError(w, http.StatusInternalServerError, "server_error", "failed to issue refresh token")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token":  access,
		"token_type":    "Bearer",
		"expires_in":    int(oauthAccessTTL.Seconds()),
		"refresh_token": refresh,
		"scope":         scope,
	})
}

func writeOAuthError(w http.ResponseWriter, status int, code, desc string) {
	writeJSON(w, status, map[string]string{
		"error":             code,
		"error_description": desc,
	})
}
