package store

import (
	"context"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// MemoryStore is a thread-safe in-memory Store used in unit tests and zero-dependency dev runs.
type MemoryStore struct {
	mu          sync.RWMutex
	users       map[string]*User
	teams       map[string]*Team
	members     map[string]map[string]*TeamMember        // teamID -> memberKey -> member
	sprints     map[string]map[string]*Sprint            // teamID -> sprintID -> sprint
	items       map[string]map[int64]*WorkItem           // teamID -> number -> item
	runs        map[string]map[string]*Run               // teamID -> runID -> run
	apiKeys     map[string]*APIKey
	whiteboards map[string]map[string]*Whiteboard        // teamID -> boardID -> whiteboard
	wbElements  map[string]map[string]*WhiteboardElement // teamID -> boardID_elemID -> element
}

// NewMemoryStore creates an empty MemoryStore.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		users:       make(map[string]*User),
		teams:       make(map[string]*Team),
		members:     make(map[string]map[string]*TeamMember),
		sprints:     make(map[string]map[string]*Sprint),
		items:       make(map[string]map[int64]*WorkItem),
		runs:        make(map[string]map[string]*Run),
		apiKeys:     make(map[string]*APIKey),
		whiteboards: make(map[string]map[string]*Whiteboard),
		wbElements:  make(map[string]map[string]*WhiteboardElement),
	}
}

func cloneUser(u *User) *User {
	if u == nil {
		return nil
	}
	cp := *u
	if u.LastUsage != nil {
		lu := *u.LastUsage
		lu.Windows = append([]UsageWindow(nil), u.LastUsage.Windows...)
		cp.LastUsage = &lu
	}
	return &cp
}

func cloneTeam(t *Team) *Team {
	if t == nil {
		return nil
	}
	cp := *t
	cp.OIDCGroups = append([]string(nil), t.OIDCGroups...)
	cp.Repos = make([]TeamRepo, len(t.Repos))
	for i, r := range t.Repos {
		r.AllowedTools = append([]string(nil), r.AllowedTools...)
		cp.Repos[i] = r
	}
	if t.Models != nil {
		cp.Models = make(map[string]string, len(t.Models))
		for k, v := range t.Models {
			cp.Models[k] = v
		}
	}
	return &cp
}

func cloneMember(m *TeamMember) *TeamMember {
	if m == nil {
		return nil
	}
	cp := *m
	return &cp
}

func cloneSprint(s *Sprint) *Sprint {
	if s == nil {
		return nil
	}
	cp := *s
	return &cp
}

func cloneItem(it *WorkItem) *WorkItem {
	if it == nil {
		return nil
	}
	cp := *it
	cp.Repos = append([]string(nil), it.Repos...)
	cp.PRLinks = append([]string(nil), it.PRLinks...)
	cp.Notes = append([]WorkItemNote(nil), it.Notes...)
	if it.QueuedAt != nil {
		qt := *it.QueuedAt
		cp.QueuedAt = &qt
	}
	return &cp
}

func cloneRun(r *Run) *Run {
	if r == nil {
		return nil
	}
	cp := *r
	cp.Repos = append([]string(nil), r.Repos...)
	cp.PRLinks = append([]string(nil), r.PRLinks...)
	if r.FinishedAt != nil {
		ft := *r.FinishedAt
		cp.FinishedAt = &ft
	}
	return &cp
}

func cloneAPIKey(k *APIKey) *APIKey {
	if k == nil {
		return nil
	}
	cp := *k
	if k.LastUsedAt != nil {
		lt := *k.LastUsedAt
		cp.LastUsedAt = &lt
	}
	return &cp
}

func cloneWhiteboard(wb *Whiteboard) *Whiteboard {
	if wb == nil {
		return nil
	}
	cp := *wb
	return &cp
}

func cloneWhiteboardElement(el *WhiteboardElement) *WhiteboardElement {
	if el == nil {
		return nil
	}
	cp := *el
	return &cp
}

// --- Users ---

func (m *MemoryStore) UpsertUser(_ context.Context, u *User) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if u.SessionLimit <= 0 {
		u.SessionLimit = 0.90
	}
	if u.WeekLimit <= 0 {
		u.WeekLimit = 0.95
	}
	if u.CreatedAt.IsZero() {
		if existing, ok := m.users[u.Subject]; ok {
			u.CreatedAt = existing.CreatedAt
		} else {
			u.CreatedAt = time.Now().UTC()
		}
	}
	m.users[u.Subject] = cloneUser(u)
	return nil
}

