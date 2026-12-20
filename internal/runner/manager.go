package runner

import (
	"bufio"
	"context"
	"embed"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"nightshift/internal/auth"
	"nightshift/internal/config"
	"nightshift/internal/crypto"
	"nightshift/internal/store"
)

//go:embed prompts/*.md
var promptFS embed.FS

// Manager coordinates container runs, live activity streaming, bootstrap payloads, and usage probes.
type Manager struct {
	cfg      *config.Config
	store    store.Store
	cipher   *crypto.Cipher
	sessions *auth.Manager
	runtime  Runtime
	hub      *ActivityHub

	mu         sync.RWMutex
	bootstraps map[string]*BootstrapPayload
}

// NewManager creates a run Manager.
func NewManager(cfg *config.Config, s store.Store, c *crypto.Cipher, sessions *auth.Manager, rt Runtime, hub *ActivityHub) *Manager {
	return &Manager{
		cfg:        cfg,
		store:      s,
		cipher:     c,
		sessions:   sessions,
		runtime:    rt,
		hub:        hub,
		bootstraps: make(map[string]*BootstrapPayload),
	}
}

// Hub returns the ActivityHub used for SSE broadcasting.
func (m *Manager) Hub() *ActivityHub { return m.hub }

// GetBootstrap returns the pending BootstrapPayload for a container run.
func (m *Manager) GetBootstrap(runID string) (*BootstrapPayload, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	b, ok := m.bootstraps[runID]
	return b, ok
}

func (m *Manager) setBootstrap(runID string, b *BootstrapPayload) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.bootstraps[runID] = b
}

func (m *Manager) delBootstrap(runID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.bootstraps, runID)
}

func expandPrompt(file string, vars map[string]string) string {
	b, _ := promptFS.ReadFile("prompts/" + file)
	text := string(b)
	for k, v := range vars {
		text = strings.ReplaceAll(text, "{{"+k+"}}", v)
	}
	return text
}

func formatAgentRepos(repos []AgentRepo) string {
	lines := make([]string, len(repos))
	for i, r := range repos {
		base := r.DefaultBase
		if base == "" {
			base = "main"
		}
		lines[i] = fmt.Sprintf("- %s: ./%s (base %s)", r.Alias, r.Alias, base)
	}
	return strings.Join(lines, "\n")
}

// CountActiveRunsByUser returns how many active (starting/running) runs userSub currently owns.
func (m *Manager) CountActiveRunsByUser(ctx context.Context, userSub string, autoOnly bool) (int, error) {
	runs, err := m.store.ListRuns(ctx, "", 200)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, r := range runs {
		if r.UserSub == userSub && r.IsActive() {
			if autoOnly && r.Trigger != store.TriggerAutoQueue && r.Trigger != store.TriggerResume {
				continue
			}
			n++
		}
	}
	return n, nil
}

// StartTask starts a new containerized agent run on a work item using userSub's default agent and model.
func (m *Manager) StartTask(ctx context.Context, teamID string, itemNum int64, userSub, trigger string) (*store.Run, error) {
	return m.StartTaskWithOptions(ctx, teamID, itemNum, userSub, trigger, StartOptions{})
}

