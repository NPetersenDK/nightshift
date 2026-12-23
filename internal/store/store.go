package store

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

var (
	ErrNotFound = errors.New("not found")
	ErrConflict = errors.New("conflict")
)

const MaxItemNotes = 50
const MaxItemHistory = 100

// Store defines the persistence contract for Nightshift (Azure Table Storage or in-memory).
type Store interface {
	// Users
	UpsertUser(ctx context.Context, u *User) error
	GetUser(ctx context.Context, sub string) (*User, error)
	ListUsers(ctx context.Context) ([]*User, error)
	LinkPendingMemberships(ctx context.Context, u *User) error

	// Teams
	CreateTeam(ctx context.Context, t *Team) error
	UpdateTeam(ctx context.Context, t *Team) error
	DeleteTeam(ctx context.Context, teamID string) error
	GetTeam(ctx context.Context, teamID string) (*Team, error)
	ListTeams(ctx context.Context) ([]*Team, error)
	NextItemNumber(ctx context.Context, teamID string) (int64, error)

	// TeamMembers
	UpsertTeamMember(ctx context.Context, m *TeamMember) error
	DeleteTeamMember(ctx context.Context, teamID, memberKey string) error
	ListTeamMembers(ctx context.Context, teamID string) ([]*TeamMember, error)
	ListUserTeams(ctx context.Context, userSub string) ([]*Team, error)
	IsTeamMember(ctx context.Context, teamID, userSub string) (*TeamMember, bool, error)
	SyncUserOIDCGroups(ctx context.Context, u *User, groups []string) error

	// Sprints
	CreateSprint(ctx context.Context, s *Sprint) error
	UpdateSprint(ctx context.Context, s *Sprint) error
	DeleteSprint(ctx context.Context, teamID, sprintID string) error
	GetSprint(ctx context.Context, teamID, sprintID string) (*Sprint, error)
	ListSprints(ctx context.Context, teamID string) ([]*Sprint, error)

	// WorkItems
	CreateWorkItem(ctx context.Context, item *WorkItem) error
	UpdateWorkItem(ctx context.Context, item *WorkItem) error
	DeleteWorkItem(ctx context.Context, teamID string, number int64) error
	GetWorkItem(ctx context.Context, teamID string, number int64) (*WorkItem, error)
	ListWorkItems(ctx context.Context, teamID string) ([]*WorkItem, error)

	// Runs (execution metadata only; no chat transcripts)
	SaveRun(ctx context.Context, run *Run) error
	GetRun(ctx context.Context, teamID, runID string) (*Run, error)
	FindRunByID(ctx context.Context, runID string) (*Run, error)
	ListRuns(ctx context.Context, teamID string, limit int) ([]*Run, error)

	// APIKeys
	CreateAPIKey(ctx context.Context, key *APIKey) error
	GetAPIKey(ctx context.Context, keyID string) (*APIKey, error)
	ListAPIKeysByUser(ctx context.Context, userSub string) ([]*APIKey, error)
	RevokeAPIKey(ctx context.Context, userSub, keyID string) error
	TouchAPIKey(ctx context.Context, keyID string, t time.Time) error

	// Whiteboards
	CreateWhiteboard(ctx context.Context, wb *Whiteboard) error
	UpdateWhiteboard(ctx context.Context, wb *Whiteboard) error
	DeleteWhiteboard(ctx context.Context, teamID, boardID string) error
	GetWhiteboard(ctx context.Context, teamID, boardID string) (*Whiteboard, error)
	ListWhiteboards(ctx context.Context, teamID string) ([]*Whiteboard, error)
	UpsertWhiteboardElement(ctx context.Context, el *WhiteboardElement) error
	GetWhiteboardElement(ctx context.Context, teamID, boardID, elemID string) (*WhiteboardElement, error)
	DeleteWhiteboardElement(ctx context.Context, teamID, boardID, elemID string) error
	ListWhiteboardElements(ctx context.Context, teamID, boardID string) ([]*WhiteboardElement, error)
}

