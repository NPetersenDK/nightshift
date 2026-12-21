package scheduler

import (
	"context"
	"log/slog"
	"sort"
	"time"

	"nightshift/internal/store"
)

// RunnerAPI defines the subset of runner.Manager used by Scheduler (simplifies testing).
type RunnerAPI interface {
	CountActiveRunsByUser(ctx context.Context, userSub string, autoOnly bool) (int, error)
	CheckUserUsage(ctx context.Context, userSub string) (*store.UsageSnapshot, error)
	StartTask(ctx context.Context, teamID string, itemNum int64, userSub, trigger string) (*store.Run, error)
	ResumeRun(ctx context.Context, prev *store.Run) (*store.Run, error)
}

// Scheduler periodically resumes paused runs and starts tasks queued with "Run when usage allows".
type Scheduler struct {
	store           store.Store
	runner          RunnerAPI
	interval        time.Duration
	maxAutoUserRuns int
	usageCacheTTL   time.Duration
}

// New constructs a Scheduler.
func New(s store.Store, r RunnerAPI, interval time.Duration, maxAutoUserRuns int) *Scheduler {
	if interval <= 0 {
		interval = 2 * time.Minute
	}
	if maxAutoUserRuns <= 0 {
		maxAutoUserRuns = 1
	}
	return &Scheduler{
		store:           s,
		runner:          r,
		interval:        interval,
		maxAutoUserRuns: maxAutoUserRuns,
		usageCacheTTL:   5 * time.Minute,
	}
}

// Run starts the background ticker until ctx is cancelled.
func (s *Scheduler) Run(ctx context.Context) {
	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.Tick(ctx)
		}
	}
}

// Tick executes one pass: resume eligible paused runs, then pick eligible queued tasks.
func (s *Scheduler) Tick(ctx context.Context) {
	now := time.Now().Unix()

	// Step A: Resume paused runs whose reset window has passed.
	runs, err := s.store.ListRuns(ctx, "", 200)
	if err != nil {
		slog.Warn("scheduler list runs failed", "err", err)
		return
	}
	for _, r := range runs {
		if r.Status != store.RunPaused || r.ResumeAfter > now {
			continue
		}
		if !s.userReady(ctx, r.UserSub) {
			continue
		}
		if _, err := s.runner.ResumeRun(ctx, r); err != nil {
			slog.Warn("scheduler resume failed", "runId", r.RunID, "err", err)
		}
	}

	// Step B: Pick queued Start tasks across teams, grouped by QueuedBySub.
	teams, err := s.store.ListTeams(ctx)
	if err != nil {
		slog.Warn("scheduler list teams failed", "err", err)
		return
	}
	byUser := make(map[string][]*store.WorkItem)
	for _, t := range teams {
		items, err := s.store.ListWorkItems(ctx, t.ID)
		if err != nil {
			continue
		}
		byNum := make(map[int64]*store.WorkItem, len(items))
		for _, it := range items {
			byNum[it.Number] = it
		}
		for _, it := range items {
			if (it.Type == store.ItemTypeTask || it.Type == store.ItemTypeBug) &&
				it.Status == store.StatusStart && it.QueuedForAuto && it.QueuedBySub != "" && it.ActiveRunID == "" {
				if len(store.OpenBlockers(it, byNum)) > 0 {
					continue
				}
				byUser[it.QueuedBySub] = append(byUser[it.QueuedBySub], it)
			}
		}
	}

	for userSub, list := range byUser {
		if !s.userReady(ctx, userSub) {
			continue
		}
		sort.Slice(list, func(i, j int) bool {
			pi, pj := priorityRank(list[i].Priority), priorityRank(list[j].Priority)
			if pi != pj {
				return pi > pj
			}
			var ti, tj time.Time
			if list[i].QueuedAt != nil {
				ti = *list[i].QueuedAt
			}
			if list[j].QueuedAt != nil {
				tj = *list[j].QueuedAt
			}
			return ti.Before(tj)
		})
		next := list[0]
		if _, err := s.runner.StartTask(ctx, next.TeamID, next.Number, userSub, store.TriggerAutoQueue); err != nil {
			slog.Warn("scheduler auto-start failed", "team", next.TeamID, "item", next.Number, "err", err)
		}
	}
}

func (s *Scheduler) userReady(ctx context.Context, userSub string) bool {
	active, err := s.runner.CountActiveRunsByUser(ctx, userSub, true)
	if err != nil || active >= s.maxAutoUserRuns {
		return false
	}
	user, err := s.store.GetUser(ctx, userSub)
	if err != nil || !user.HasClaudeToken() || !user.HasGHToken() {
		return false
	}
	usage := user.LastUsage
	if usage == nil || time.Since(usage.CheckedAt) > s.usageCacheTTL {
		fresh, err := s.runner.CheckUserUsage(ctx, userSub)
		if err != nil {
			slog.Warn("scheduler usage probe failed", "user", userSub, "err", err)
			return false
		}
		usage = fresh
	}
	sess, ok1 := usage.Get("Current session")
	week, ok2 := usage.Get("Current week (all models)")
	if !ok1 || !ok2 {
		return false
	}
	if sess >= user.SessionLimit || week >= user.WeekLimit {
		return false
	}
	return true
}

func priorityRank(p string) int {
	switch p {
	case store.PriorityCritical:
		return 4
	case store.PriorityHigh:
		return 3
	case store.PriorityMedium:
		return 2
	case store.PriorityLow:
		return 1
	default:
		return 0
	}
}