// StartTaskWithOptions starts a new containerized agent run with optional agent/model overrides.
func (m *Manager) StartTaskWithOptions(ctx context.Context, teamID string, itemNum int64, userSub, trigger string, opt StartOptions) (*store.Run, error) {
	team, err := m.store.GetTeam(ctx, teamID)
	if err != nil {
		return nil, err
	}
	if team.AIDisabled {
		return nil, errors.New("AI agents are disabled for this team")
	}
	item, err := m.store.GetWorkItem(ctx, teamID, itemNum)
	if err != nil {
		return nil, err
	}
	if item.ActiveRunID != "" {
		existing, rerr := m.store.GetRun(ctx, teamID, item.ActiveRunID)
		if rerr == nil && existing.IsActive() {
			return nil, fmt.Errorf("item #%d already has an active run", itemNum)
		}
		// Stale ActiveRunID pointing to a failed/finished/missing run: clear it and allow retry.
		item.ActiveRunID = ""
		_ = m.store.UpdateWorkItem(ctx, item)
	}
	user, err := m.store.GetUser(ctx, userSub)
	if err != nil {
		return nil, err
	}
	agent := strings.ToLower(strings.TrimSpace(opt.Agent))
	if agent == "" {
		agent = user.PreferredAgent()
	}
	switch agent {
	case store.AgentClaude, store.AgentCopilot, store.AgentAntigravity:
	default:
		return nil, fmt.Errorf("unsupported agent %q", agent)
	}
	model := strings.TrimSpace(opt.Model)
	if model == "" {
		model = strings.TrimSpace(user.DefaultModel)
	}

	if !user.HasGHToken() {
		return nil, errors.New("GitHub token is not configured in Credentials")
	}
	ghToken, err := m.cipher.Open(user.GHTokenEnc)
	if err != nil {
		return nil, fmt.Errorf("decrypt GitHub token: %w", err)
	}

	var claudeToken, copilotToken, antigravityToken string
	switch agent {
	case store.AgentClaude:
		if !user.HasClaudeToken() {
			return nil, errors.New("Claude OAuth token is not configured in Credentials")
		}
		claudeToken, err = m.cipher.Open(user.ClaudeTokenEnc)
		if err != nil {
			return nil, fmt.Errorf("decrypt Claude token: %w", err)
		}
	case store.AgentCopilot:
		if user.HasCopilotToken() {
			copilotToken, err = m.cipher.Open(user.CopilotTokenEnc)
			if err != nil {
				return nil, fmt.Errorf("decrypt Copilot token: %w", err)
			}
		} else {
			copilotToken = ghToken
		}
	case store.AgentAntigravity:
		if !user.HasAntigravityToken() {
			return nil, errors.New("Antigravity CLI token is not configured in Credentials")
		}
		antigravityToken, err = m.cipher.Open(user.AntigravityTokenEnc)
		if err != nil {
			return nil, fmt.Errorf("decrypt Antigravity token: %w", err)
		}
	}

	activeCount, err := m.CountActiveRunsByUser(ctx, userSub, false)
	if err != nil {
		return nil, err
	}
	maxRuns := m.cfg.MaxUserRuns
	if maxRuns <= 0 {
		maxRuns = 2
	}
	if activeCount >= maxRuns {
		return nil, fmt.Errorf("concurrent run limit reached (%d/%d)", activeCount, maxRuns)
	}

	// Resolve parent chain for repo inheritance and prompt context.
	var parent, grandparent *store.WorkItem
	if item.ParentNumber > 0 {
		parent, _ = m.store.GetWorkItem(ctx, teamID, item.ParentNumber)
		if parent != nil && parent.ParentNumber > 0 {
			grandparent, _ = m.store.GetWorkItem(ctx, teamID, parent.ParentNumber)
		}
	}
	branch, aliases, repos, unknown, prompt := buildTaskPrompt(team, item, parent, grandparent)
	if len(aliases) == 0 {
		return nil, errors.New("no repository configured on this task, story, or feature")
	}
	if len(unknown) > 0 {
		return nil, fmt.Errorf("unknown repository alias(es) for team %s: %s", team.Name, strings.Join(unknown, ", "))
	}

	runID := store.NewID(10)
	sessionID := store.NewUUID()
	run := &store.Run{
		RunID:      runID,
		TeamID:     teamID,
		ItemNumber: item.Number,
		ItemTitle:  item.Title,
		UserSub:    user.Subject,
		UserName:   user.Name,
		Trigger:    trigger,
		Agent:      agent,
		Model:      model,
		Status:     store.RunStarting,
		Branch:     branch,
		Repos:      aliases,
		SessionID:  sessionID,
		StartedAt:  time.Now().UTC(),
	}
	if err := m.store.SaveRun(ctx, run); err != nil {
		return nil, err
	}

	item.Status = store.StatusInProgress
	item.ActiveRunID = runID
	item.Branch = branch
	item.QueuedForAuto = false
	detail := fmt.Sprintf("Started %s run on branch %s", agent, branch)
	if model != "" {
		detail = fmt.Sprintf("Started %s (%s) run on branch %s", agent, model, branch)
	}
	store.AppendHistory(item, user.Name, "run_started", detail)
	_ = m.store.UpdateWorkItem(ctx, item)

	skillsRepo := strings.TrimSpace(team.SkillsRepo)
	skillsBranch := strings.TrimSpace(team.SkillsBranch)
	if skillsRepo == "" {
		skillsRepo = m.cfg.SkillsRepo
		skillsBranch = m.cfg.SkillsBranch
	}
	boot := &BootstrapPayload{
		RunID:         runID,
		TeamID:        teamID,
		ItemNumber:    item.Number,
		Branch:        branch,
		Agent:         agent,
		Repos:         repos,
		SkillsRepo:    skillsRepo,
		SkillsBranch:  skillsBranch,
		Prompt:        prompt,
		Model:         model,
		Models:        team.Models,
		AllowAllTools: m.cfg.DockerAllowAllTools,
		SessionID:     sessionID,
		Resume:        false,
		HasPVC:        m.cfg.Runtime == "docker" || m.cfg.K8sClaudeHomePVC != "",
	}
	m.launchAsync(run, boot, user, claudeToken, ghToken, copilotToken, antigravityToken)
	return run, nil
}

