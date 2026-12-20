package auth

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/oauth2"

	"nightshift/internal/config"
	"nightshift/internal/store"
)

const (
	stateCookieName   = "ns_oidc_state"
	nonceCookieName   = "ns_oidc_nonce"
	pkceCookieName    = "ns_oidc_pkce"
	idTokenCookieName = "ns_id_token"
)

// Handler serves /auth/* routes for pure Keycloak/OIDC authentication.
type Handler struct {
	OIDC      *OIDC
	Sessions  *Manager
	Store     store.Store
	Providers []config.LoginProvider
	PublicURL string
	Secure    bool
}

// Register mounts the /auth/* HTTP handlers onto mux.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /auth/providers", h.handleProviders)
	mux.HandleFunc("GET /auth/oidc/login", h.handleLogin)
	mux.HandleFunc("GET /auth/oidc/callback", h.handleCallback)
	mux.HandleFunc("GET /auth/logout", h.handleLogout)
	mux.HandleFunc("GET /auth/me", h.handleMe)
}

func (h *Handler) handleProviders(w http.ResponseWriter, _ *http.Request) {
	if h.OIDC == nil {
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "oidc is not configured"})
		return
	}
	providers := h.Providers
	if providers == nil {
		providers = []config.LoginProvider{}
	}
	writeJSON(w, http.StatusOK, providers)
}

func (h *Handler) handleLogin(w http.ResponseWriter, r *http.Request) {
	if h.OIDC == nil {
		slog.Error("oidc login requested but NIGHTSHIFT_OIDC_ISSUER is not configured")
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "OIDC authentication is not configured"})
		return
	}
	state := randomToken(24)
	nonce := randomToken(24)
	pkce := oauth2.GenerateVerifier()
	h.setTempCookie(w, stateCookieName, state)
	h.setTempCookie(w, nonceCookieName, nonce)
	h.setTempCookie(w, pkceCookieName, pkce)

	redirectURI := h.callbackURL(r)
	hint := strings.TrimSpace(r.URL.Query().Get("hint"))
	http.Redirect(w, r, h.OIDC.AuthCodeURL(state, hint, redirectURI, nonce, pkce), http.StatusFound)
}

func (h *Handler) handleCallback(w http.ResponseWriter, r *http.Request) {
	if h.OIDC == nil {
		http.Error(w, "OIDC is not configured", http.StatusServiceUnavailable)
		return
	}
	if errMsg := r.URL.Query().Get("error"); errMsg != "" {
		slog.Warn("oidc callback returned error", "error", errMsg, "desc", r.URL.Query().Get("error_description"))
		http.Error(w, "sign-in failed: "+errMsg, http.StatusUnauthorized)
		return
	}
	stateCookie, err1 := r.Cookie(stateCookieName)
	nonceCookie, err2 := r.Cookie(nonceCookieName)
	pkceCookie, err3 := r.Cookie(pkceCookieName)
	h.clearCookie(w, stateCookieName)
	h.clearCookie(w, nonceCookieName)
	h.clearCookie(w, pkceCookieName)

	if err1 != nil || err2 != nil || err3 != nil || stateCookie.Value == "" || r.URL.Query().Get("state") != stateCookie.Value {
		http.Error(w, "invalid login state", http.StatusBadRequest)
		return
	}
	code := r.URL.Query().Get("code")
	if code == "" {
		http.Error(w, "missing authorization code", http.StatusBadRequest)
		return
	}

	res, err := h.OIDC.Exchange(r.Context(), code, h.callbackURL(r), nonceCookie.Value, pkceCookie.Value)
	if err != nil {
		var denied *AccessDeniedError
		if errors.As(err, &denied) {
			logoutURL := h.OIDC.LogoutURL(denied.RawIDToken, h.PublicURL)
			renderDenied(w, denied, logoutURL)
			return
		}
		slog.Error("oidc exchange failed", "err", err)
		http.Error(w, "authentication failed", http.StatusUnauthorized)
		return
	}

	// Upsert user preserving existing encrypted tokens and preferences.
	user, err := h.Store.GetUser(r.Context(), res.Identity.Subject)
	if err != nil {
		user = &store.User{
			Subject:      res.Identity.Subject,
			SessionLimit: 0.90,
			WeekLimit:    0.95,
			CreatedAt:    time.Now().UTC(),
		}
	}
	user.Name = res.Identity.Name
	user.Email = res.Claims.Email
	user.PreferredUsername = res.Claims.PreferredUsername
	user.Role = string(res.Identity.Role)
	user.LastSeenAt = time.Now().UTC()
	if err := h.Store.UpsertUser(r.Context(), user); err != nil {
		slog.Error("upsert user failed", "err", err)
		http.Error(w, "failed to save user profile", http.StatusInternalServerError)
		return
	}
	if err := h.Store.LinkPendingMemberships(r.Context(), user); err != nil {
		slog.Warn("link pending memberships failed", "err", err)
	}
	if res.Claims.Groups != nil {
		if err := h.Store.SyncUserOIDCGroups(r.Context(), user, *res.Claims.Groups); err != nil {
			slog.Warn("sync oidc groups failed", "err", err)
		}
	}

	if err := h.Sessions.Issue(w, res.Identity); err != nil {
		http.Error(w, "failed to create session", http.StatusInternalServerError)
		return
	}
	if res.RawIDToken != "" && len(res.RawIDToken) < 3800 {
		http.SetCookie(w, &http.Cookie{
			Name:     idTokenCookieName,
			Value:    res.RawIDToken,
			Path:     "/auth/logout",
			HttpOnly: true,
			Secure:   h.Secure,
			SameSite: http.SameSiteLaxMode,
			Expires:  time.Now().Add(sessionTTL),
		})
	}
	dest := "/"
	if c, err := r.Cookie(postLoginNextCookieName); err == nil {
		h.clearCookie(w, postLoginNextCookieName)
		if unescaped, err := url.QueryUnescape(c.Value); err == nil &&
			strings.HasPrefix(unescaped, "/oauth/authorize?") &&
			!strings.HasPrefix(unescaped, "//") {
			dest = unescaped
		}
	}
	http.Redirect(w, r, dest, http.StatusFound)
}