// EncodeKey encodes an arbitrary identifier (such as an OIDC sub containing | or /)
// into an Azure Table Storage safe RowKey.
func EncodeKey(s string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(s))
}

// PendingMemberKey returns the RowKey used for a pre-assigned email or username.
func PendingMemberKey(identifier string) string {
	return "pending_" + EncodeKey(strings.ToLower(strings.TrimSpace(identifier)))
}

// ItemRowKey formats a work item number so lexicographical ordering matches numeric order.
func ItemRowKey(number int64) string {
	return fmt.Sprintf("%08d", number)
}

// WhiteboardElementRowKey combines a board ID and element ID into a safe RowKey.
func WhiteboardElementRowKey(boardID, elemID string) string {
	return boardID + "_" + elemID
}

// NormalizeWhiteboardColor returns a valid whiteboard color preset, defaulting by element kind.
func NormalizeWhiteboardColor(color, kind string) string {
	switch color {
	case WhiteboardColorAmber, WhiteboardColorBlue, WhiteboardColorGreen,
		WhiteboardColorPurple, WhiteboardColorRose, WhiteboardColorSlate:
		return color
	default:
		if kind == WhiteboardKindGroup {
			return WhiteboardColorBlue
		}
		return WhiteboardColorAmber
	}
}

var reNonAlnum = regexp.MustCompile(`[^a-z0-9]+`)

// Slugify converts a display name into a URL/RowKey-safe slug.
func Slugify(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.NewReplacer("æ", "ae", "ø", "oe", "å", "aa").Replace(s)
	s = strings.Trim(reNonAlnum.ReplaceAllString(s, "-"), "-")
	if len(s) > 40 {
		s = strings.Trim(s[:40], "-")
	}
	return s
}

// NewID returns a short random URL-safe identifier.
func NewID(nBytes int) string {
	if nBytes <= 0 {
		nBytes = 8
	}
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return fmt.Sprintf("%x", b)
}

// NewUUID returns a random UUIDv4 string (used for Claude session IDs).
func NewUUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// ResolveItemRepos picks repo aliases nearest-wins: item -> parent -> grandparent.
func ResolveItemRepos(items ...*WorkItem) []string {
	for _, it := range items {
		if it != nil && len(it.Repos) > 0 {
			out := make([]string, 0, len(it.Repos))
			for _, r := range it.Repos {
				r = strings.TrimSpace(r)
				if r != "" && !slices.Contains(out, r) {
					out = append(out, r)
				}
			}
			if len(out) > 0 {
				return out
			}
		}
	}
	return nil
}

// AppendNote adds a note to a work item and trims older notes beyond MaxItemNotes.
func AppendNote(item *WorkItem, author, text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	if len(text) > 2000 {
		text = text[:2000]
	}
	item.Notes = append(item.Notes, WorkItemNote{
		ID:        NewID(6),
		Author:    author,
		Text:      text,
		CreatedAt: time.Now().UTC(),
	})
	if len(item.Notes) > MaxItemNotes {
		item.Notes = item.Notes[len(item.Notes)-MaxItemNotes:]
	}
}

// AppendHistory records an audit/lifecycle event on a work item, keeping the newest MaxItemHistory entries.
func AppendHistory(item *WorkItem, actor, action, detail string) {
	detail = strings.TrimSpace(detail)
	if len(detail) > 240 {
		detail = detail[:240]
	}
	if actor == "" {
		actor = "Nightshift"
	}
	item.History = append(item.History, WorkItemHistoryEntry{
		ID:        NewID(6),
		Actor:     actor,
		Action:    action,
		Detail:    detail,
		CreatedAt: time.Now().UTC(),
	})
	if len(item.History) > MaxItemHistory {
		item.History = item.History[len(item.History)-MaxItemHistory:]
	}
}