// PreviewPrompt returns the exact branch, resolved repos, and prompt that would be sent to the agent.
func (m *Manager) PreviewPrompt(ctx context.Context, teamID string, itemNum int64) (branch string, aliases []string, prompt string, err error) {
	team, err := m.store.GetTeam(ctx, teamID)
	if err != nil {
		return "", nil, "", err
	}
	item, err := m.store.GetWorkItem(ctx, teamID, itemNum)
	if err != nil {
		return "", nil, "", err
	}
	var parent, grandparent *store.WorkItem
	if item.ParentNumber > 0 {
		parent, _ = m.store.GetWorkItem(ctx, teamID, item.ParentNumber)
		if parent != nil && parent.ParentNumber > 0 {
			grandparent, _ = m.store.GetWorkItem(ctx, teamID, parent.ParentNumber)
		}
	}
	branch, aliases, _, _, prompt = buildTaskPrompt(team, item, parent, grandparent)
	return branch, aliases, prompt, nil
}

func buildTaskPrompt(team *store.Team, item, parent, grandparent *store.WorkItem) (branch string, aliases []string, repos []AgentRepo, unknown []string, prompt string) {
	aliases = store.ResolveItemRepos(item, parent, grandparent)
	for _, a := range aliases {
		tr, ok := team.FindRepo(a)
		if !ok {
			unknown = append(unknown, a)
			continue
		}
		repos = append(repos, AgentRepo{
			Alias:        tr.Alias,
			URL:          tr.URL,
			DefaultBase:  tr.DefaultBase,
			AllowedTools: tr.AllowedTools,
			Model:        tr.Model,
		})
	}
	branchBase := item
	if parent != nil && parent.Type == store.ItemTypeStory {
		branchBase = parent
	}
	branch = item.Branch
	if branch == "" {
		prefix := "task"
		if branchBase.Type == store.ItemTypeStory {
			prefix = "us"
		}
		branch = fmt.Sprintf("feature/%s%d-%s", prefix, branchBase.Number, store.Slugify(branchBase.Title))
	}
	var ctxLines []string
	if parent != nil {
		ctxLines = append(ctxLines, fmt.Sprintf("Context: %s #%d %q. %s", parent.Type, parent.Number, parent.Title, parent.Description))
	}
	if grandparent != nil {
		ctxLines = append(ctxLines, fmt.Sprintf("%s #%d %q.", grandparent.Type, grandparent.Number, grandparent.Title))
	}
	taskBody := strings.TrimSpace(item.Description + "\n" + item.AcceptanceCriteria)
	prompt = expandPrompt("prompt.md", map[string]string{
		"taskId":    fmt.Sprint(item.Number),
		"taskTitle": item.Title,
		"taskBody":  taskBody,
		"context":   strings.Join(ctxLines, "\n"),
		"branch":    branch,
		"repos":     formatAgentRepos(repos),
		"close":     "nightshift close",
	})
	return branch, aliases, repos, unknown, prompt
}

