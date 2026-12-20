package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"nightshift/internal/store"
)

// GenerateAPIKey generates a new personal API key in the format "ns_<id>.<secretHex>".
// Only the SHA-256 hash of the full token is stored.
func GenerateAPIKey() (rawToken, keyID, prefix, keyHash string, err error) {
	idBytes := make([]byte, 6)
	if _, err = rand.Read(idBytes); err != nil {
		return "", "", "", "", err
	}
	secBytes := make([]byte, 20)
	if _, err = rand.Read(secBytes); err != nil {
		return "", "", "", "", err
	}
	keyID = hex.EncodeToString(idBytes)
	secret := hex.EncodeToString(secBytes)
	rawToken = fmt.Sprintf("ns_%s.%s", keyID, secret)
	prefix = fmt.Sprintf("ns_%s", keyID)
	keyHash = hashToken(rawToken)
	return rawToken, keyID, prefix, keyHash, nil
}

func hashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// AuthenticateBearer validates "Authorization: Bearer ns_<id>.<secret>" against stored API keys.
func AuthenticateBearer(ctx context.Context, s store.Store, authHeader string) (Identity, error) {
	scheme, token, ok := strings.Cut(strings.TrimSpace(authHeader), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return Identity{}, ErrUnauthenticated
	}
	token = strings.TrimSpace(token)
	if !strings.HasPrefix(token, "ns_") {
		return Identity{}, ErrUnauthenticated
	}
	left, _, ok := strings.Cut(token, ".")
	if !ok {
		return Identity{}, ErrUnauthenticated
	}
	keyID := strings.TrimPrefix(left, "ns_")
	if keyID == "" {
		return Identity{}, ErrUnauthenticated
	}
	key, err := s.GetAPIKey(ctx, keyID)
	if err != nil || key.Revoked {
		return Identity{}, ErrUnauthenticated
	}
	gotHash := hashToken(token)
	if subtle.ConstantTimeCompare([]byte(gotHash), []byte(key.KeyHash)) != 1 {
		return Identity{}, ErrUnauthenticated
	}
	u, err := s.GetUser(ctx, key.UserSub)
	if err != nil {
		return Identity{}, ErrUnauthenticated
	}
	go func() {
		_ = s.TouchAPIKey(context.Background(), keyID, time.Now().UTC())
	}()
	return Identity{
		Subject: u.Subject,
		Name:    u.Name,
		Email:   u.Email,
		Role:    Role(u.Role),
	}, nil
}
