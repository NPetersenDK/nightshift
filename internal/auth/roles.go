package auth

import "strings"

// Role is a global Nightshift platform role mapped from OIDC claims.
type Role string

const (
	RoleAdmin  = Role("admin")
	RoleMember = Role("member")
	RoleDeny   = Role("deny")
)

// AccessDeniedError carries the denied user's OIDC claims for the denied page.
type AccessDeniedError struct {
	Username   string
	Name       string
	Email      string
	Subject    string
	Claim      string
	Values     []string
	RawIDToken string
}

func (e *AccessDeniedError) Error() string { return "no role assigned" }

// RoleMapping maps one OIDC claim value to one Nightshift role.
type RoleMapping struct {
	Value string
	Role  Role
}

// RoleMap resolves OIDC claim values into a global Nightshift role.
type RoleMap struct {
	Claim   string
	Map     []RoleMapping
	Default Role
}

// Resolve returns admin if any admin mapping matches, else the first match in order, else Default (deny if unset).
func (m RoleMap) Resolve(values []string) Role {
	set := make(map[string]struct{}, len(values))
	for _, v := range values {
		set[v] = struct{}{}
	}
	for _, e := range m.Map {
		if e.Role != RoleAdmin {
			continue
		}
		if _, ok := set[e.Value]; ok {
			return RoleAdmin
		}
	}
	for _, e := range m.Map {
		if _, ok := set[e.Value]; ok {
			return e.Role
		}
	}
	if m.Default != "" {
		return m.Default
	}
	return RoleDeny
}

// ParseRoleMap parses "claimValue=role,claimValue=role" pairs, skipping malformed entries.
func ParseRoleMap(s string) []RoleMapping {
	var out []RoleMapping
	for _, pair := range strings.Split(s, ",") {
		value, role, ok := strings.Cut(pair, "=")
		value, role = strings.TrimSpace(value), strings.TrimSpace(role)
		if !ok || value == "" || role == "" {
			continue
		}
		out = append(out, RoleMapping{Value: value, Role: Role(role)})
	}
	return out
}