// ResumeRun restarts a paused run using prompt-resume.md on the same branch/session.
func (m *Manager) ResumeRun(ctx context.Context, prev *store.Run) (*store.Run, error) {
	team, err := m.store.GetTeam(ctx, prev.TeamID)
	if err != nil {
		return nil, err
	}
	item, err := m.store.GetWorkItem(ctx, prev.TeamID, prev.ItemNumber)
	if err != nil {
		return nil, err
	}
	user, err := m.store.GetUser(ctx, prev.UserSub)
	if err != nil {
		return nil, err
	}
	claudeToken, err := m.cipher.Open(user.ClaudeTokenEnc)
	if err != nil || claudeToken == "" {
		return nil, errors.New("user Claude token missing")
	}
	ghToken, err := m.cipher.Open(user.GHTokenEnc)
	if err != nil || ghToken == "" {
		return nil, errors.New("user GitHub token missing")
	}

	var repos []AgentRepo
	for _, a := range prev.Repos {
		if tr, ok := team.FindRepo(a); ok {
			repos = append(repos, AgentRepo{
				Alias:        tr.Alias,
				URL:          tr.URL,
				DefaultBase:  tr.DefaultBase,
				AllowedTools: tr.AllowedTools,
				Model:        tr.Model,
			})
		}
	}
	prompt := expandPrompt("prompt-resume.md", map[string]string{
		"taskId":    fmt.Sprint(prev.ItemNumber),
		"taskTitle": prev.ItemTitle,
		"branch":    prev.Branch,
		"repos":     formatAgentRepos(repos),
		"close":     "nightshift close",
	})

	prev.Status = store.RunStarting
	prev.ResumeAfter = 0
	prev.Trigger = store.TriggerResume
	prev.StartedAt = time.Now().UTC()
	_ = m.store.SaveRun(ctx, prev)

	item.ActiveRunID = prev.RunID
	item.Status = store.StatusInProgress
	_ = m.store.UpdateWorkItem(ctx, item)

	agent := prev.Agent
	if agent == "" {
		agent = store.AgentClaude
	}
	skillsRepo := strings.TrimSpace(team.SkillsRepo)
	skillsBranch := strings.TrimSpace(team.SkillsBranch)
	if skillsRepo == "" {
		skillsRepo = m.cfg.SkillsRepo
		skillsBranch = m.cfg.SkillsBranch
	}
	boot := &BootstrapPayload{
		RunID:         prev.RunID,
		TeamID:        prev.TeamID,
		ItemNumber:    prev.ItemNumber,
		Branch:        prev.Branch,
		Agent:         agent,
		Repos:         repos,
		SkillsRepo:    skillsRepo,
		SkillsBranch:  skillsBranch,
		Prompt:        prompt,
		Model:         prev.Model,
		Models:        team.Models,
		AllowAllTools: m.cfg.DockerAllowAllTools,
		SessionID:     prev.SessionID,
		Resume:        true,
		HasPVC:        m.cfg.Runtime == "docker" || m.cfg.K8sClaudeHomePVC != "",
	}
	m.launchAsync(prev, boot, user, claudeToken, ghToken, "", "")
	return prev, nil
}

// StartOptions allows callers to override the user's default agent and model for a single run.
type StartOptions struct {
	Agent string
	Model string
}

