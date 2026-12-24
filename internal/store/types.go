package store

import "time"

// Work item types.
const (
	ItemTypeFeature = "feature"
	ItemTypeStory   = "story"
	ItemTypeTask    = "task"
	ItemTypeBug     = "bug"
)

// Work item board statuses.
const (
	StatusStart      = "start"
	StatusInProgress = "in_progress"
	StatusDone       = "done"
)

// Work item priorities.
const (
	PriorityLow      = "low"
	PriorityMedium   = "medium"
	PriorityHigh     = "high"
	PriorityCritical = "critical"
)

// Sprint statuses.
const (
	SprintPlanned   = "planned"
	SprintActive    = "active"
	SprintCompleted = "completed"
)

// Team member roles.
const (
	TeamRoleLead   = "lead"
	TeamRoleMember = "member"
)

// Global user roles.
const (
	GlobalRoleAdmin  = "admin"
	GlobalRoleMember = "member"
)

// Run statuses.
const (
	RunStarting       = "starting"
	RunRunning        = "running"
	RunPaused         = "paused"
	RunCompleted      = "completed"
	RunNeedsAttention = "needs_attention"
	RunFailed         = "failed"
	RunStopped        = "stopped"
)

// AI agent providers.
const (
	AgentClaude      = "claude"
	AgentCopilot     = "copilot"
	AgentAntigravity = "antigravity"
)

// Run triggers.
const (
	TriggerManual    = "manual"
	TriggerAutoQueue = "auto_queue"
	TriggerMCP       = "mcp"
	TriggerResume    = "resume"
)

// Whiteboard element kinds.
const (
	WhiteboardKindNote  = "note"
	WhiteboardKindGroup = "group"
)

// Whiteboard element color presets.
const (
	WhiteboardColorAmber  = "amber"
	WhiteboardColorBlue   = "blue"
	WhiteboardColorGreen  = "green"
	WhiteboardColorPurple = "purple"
	WhiteboardColorRose   = "rose"
	WhiteboardColorSlate  = "slate"
)

// UsageWindow represents a single Claude subscription usage window.
type UsageWindow struct {
	Name  string  `json:"name"`
	Used  float64 `json:"used"`
	Reset string  `json:"reset"`
}

// UsageSnapshot caches the latest usage probe for a user.
type UsageSnapshot struct {
	Source    string        `json:"source"`
	CheckedAt time.Time     `json:"checkedAt"`
	Windows   []UsageWindow `json:"windows"`
}

// Get returns the utilization (0..1) of the named window.
func (u *UsageSnapshot) Get(name string) (float64, bool) {
	if u == nil {
		return 0, false
	}
	for _, w := range u.Windows {
		if w.Name == name {
			return w.Used, true
		}
	}
	return 0, false
}

// User stores an OIDC user profile plus their encrypted personal tokens.
type User struct {
	Subject           string         `json:"subject"`
	Name              string         `json:"name"`
	Email             string         `json:"email"`
	PreferredUsername string         `json:"preferredUsername"`
	Role              string         `json:"role"`
	ClaudeTokenEnc      string         `json:"-"`
	GHTokenEnc          string         `json:"-"`
	CopilotTokenEnc     string         `json:"-"`
	AntigravityTokenEnc string         `json:"-"`
	DefaultAgent        string         `json:"defaultAgent,omitempty"`
	DefaultModel        string         `json:"defaultModel,omitempty"`
	GitName             string         `json:"gitName"`
	GitEmail          string         `json:"gitEmail"`
	SessionLimit      float64        `json:"sessionLimit"`
	WeekLimit         float64        `json:"weekLimit"`
	LastUsage         *UsageSnapshot `json:"lastUsage,omitempty"`
	CreatedAt         time.Time      `json:"createdAt"`
	LastSeenAt        time.Time      `json:"lastSeenAt"`
}

// HasClaudeToken reports whether the user has stored a Claude OAuth token.
func (u *User) HasClaudeToken() bool { return u != nil && u.ClaudeTokenEnc != "" }

// HasGHToken reports whether the user has stored a GitHub token.
func (u *User) HasGHToken() bool { return u != nil && u.GHTokenEnc != "" }

// HasCopilotToken reports whether the user has a dedicated Copilot token.
func (u *User) HasCopilotToken() bool { return u != nil && u.CopilotTokenEnc != "" }

// CanUseCopilot reports whether the user has a Copilot token or a GitHub token fallback.
func (u *User) CanUseCopilot() bool { return u.HasCopilotToken() || u.HasGHToken() }