func (m *MemoryStore) GetUser(_ context.Context, sub string) (*User, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	u, ok := m.users[sub]
	if !ok {
		return nil, ErrNotFound
	}
	return cloneUser(u), nil
}

func (m *MemoryStore) ListUsers(_ context.Context) ([]*User, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*User, 0, len(m.users))
	for _, u := range m.users {
		out = append(out, cloneUser(u))
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out, nil
}

func (m *MemoryStore) LinkPendingMemberships(_ context.Context, u *User) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	email := strings.ToLower(strings.TrimSpace(u.Email))
	username := strings.ToLower(strings.TrimSpace(u.PreferredUsername))
	for teamID, tm := range m.members {
		for key, mem := range tm {
			if mem.UserSub != "" {
				continue
			}
			pid := strings.ToLower(strings.TrimSpace(mem.PendingIdentifier))
			if pid != "" && (pid == email || pid == username) {
				newKey := EncodeKey(u.Subject)
				mem.MemberKey = newKey
				mem.UserSub = u.Subject
				mem.UserName = u.Name
				mem.UserEmail = u.Email
				mem.PendingIdentifier = ""
				delete(tm, key)
				if existing, ok := tm[newKey]; ok {
					if mem.TeamRole == TeamRoleLead {
						existing.TeamRole = TeamRoleLead
					}
					existing.UserName = u.Name
					existing.UserEmail = u.Email
				} else {
					tm[newKey] = mem
				}
				m.members[teamID] = tm
			}
		}
	}
	return nil
}

// --- Teams ---

func (m *MemoryStore) CreateTeam(_ context.Context, t *Team) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.teams[t.ID]; exists {
		return ErrConflict
	}
	now := time.Now().UTC()
	if t.CreatedAt.IsZero() {
		t.CreatedAt = now
	}
	t.UpdatedAt = now
	m.teams[t.ID] = cloneTeam(t)
	return nil
}

func (m *MemoryStore) UpdateTeam(_ context.Context, t *Team) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	existing, exists := m.teams[t.ID]
	if !exists {
		return ErrNotFound
	}
	cp := cloneTeam(t)
	if cp.NextItemSeq < existing.NextItemSeq {
		cp.NextItemSeq = existing.NextItemSeq
	}
	cp.CreatedAt = existing.CreatedAt
	cp.UpdatedAt = time.Now().UTC()
	m.teams[t.ID] = cp
	return nil
}

func (m *MemoryStore) DeleteTeam(_ context.Context, teamID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.teams[teamID]; !exists {
		return ErrNotFound
	}
	delete(m.teams, teamID)
	delete(m.members, teamID)
	delete(m.sprints, teamID)
	delete(m.items, teamID)
	delete(m.runs, teamID)
	delete(m.whiteboards, teamID)
	delete(m.wbElements, teamID)
	return nil
}

func (m *MemoryStore) GetTeam(_ context.Context, teamID string) (*Team, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	t, ok := m.teams[teamID]
	if !ok {
		return nil, ErrNotFound
	}
	return cloneTeam(t), nil
}

func (m *MemoryStore) ListTeams(_ context.Context) ([]*Team, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*Team, 0, len(m.teams))
	for _, t := range m.teams {
		out = append(out, cloneTeam(t))
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out, nil
}

func (m *MemoryStore) NextItemNumber(_ context.Context, teamID string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.teams[teamID]
	if !ok {
		return 0, ErrNotFound
	}
	t.NextItemSeq++
	t.UpdatedAt = time.Now().UTC()
	return t.NextItemSeq, nil
}

// --- TeamMembers ---

func (m *MemoryStore) UpsertTeamMember(_ context.Context, mem *TeamMember) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.teams[mem.TeamID]; !ok {
		return ErrNotFound
	}
	if mem.MemberKey == "" {
		if mem.UserSub != "" {
			mem.MemberKey = EncodeKey(mem.UserSub)
		} else {
			mem.MemberKey = PendingMemberKey(mem.PendingIdentifier)
		}
	}
	if mem.AddedAt.IsZero() {
		mem.AddedAt = time.Now().UTC()
	}
	if m.members[mem.TeamID] == nil {
		m.members[mem.TeamID] = make(map[string]*TeamMember)
	}
	m.members[mem.TeamID][mem.MemberKey] = cloneMember(mem)
	return nil
}