func (m *Manager) launchAsync(run *store.Run, boot *BootstrapPayload, user *store.User, claudeToken, ghToken, copilotToken, antigravityToken string) {
	m.setBootstrap(run.RunID, boot)
	m.hub.Publish(run.RunID, ActivityEvent{Kind: "status", Message: fmt.Sprintf("Starting container for #%d on branch %s", run.ItemNumber, run.Branch)})
	m.hub.PublishTeam(TeamEvent{Type: "run_updated", TeamID: run.TeamID, ItemNumber: run.ItemNumber, RunID: run.RunID})

	go func() {
		defer m.delBootstrap(run.RunID)
		if m.runtime == nil {
			m.finishRun(run, store.RunFailed, "Container runtime is not configured", 0)
			return
		}
		timeout := time.Duration(m.cfg.TaskTimeoutMinutes) * time.Minute
		runTok, err := m.sessions.MintRunToken(run.RunID, run.TeamID, run.ItemNumber, timeout+30*time.Minute)
		if err != nil {
			m.finishRun(run, store.RunFailed, "Failed to mint run token: "+err.Error(), 0)
			return
		}

		ctx, cancel := context.WithTimeout(context.Background(), timeout+5*time.Minute)
		defer cancel()

		gitName := user.GitName
		if gitName == "" {
			gitName = user.Name
		}
		gitEmail := user.GitEmail
		if gitEmail == "" {
			gitEmail = user.Email
		}

		ref, logs, waitFn, err := m.runtime.StartAgent(ctx, StartAgentSpec{
			RunID:            run.RunID,
			UserSub:          user.Subject,
			Agent:            boot.Agent,
			ClaudeToken:      claudeToken,
			GHToken:          ghToken,
			CopilotToken:     copilotToken,
			AntigravityToken: antigravityToken,
			RunToken:         runTok,
			InternalURL:      m.cfg.InternalURL,
			GitName:          gitName,
			GitEmail:         gitEmail,
			Timeout:          timeout,
		})
		if err != nil {
			slog.Error("start agent container failed", "runId", run.RunID, "err", err)
			m.finishRun(run, store.RunFailed, "Container start failed: "+err.Error(), 0)
			return
		}

		run.RuntimeRef = ref
		run.Status = store.RunRunning
		_ = m.store.SaveRun(context.Background(), run)
		m.hub.Publish(run.RunID, ActivityEvent{Kind: "status", Message: "Container running: " + ref})
		m.hub.PublishTeam(TeamEvent{Type: "run_updated", TeamID: run.TeamID, ItemNumber: run.ItemNumber, RunID: run.RunID})

		var lastResult, lastLimit *Event
		if logs != nil {
			sc := bufio.NewScanner(logs)
			sc.Buffer(make([]byte, 1<<20), 64<<20)
			for sc.Scan() {
				ev, activities := ParseActivityLine(sc.Text())
				if ev != nil {
					if ev.Type == "result" {
						cp := *ev
						lastResult = &cp
					} else if ev.Type == "rate_limit_event" {
						cp := *ev
						lastLimit = &cp
					}
				}
				for _, a := range activities {
					m.hub.Publish(run.RunID, a)
				}
			}
			_ = logs.Close()
		}

		var waitErr error
		if waitFn != nil {
			waitErr = waitFn()
		}

		// Reload run in case StopRun already marked it stopped.
		if latest, err := m.store.GetRun(context.Background(), run.TeamID, run.RunID); err == nil && latest.Status == store.RunStopped {
			return
		}

		if isLimitHit(lastResult) {
			reset := time.Now().Unix() + 900
			if lastLimit != nil && lastLimit.RateLimitInfo.ResetsAt > 0 {
				reset = int64(lastLimit.RateLimitInfo.ResetsAt)
			}
			resumeAt := reset + 60
			msg := fmt.Sprintf("Usage limit hit; paused until %s", time.Unix(resumeAt, 0).UTC().Format("15:04 UTC"))
			m.finishRun(run, store.RunPaused, msg, resumeAt)
			return
		}

		if lastResult == nil || lastResult.IsError {
			run.Attempts++
			why := "Agent exited without result"
			if lastResult != nil && lastResult.resultText() != "" {
				why = clip(lastResult.resultText(), 300)
			} else if waitErr != nil {
				why = clip(waitErr.Error(), 300)
			}
			m.finishRun(run, store.RunFailed, why, 0)
			return
		}

		// Check whether Claude closed the task via nightshift close.
		item, err := m.store.GetWorkItem(context.Background(), run.TeamID, run.ItemNumber)
		if err == nil && item.Status == store.StatusDone {
			summary := clip(lastResult.resultText(), 300)
			if summary == "" {
				summary = "Completed"
			}
			m.finishRun(run, store.RunCompleted, summary, 0)
			return
		}
		summary := clip(lastResult.resultText(), 300)
		if summary == "" {
			summary = "Finished without closing task (needs attention)"
		}
		m.finishRun(run, store.RunNeedsAttention, summary, 0)
	}()
}

