package scheduler

import (
	"context"
	"testing"
	"time"

	"nightshift/internal/store"
)

type fakeRunner struct {
	active  int
	usage   *store.UsageSnapshot
	started []int64
	resumed []string
}

func (f *fakeRunner) CountActiveRunsByUser(context.Context, string, bool) (int, error) {
	return f.active, nil
}
func (f *fakeRunner) CheckUserUsage(context.Context, string) (*store.UsageSnapshot, error) {
	return f.usage, nil
}
func (f *fakeRunner) StartTask(_ context.Context, _ string, itemNum int64, _, _ string) (*store.Run, error) {
	f.started = append(f.started, itemNum)
	return &store.Run{RunID: "new"}, nil
}
func (f *fakeRunner) ResumeRun(_ context.Context, prev *store.Run) (*store.Run, error) {
	f.resumed = append(f.resumed, prev.RunID)
	return prev, nil
}

func TestSchedulerUsageGatingAndPriority(t *testing.T) {
	ctx := context.Background()
	s := store.NewMemoryStore()
	_ = s.CreateTeam(ctx, &store.Team{ID: "core", Name: "Core"})
	_ = s.UpsertUser(ctx, &store.User{
		Subject:        "u1",
		Name:           "Alice",
		ClaudeTokenEnc: "enc1",
		GHTokenEnc:     "enc2",
		SessionLimit:   0.90,
		WeekLimit:      0.95,
	})
	now := time.Now().UTC()
	_ = s.CreateWorkItem(ctx, &store.WorkItem{TeamID: "core", Number: 1, Type: store.ItemTypeTask, Status: store.StatusStart, Priority: store.PriorityLow, QueuedForAuto: true, QueuedBySub: "u1", QueuedAt: &now})
	_ = s.CreateWorkItem(ctx, &store.WorkItem{TeamID: "core", Number: 2, Type: store.ItemTypeTask, Status: store.StatusStart, Priority: store.PriorityHigh, QueuedForAuto: true, QueuedBySub: "u1", QueuedAt: &now})
	_ = s.SaveRun(ctx, &store.Run{RunID: "paused-1", TeamID: "core", UserSub: "u1", Status: store.RunPaused, ResumeAfter: now.Add(-time.Minute).Unix()})

	// Over limit: nothing should start or resume.
	fr := &fakeRunner{
		usage: &store.UsageSnapshot{CheckedAt: now, Windows: []store.UsageWindow{
			{Name: "Current session", Used: 0.95},
			{Name: "Current week (all models)", Used: 0.40},
		}},
	}
	sc := New(s, fr, time.Minute, 1)
	sc.Tick(ctx)
	if len(fr.started) != 0 || len(fr.resumed) != 0 {
		t.Fatalf("expected gated when over limit, got started=%v resumed=%v", fr.started, fr.resumed)
	}

	// Headroom available: resumes paused run and starts highest priority queued task.
	fr.usage.Windows[0].Used = 0.25
	sc.Tick(ctx)
	if len(fr.resumed) != 1 || fr.resumed[0] != "paused-1" {
		t.Fatalf("expected paused-1 resumed, got %v", fr.resumed)
	}
	if len(fr.started) != 1 || fr.started[0] != 2 {
		t.Fatalf("expected high-priority task #2 started, got %v", fr.started)
	}
}
