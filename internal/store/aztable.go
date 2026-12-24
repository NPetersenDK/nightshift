package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
	"github.com/Azure/azure-sdk-for-go/sdk/data/aztables"
)

// AzureTableStore persists Nightshift data in Azure Storage Account Tables.
// Chat transcripts are never stored here; only execution metadata is persisted in Runs.
type AzureTableStore struct {
	users       *aztables.Client
	teams       *aztables.Client
	members     *aztables.Client
	sprints     *aztables.Client
	items       *aztables.Client
	runs        *aztables.Client
	apiKeys     *aztables.Client
	whiteboards *aztables.Client
	wbElements  *aztables.Client
}

// NewAzureTableStore connects to Azure Table Storage (or Azurite) and ensures all tables exist.
func NewAzureTableStore(ctx context.Context, connStr, endpoint, prefix string) (*AzureTableStore, error) {
	if prefix == "" {
		prefix = "nightshift"
	}
	var svc *aztables.ServiceClient
	var err error
	if connStr != "" {
		svc, err = aztables.NewServiceClientFromConnectionString(connStr, nil)
	} else {
		cred, cerr := azidentity.NewDefaultAzureCredential(nil)
		if cerr != nil {
			return nil, fmt.Errorf("azure default credential: %w", cerr)
		}
		svc, err = aztables.NewServiceClient(endpoint, cred, nil)
	}
	if err != nil {
		return nil, fmt.Errorf("aztables client: %w", err)
	}

	ensure := func(suffix string) (*aztables.Client, error) {
		name := prefix + suffix
		c := svc.NewClient(name)
		if _, err := c.CreateTable(ctx, nil); err != nil {
			var respErr *azcore.ResponseError
			if !errors.As(err, &respErr) || respErr.StatusCode != http.StatusConflict {
				return nil, fmt.Errorf("create table %s: %w", name, err)
			}
		}
		return c, nil
	}

	s := &AzureTableStore{}
	if s.users, err = ensure("Users"); err != nil {
		return nil, err
	}
	if s.teams, err = ensure("Teams"); err != nil {
		return nil, err
	}
	if s.members, err = ensure("TeamMembers"); err != nil {
		return nil, err
	}
	if s.sprints, err = ensure("Sprints"); err != nil {
		return nil, err
	}
	if s.items, err = ensure("WorkItems"); err != nil {
		return nil, err
	}
	if s.runs, err = ensure("Runs"); err != nil {
		return nil, err
	}
	if s.apiKeys, err = ensure("APIKeys"); err != nil {
		return nil, err
	}
	if s.whiteboards, err = ensure("Whiteboards"); err != nil {
		return nil, err
	}
	if s.wbElements, err = ensure("WhiteboardElements"); err != nil {
		return nil, err
	}
	return s, nil
}

func isNotFound(err error) bool {
	var respErr *azcore.ResponseError
	return errors.As(err, &respErr) && respErr.StatusCode == http.StatusNotFound
}

func isConflict(err error) bool {
	var respErr *azcore.ResponseError
	return errors.As(err, &respErr) && (respErr.StatusCode == http.StatusConflict || respErr.StatusCode == http.StatusPreconditionFailed)
}

func escapeOData(s string) string {
	return strings.ReplaceAll(s, "'", "''")
}

func mustJSON(v any) string {
	if v == nil {
		return ""
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func unmarshalJSON[T any](raw string) T {
	var out T
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &out)
	}
	return out
}

func runRowKey(startedAt time.Time, runID string) string {
	rev := math.MaxInt64 - startedAt.UTC().UnixNano()
	return fmt.Sprintf("%019d_%s", rev, runID)
}

func upsertEntity(ctx context.Context, c *aztables.Client, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = c.UpsertEntity(ctx, b, &aztables.UpsertEntityOptions{UpdateMode: aztables.UpdateModeReplace})
	return err
}

func deleteEntity(ctx context.Context, c *aztables.Client, pk, rk string) error {
	_, err := c.DeleteEntity(ctx, pk, rk, nil)
	if isNotFound(err) {
		return ErrNotFound
	}
	return err
}

func getEntity(ctx context.Context, c *aztables.Client, pk, rk string, out any) (azcore.ETag, error) {
	resp, err := c.GetEntity(ctx, pk, rk, nil)
	if err != nil {
		if isNotFound(err) {
			return "", ErrNotFound
		}
		return "", err
	}
	if err := json.Unmarshal(resp.Value, out); err != nil {
		return "", err
	}
	return resp.ETag, nil
}

// --- Users ---

type userEntity struct {
	aztables.Entity
	Subject           string  `json:"Subject"`
	Name              string  `json:"Name"`
	Email             string  `json:"Email"`
	PreferredUsername string  `json:"PreferredUsername"`
	Role              string  `json:"Role"`
	ClaudeTokenEnc      string  `json:"ClaudeTokenEnc"`
	GHTokenEnc          string  `json:"GHTokenEnc"`
	CopilotTokenEnc     string  `json:"CopilotTokenEnc"`
	AntigravityTokenEnc string  `json:"AntigravityTokenEnc"`
	DefaultAgent        string  `json:"DefaultAgent"`
	DefaultModel        string  `json:"DefaultModel"`
	GitName             string  `json:"GitName"`
	GitEmail          string  `json:"GitEmail"`
	SessionLimit      float64 `json:"SessionLimit"`
	WeekLimit         float64 `json:"WeekLimit"`
	LastUsageJSON     string  `json:"LastUsageJSON"`
	CreatedAt         string  `json:"CreatedAt"`
	LastSeenAt        string  `json:"LastSeenAt"`
}

func (e userEntity) toModel() *User {
	u := &User{
		Subject:           e.Subject,
		Name:              e.Name,
		Email:             e.Email,
		PreferredUsername: e.PreferredUsername,
		Role:              e.Role,
		ClaudeTokenEnc:      e.ClaudeTokenEnc,
		GHTokenEnc:          e.GHTokenEnc,
		CopilotTokenEnc:     e.CopilotTokenEnc,
		AntigravityTokenEnc: e.AntigravityTokenEnc,
		DefaultAgent:        e.DefaultAgent,
		DefaultModel:        e.DefaultModel,
		GitName:             e.GitName,
		GitEmail:          e.GitEmail,
		SessionLimit:      e.SessionLimit,
		WeekLimit:         e.WeekLimit,
	}
	if u.SessionLimit <= 0 {
		u.SessionLimit = 0.90
	}
	if u.WeekLimit <= 0 {
		u.WeekLimit = 0.95
	}
	if e.LastUsageJSON != "" {
		var snap UsageSnapshot
		if json.Unmarshal([]byte(e.LastUsageJSON), &snap) == nil {
			u.LastUsage = &snap
		}
	}
	u.CreatedAt, _ = time.Parse(time.RFC3339Nano, e.CreatedAt)
	u.LastSeenAt, _ = time.Parse(time.RFC3339Nano, e.LastSeenAt)
	return u
}