func (m *Manager) finishRun(run *store.Run, status, summary string, resumeAfter int64) {
	now := time.Now().UTC()
	run.Status = status
	run.Summary = summary
	run.ResumeAfter = resumeAfter
	if status != store.RunPaused {
		run.FinishedAt = &now
	}
	if status == store.RunFailed || status == store.RunNeedsAttention {
		recent := m.hub.Recent(run.RunID)
		if len(recent) > 20 {
			recent = recent[len(recent)-20:]
		}
		var lines []string
		for _, ev := range recent {
			lines = append(lines, fmt.Sprintf("%s [%s] %s", ev.Timestamp.UTC().Format("15:04:05"), ev.Kind, ev.Message))
		}
		if len(lines) > 0 {
			tail := strings.Join(lines, "\n")
			if len(tail) > 4000 {
				tail = tail[len(tail)-4000:]
			}
			run.ErrorLog = tail
		}
	}
	_ = m.store.SaveRun(context.Background(), run)

	if item, err := m.store.GetWorkItem(context.Background(), run.TeamID, run.ItemNumber); err == nil {
		if item.ActiveRunID == run.RunID && status != store.RunPaused {
			item.ActiveRunID = ""
		}
		if status == store.RunFailed || status == store.RunNeedsAttention {
			store.AppendNote(item, "Nightshift", fmt.Sprintf("Run %s: %s", status, summary))
		}
		action := "run_" + status
		store.AppendHistory(item, "Nightshift", action, fmt.Sprintf("[%s] %s", run.Agent, summary))
		_ = m.store.UpdateWorkItem(context.Background(), item)
	}
	kind := "status"
	if status == store.RunFailed {
		kind = "error"
	} else if status == store.RunCompleted {
		kind = "result"
	}
	m.hub.Publish(run.RunID, ActivityEvent{Kind: kind, Message: summary})
	m.hub.PublishTeam(TeamEvent{Type: "run_updated", TeamID: run.TeamID, ItemNumber: run.ItemNumber, RunID: run.RunID})
}

// StopRun terminates an active container run.
func (m *Manager) StopRun(ctx context.Context, runID, actor string) (*store.Run, error) {
	run, err := m.store.FindRunByID(ctx, runID)
	if err != nil {
		return nil, err
	}
	if run.RuntimeRef != "" && m.runtime != nil {
		_ = m.runtime.StopAgent(ctx, run.RuntimeRef)
	}
	now := time.Now().UTC()
	run.Status = store.RunStopped
	run.Summary = "Stopped by " + actor
	run.FinishedAt = &now
	if err := m.store.SaveRun(ctx, run); err != nil {
		return nil, err
	}
	if item, err := m.store.GetWorkItem(ctx, run.TeamID, run.ItemNumber); err == nil && item.ActiveRunID == run.RunID {
		item.ActiveRunID = ""
		store.AppendHistory(item, actor, "run_stopped", fmt.Sprintf("Stopped %s run", run.Agent))
		_ = m.store.UpdateWorkItem(ctx, item)
	}
	m.hub.Publish(run.RunID, ActivityEvent{Kind: "status", Message: "Stopped by " + actor})
	m.hub.PublishTeam(TeamEvent{Type: "run_updated", TeamID: run.TeamID, ItemNumber: run.ItemNumber, RunID: run.RunID})
	return run, nil
}

// CheckUserUsage probes Claude usage for userSub and caches it on the user record.
func (m *Manager) CheckUserUsage(ctx context.Context, userSub string) (*store.UsageSnapshot, error) {
	user, err := m.store.GetUser(ctx, userSub)
	if err != nil {
		return nil, err
	}
	if !user.HasClaudeToken() {
		return nil, errors.New("Claude OAuth token is not configured")
	}
	if m.runtime == nil {
		return nil, errors.New("container runtime is not configured")
	}
	tok, err := m.cipher.Open(user.ClaudeTokenEnc)
	if err != nil {
		return nil, err
	}
	snap, err := m.runtime.RunUsageProbe(ctx, userSub, tok)
	if err != nil {
		return nil, err
	}
	user.LastUsage = snap
	_ = m.store.UpsertUser(ctx, user)
	return snap, nil
}