// OpenBlockers returns blocker item numbers that are not yet done.
func OpenBlockers(item *WorkItem, byNum map[int64]*WorkItem) []int64 {
	if item == nil || len(item.BlockedBy) == 0 {
		return nil
	}
	var open []int64
	for _, b := range item.BlockedBy {
		if b == item.Number {
			continue
		}
		if blk, ok := byNum[b]; ok && blk.Status != StatusDone {
			open = append(open, b)
		}
	}
	return open
}

// MergePRLinks appends distinct PR URLs preserving order.
func MergePRLinks(existing, added []string) []string {
	out := append([]string(nil), existing...)
	for _, u := range added {
		u = strings.TrimSpace(u)
		if u != "" && !slices.Contains(out, u) {
			out = append(out, u)
		}
	}
	return out
}

// CascadeCloseResult reports what CascadeClose changed.
type CascadeCloseResult struct {
	Lines       []string
	ClosedItems []*WorkItem
	Primary     *WorkItem
}

// CascadeClose adds a note (and PR links) to an item, marks it done (unless commentOnly),
// and cascades done status up to parent Stories/Features when all sibling children are done.
// Features with KeepOpen=true are never automatically closed.
func CascadeClose(ctx context.Context, s Store, teamID string, itemNum int64, author, comment string, prLinks []string, commentOnly, noCascade bool) (*CascadeCloseResult, error) {
	item, err := s.GetWorkItem(ctx, teamID, itemNum)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	AppendNote(item, author, comment)
	item.PRLinks = MergePRLinks(item.PRLinks, prLinks)
	item.UpdatedAt = now
	res := &CascadeCloseResult{Primary: item}

	if commentOnly {
		AppendHistory(item, author, "note", "Added comment via agent close")
		if err := s.UpdateWorkItem(ctx, item); err != nil {
			return nil, err
		}
		res.Lines = append(res.Lines, "commented")
		return res, nil
	}

	item.Status = StatusDone
	item.QueuedForAuto = false
	item.ActiveRunID = ""
	AppendHistory(item, author, "status", "Marked done")
	if err := s.UpdateWorkItem(ctx, item); err != nil {
		return nil, err
	}
	res.Lines = append(res.Lines, fmt.Sprintf("done #%d", item.Number))
	res.ClosedItems = append(res.ClosedItems, item)

	if noCascade || item.ParentNumber == 0 {
		return res, nil
	}

	allItems, err := s.ListWorkItems(ctx, teamID)
	if err != nil {
		return res, err
	}
	byNum := make(map[int64]*WorkItem, len(allItems))
	children := make(map[int64][]*WorkItem)
	for _, it := range allItems {
		byNum[it.Number] = it
		if it.ParentNumber > 0 {
			children[it.ParentNumber] = append(children[it.ParentNumber], it)
		}
	}

	cur := item
	for cur.ParentNumber > 0 {
		parent := byNum[cur.ParentNumber]
		if parent == nil || parent.Status == StatusDone || parent.KeepOpen {
			break
		}
		var open []string
		for _, ch := range children[parent.Number] {
			if ch.Number == cur.Number {
				continue
			}
			if ch.Status != StatusDone {
				open = append(open, fmt.Sprintf("#%d", ch.Number))
			}
		}
		if len(open) > 0 {
			res.Lines = append(res.Lines, "open "+strings.Join(open, ","))
			break
		}
		AppendNote(parent, "Nightshift", fmt.Sprintf("All children closed (last: #%d)", cur.Number))
		AppendHistory(parent, "Nightshift", "status", fmt.Sprintf("Auto-closed (all children done; last: #%d)", cur.Number))
		parent.Status = StatusDone
		parent.QueuedForAuto = false
		parent.ActiveRunID = ""
		parent.UpdatedAt = now
		if err := s.UpdateWorkItem(ctx, parent); err != nil {
			return res, err
		}
		res.Lines = append(res.Lines, fmt.Sprintf("done #%d", parent.Number))
		res.ClosedItems = append(res.ClosedItems, parent)
		cur = parent
	}
	return res, nil
}
