package auth

import (
	"context"
	"fmt"
	"net/url"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// OIDCConfig configures any standard OIDC provider (Keycloak, Entra ID, etc.).
type OIDCConfig struct {
	Issuer       string
	ClientID     string
	ClientSecret string
	RedirectURL  string
	GroupsClaim  string
	Roles        RoleMap
}

// OIDCClaims holds normalized profile claims extracted from an ID token.
type OIDCClaims struct {
	Sub               string
	Name              string
	Email             string
	PreferredUsername string
	Groups            *[]string
}

// ExchangeResult is a verified, role-mapped OIDC login.
type ExchangeResult struct {
	Identity   Identity
	RawIDToken string
	Claims     OIDCClaims
}

// OIDC handles the Authorization Code + PKCE flow.
type OIDC struct {
	oauth         *oauth2.Config
	verifier      *oidc.IDTokenVerifier
	roles         RoleMap
	groupsClaim   string
	endSessionURL string
}

// NewOIDC discovers the provider metadata and constructs the OIDC client.
func NewOIDC(ctx context.Context, cfg OIDCConfig) (*OIDC, error) {
	provider, err := oidc.NewProvider(ctx, cfg.Issuer)
	if err != nil {
		return nil, fmt.Errorf("oidc discovery: %w", err)
	}
	var disc struct {
		EndSessionEndpoint string `json:"end_session_endpoint"`
	}
	_ = provider.Claims(&disc)
	return &OIDC{
		oauth: &oauth2.Config{
			ClientID:     cfg.ClientID,
			ClientSecret: cfg.ClientSecret,
			RedirectURL:  cfg.RedirectURL,
			Endpoint:     provider.Endpoint(),
			Scopes:       []string{oidc.ScopeOpenID, "profile", "email"},
		},
		verifier:      provider.Verifier(&oidc.Config{ClientID: cfg.ClientID}),
		roles:         cfg.Roles,
		groupsClaim:   cfg.GroupsClaim,
		endSessionURL: disc.EndSessionEndpoint,
	}, nil
}

// LogoutURL returns the RP-initiated logout URL, or "" if the provider does not advertise one.
func (o *OIDC) LogoutURL(rawIDToken, postLogoutRedirect string) string {
	if o.endSessionURL == "" {
		return ""
	}
	q := url.Values{}
	if rawIDToken != "" {
		q.Set("id_token_hint", rawIDToken)
	}
	if postLogoutRedirect != "" {
		q.Set("post_logout_redirect_uri", postLogoutRedirect)
		q.Set("client_id", o.oauth.ClientID)
	}
	if len(q) == 0 {
		return o.endSessionURL
	}
	return o.endSessionURL + "?" + q.Encode()
}

// AuthCodeURL returns the provider authorization URL with nonce and PKCE S256 challenge.
func (o *OIDC) AuthCodeURL(state, idpHint, redirectURI, nonce, pkceVerifier string) string {
	opts := make([]oauth2.AuthCodeOption, 0, 4)
	if idpHint != "" {
		opts = append(opts, oauth2.SetAuthURLParam("kc_idp_hint", idpHint))
	}
	if redirectURI != "" {
		opts = append(opts, oauth2.SetAuthURLParam("redirect_uri", redirectURI))
	}
	opts = append(opts, oidc.Nonce(nonce), oauth2.S256ChallengeOption(pkceVerifier))
	return o.oauth.AuthCodeURL(state, opts...)
}

// Exchange exchanges the authorization code, verifies the ID token + nonce, and maps roles.
func (o *OIDC) Exchange(ctx context.Context, code, redirectURI, expectedNonce, pkceVerifier string) (ExchangeResult, error) {
	if expectedNonce == "" || pkceVerifier == "" {
		return ExchangeResult{}, fmt.Errorf("login flow is missing nonce or PKCE verifier")
	}
	opts := []oauth2.AuthCodeOption{oauth2.VerifierOption(pkceVerifier)}
	if redirectURI != "" {
		opts = append(opts, oauth2.SetAuthURLParam("redirect_uri", redirectURI))
	}
	tok, err := o.oauth.Exchange(ctx, code, opts...)
	if err != nil {
		return ExchangeResult{}, fmt.Errorf("token exchange: %w", err)
	}
	rawID, ok := tok.Extra("id_token").(string)
	if !ok {
		return ExchangeResult{}, fmt.Errorf("no id_token in response")
	}
	idToken, err := o.verifier.Verify(ctx, rawID)
	if err != nil {
		return ExchangeResult{}, fmt.Errorf("verify id_token: %w", err)
	}
	if idToken.Nonce != expectedNonce {
		return ExchangeResult{}, fmt.Errorf("id_token nonce mismatch")
	}
	var claims map[string]any
	if err := idToken.Claims(&claims); err != nil {
		return ExchangeResult{}, err
	}
	return o.resolve(idToken.Subject, rawID, claims)
}

func (o *OIDC) resolve(subject, rawID string, claims map[string]any) (ExchangeResult, error) {
	name := stringClaim(claims, "name")
	email := stringClaim(claims, "email")
	username := stringClaim(claims, "preferred_username")
	if email == "" {
		email = username
	}
	if name == "" {
		name = email
	}
	roleValues := stringSliceClaim(claims, o.roles.Claim)
	role := o.roles.Resolve(roleValues)
	if role == RoleDeny {
		return ExchangeResult{}, &AccessDeniedError{
			Username:   username,
			Name:       stringClaim(claims, "name"),
			Email:      stringClaim(claims, "email"),
			Subject:    subject,
			Claim:      o.roles.Claim,
			Values:     roleValues,
			RawIDToken: rawID,
		}
	}
	out := ExchangeResult{
		Identity: Identity{
			Subject: subject,
			Name:    name,
			Email:   email,
			Role:    role,
		},
		RawIDToken: rawID,
		Claims: OIDCClaims{
			Sub:               subject,
			Name:              name,
			Email:             email,
			PreferredUsername: username,
		},
	}
	if o.groupsClaim != "" {
		if _, present := claims[o.groupsClaim]; present {
			g := stringSliceClaim(claims, o.groupsClaim)
			if g == nil {
				g = []string{}
			}
			out.Claims.Groups = &g
		}
	}
	return out, nil
}

func stringClaim(m map[string]any, key string) string {
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}

func stringSliceClaim(m map[string]any, key string) []string {
	switch raw := m[key].(type) {
	case []any:
		out := make([]string, 0, len(raw))
		for _, v := range raw {
			if s, ok := v.(string); ok {
				out = append(out, s)
			}
		}
		return out
	case string:
		return []string{raw}
	default:
		return nil
	}
}