func (h *Handler) handleLogout(w http.ResponseWriter, r *http.Request) {
	var rawID string
	if c, err := r.Cookie(idTokenCookieName); err == nil {
		rawID = c.Value
	}
	h.Sessions.Clear(w)
	http.SetCookie(w, &http.Cookie{
		Name:     idTokenCookieName,
		Value:    "",
		Path:     "/auth/logout",
		HttpOnly: true,
		Secure:   h.Secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
	if h.OIDC != nil {
		if u := h.OIDC.LogoutURL(rawID, h.PublicURL); u != "" {
			http.Redirect(w, r, u, http.StatusFound)
			return
		}
	}
	http.Redirect(w, r, "/", http.StatusFound)
}

func (h *Handler) handleMe(w http.ResponseWriter, r *http.Request) {
	id, err := h.AuthenticateRequest(r)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return
	}
	u, err := h.Store.GetUser(r.Context(), id.Subject)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "user not found"})
		return
	}
	var teams []*store.Team
	if id.Role == RoleAdmin {
		teams, _ = h.Store.ListTeams(r.Context())
	} else {
		teams, _ = h.Store.ListUserTeams(r.Context(), id.Subject)
	}
	if teams == nil {
		teams = []*store.Team{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"subject":             u.Subject,
		"name":                u.Name,
		"email":               u.Email,
		"role":                u.Role,
		"hasClaudeToken":      u.HasClaudeToken(),
		"hasGHToken":          u.HasGHToken(),
		"hasCopilotToken":     u.HasCopilotToken(),
		"hasAntigravityToken": u.HasAntigravityToken(),
		"defaultAgent":        u.PreferredAgent(),
		"defaultModel":        u.DefaultModel,
		"gitName":             u.GitName,
		"gitEmail":            u.GitEmail,
		"sessionLimit":        u.SessionLimit,
		"weekLimit":           u.WeekLimit,
		"teams":               teams,
	})
}

// AuthenticateRequest accepts either a valid session cookie or a Bearer Personal API Key.
func (h *Handler) AuthenticateRequest(r *http.Request) (Identity, error) {
	if authz := r.Header.Get("Authorization"); authz != "" {
		return AuthenticateBearer(r.Context(), h.Store, authz)
	}
	return h.Sessions.Authenticate(r)
}

func (h *Handler) callbackURL(r *http.Request) string {
	if h.OIDC != nil && h.OIDC.oauth.RedirectURL != "" {
		return h.OIDC.oauth.RedirectURL
	}
	if h.PublicURL != "" {
		return strings.TrimRight(h.PublicURL, "/") + "/auth/oidc/callback"
	}
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	return scheme + "://" + r.Host + "/auth/oidc/callback"
}

func (h *Handler) setTempCookie(w http.ResponseWriter, name, value string) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/auth/oidc/callback",
		HttpOnly: true,
		Secure:   h.Secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   600,
	})
}

func (h *Handler) clearCookie(w http.ResponseWriter, name string) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    "",
		Path:     "/auth/oidc/callback",
		HttpOnly: true,
		Secure:   h.Secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

func randomToken(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