// HasAntigravityToken reports whether the user has stored an Antigravity CLI token/key.
func (u *User) HasAntigravityToken() bool { return u != nil && u.AntigravityTokenEnc != "" }

// PreferredAgent returns the user's configured default agent, falling back to claude.
func (u *User) PreferredAgent() string {
	if u == nil {
		return AgentClaude
	}
	switch u.DefaultAgent {
	case AgentCopilot, AgentAntigravity, AgentClaude:
		return u.DefaultAgent
	default:
		return AgentClaude
	}
}

// TeamRepo configures one git repository available to a team.
type TeamRepo struct {
	Alias        string   `json:"alias"`
	URL          string   `json:"url"`
	DefaultBase  string   `json:"defaultBase,omitempty"`
	AllowedTools []string `json:"allowedTools,omitempty"`
	Model        string   `json:"model,omitempty"`
}

// Team groups sprints, work items, repos, webhooks, and members.
type Team struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	Description   string            `json:"description,omitempty"`
	OIDCGroups    []string          `json:"oidcGroups,omitempty"`
	Repos         []TeamRepo        `json:"repos"`
	WebhookURL    string            `json:"webhookUrl,omitempty"`
	WebhookFormat string            `json:"webhookFormat,omitempty"`
	DefaultModel  string            `json:"defaultModel,omitempty"`
	Models        map[string]string `json:"models,omitempty"`
	AIDisabled    bool              `json:"aiDisabled,omitempty"`
	SkillsRepo    string            `json:"skillsRepo,omitempty"`
	SkillsBranch  string            `json:"skillsBranch,omitempty"`
	NextItemSeq   int64             `json:"nextItemSeq"`
	CreatedAt     time.Time         `json:"createdAt"`
	UpdatedAt     time.Time         `json:"updatedAt"`
}

// AIEnabled reports whether AI agent runs are enabled for this team.
func (t *Team) AIEnabled() bool { return t != nil && !t.AIDisabled }

// FindRepo looks up a repo alias in the team.
func (t *Team) FindRepo(alias string) (TeamRepo, bool) {
	for _, r := range t.Repos {
		if r.Alias == alias {
			return r, true
		}
	}
	return TeamRepo{}, false
}

// TeamMember links a user (or a pending email/username pre-assignment) to a team.
type TeamMember struct {
	TeamID            string    `json:"teamId"`
	MemberKey         string    `json:"memberKey"`
	UserSub           string    `json:"userSub,omitempty"`
	PendingIdentifier string    `json:"pendingIdentifier,omitempty"`
	UserName          string    `json:"userName,omitempty"`
	UserEmail         string    `json:"userEmail,omitempty"`
	TeamRole          string    `json:"teamRole"`
	Source            string    `json:"source"` // "manual" or "oidc"
	AddedAt           time.Time `json:"addedAt"`
}

// Sprint groups work items into a timeboxed iteration.
type Sprint struct {
	ID        string    `json:"id"`
	TeamID    string    `json:"teamId"`
	Name      string    `json:"name"`
	Goal      string    `json:"goal,omitempty"`
	StartDate string    `json:"startDate,omitempty"`
	EndDate   string    `json:"endDate,omitempty"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"createdAt"`
}

// WorkItemNote is a short status note or blocker (not a chat log).
type WorkItemNote struct {
	ID        string    `json:"id"`
	Author    string    `json:"author"`
	Text      string    `json:"text"`
	CreatedAt time.Time `json:"createdAt"`
}

// WorkItemHistoryEntry records one change or lifecycle event on a work item.
type WorkItemHistoryEntry struct {
	ID        string    `json:"id"`
	Actor     string    `json:"actor"`
	Action    string    `json:"action"`
	Detail    string    `json:"detail"`
	CreatedAt time.Time `json:"createdAt"`
}

