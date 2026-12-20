package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// ErrUnauthenticated indicates missing, invalid, or expired credentials.
var ErrUnauthenticated = errors.New("unauthenticated")

// Identity represents an authenticated Nightshift user.
type Identity struct {
	Subject string `json:"subject"`
	Name    string `json:"name"`
	Email   string `json:"email"`
	Role    Role   `json:"role"`
}

const (
	SessionCookieName = "nightshift_session"
	sessionTTL        = 12 * time.Hour
)

// Manager issues and verifies HMAC-SHA256 session cookies and scoped container run tokens.
type Manager struct {
	Key    []byte
	Secure bool
}

type sessionClaims struct {
	Sub   string `json:"sub"`
	Name  string `json:"name"`
	Email string `json:"email"`
	Role  string `json:"role"`
	Exp   int64  `json:"exp"`
}

// RunClaims scopes a container callback token to a single run and work item.
type RunClaims struct {
	RunID      string `json:"runId"`
	TeamID     string `json:"teamId"`
	ItemNumber int64  `json:"itemNumber"`
	Exp        int64  `json:"exp"`
}

func (m *Manager) Issue(w http.ResponseWriter, id Identity) error {
	c := sessionClaims{
		Sub:   id.Subject,
		Name:  id.Name,
		Email: id.Email,
		Role:  string(id.Role),
		Exp:   time.Now().Add(sessionTTL).Unix(),
	}
	payload, err := json.Marshal(c)
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    m.sign(payload),
		Path:     "/",
		HttpOnly: true,
		Secure:   m.Secure,
		SameSite: http.SameSiteLaxMode,
		Expires:  time.Now().Add(sessionTTL),
	})
	return nil
}

func (m *Manager) Clear(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   m.Secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

func (m *Manager) Authenticate(r *http.Request) (Identity, error) {
	cookie, err := r.Cookie(SessionCookieName)
	if err != nil {
		return Identity{}, ErrUnauthenticated
	}
	var c sessionClaims
	if err := m.verify(cookie.Value, &c); err != nil {
		return Identity{}, ErrUnauthenticated
	}
	if time.Now().Unix() > c.Exp {
		return Identity{}, ErrUnauthenticated
	}
	return Identity{Subject: c.Sub, Name: c.Name, Email: c.Email, Role: Role(c.Role)}, nil
}

// MintRunToken creates a signed bearer token usable only by an agent container for one run.
func (m *Manager) MintRunToken(runID, teamID string, itemNumber int64, ttl time.Duration) (string, error) {
	if ttl <= 0 {
		ttl = 8 * time.Hour
	}
	c := RunClaims{
		RunID:      runID,
		TeamID:     teamID,
		ItemNumber: itemNumber,
		Exp:        time.Now().Add(ttl).Unix(),
	}
	payload, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	return m.sign(payload), nil
}

// VerifyRunToken validates a container run token.
func (m *Manager) VerifyRunToken(token string) (*RunClaims, error) {
	var c RunClaims
	if err := m.verify(token, &c); err != nil {
		return nil, err
	}
	if time.Now().Unix() > c.Exp {
		return nil, errors.New("run token expired")
	}
	if c.RunID == "" || c.TeamID == "" || c.ItemNumber <= 0 {
		return nil, errors.New("invalid run claims")
	}
	return &c, nil
}

func (m *Manager) sign(payload []byte) string {
	mac := hmac.New(sha256.New, m.Key)
	mac.Write(payload)
	sig := mac.Sum(nil)
	return base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func (m *Manager) verify(token string, out any) error {
	payloadB64, sigB64, ok := strings.Cut(token, ".")
	if !ok || payloadB64 == "" || sigB64 == "" {
		return fmt.Errorf("malformed token")
	}
	payload, err := base64.RawURLEncoding.Strict().DecodeString(payloadB64)
	if err != nil {
		return err
	}
	sig, err := base64.RawURLEncoding.Strict().DecodeString(sigB64)
	if err != nil {
		return err
	}
	mac := hmac.New(sha256.New, m.Key)
	mac.Write(payload)
	if subtle.ConstantTimeCompare(sig, mac.Sum(nil)) != 1 {
		return fmt.Errorf("bad signature")
	}
	return json.Unmarshal(payload, out)
}
