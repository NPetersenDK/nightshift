package auth

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	prefixClientID = "ns_cid_"
	prefixAuthCode = "ns_code_"
	prefixAccess   = "ns_oat_"
	prefixRefresh  = "ns_ort_"

	oauthCodeTTL    = 2 * time.Minute
	oauthAccessTTL  = 1 * time.Hour
	oauthRefreshTTL = 30 * 24 * time.Hour
)

// RegisteredClientClaims is encoded inside a stateless RFC 7591 client_id.
type RegisteredClientClaims struct {
	Name         string   `json:"name"`
	RedirectURIs []string `json:"uris"`
	IssuedAt     int64    `json:"iat"`
}

// AuthCodeClaims is encoded inside a short-lived PKCE authorization code.
type AuthCodeClaims struct {
	Sub           string `json:"sub"`
	ClientID      string `json:"cid"`
	RedirectURI   string `json:"uri"`
	CodeChallenge string `json:"cc"`
	Resource      string `json:"res,omitempty"`
	Scope         string `json:"scope"`
	JTI           string `json:"jti"`
	Exp           int64  `json:"exp"`
}

// OAuthTokenClaims is encoded inside an MCP OAuth access or refresh token.
type OAuthTokenClaims struct {
	Type     string `json:"typ"` // "access" or "refresh"
	Sub      string `json:"sub"`
	ClientID string `json:"cid"`
	Resource string `json:"res,omitempty"`
	Scope    string `json:"scope"`
	Exp      int64  `json:"exp"`
}

var allowedCustomSchemes = map[string]bool{
	"cursor":          true,
	"vscode":          true,
	"vscode-insiders": true,
	"antigravity":     true,
	"claude":          true,
	"windsurf":        true,
}

func isLoopbackHost(host string) bool {
	h := strings.ToLower(host)
	if h == "localhost" || h == "127.0.0.1" || h == "::1" {
		return true
	}
	if ip := net.ParseIP(h); ip != nil && ip.IsLoopback() {
		return true
	}
	return false
}

// ValidateRedirectURI ensures an OAuth redirect URI is safe (HTTPS, loopback HTTP, or allowed desktop scheme).
func ValidateRedirectURI(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return errors.New("redirect_uri is empty")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid redirect_uri: %w", err)
	}
	if u.Fragment != "" {
		return errors.New("redirect_uri must not contain a fragment")
	}
	scheme := strings.ToLower(u.Scheme)
	switch {
	case scheme == "https":
		if u.Host == "" {
			return errors.New("https redirect_uri requires a host")
		}
		return nil
	case scheme == "http":
		if !isLoopbackHost(u.Hostname()) {
			return errors.New("http redirect_uri is only allowed for loopback addresses")
		}
		return nil
	case allowedCustomSchemes[scheme]:
		return nil
	default:
		return fmt.Errorf("unsupported redirect_uri scheme %q", scheme)
	}
}

// MatchRedirectURI matches a candidate redirect URI against registered URIs,
// allowing ephemeral loopback port differences per RFC 8252 §7.3.
func MatchRedirectURI(registered []string, candidate string) bool {
	candURL, err := url.Parse(candidate)
	if err != nil || candURL.Fragment != "" {
		return false
	}
	candLoopback := strings.EqualFold(candURL.Scheme, "http") && isLoopbackHost(candURL.Hostname())
	for _, r := range registered {
		if r == candidate {
			return true
		}
		if !candLoopback {
			continue
		}
		regURL, err := url.Parse(r)
		if err != nil {
			continue
		}
		if strings.EqualFold(regURL.Scheme, "http") &&
			strings.EqualFold(regURL.Hostname(), candURL.Hostname()) &&
			regURL.Path == candURL.Path {
			return true
		}
	}
	return false
}