func (s *AzureTableStore) UpsertUser(ctx context.Context, u *User) error {
	if u.SessionLimit <= 0 {
		u.SessionLimit = 0.90
	}
	if u.WeekLimit <= 0 {
		u.WeekLimit = 0.95
	}
	if u.CreatedAt.IsZero() {
		if existing, err := s.GetUser(ctx, u.Subject); err == nil && !existing.CreatedAt.IsZero() {
			u.CreatedAt = existing.CreatedAt
		} else {
			u.CreatedAt = time.Now().UTC()
		}
	}
	usageJSON := ""
	if u.LastUsage != nil {
		usageJSON = mustJSON(u.LastUsage)
	}
	ent := userEntity{
		Entity:            aztables.Entity{PartitionKey: "user", RowKey: EncodeKey(u.Subject)},
		Subject:           u.Subject,
		Name:              u.Name,
		Email:             u.Email,
		PreferredUsername: u.PreferredUsername,
		Role:              u.Role,
		ClaudeTokenEnc:      u.ClaudeTokenEnc,
		GHTokenEnc:          u.GHTokenEnc,
		CopilotTokenEnc:     u.CopilotTokenEnc,
		AntigravityTokenEnc: u.AntigravityTokenEnc,
		DefaultAgent:        u.DefaultAgent,
		DefaultModel:        u.DefaultModel,
		GitName:             u.GitName,
		GitEmail:          u.GitEmail,
		SessionLimit:      u.SessionLimit,
		WeekLimit:         u.WeekLimit,
		LastUsageJSON:     usageJSON,
		CreatedAt:         u.CreatedAt.UTC().Format(time.RFC3339Nano),
		LastSeenAt:        u.LastSeenAt.UTC().Format(time.RFC3339Nano),
	}
	return upsertEntity(ctx, s.users, ent)
}

func (s *AzureTableStore) GetUser(ctx context.Context, sub string) (*User, error) {
	var ent userEntity
	if _, err := getEntity(ctx, s.users, "user", EncodeKey(sub), &ent); err != nil {
		return nil, err
	}
	return ent.toModel(), nil
}