func (m *MemoryStore) DeleteTeamMember(_ context.Context, teamID, memberKey string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.members[teamID] == nil {
		return ErrNotFound
	}
	if _, ok := m.members[teamID][memberKey]; !ok {
		return ErrNotFound
	}
	delete(m.members[teamID], memberKey)
	return nil
}

func (m *MemoryStore) ListTeamMembers(_ context.Context, teamID string) ([]*TeamMember, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	tm := m.members[teamID]
	out := make([]*TeamMember, 0, len(tm))
	for _, mem := range tm {
		out = append(out, cloneMember(mem))
	}
	sort.Slice(out, func(i, j int) bool {
		a := strings.ToLower(out[i].UserName + out[i].PendingIdentifier)
		b := strings.ToLower(out[j].UserName + out[j].PendingIdentifier)
		return a < b
	})
	return out, nil
}

func (m *MemoryStore) ListUserTeams(_ context.Context, userSub string) ([]*Team, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	key := EncodeKey(userSub)
	var out []*Team
	for teamID, t := range m.teams {
		if mem, ok := m.members[teamID][key]; ok && mem.UserSub == userSub {
			out = append(out, cloneTeam(t))
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out, nil
}

func (m *MemoryStore) IsTeamMember(_ context.Context, teamID, userSub string) (*TeamMember, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	key := EncodeKey(userSub)
	mem, ok := m.members[teamID][key]
	if !ok {
		return nil, false, nil
	}
	return cloneMember(mem), true, nil
}

func (m *MemoryStore) SyncUserOIDCGroups(_ context.Context, u *User, groups []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := EncodeKey(u.Subject)
	for teamID, t := range m.teams {
		match := false
		for _, g := range t.OIDCGroups {
			if slices.Contains(groups, g) {
				match = true
				break
			}
		}
		if m.members[teamID] == nil {
			m.members[teamID] = make(map[string]*TeamMember)
		}
		existing := m.members[teamID][key]
		if match && existing == nil {
			m.members[teamID][key] = &TeamMember{
				TeamID:    teamID,
				MemberKey: key,
				UserSub:   u.Subject,
				UserName:  u.Name,
				UserEmail: u.Email,
				TeamRole:  TeamRoleMember,
				Source:    "oidc",
				AddedAt:   time.Now().UTC(),
			}
		} else if !match && existing != nil && existing.Source == "oidc" {
			delete(m.members[teamID], key)
		}
	}
	return nil
}

// --- Sprints ---

func (m *MemoryStore) CreateSprint(_ context.Context, s *Sprint) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s.ID == "" {
		s.ID = NewID(6)
	}
	if s.CreatedAt.IsZero() {
		s.CreatedAt = time.Now().UTC()
	}
	if s.Status == "" {
		s.Status = SprintPlanned
	}
	if m.sprints[s.TeamID] == nil {
		m.sprints[s.TeamID] = make(map[string]*Sprint)
	}
	m.sprints[s.TeamID][s.ID] = cloneSprint(s)
	return nil
}

func (m *MemoryStore) UpdateSprint(_ context.Context, s *Sprint) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sprints[s.TeamID] == nil {
		return ErrNotFound
	}
	if _, ok := m.sprints[s.TeamID][s.ID]; !ok {
		return ErrNotFound
	}
	m.sprints[s.TeamID][s.ID] = cloneSprint(s)
	return nil
}

func (m *MemoryStore) DeleteSprint(_ context.Context, teamID, sprintID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sprints[teamID] == nil {
		return ErrNotFound
	}
	if _, ok := m.sprints[teamID][sprintID]; !ok {
		return ErrNotFound
	}
	delete(m.sprints[teamID], sprintID)
	return nil
}

func (m *MemoryStore) GetSprint(_ context.Context, teamID, sprintID string) (*Sprint, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s, ok := m.sprints[teamID][sprintID]
	if !ok {
		return nil, ErrNotFound
	}
	return cloneSprint(s), nil
}