// VerifyPKCES256 validates a PKCE S256 code_verifier against a code_challenge.
func VerifyPKCES256(verifier, challenge string) bool {
	if len(verifier) < 43 || len(verifier) > 128 || challenge == "" {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	got := base64.RawURLEncoding.EncodeToString(sum[:])
	return subtle.ConstantTimeCompare([]byte(got), []byte(challenge)) == 1
}

// MintClientID encodes and signs a dynamically registered MCP client definition.
func (m *Manager) MintClientID(name string, redirectURIs []string) (string, int64, error) {
	iat := time.Now().UTC().Unix()
	payload, err := json.Marshal(RegisteredClientClaims{
		Name:         name,
		RedirectURIs: redirectURIs,
		IssuedAt:     iat,
	})
	if err != nil {
		return "", 0, err
	}
	return prefixClientID + m.sign(payload), iat, nil
}

// VerifyClientID verifies a stateless dynamically registered client_id.
func (m *Manager) VerifyClientID(clientID string) (*RegisteredClientClaims, error) {
	raw, ok := strings.CutPrefix(clientID, prefixClientID)
	if !ok {
		return nil, errors.New("unknown client_id")
	}
	var c RegisteredClientClaims
	if err := m.verify(raw, &c); err != nil {
		return nil, fmt.Errorf("invalid client_id: %w", err)
	}
	if len(c.RedirectURIs) == 0 {
		return nil, errors.New("client has no redirect_uris")
	}
	return &c, nil
}

// MintAuthCode creates a short-lived signed authorization code bound to PKCE and client.
func (m *Manager) MintAuthCode(c AuthCodeClaims) (string, error) {
	if c.JTI == "" {
		c.JTI = randomToken(16)
	}
	if c.Exp == 0 {
		c.Exp = time.Now().UTC().Add(oauthCodeTTL).Unix()
	}
	payload, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	return prefixAuthCode + m.sign(payload), nil
}

// VerifyAuthCode validates signature and expiry of an authorization code.
func (m *Manager) VerifyAuthCode(code string) (*AuthCodeClaims, error) {
	raw, ok := strings.CutPrefix(code, prefixAuthCode)
	if !ok {
		return nil, errors.New("invalid authorization code")
	}
	var c AuthCodeClaims
	if err := m.verify(raw, &c); err != nil {
		return nil, errors.New("invalid authorization code")
	}
	if time.Now().UTC().Unix() > c.Exp {
		return nil, errors.New("authorization code expired")
	}
	if c.Sub == "" || c.ClientID == "" || c.CodeChallenge == "" || c.JTI == "" {
		return nil, errors.New("incomplete authorization code claims")
	}
	return &c, nil
}

// MintOAuthAccessToken signs an MCP OAuth access token (1h TTL).
func (m *Manager) MintOAuthAccessToken(sub, clientID, resource, scope string) (string, time.Time, error) {
	exp := time.Now().UTC().Add(oauthAccessTTL)
	payload, err := json.Marshal(OAuthTokenClaims{
		Type:     "access",
		Sub:      sub,
		ClientID: clientID,
		Resource: resource,
		Scope:    scope,
		Exp:      exp.Unix(),
	})
	if err != nil {
		return "", time.Time{}, err
	}
	return prefixAccess + m.sign(payload), exp, nil
}

// VerifyOAuthAccessToken validates signature, type, expiry, and optional resource audience.
func (m *Manager) VerifyOAuthAccessToken(token, expectedResource string) (*OAuthTokenClaims, error) {
	raw, ok := strings.CutPrefix(token, prefixAccess)
	if !ok {
		return nil, ErrUnauthenticated
	}
	var c OAuthTokenClaims
	if err := m.verify(raw, &c); err != nil {
		return nil, ErrUnauthenticated
	}
	if c.Type != "access" || c.Sub == "" || time.Now().UTC().Unix() > c.Exp {
		return nil, ErrUnauthenticated
	}
	if c.Resource != "" && expectedResource != "" {
		got := strings.TrimRight(c.Resource, "/")
		want := strings.TrimRight(expectedResource, "/")
		base := strings.TrimSuffix(want, "/mcp")
		if got != want && got != base {
			return nil, ErrUnauthenticated
		}
	}
	return &c, nil
}

// MintOAuthRefreshToken signs an MCP OAuth refresh token (30d TTL).
func (m *Manager) MintOAuthRefreshToken(sub, clientID, resource, scope string) (string, error) {
	payload, err := json.Marshal(OAuthTokenClaims{
		Type:     "refresh",
		Sub:      sub,
		ClientID: clientID,
		Resource: resource,
		Scope:    scope,
		Exp:      time.Now().UTC().Add(oauthRefreshTTL).Unix(),
	})
	if err != nil {
		return "", err
	}
	return prefixRefresh + m.sign(payload), nil
}

// VerifyOAuthRefreshToken validates signature, type, expiry, and client binding.
func (m *Manager) VerifyOAuthRefreshToken(token, clientID string) (*OAuthTokenClaims, error) {
	raw, ok := strings.CutPrefix(token, prefixRefresh)
	if !ok {
		return nil, ErrUnauthenticated
	}
	var c OAuthTokenClaims
	if err := m.verify(raw, &c); err != nil {
		return nil, ErrUnauthenticated
	}
	if c.Type != "refresh" || c.Sub == "" || time.Now().UTC().Unix() > c.Exp {
		return nil, ErrUnauthenticated
	}
	if clientID != "" && c.ClientID != clientID {
		return nil, ErrUnauthenticated
	}
	return &c, nil
}

// codeReplayGuard prevents authorization codes from being exchanged twice on the same replica.
type codeReplayGuard struct {
	mu   sync.Mutex
	used map[string]int64
}

func newCodeReplayGuard() *codeReplayGuard {
	return &codeReplayGuard{used: make(map[string]int64)}
}

// consume returns true on first use of jti, false if already consumed.
func (g *codeReplayGuard) consume(jti string, exp int64) bool {
	now := time.Now().UTC().Unix()
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.used) > 256 {
		for k, v := range g.used {
			if v < now {
				delete(g.used, k)
			}
		}
	}
	if _, seen := g.used[jti]; seen {
		return false
	}
	g.used[jti] = exp
	return true
}
