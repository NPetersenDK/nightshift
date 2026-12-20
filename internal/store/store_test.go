package store

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestEncodeKeySafety(t *testing.T) {
	raw := "auth0|user/with#bad?chars\\and=equals"
	enc := EncodeKey(raw)
	if strings.ContainsAny(enc, "/\\#?|=") {
		t.Fatalf("encoded key contains forbidden characters: %q", enc)
	}
}

func TestPendingMembershipAutoLinking(t *testing.T) {
	ctx := context.Background()
	s := NewMemoryStore()
	if err := s.CreateTeam(ctx, &Team{ID: "core", Name: "Core"}); err != nil {
		t.Fatalf("CreateTeam: %v", err)
	}
	err := s.UpsertTeamMember(ctx, &TeamMember{
		TeamID:            "core",
		PendingIdentifier: "alice@example.com",
		TeamRole:          TeamRoleLead,
		Source:            "manual",
	})
	if err != nil {
		t.Fatalf("UpsertTeamMember: %v", err)
	}

	u := &User{Subject: "kc|12345", Name: "Alice", Email: "Alice@Example.com", PreferredUsername: "alice", Role: GlobalRoleMember}
	if err := s.UpsertUser(ctx, u); err != nil {
		t.Fatalf("UpsertUser: %v", err)
	}
	if err := s.LinkPendingMemberships(ctx, u); err != nil {
		t.Fatalf("LinkPendingMemberships: %v", err)
	}

	mem, ok, err := s.IsTeamMember(ctx, "core", u.Subject)
	if err != nil || !ok {
		t.Fatalf("expected Alice to be linked to core: ok=%v err=%v", ok, err)
	}
	if mem.TeamRole != TeamRoleLead {
		t.Fatalf("expected lead role preserved, got %q", mem.TeamRole)
	}
	teams, err := s.ListUserTeams(ctx, u.Subject)
	if err != nil || len(teams) != 1 || teams[0].ID != "core" {
		t.Fatalf("ListUserTeams unexpected: %+v %v", teams, err)
	}
}

func TestCascadeCloseRespectsKeepOpen(t *testing.T) {
	ctx := context.Background()
	s := NewMemoryStore()
	_ = s.CreateTeam(ctx, &Team{ID: "alpha", Name: "Alpha"})

	featNum, _ := s.NextItemNumber(ctx, "alpha")
	storyNum, _ := s.NextItemNumber(ctx, "alpha")
	t1Num, _ := s.NextItemNumber(ctx, "alpha")
	t2Num, _ := s.NextItemNumber(ctx, "alpha")

	_ = s.CreateWorkItem(ctx, &WorkItem{TeamID: "alpha", Number: featNum, Type: ItemTypeFeature, Title: "KeepOpen Feature", KeepOpen: true, Repos: []string{"api"}})
	_ = s.CreateWorkItem(ctx, &WorkItem{TeamID: "alpha", Number: storyNum, Type: ItemTypeStory, ParentNumber: featNum, Title: "Story 1"})
	_ = s.CreateWorkItem(ctx, &WorkItem{TeamID: "alpha", Number: t1Num, Type: ItemTypeTask, ParentNumber: storyNum, Title: "Task 1"})
	_ = s.CreateWorkItem(ctx, &WorkItem{TeamID: "alpha", Number: t2Num, Type: ItemTypeTask, ParentNumber: storyNum, Title: "Task 2"})

	res1, err := CascadeClose(ctx, s, "alpha", t1Num, "Claude", "PR https://github.com/org/repo/pull/1", []string{"https://github.com/org/repo/pull/1"}, false, false)
	if err != nil {
		t.Fatalf("CascadeClose t1: %v", err)
	}
	if len(res1.ClosedItems) != 1 {
		t.Fatalf("expected only t1 closed while t2 open, got %d", len(res1.ClosedItems))
	}
	st, _ := s.GetWorkItem(ctx, "alpha", storyNum)
	if st.Status == StatusDone {
		t.Fatalf("story should still be open")
	}

	res2, err := CascadeClose(ctx, s, "alpha", t2Num, "Claude", "Done", nil, false, false)
	if err != nil {
		t.Fatalf("CascadeClose t2: %v", err)
	}
	if len(res2.ClosedItems) != 2 {
		t.Fatalf("expected t2 + story closed, got %d", len(res2.ClosedItems))
	}
	st, _ = s.GetWorkItem(ctx, "alpha", storyNum)
	if st.Status != StatusDone {
		t.Fatalf("expected story done")
	}
	ft, _ := s.GetWorkItem(ctx, "alpha", featNum)
	if ft.Status == StatusDone {
		t.Fatalf("keepOpen feature must not be auto-closed")
	}
}

func TestRunsOrderingAndAPIKeys(t *testing.T) {
	ctx := context.Background()
	s := NewMemoryStore()
	_ = s.CreateTeam(ctx, &Team{ID: "t1", Name: "T1"})
	now := time.Now().UTC()
	_ = s.SaveRun(ctx, &Run{RunID: "old", TeamID: "t1", StartedAt: now.Add(-time.Hour), Status: RunCompleted})
	_ = s.SaveRun(ctx, &Run{RunID: "new", TeamID: "t1", StartedAt: now, Status: RunRunning})
	runs, _ := s.ListRuns(ctx, "t1", 10)
	if len(runs) != 2 || runs[0].RunID != "new" {
		t.Fatalf("expected newest run first, got %+v", runs)
	}

	_ = s.CreateAPIKey(ctx, &APIKey{ID: "k1", UserSub: "u1", Name: "laptop", Prefix: "ns_k1", KeyHash: "abc"})
	if err := s.RevokeAPIKey(ctx, "other", "k1"); err == nil {
		t.Fatalf("other user must not revoke k1")
	}
	if err := s.RevokeAPIKey(ctx, "u1", "k1"); err != nil {
		t.Fatalf("RevokeAPIKey: %v", err)
	}
	k, _ := s.GetAPIKey(ctx, "k1")
	if !k.Revoked {
		t.Fatalf("expected revoked")
	}
}

func TestResolveItemReposNearestWins(t *testing.T) {
	feat := &WorkItem{Repos: []string{"web", "api"}}
	story := &WorkItem{Repos: []string{"api"}}
	task := &WorkItem{}
	got := ResolveItemRepos(task, story, feat)
	if len(got) != 1 || got[0] != "api" {
		t.Fatalf("expected [api], got %v", got)
	}
}