// WorkItem represents a Feature, User Story, or Task on a team's board.
type WorkItem struct {
	TeamID             string         `json:"teamId"`
	Number             int64          `json:"number"`
	Type               string         `json:"type"`
	ParentNumber       int64          `json:"parentNumber,omitempty"`
	SprintID           string         `json:"sprintId,omitempty"`
	Title              string         `json:"title"`
	Description        string         `json:"description,omitempty"`
	AcceptanceCriteria string         `json:"acceptanceCriteria,omitempty"`
	Status             string         `json:"status"`
	Priority           string         `json:"priority"`
	Position           int64          `json:"position"`
	Repos              []string       `json:"repos,omitempty"`
	Labels             []string       `json:"labels,omitempty"`
	BlockedBy          []int64        `json:"blockedBy,omitempty"`
	KeepOpen           bool           `json:"keepOpen,omitempty"`
	AssigneeSub        string         `json:"assigneeSub,omitempty"`
	AssigneeName       string         `json:"assigneeName,omitempty"`
	QueuedForAuto      bool           `json:"queuedForAuto,omitempty"`
	QueuedBySub        string         `json:"queuedBySub,omitempty"`
	QueuedByName       string         `json:"queuedByName,omitempty"`
	QueuedAt           *time.Time     `json:"queuedAt,omitempty"`
	ActiveRunID        string         `json:"activeRunId,omitempty"`
	Branch             string         `json:"branch,omitempty"`
	PRLinks            []string       `json:"prLinks,omitempty"`
	Notes              []WorkItemNote         `json:"notes,omitempty"`
	History            []WorkItemHistoryEntry `json:"history,omitempty"`
	CreatedBySub       string                 `json:"createdBySub,omitempty"`
	CreatedAt          time.Time      `json:"createdAt"`
	UpdatedAt          time.Time      `json:"updatedAt"`
}

// Run records execution metadata for one Claude container run (no chat transcript).
type Run struct {
	RunID       string     `json:"runId"`
	TeamID      string     `json:"teamId"`
	ItemNumber  int64      `json:"itemNumber"`
	ItemTitle   string     `json:"itemTitle"`
	UserSub     string     `json:"userSub"`
	UserName    string     `json:"userName"`
	Trigger     string     `json:"trigger"`
	Agent       string     `json:"agent,omitempty"`
	Model       string     `json:"model,omitempty"`
	Status      string     `json:"status"`
	RuntimeRef  string     `json:"runtimeRef,omitempty"`
	Branch      string     `json:"branch,omitempty"`
	Repos       []string   `json:"repos,omitempty"`
	SessionID   string     `json:"sessionId,omitempty"`
	ResumeAfter int64      `json:"resumeAfter,omitempty"`
	Attempts    int        `json:"attempts"`
	Summary     string     `json:"summary,omitempty"`
	ErrorLog    string     `json:"errorLog,omitempty"`
	PRLinks     []string   `json:"prLinks,omitempty"`
	StartedAt   time.Time  `json:"startedAt"`
	FinishedAt  *time.Time `json:"finishedAt,omitempty"`
}

// IsActive reports whether the run currently holds a running/starting container.
func (r *Run) IsActive() bool {
	return r != nil && (r.Status == RunStarting || r.Status == RunRunning)
}

// APIKey is a personal bearer token for MCP and API access.
type APIKey struct {
	ID         string     `json:"id"`
	UserSub    string     `json:"userSub"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix"`
	KeyHash    string     `json:"-"`
	CreatedAt  time.Time  `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt,omitempty"`
	Revoked    bool       `json:"revoked"`
}

// Whiteboard is a brainstorming canvas belonging to a team.
type Whiteboard struct {
	ID            string    `json:"id"`
	TeamID        string    `json:"teamId"`
	Name          string    `json:"name"`
	Description   string    `json:"description,omitempty"`
	CreatedBySub  string    `json:"createdBySub,omitempty"`
	CreatedByName string    `json:"createdByName,omitempty"`
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
}

// WhiteboardElement is a sticky note or visual group frame on a Whiteboard.
type WhiteboardElement struct {
	ID               string    `json:"id"`
	TeamID           string    `json:"teamId"`
	BoardID          string    `json:"boardId"`
	Kind             string    `json:"kind"` // "note" or "group"
	GroupID          string    `json:"groupId,omitempty"`
	Title            string    `json:"title"`
	Body             string    `json:"body,omitempty"`
	Color            string    `json:"color"`
	X                float64   `json:"x"`
	Y                float64   `json:"y"`
	W                float64   `json:"w"`
	H                float64   `json:"h"`
	ZIndex           int64     `json:"zIndex"`
	Order            int64     `json:"order,omitempty"`
	Collapsed        bool      `json:"collapsed,omitempty"`
	LinkedItemNumber int64     `json:"linkedItemNumber,omitempty"`
	LinkedItemType   string    `json:"linkedItemType,omitempty"`
	CreatedBySub     string    `json:"createdBySub,omitempty"`
	CreatedByName    string    `json:"createdByName,omitempty"`
	CreatedAt        time.Time `json:"createdAt"`
	UpdatedAt        time.Time `json:"updatedAt"`
}