func (m *MemoryStore) ListSprints(_ context.Context, teamID string) ([]*Sprint, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	sp := m.sprints[teamID]
	out := make([]*Sprint, 0, len(sp))
	for _, s := range sp {
		out = append(out, cloneSprint(s))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

// --- WorkItems ---

func (m *MemoryStore) CreateWorkItem(_ context.Context, item *WorkItem) error {
	m.mu.Lock()
	defer m.mu.Unlock()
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
	if m.items[item.TeamID] == nil {
		m.items[item.TeamID] = make(map[int64]*WorkItem)
	}
	m.items[item.TeamID][item.Number] = cloneItem(item)
	return nil
}

func (m *MemoryStore) UpdateWorkItem(_ context.Context, item *WorkItem) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.items[item.TeamID] == nil {
		return ErrNotFound
	}
	if _, ok := m.items[item.TeamID][item.Number]; !ok {
		return ErrNotFound
	}
	item.UpdatedAt = time.Now().UTC()
	m.items[item.TeamID][item.Number] = cloneItem(item)
	return nil
}

func (m *MemoryStore) DeleteWorkItem(_ context.Context, teamID string, number int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.items[teamID] == nil {
		return ErrNotFound
	}
	if _, ok := m.items[teamID][number]; !ok {
		return ErrNotFound
	}
	delete(m.items[teamID], number)
	return nil
}

func (m *MemoryStore) GetWorkItem(_ context.Context, teamID string, number int64) (*WorkItem, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	it, ok := m.items[teamID][number]
	if !ok {
		return nil, ErrNotFound
	}
	return cloneItem(it), nil
}

func (m *MemoryStore) ListWorkItems(_ context.Context, teamID string) ([]*WorkItem, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	items := m.items[teamID]
	out := make([]*WorkItem, 0, len(items))
	for _, it := range items {
		out = append(out, cloneItem(it))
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

func (m *MemoryStore) SaveRun(_ context.Context, run *Run) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if run.StartedAt.IsZero() {
		run.StartedAt = time.Now().UTC()
	}
	if m.runs[run.TeamID] == nil {
		m.runs[run.TeamID] = make(map[string]*Run)
	}
	m.runs[run.TeamID][run.RunID] = cloneRun(run)
	return nil
}

func (m *MemoryStore) GetRun(_ context.Context, teamID, runID string) (*Run, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	r, ok := m.runs[teamID][runID]
	if !ok {
		return nil, ErrNotFound
	}
	return cloneRun(r), nil
}

func (m *MemoryStore) FindRunByID(_ context.Context, runID string) (*Run, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, tr := range m.runs {
		if r, ok := tr[runID]; ok {
			return cloneRun(r), nil
		}
	}
	return nil, ErrNotFound
}

func (m *MemoryStore) ListRuns(_ context.Context, teamID string, limit int) ([]*Run, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []*Run
	if teamID != "" {
		for _, r := range m.runs[teamID] {
			out = append(out, cloneRun(r))
		}
	} else {
		for _, tr := range m.runs {
			for _, r := range tr {
				out = append(out, cloneRun(r))
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt.After(out[j].StartedAt) })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// --- APIKeys ---

func (m *MemoryStore) CreateAPIKey(_ context.Context, key *APIKey) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if key.CreatedAt.IsZero() {
		key.CreatedAt = time.Now().UTC()
	}
	m.apiKeys[key.ID] = cloneAPIKey(key)
	return nil
}

func (m *MemoryStore) GetAPIKey(_ context.Context, keyID string) (*APIKey, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	k, ok := m.apiKeys[keyID]
	if !ok {
		return nil, ErrNotFound
	}
	return cloneAPIKey(k), nil
}

func (m *MemoryStore) ListAPIKeysByUser(_ context.Context, userSub string) ([]*APIKey, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []*APIKey
	for _, k := range m.apiKeys {
		if k.UserSub == userSub {
			out = append(out, cloneAPIKey(k))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

func (m *MemoryStore) RevokeAPIKey(_ context.Context, userSub, keyID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k, ok := m.apiKeys[keyID]
	if !ok || k.UserSub != userSub {
		return ErrNotFound
	}
	k.Revoked = true
	return nil
}

func (m *MemoryStore) TouchAPIKey(_ context.Context, keyID string, t time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k, ok := m.apiKeys[keyID]
	if !ok {
		return ErrNotFound
	}
	k.LastUsedAt = &t
	return nil
}

// --- Whiteboards ---

func (m *MemoryStore) CreateWhiteboard(_ context.Context, wb *Whiteboard) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	if wb.ID == "" {
		wb.ID = NewID(6)
	}
	if wb.CreatedAt.IsZero() {
		wb.CreatedAt = now
	}
	wb.UpdatedAt = now
	if m.whiteboards[wb.TeamID] == nil {
		m.whiteboards[wb.TeamID] = make(map[string]*Whiteboard)
	}
	m.whiteboards[wb.TeamID][wb.ID] = cloneWhiteboard(wb)
	return nil
}

func (m *MemoryStore) UpdateWhiteboard(_ context.Context, wb *Whiteboard) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.whiteboards[wb.TeamID] == nil {
		return ErrNotFound
	}
	existing, ok := m.whiteboards[wb.TeamID][wb.ID]
	if !ok {
		return ErrNotFound
	}
	wb.CreatedAt = existing.CreatedAt
	wb.UpdatedAt = time.Now().UTC()
	m.whiteboards[wb.TeamID][wb.ID] = cloneWhiteboard(wb)
	return nil
}

func (m *MemoryStore) DeleteWhiteboard(_ context.Context, teamID, boardID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.whiteboards[teamID] == nil {
		return ErrNotFound
	}
	if _, ok := m.whiteboards[teamID][boardID]; !ok {
		return ErrNotFound
	}
	delete(m.whiteboards[teamID], boardID)
	if elems := m.wbElements[teamID]; elems != nil {
		for k, el := range elems {
			if el.BoardID == boardID {
				delete(elems, k)
			}
		}
	}
	return nil
}

func (m *MemoryStore) GetWhiteboard(_ context.Context, teamID, boardID string) (*Whiteboard, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	wb, ok := m.whiteboards[teamID][boardID]
	if !ok {
		return nil, ErrNotFound
	}
	return cloneWhiteboard(wb), nil
}

func (m *MemoryStore) ListWhiteboards(_ context.Context, teamID string) ([]*Whiteboard, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	wbs := m.whiteboards[teamID]
	out := make([]*Whiteboard, 0, len(wbs))
	for _, wb := range wbs {
		out = append(out, cloneWhiteboard(wb))
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].UpdatedAt.After(out[j].UpdatedAt)
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out, nil
}

func (m *MemoryStore) UpsertWhiteboardElement(_ context.Context, el *WhiteboardElement) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	if el.ID == "" {
		el.ID = NewID(6)
	}
	if el.Kind != WhiteboardKindGroup {
		el.Kind = WhiteboardKindNote
	}
	el.Color = NormalizeWhiteboardColor(el.Color, el.Kind)
	rk := WhiteboardElementRowKey(el.BoardID, el.ID)
	if m.wbElements[el.TeamID] == nil {
		m.wbElements[el.TeamID] = make(map[string]*WhiteboardElement)
	}
	if existing, ok := m.wbElements[el.TeamID][rk]; ok && !existing.CreatedAt.IsZero() {
		el.CreatedAt = existing.CreatedAt
	} else if el.CreatedAt.IsZero() {
		el.CreatedAt = now
	}
	el.UpdatedAt = now
	m.wbElements[el.TeamID][rk] = cloneWhiteboardElement(el)
	if wb, ok := m.whiteboards[el.TeamID][el.BoardID]; ok {
		wb.UpdatedAt = now
	}
	return nil
}

func (m *MemoryStore) GetWhiteboardElement(_ context.Context, teamID, boardID, elemID string) (*WhiteboardElement, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	el, ok := m.wbElements[teamID][WhiteboardElementRowKey(boardID, elemID)]
	if !ok {
		return nil, ErrNotFound
	}
	return cloneWhiteboardElement(el), nil
}

func (m *MemoryStore) DeleteWhiteboardElement(_ context.Context, teamID, boardID, elemID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	rk := WhiteboardElementRowKey(boardID, elemID)
	if m.wbElements[teamID] == nil {
		return ErrNotFound
	}
	if _, ok := m.wbElements[teamID][rk]; !ok {
		return ErrNotFound
	}
	delete(m.wbElements[teamID], rk)
	if wb, ok := m.whiteboards[teamID][boardID]; ok {
		wb.UpdatedAt = time.Now().UTC()
	}
	return nil
}

func (m *MemoryStore) ListWhiteboardElements(_ context.Context, teamID, boardID string) ([]*WhiteboardElement, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	elems := m.wbElements[teamID]
	out := make([]*WhiteboardElement, 0)
	for _, el := range elems {
		if el.BoardID == boardID {
			out = append(out, cloneWhiteboardElement(el))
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