func (s *AzureTableStore) ListUsers(ctx context.Context) ([]*User, error) {
	filter := "PartitionKey eq 'user'"
	pager := s.users.NewListEntitiesPager(&aztables.ListEntitiesOptions{Filter: &filter})
	var out []*User
	for pager.More() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, raw := range page.Entities {
			var ent userEntity
			if json.Unmarshal(raw, &ent) == nil {
				out = append(out, ent.toModel())
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out, nil
}

func (s *AzureTableStore) LinkPendingMemberships(ctx context.Context, u *User) error {
	email := strings.ToLower(strings.TrimSpace(u.Email))
	username := strings.ToLower(strings.TrimSpace(u.PreferredUsername))
	if email == "" && username == "" {
		return nil
	}
	keys := make([]string, 0, 2)
	if email != "" {
		keys = append(keys, PendingMemberKey(email))
	}
	if username != "" && username != email {
		keys = append(keys, PendingMemberKey(username))
	}
	for _, pk := range keys {
		filter := fmt.Sprintf("RowKey eq '%s'", escapeOData(pk))
		pager := s.members.NewListEntitiesPager(&aztables.ListEntitiesOptions{Filter: &filter})
		for pager.More() {
			page, err := pager.NextPage(ctx)
			if err != nil {
				return err
			}
			for _, raw := range page.Entities {
				var ent memberEntity
				if json.Unmarshal(raw, &ent) != nil {
					continue
				}
				m := ent.toModel()
				oldKey := m.MemberKey
				newKey := EncodeKey(u.Subject)
				m.MemberKey = newKey
				m.UserSub = u.Subject
				m.UserName = u.Name
				m.UserEmail = u.Email
				m.PendingIdentifier = ""
				if err := s.UpsertTeamMember(ctx, m); err != nil {
					return err
				}
				_ = deleteEntity(ctx, s.members, m.TeamID, oldKey)
			}
		}
	}
	return nil
}

// --- Teams ---

type teamEntity struct {
	aztables.Entity
	Name           string `json:"Name"`
	Description    string `json:"Description"`
	OIDCGroupsJSON string `json:"OIDCGroupsJSON"`
	ReposJSON      string `json:"ReposJSON"`
	WebhookURL     string `json:"WebhookURL"`
	WebhookFormat  string `json:"WebhookFormat"`
	DefaultModel   string `json:"DefaultModel"`
	ModelsJSON     string `json:"ModelsJSON"`
	AIDisabled     bool   `json:"AIDisabled"`
	SkillsRepo     string `json:"SkillsRepo"`
	SkillsBranch   string `json:"SkillsBranch"`
	NextItemSeq    int64  `json:"NextItemSeq"`
	CreatedAt      string `json:"CreatedAt"`
	UpdatedAt      string `json:"UpdatedAt"`
}

func (e teamEntity) toModel() *Team {
	t := &Team{
		ID:            e.RowKey,
		Name:          e.Name,
		Description:   e.Description,
		OIDCGroups:    unmarshalJSON[[]string](e.OIDCGroupsJSON),
		Repos:         unmarshalJSON[[]TeamRepo](e.ReposJSON),
		WebhookURL:    e.WebhookURL,
		WebhookFormat: e.WebhookFormat,
		DefaultModel:  e.DefaultModel,
		Models:        unmarshalJSON[map[string]string](e.ModelsJSON),
		AIDisabled:    e.AIDisabled,
		SkillsRepo:    e.SkillsRepo,
		SkillsBranch:  e.SkillsBranch,
		NextItemSeq:   e.NextItemSeq,
	}
	if t.Repos == nil {
		t.Repos = []TeamRepo{}
	}
	t.CreatedAt, _ = time.Parse(time.RFC3339Nano, e.CreatedAt)
	t.UpdatedAt, _ = time.Parse(time.RFC3339Nano, e.UpdatedAt)
	return t
}

func teamToEntity(t *Team) teamEntity {
	return teamEntity{
		Entity:         aztables.Entity{PartitionKey: "team", RowKey: t.ID},
		Name:           t.Name,
		Description:    t.Description,
		OIDCGroupsJSON: mustJSON(t.OIDCGroups),
		ReposJSON:      mustJSON(t.Repos),
		WebhookURL:     t.WebhookURL,
		WebhookFormat:  t.WebhookFormat,
		DefaultModel:   t.DefaultModel,
		ModelsJSON:     mustJSON(t.Models),
		AIDisabled:     t.AIDisabled,
		SkillsRepo:     t.SkillsRepo,
		SkillsBranch:   t.SkillsBranch,
		NextItemSeq:    t.NextItemSeq,
		CreatedAt:      t.CreatedAt.UTC().Format(time.RFC3339Nano),
		UpdatedAt:      t.UpdatedAt.UTC().Format(time.RFC3339Nano),
	}
}

func (s *AzureTableStore) CreateTeam(ctx context.Context, t *Team) error {
	now := time.Now().UTC()
	if t.CreatedAt.IsZero() {
		t.CreatedAt = now
	}
	t.UpdatedAt = now
	b, err := json.Marshal(teamToEntity(t))
	if err != nil {
		return err
	}
	_, err = s.teams.AddEntity(ctx, b, nil)
	if isConflict(err) {
		return ErrConflict
	}
	return err
}

func (s *AzureTableStore) UpdateTeam(ctx context.Context, t *Team) error {
	for range 8 {
		var existing teamEntity
		etag, err := getEntity(ctx, s.teams, "team", t.ID, &existing)
		if err != nil {
			return err
		}
		if t.NextItemSeq < existing.NextItemSeq {
			t.NextItemSeq = existing.NextItemSeq
		}
		t.CreatedAt, _ = time.Parse(time.RFC3339Nano, existing.CreatedAt)
		t.UpdatedAt = time.Now().UTC()
		b, err := json.Marshal(teamToEntity(t))
		if err != nil {
			return err
		}
		_, err = s.teams.UpdateEntity(ctx, b, &aztables.UpdateEntityOptions{IfMatch: &etag, UpdateMode: aztables.UpdateModeReplace})
		if isConflict(err) {
			continue
		}
		return err
	}
	return ErrConflict
}

func (s *AzureTableStore) DeleteTeam(ctx context.Context, teamID string) error {
	if err := deleteEntity(ctx, s.teams, "team", teamID); err != nil {
		return err
	}
	for _, c := range []*aztables.Client{s.members, s.sprints, s.items, s.runs, s.whiteboards, s.wbElements} {
		filter := fmt.Sprintf("PartitionKey eq '%s'", escapeOData(teamID))
		pager := c.NewListEntitiesPager(&aztables.ListEntitiesOptions{Filter: &filter})
		for pager.More() {
			page, err := pager.NextPage(ctx)
			if err != nil {
				break
			}
			for _, raw := range page.Entities {
				var ent aztables.Entity
				if json.Unmarshal(raw, &ent) == nil {
					_ = deleteEntity(ctx, c, ent.PartitionKey, ent.RowKey)
				}
			}
		}
	}
	return nil
}

func (s *AzureTableStore) GetTeam(ctx context.Context, teamID string) (*Team, error) {
	var ent teamEntity
	if _, err := getEntity(ctx, s.teams, "team", teamID, &ent); err != nil {
		return nil, err
	}
	return ent.toModel(), nil
}

func (s *AzureTableStore) ListTeams(ctx context.Context) ([]*Team, error) {
	filter := "PartitionKey eq 'team'"
	pager := s.teams.NewListEntitiesPager(&aztables.ListEntitiesOptions{Filter: &filter})
	var out []*Team
	for pager.More() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, raw := range page.Entities {
			var ent teamEntity
			if json.Unmarshal(raw, &ent) == nil {
				out = append(out, ent.toModel())
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out, nil
}

func (s *AzureTableStore) NextItemNumber(ctx context.Context, teamID string) (int64, error) {
	for range 12 {
		var ent teamEntity
		etag, err := getEntity(ctx, s.teams, "team", teamID, &ent)
		if err != nil {
			return 0, err
		}
		ent.NextItemSeq++
		ent.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
		b, err := json.Marshal(ent)
		if err != nil {
			return 0, err
		}
		_, err = s.teams.UpdateEntity(ctx, b, &aztables.UpdateEntityOptions{IfMatch: &etag, UpdateMode: aztables.UpdateModeReplace})
		if isConflict(err) {
			continue
		}
		if err != nil {
			return 0, err
		}
		return ent.NextItemSeq, nil
	}
	return 0, ErrConflict
}

// --- TeamMembers ---

type memberEntity struct {
	aztables.Entity
	UserSub           string `json:"UserSub"`
	PendingIdentifier string `json:"PendingIdentifier"`
	UserName          string `json:"UserName"`
	UserEmail         string `json:"UserEmail"`
	TeamRole          string `json:"TeamRole"`
	Source            string `json:"Source"`
	AddedAt           string `json:"AddedAt"`
}

func (e memberEntity) toModel() *TeamMember {
	m := &TeamMember{
		TeamID:            e.PartitionKey,
		MemberKey:         e.RowKey,
		UserSub:           e.UserSub,
		PendingIdentifier: e.PendingIdentifier,
		UserName:          e.UserName,
		UserEmail:         e.UserEmail,
		TeamRole:          e.TeamRole,
		Source:            e.Source,
	}
	m.AddedAt, _ = time.Parse(time.RFC3339Nano, e.AddedAt)
	return m
}

func (s *AzureTableStore) UpsertTeamMember(ctx context.Context, m *TeamMember) error {
	if _, err := s.GetTeam(ctx, m.TeamID); err != nil {
		return err
	}
	if m.MemberKey == "" {
		if m.UserSub != "" {
			m.MemberKey = EncodeKey(m.UserSub)
		} else {
			m.MemberKey = PendingMemberKey(m.PendingIdentifier)
		}
	}
	if m.AddedAt.IsZero() {
		m.AddedAt = time.Now().UTC()
	}
	ent := memberEntity{
		Entity:            aztables.Entity{PartitionKey: m.TeamID, RowKey: m.MemberKey},
		UserSub:           m.UserSub,
		PendingIdentifier: m.PendingIdentifier,
		UserName:          m.UserName,
		UserEmail:         m.UserEmail,
		TeamRole:          m.TeamRole,
		Source:            m.Source,
		AddedAt:           m.AddedAt.UTC().Format(time.RFC3339Nano),
	}
	return upsertEntity(ctx, s.members, ent)
}

func (s *AzureTableStore) DeleteTeamMember(ctx context.Context, teamID, memberKey string) error {
	return deleteEntity(ctx, s.members, teamID, memberKey)
}

func (s *AzureTableStore) ListTeamMembers(ctx context.Context, teamID string) ([]*TeamMember, error) {
	filter := fmt.Sprintf("PartitionKey eq '%s'", escapeOData(teamID))
	pager := s.members.NewListEntitiesPager(&aztables.ListEntitiesOptions{Filter: &filter})
	var out []*TeamMember
	for pager.More() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, raw := range page.Entities {
			var ent memberEntity
			if json.Unmarshal(raw, &ent) == nil {
				out = append(out, ent.toModel())
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a := strings.ToLower(out[i].UserName + out[i].PendingIdentifier)
		b := strings.ToLower(out[j].UserName + out[j].PendingIdentifier)
		return a < b
	})
	return out, nil
}

func (s *AzureTableStore) ListUserTeams(ctx context.Context, userSub string) ([]*Team, error) {
	rk := EncodeKey(userSub)
	filter := fmt.Sprintf("RowKey eq '%s'", escapeOData(rk))
	pager := s.members.NewListEntitiesPager(&aztables.ListEntitiesOptions{Filter: &filter})
	teamIDs := make(map[string]bool)
	for pager.More() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, raw := range page.Entities {
			var ent memberEntity
			if json.Unmarshal(raw, &ent) == nil && ent.UserSub == userSub {
				teamIDs[ent.PartitionKey] = true
			}
		}
	}
	if len(teamIDs) == 0 {
		return nil, nil
	}
	all, err := s.ListTeams(ctx)
	if err != nil {
		return nil, err
	}
	var out []*Team
	for _, t := range all {
		if teamIDs[t.ID] {
			out = append(out, t)
		}
	}
	return out, nil
}

func (s *AzureTableStore) IsTeamMember(ctx context.Context, teamID, userSub string) (*TeamMember, bool, error) {
	var ent memberEntity
	_, err := getEntity(ctx, s.members, teamID, EncodeKey(userSub), &ent)
	if errors.Is(err, ErrNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return ent.toModel(), true, nil
}

func (s *AzureTableStore) SyncUserOIDCGroups(ctx context.Context, u *User, groups []string) error {
	teams, err := s.ListTeams(ctx)
	if err != nil {
		return err
	}
	for _, t := range teams {
		match := false
		for _, g := range t.OIDCGroups {
			if slices.Contains(groups, g) {
				match = true
				break
			}
		}
		existing, ok, err := s.IsTeamMember(ctx, t.ID, u.Subject)
		if err != nil {
			return err
		}
		if match && !ok {
			if err := s.UpsertTeamMember(ctx, &TeamMember{
				TeamID:    t.ID,
				MemberKey: EncodeKey(u.Subject),
				UserSub:   u.Subject,
				UserName:  u.Name,
				UserEmail: u.Email,
				TeamRole:  TeamRoleMember,
				Source:    "oidc",
				AddedAt:   time.Now().UTC(),
			}); err != nil {
				return err
			}
		} else if !match && ok && existing.Source == "oidc" {
			_ = s.DeleteTeamMember(ctx, t.ID, existing.MemberKey)
		}
	}
	return nil
}

// --- Sprints ---

type sprintEntity struct {
	aztables.Entity
	Name      string `json:"Name"`
	Goal      string `json:"Goal"`
	StartDate string `json:"StartDate"`
	EndDate   string `json:"EndDate"`
	Status    string `json:"Status"`
	CreatedAt string `json:"CreatedAt"`
}

func (e sprintEntity) toModel() *Sprint {
	sp := &Sprint{
		ID:        e.RowKey,
		TeamID:    e.PartitionKey,
		Name:      e.Name,
		Goal:      e.Goal,
		StartDate: e.StartDate,
		EndDate:   e.EndDate,
		Status:    e.Status,
	}
	sp.CreatedAt, _ = time.Parse(time.RFC3339Nano, e.CreatedAt)
	return sp
}

func (s *AzureTableStore) CreateSprint(ctx context.Context, sp *Sprint) error {
	if sp.ID == "" {
		sp.ID = NewID(6)
	}
	if sp.CreatedAt.IsZero() {
		sp.CreatedAt = time.Now().UTC()
	}
	if sp.Status == "" {
		sp.Status = SprintPlanned
	}
	return upsertEntity(ctx, s.sprints, sprintEntity{
		Entity:    aztables.Entity{PartitionKey: sp.TeamID, RowKey: sp.ID},
		Name:      sp.Name,
		Goal:      sp.Goal,
		StartDate: sp.StartDate,
		EndDate:   sp.EndDate,
		Status:    sp.Status,
		CreatedAt: sp.CreatedAt.UTC().Format(time.RFC3339Nano),
	})
}

func (s *AzureTableStore) UpdateSprint(ctx context.Context, sp *Sprint) error {
	return s.CreateSprint(ctx, sp)
}

func (s *AzureTableStore) DeleteSprint(ctx context.Context, teamID, sprintID string) error {
	return deleteEntity(ctx, s.sprints, teamID, sprintID)
}

func (s *AzureTableStore) GetSprint(ctx context.Context, teamID, sprintID string) (*Sprint, error) {
	var ent sprintEntity
	if _, err := getEntity(ctx, s.sprints, teamID, sprintID, &ent); err != nil {
		return nil, err
	}
	return ent.toModel(), nil
}

func (s *AzureTableStore) ListSprints(ctx context.Context, teamID string) ([]*Sprint, error) {
	filter := fmt.Sprintf("PartitionKey eq '%s'", escapeOData(teamID))
	pager := s.sprints.NewListEntitiesPager(&aztables.ListEntitiesOptions{Filter: &filter})
	var out []*Sprint
	for pager.More() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, raw := range page.Entities {
			var ent sprintEntity
			if json.Unmarshal(raw, &ent) == nil {
				out = append(out, ent.toModel())
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

// --- WorkItems ---

type itemEntity struct {
	aztables.Entity
	Number             int64  `json:"Number"`
	Type               string `json:"Type"`
	ParentNumber       int64  `json:"ParentNumber"`
	SprintID           string `json:"SprintID"`
	Title              string `json:"Title"`
	Description        string `json:"Description"`
	AcceptanceCriteria string `json:"AcceptanceCriteria"`
	Status             string `json:"Status"`
	Priority           string `json:"Priority"`
	Position           int64  `json:"Position"`
	ReposJSON          string `json:"ReposJSON"`
	LabelsJSON         string `json:"LabelsJSON"`
	BlockedByJSON      string `json:"BlockedByJSON"`
	KeepOpen           bool   `json:"KeepOpen"`
	AssigneeSub        string `json:"AssigneeSub"`
	AssigneeName       string `json:"AssigneeName"`
	QueuedForAuto      bool   `json:"QueuedForAuto"`
	QueuedBySub        string `json:"QueuedBySub"`
	QueuedByName       string `json:"QueuedByName"`
	QueuedAt           string `json:"QueuedAt"`
	ActiveRunID        string `json:"ActiveRunID"`
	Branch             string `json:"Branch"`
	PRLinksJSON        string `json:"PRLinksJSON"`
	NotesJSON          string `json:"NotesJSON"`
	HistoryJSON        string `json:"HistoryJSON"`
	CreatedBySub       string `json:"CreatedBySub"`
	CreatedAt          string `json:"CreatedAt"`
	UpdatedAt          string `json:"UpdatedAt"`
}

func (e itemEntity) toModel() *WorkItem {
	it := &WorkItem{
		TeamID:             e.PartitionKey,
		Number:             e.Number,
		Type:               e.Type,
		ParentNumber:       e.ParentNumber,
		SprintID:           e.SprintID,
		Title:              e.Title,
		Description:        e.Description,
		AcceptanceCriteria: e.AcceptanceCriteria,
		Status:             e.Status,
		Priority:           e.Priority,
		Position:           e.Position,
		Repos:              unmarshalJSON[[]string](e.ReposJSON),
		Labels:             unmarshalJSON[[]string](e.LabelsJSON),
		BlockedBy:          unmarshalJSON[[]int64](e.BlockedByJSON),
		KeepOpen:           e.KeepOpen,
		AssigneeSub:        e.AssigneeSub,
		AssigneeName:       e.AssigneeName,
		QueuedForAuto:      e.QueuedForAuto,
		QueuedBySub:        e.QueuedBySub,
		QueuedByName:       e.QueuedByName,
		ActiveRunID:        e.ActiveRunID,
		Branch:             e.Branch,
		PRLinks:            unmarshalJSON[[]string](e.PRLinksJSON),
		Notes:              unmarshalJSON[[]WorkItemNote](e.NotesJSON),
		History:            unmarshalJSON[[]WorkItemHistoryEntry](e.HistoryJSON),
		CreatedBySub:       e.CreatedBySub,
	}
	if e.QueuedAt != "" {
		if qt, err := time.Parse(time.RFC3339Nano, e.QueuedAt); err == nil {
			it.QueuedAt = &qt
		}
	}
	it.CreatedAt, _ = time.Parse(time.RFC3339Nano, e.CreatedAt)
	it.UpdatedAt, _ = time.Parse(time.RFC3339Nano, e.UpdatedAt)
	return it
}

func itemToEntity(it *WorkItem) itemEntity {
	queuedAt := ""
	if it.QueuedAt != nil {
		queuedAt = it.QueuedAt.UTC().Format(time.RFC3339Nano)
	}
	return itemEntity{
		Entity:             aztables.Entity{PartitionKey: it.TeamID, RowKey: ItemRowKey(it.Number)},
		Number:             it.Number,
		Type:               it.Type,
		ParentNumber:       it.ParentNumber,
		SprintID:           it.SprintID,
		Title:              it.Title,
		Description:        it.Description,
		AcceptanceCriteria: it.AcceptanceCriteria,
		Status:             it.Status,
		Priority:           it.Priority,
		Position:           it.Position,
		ReposJSON:          mustJSON(it.Repos),
		LabelsJSON:         mustJSON(it.Labels),
		BlockedByJSON:      mustJSON(it.BlockedBy),
		KeepOpen:           it.KeepOpen,
		AssigneeSub:        it.AssigneeSub,
		AssigneeName:       it.AssigneeName,
		QueuedForAuto:      it.QueuedForAuto,
		QueuedBySub:        it.QueuedBySub,
		QueuedByName:       it.QueuedByName,
		QueuedAt:           queuedAt,
		ActiveRunID:        it.ActiveRunID,
		Branch:             it.Branch,
		PRLinksJSON:        mustJSON(it.PRLinks),
		NotesJSON:          mustJSON(it.Notes),
		HistoryJSON:        mustJSON(it.History),
		CreatedBySub:       it.CreatedBySub,
		CreatedAt:          it.CreatedAt.UTC().Format(time.RFC3339Nano),
		UpdatedAt:          it.UpdatedAt.UTC().Format(time.RFC3339Nano),
	}
}

func (s *AzureTableStore) CreateWorkItem(ctx context.Context, item *WorkItem) error {
	now := time.Now().UTC()
	if item.CreatedAt.IsZero() {
		item.CreatedAt = now
	}
	item.UpdatedAt = now
	if item.Status == "" {
		item.Status = StatusStart
	}
	if item.Priority == "" {
		item.Priority = PriorityMedium
	}
	return upsertEntity(ctx, s.items, itemToEntity(item))
}

func (s *AzureTableStore) UpdateWorkItem(ctx context.Context, item *WorkItem) error {
	item.UpdatedAt = time.Now().UTC()
	return upsertEntity(ctx, s.items, itemToEntity(item))
}

func (s *AzureTableStore) DeleteWorkItem(ctx context.Context, teamID string, number int64) error {
	return deleteEntity(ctx, s.items, teamID, ItemRowKey(number))
}

func (s *AzureTableStore) GetWorkItem(ctx context.Context, teamID string, number int64) (*WorkItem, error) {
	var ent itemEntity
	if _, err := getEntity(ctx, s.items, teamID, ItemRowKey(number), &ent); err != nil {
		return nil, err
	}
	return ent.toModel(), nil
}

func (s *AzureTableStore) ListWorkItems(ctx context.Context, teamID string) ([]*WorkItem, error) {
	filter := fmt.Sprintf("PartitionKey eq '%s'", escapeOData(teamID))
	pager := s.items.NewListEntitiesPager(&aztables.ListEntitiesOptions{Filter: &filter})
	var out []*WorkItem
	for pager.More() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, raw := range page.Entities {
			var ent itemEntity
			if json.Unmarshal(raw, &ent) == nil {
				out = append(out, ent.toModel())
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Position != out[j].Position {
			return out[i].Position < out[j].Position
		}
		return out[i].Number < out[j].Number
	})
	return out, nil
}

// --- Runs ---

type runEntity struct {
	aztables.Entity
	RunID       string `json:"RunID"`
	ItemNumber  int64  `json:"ItemNumber"`
	ItemTitle   string `json:"ItemTitle"`
	UserSub     string `json:"UserSub"`
	UserName    string `json:"UserName"`
	Trigger     string `json:"Trigger"`
	Agent       string `json:"Agent"`
	Model       string `json:"Model"`
	Status      string `json:"Status"`
	RuntimeRef  string `json:"RuntimeRef"`
	Branch      string `json:"Branch"`
	ReposJSON   string `json:"ReposJSON"`
	SessionID   string `json:"SessionID"`
	ResumeAfter int64  `json:"ResumeAfter"`
	Attempts    int    `json:"Attempts"`
	Summary     string `json:"Summary"`
	ErrorLog    string `json:"ErrorLog"`
	PRLinksJSON string `json:"PRLinksJSON"`
	StartedAt   string `json:"StartedAt"`
	FinishedAt  string `json:"FinishedAt"`
}

func (e runEntity) toModel() *Run {
	r := &Run{
		RunID:       e.RunID,
		TeamID:      e.PartitionKey,
		ItemNumber:  e.ItemNumber,
		ItemTitle:   e.ItemTitle,
		UserSub:     e.UserSub,
		UserName:    e.UserName,
		Trigger:     e.Trigger,
		Agent:       e.Agent,
		Model:       e.Model,
		Status:      e.Status,
		RuntimeRef:  e.RuntimeRef,
		Branch:      e.Branch,
		Repos:       unmarshalJSON[[]string](e.ReposJSON),
		SessionID:   e.SessionID,
		ResumeAfter: e.ResumeAfter,
		Attempts:    e.Attempts,
		Summary:     e.Summary,
		ErrorLog:    e.ErrorLog,
		PRLinks:     unmarshalJSON[[]string](e.PRLinksJSON),
	}
	r.StartedAt, _ = time.Parse(time.RFC3339Nano, e.StartedAt)
	if e.FinishedAt != "" {
		if ft, err := time.Parse(time.RFC3339Nano, e.FinishedAt); err == nil {
			r.FinishedAt = &ft
		}
	}
	return r
}

func (s *AzureTableStore) SaveRun(ctx context.Context, run *Run) error {
	if run.StartedAt.IsZero() {
		run.StartedAt = time.Now().UTC()
	}
	fin := ""
	if run.FinishedAt != nil {
		fin = run.FinishedAt.UTC().Format(time.RFC3339Nano)
	}
	ent := runEntity{
		Entity:      aztables.Entity{PartitionKey: run.TeamID, RowKey: runRowKey(run.StartedAt, run.RunID)},
		RunID:       run.RunID,
		ItemNumber:  run.ItemNumber,
		ItemTitle:   run.ItemTitle,
		UserSub:     run.UserSub,
		UserName:    run.UserName,
		Trigger:     run.Trigger,
		Agent:       run.Agent,
		Model:       run.Model,
		Status:      run.Status,
		RuntimeRef:  run.RuntimeRef,
		Branch:      run.Branch,
		ReposJSON:   mustJSON(run.Repos),
		SessionID:   run.SessionID,
		ResumeAfter: run.ResumeAfter,
		Attempts:    run.Attempts,
		Summary:     run.Summary,
		ErrorLog:    run.ErrorLog,
		PRLinksJSON: mustJSON(run.PRLinks),
		StartedAt:   run.StartedAt.UTC().Format(time.RFC3339Nano),
		FinishedAt:  fin,
	}
	return upsertEntity(ctx, s.runs, ent)
}

func (s *AzureTableStore) GetRun(ctx context.Context, teamID, runID string) (*Run, error) {
	filter := fmt.Sprintf("PartitionKey eq '%s' and RunID eq '%s'", escapeOData(teamID), escapeOData(runID))
	pager := s.runs.NewListEntitiesPager(&aztables.ListEntitiesOptions{Filter: &filter})
	for pager.More() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, raw := range page.Entities {
			var ent runEntity
			if json.Unmarshal(raw, &ent) == nil {
				return ent.toModel(), nil
			}
		}
	}
	return nil, ErrNotFound
}

func (s *AzureTableStore) FindRunByID(ctx context.Context, runID string) (*Run, error) {
	filter := fmt.Sprintf("RunID eq '%s'", escapeOData(runID))
	pager := s.runs.NewListEntitiesPager(&aztables.ListEntitiesOptions{Filter: &filter})
	for pager.More() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, raw := range page.Entities {
			var ent runEntity
			if json.Unmarshal(raw, &ent) == nil {
				return ent.toModel(), nil
			}
		}
	}
	return nil, ErrNotFound
}

func (s *AzureTableStore) ListRuns(ctx context.Context, teamID string, limit int) ([]*Run, error) {
	opts := &aztables.ListEntitiesOptions{}
	if teamID != "" {
		f := fmt.Sprintf("PartitionKey eq '%s'", escapeOData(teamID))
		opts.Filter = &f
	}
	pager := s.runs.NewListEntitiesPager(opts)
	var out []*Run
	for pager.More() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, raw := range page.Entities {
			var ent runEntity
			if json.Unmarshal(raw, &ent) == nil {
				out = append(out, ent.toModel())
			}
		}
		if teamID != "" && limit > 0 && len(out) >= limit {
			break
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt.After(out[j].StartedAt) })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// --- APIKeys ---

type apiKeyEntity struct {
	aztables.Entity
	UserSub    string `json:"UserSub"`
	Name       string `json:"Name"`
	Prefix     string `json:"Prefix"`
	KeyHash    string `json:"KeyHash"`
	CreatedAt  string `json:"CreatedAt"`
	LastUsedAt string `json:"LastUsedAt"`
	Revoked    bool   `json:"Revoked"`
}

func (e apiKeyEntity) toModel() *APIKey {
	k := &APIKey{
		ID:      e.RowKey,
		UserSub: e.UserSub,
		Name:    e.Name,
		Prefix:  e.Prefix,
		KeyHash: e.KeyHash,
		Revoked: e.Revoked,
	}
	k.CreatedAt, _ = time.Parse(time.RFC3339Nano, e.CreatedAt)
	if e.LastUsedAt != "" {
		if lt, err := time.Parse(time.RFC3339Nano, e.LastUsedAt); err == nil {
			k.LastUsedAt = &lt
		}
	}
	return k
}

func apiKeyToEntity(k *APIKey) apiKeyEntity {
	last := ""
	if k.LastUsedAt != nil {
		last = k.LastUsedAt.UTC().Format(time.RFC3339Nano)
	}
	return apiKeyEntity{
		Entity:     aztables.Entity{PartitionKey: "apikey", RowKey: k.ID},
		UserSub:    k.UserSub,
		Name:       k.Name,
		Prefix:     k.Prefix,
		KeyHash:    k.KeyHash,
		CreatedAt:  k.CreatedAt.UTC().Format(time.RFC3339Nano),
		LastUsedAt: last,
		Revoked:    k.Revoked,
	}
}

func (s *AzureTableStore) CreateAPIKey(ctx context.Context, key *APIKey) error {
	if key.CreatedAt.IsZero() {
		key.CreatedAt = time.Now().UTC()
	}
	return upsertEntity(ctx, s.apiKeys, apiKeyToEntity(key))
}

func (s *AzureTableStore) GetAPIKey(ctx context.Context, keyID string) (*APIKey, error) {
	var ent apiKeyEntity
	if _, err := getEntity(ctx, s.apiKeys, "apikey", keyID, &ent); err != nil {
		return nil, err
	}
	return ent.toModel(), nil
}

func (s *AzureTableStore) ListAPIKeysByUser(ctx context.Context, userSub string) ([]*APIKey, error) {
	filter := fmt.Sprintf("PartitionKey eq 'apikey' and UserSub eq '%s'", escapeOData(userSub))
	pager := s.apiKeys.NewListEntitiesPager(&aztables.ListEntitiesOptions{Filter: &filter})
	var out []*APIKey
	for pager.More() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, raw := range page.Entities {
			var ent apiKeyEntity
			if json.Unmarshal(raw, &ent) == nil {
				out = append(out, ent.toModel())
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

func (s *AzureTableStore) RevokeAPIKey(ctx context.Context, userSub, keyID string) error {
	k, err := s.GetAPIKey(ctx, keyID)
	if err != nil {
		return err
	}
	if k.UserSub != userSub {
		return ErrNotFound
	}
	k.Revoked = true
	return upsertEntity(ctx, s.apiKeys, apiKeyToEntity(k))
}

func (s *AzureTableStore) TouchAPIKey(ctx context.Context, keyID string, t time.Time) error {
	k, err := s.GetAPIKey(ctx, keyID)
	if err != nil {
		return err
	}
	k.LastUsedAt = &t
	return upsertEntity(ctx, s.apiKeys, apiKeyToEntity(k))
}

// --- Whiteboards ---

type whiteboardEntity struct {
	aztables.Entity
	Name          string `json:"Name"`
	Description   string `json:"Description"`
	CreatedBySub  string `json:"CreatedBySub"`
	CreatedByName string `json:"CreatedByName"`
	CreatedAt     string `json:"CreatedAt"`
	UpdatedAt     string `json:"UpdatedAt"`
}

func (e whiteboardEntity) toModel() *Whiteboard {
	wb := &Whiteboard{
		ID:            e.RowKey,
		TeamID:        e.PartitionKey,
		Name:          e.Name,
		Description:   e.Description,
		CreatedBySub:  e.CreatedBySub,
		CreatedByName: e.CreatedByName,
	}
	wb.CreatedAt, _ = time.Parse(time.RFC3339Nano, e.CreatedAt)
	wb.UpdatedAt, _ = time.Parse(time.RFC3339Nano, e.UpdatedAt)
	return wb
}

func whiteboardToEntity(wb *Whiteboard) whiteboardEntity {
	return whiteboardEntity{
		Entity:        aztables.Entity{PartitionKey: wb.TeamID, RowKey: wb.ID},
		Name:          wb.Name,
		Description:   wb.Description,
		CreatedBySub:  wb.CreatedBySub,
		CreatedByName: wb.CreatedByName,
		CreatedAt:     wb.CreatedAt.UTC().Format(time.RFC3339Nano),
		UpdatedAt:     wb.UpdatedAt.UTC().Format(time.RFC3339Nano),
	}
}

func (s *AzureTableStore) CreateWhiteboard(ctx context.Context, wb *Whiteboard) error {
	now := time.Now().UTC()
	if wb.ID == "" {
		wb.ID = NewID(6)
	}
	if wb.CreatedAt.IsZero() {
		wb.CreatedAt = now
	}
	wb.UpdatedAt = now
	return upsertEntity(ctx, s.whiteboards, whiteboardToEntity(wb))
}

func (s *AzureTableStore) UpdateWhiteboard(ctx context.Context, wb *Whiteboard) error {
	existing, err := s.GetWhiteboard(ctx, wb.TeamID, wb.ID)
	if err != nil {
		return err
	}
	wb.CreatedAt = existing.CreatedAt
	wb.UpdatedAt = time.Now().UTC()
	return upsertEntity(ctx, s.whiteboards, whiteboardToEntity(wb))
}

func (s *AzureTableStore) DeleteWhiteboard(ctx context.Context, teamID, boardID string) error {
	if err := deleteEntity(ctx, s.whiteboards, teamID, boardID); err != nil {
		return err
	}
	filter := fmt.Sprintf("PartitionKey eq '%s' and BoardID eq '%s'", escapeOData(teamID), escapeOData(boardID))
	pager := s.wbElements.NewListEntitiesPager(&aztables.ListEntitiesOptions{Filter: &filter})
	for pager.More() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			break
		}
		for _, raw := range page.Entities {
			var ent aztables.Entity
			if json.Unmarshal(raw, &ent) == nil {
				_ = deleteEntity(ctx, s.wbElements, ent.PartitionKey, ent.RowKey)
			}
		}
	}
	return nil
}

func (s *AzureTableStore) GetWhiteboard(ctx context.Context, teamID, boardID string) (*Whiteboard, error) {
	var ent whiteboardEntity
	if _, err := getEntity(ctx, s.whiteboards, teamID, boardID, &ent); err != nil {
		return nil, err
	}
	return ent.toModel(), nil
}

func (s *AzureTableStore) ListWhiteboards(ctx context.Context, teamID string) ([]*Whiteboard, error) {
	filter := fmt.Sprintf("PartitionKey eq '%s'", escapeOData(teamID))
	pager := s.whiteboards.NewListEntitiesPager(&aztables.ListEntitiesOptions{Filter: &filter})
	var out []*Whiteboard
	for pager.More() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, raw := range page.Entities {
			var ent whiteboardEntity
			if json.Unmarshal(raw, &ent) == nil {
				out = append(out, ent.toModel())
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].UpdatedAt.After(out[j].UpdatedAt)
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out, nil
}

type wbElementEntity struct {
	aztables.Entity
	ElemID           string  `json:"ElemID"`
	BoardID          string  `json:"BoardID"`
	Kind             string  `json:"Kind"`
	GroupID          string  `json:"GroupID"`
	Title            string  `json:"Title"`
	Body             string  `json:"Body"`
	Color            string  `json:"Color"`
	X                float64 `json:"X"`
	Y                float64 `json:"Y"`
	W                float64 `json:"W"`
	H                float64 `json:"H"`
	ZIndex           int64   `json:"ZIndex"`
	Order            int64   `json:"Order"`
	Collapsed        bool    `json:"Collapsed"`
	LinkedItemNumber int64   `json:"LinkedItemNumber"`
	LinkedItemType   string  `json:"LinkedItemType"`
	CreatedBySub     string  `json:"CreatedBySub"`
	CreatedByName    string  `json:"CreatedByName"`
	CreatedAt        string  `json:"CreatedAt"`
	UpdatedAt        string  `json:"UpdatedAt"`
}

func (e wbElementEntity) toModel() *WhiteboardElement {
	el := &WhiteboardElement{
		ID:               e.ElemID,
		TeamID:           e.PartitionKey,
		BoardID:          e.BoardID,
		Kind:             e.Kind,
		GroupID:          e.GroupID,
		Title:            e.Title,
		Body:             e.Body,
		Color:            e.Color,
		X:                e.X,
		Y:                e.Y,
		W:                e.W,
		H:                e.H,
		ZIndex:           e.ZIndex,
		Order:            e.Order,
		Collapsed:        e.Collapsed,
		LinkedItemNumber: e.LinkedItemNumber,
		LinkedItemType:   e.LinkedItemType,
		CreatedBySub:     e.CreatedBySub,
		CreatedByName:    e.CreatedByName,
	}
	el.CreatedAt, _ = time.Parse(time.RFC3339Nano, e.CreatedAt)
	el.UpdatedAt, _ = time.Parse(time.RFC3339Nano, e.UpdatedAt)
	return el
}

func wbElementToEntity(el *WhiteboardElement) wbElementEntity {
	return wbElementEntity{
		Entity:           aztables.Entity{PartitionKey: el.TeamID, RowKey: WhiteboardElementRowKey(el.BoardID, el.ID)},
		ElemID:           el.ID,
		BoardID:          el.BoardID,
		Kind:             el.Kind,
		GroupID:          el.GroupID,
		Title:            el.Title,
		Body:             el.Body,
		Color:            el.Color,
		X:                el.X,
		Y:                el.Y,
		W:                el.W,
		H:                el.H,
		ZIndex:           el.ZIndex,
		Order:            el.Order,
		Collapsed:        el.Collapsed,
		LinkedItemNumber: el.LinkedItemNumber,
		LinkedItemType:   el.LinkedItemType,
		CreatedBySub:     el.CreatedBySub,
		CreatedByName:    el.CreatedByName,
		CreatedAt:        el.CreatedAt.UTC().Format(time.RFC3339Nano),
		UpdatedAt:        el.UpdatedAt.UTC().Format(time.RFC3339Nano),
	}
}

func (s *AzureTableStore) UpsertWhiteboardElement(ctx context.Context, el *WhiteboardElement) error {
	now := time.Now().UTC()
	if el.ID == "" {
		el.ID = NewID(6)
	}
	if el.Kind != WhiteboardKindGroup {
		el.Kind = WhiteboardKindNote
	}
	el.Color = NormalizeWhiteboardColor(el.Color, el.Kind)
	if el.CreatedAt.IsZero() {
		el.CreatedAt = now
	}
	el.UpdatedAt = now
	return upsertEntity(ctx, s.wbElements, wbElementToEntity(el))
}

func (s *AzureTableStore) GetWhiteboardElement(ctx context.Context, teamID, boardID, elemID string) (*WhiteboardElement, error) {
	var ent wbElementEntity
	if _, err := getEntity(ctx, s.wbElements, teamID, WhiteboardElementRowKey(boardID, elemID), &ent); err != nil {
		return nil, err
	}
	return ent.toModel(), nil
}

func (s *AzureTableStore) DeleteWhiteboardElement(ctx context.Context, teamID, boardID, elemID string) error {
	return deleteEntity(ctx, s.wbElements, teamID, WhiteboardElementRowKey(boardID, elemID))
}

func (s *AzureTableStore) ListWhiteboardElements(ctx context.Context, teamID, boardID string) ([]*WhiteboardElement, error) {
	filter := fmt.Sprintf("PartitionKey eq '%s' and BoardID eq '%s'", escapeOData(teamID), escapeOData(boardID))
	pager := s.wbElements.NewListEntitiesPager(&aztables.ListEntitiesOptions{Filter: &filter})
	var out []*WhiteboardElement
	for pager.More() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, raw := range page.Entities {
			var ent wbElementEntity
			if json.Unmarshal(raw, &ent) == nil {
				out = append(out, ent.toModel())
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ZIndex != out[j].ZIndex {
			return out[i].ZIndex < out[j].ZIndex
		}
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}
