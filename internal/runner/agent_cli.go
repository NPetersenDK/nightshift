package runner

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"nightshift/internal/store"
)

const resultGrace = 60 * time.Second

// RunAgentCLI runs inside the nightshift-agent container:
// fetches the task bootstrap payload from the server, clones repos, checks out the branch,
// runs Claude Code streaming JSON stdout directly, and enforces resultGrace linger cleanup.
func RunAgentCLI() error {
	internalURL := strings.TrimRight(os.Getenv("NIGHTSHIFT_INTERNAL_URL"), "/")
	runID := os.Getenv("NIGHTSHIFT_RUN_ID")
	runToken := os.Getenv("NIGHTSHIFT_RUN_TOKEN")
	if internalURL == "" || runID == "" || runToken == "" {
		return fmt.Errorf("missing NIGHTSHIFT_INTERNAL_URL, NIGHTSHIFT_RUN_ID, or NIGHTSHIFT_RUN_TOKEN")
	}

	req, err := http.NewRequest(http.MethodGet, fmt.Sprintf("%s/internal/runs/%s/bootstrap", internalURL, runID), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+runToken)
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return fmt.Errorf("fetch bootstrap: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 400))
		return fmt.Errorf("bootstrap HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var boot BootstrapPayload
	if err := json.NewDecoder(resp.Body).Decode(&boot); err != nil {
		return fmt.Errorf("decode bootstrap: %w", err)
	}

	// Setup git identity & gh credential helper (token stays in env, never written into .git/config URLs).
	_ = exec.Command("git", "config", "--global", "--add", "safe.directory", "*").Run()
	if os.Getenv("GH_TOKEN") != "" {
		_ = exec.Command("gh", "auth", "setup-git").Run()
	}
	if name := os.Getenv("NIGHTSHIFT_GIT_NAME"); name != "" {
		_ = exec.Command("git", "config", "--global", "user.name", name).Run()
	}
	if email := os.Getenv("NIGHTSHIFT_GIT_EMAIL"); email != "" {
		_ = exec.Command("git", "config", "--global", "user.email", email).Run()
	}

	workDir, _ := os.Getwd()
	if workDir == "" {
		workDir = "/work"
	}

	for _, r := range boot.Repos {
		dest := filepath.Join(workDir, r.Alias)
		if _, err := os.Stat(dest); err != nil {
			out, err := exec.Command("git", "clone", r.URL, dest).CombinedOutput()
			if err != nil {
				return fmt.Errorf("git clone %s: %s", r.Alias, strings.TrimSpace(string(out)))
			}
		}
		_, _ = runGit(dest, "fetch", "origin", "--prune")
		base := r.DefaultBase
		if base == "" {
			base = detectBaseBranch(dest)
		}
		if remoteBranchExists(dest, boot.Branch) {
			if _, err := runGit(dest, "checkout", "-B", boot.Branch, "origin/"+boot.Branch); err != nil {
				return err
			}
		} else {
			if _, err := runGit(dest, "checkout", "-b", boot.Branch, "origin/"+base); err != nil {
				return err
			}
		}
	}

	if boot.SkillsRepo != "" {
		installSkillsRepo(boot.SkillsRepo, boot.SkillsBranch)
	}

	agent := strings.ToLower(strings.TrimSpace(boot.Agent))
	if agent == "" {
		agent = strings.ToLower(strings.TrimSpace(os.Getenv("NIGHTSHIFT_AGENT")))
	}
	if agent == "" {
		agent = store.AgentClaude
	}

	var cmd *exec.Cmd
	switch agent {
	case store.AgentCopilot:
		args := []string{"-p", boot.Prompt, "--allow-all"}
		if boot.Model != "" {
			args = append(args, "--model", boot.Model)
		}
		cmd = exec.Command("copilot", args...)
	case store.AgentAntigravity:
		args := []string{"-p", boot.Prompt, "--output-format", "json"}
		if boot.Model != "" {
			args = append(args, "--model", boot.Model)
		}
		cmd = exec.Command("agy", args...)
	default:
		args := buildClaudeArgs(boot)
		cmd = exec.Command("claude", args...)
		cmd.Stdin = strings.NewReader(boot.Prompt)
	}
	cmd.Dir = workDir
	cmd.Stderr = os.Stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start claude: %w", err)
	}

	var linger *time.Timer
	kill := func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
	}
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		line := sc.Text()
		fmt.Println(line)
		if linger != nil {
			linger.Stop()
			linger = nil
		}
		if isFinalResult(line) {
			linger = time.AfterFunc(resultGrace, kill)
		}
	}
	if linger != nil {
		linger.Stop()
	}
	_ = cmd.Wait()
	return nil
}

func installSkillsRepo(repoURL, branch string) {
	if branch == "" {
		branch = "main"
	}
	dest := filepath.Join(os.TempDir(), "nightshift-skills")
	_ = os.RemoveAll(dest)
	out, err := exec.Command("git", "clone", "--depth", "1", "--branch", branch, repoURL, dest).CombinedOutput()
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: failed to clone skills repo %s (%s): %s\n", repoURL, branch, strings.TrimSpace(string(out)))
		return
	}
	srcDir := dest
	if fi, err := os.Stat(filepath.Join(dest, "skills")); err == nil && fi.IsDir() {
		srcDir = filepath.Join(dest, "skills")
	}
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		return
	}
	home, _ := os.UserHomeDir()
	if home == "" {
		home = "/home/agent"
	}
	targets := []string{
		filepath.Join(home, ".claude", "skills"),
		filepath.Join(home, ".gemini", "config", "skills"),
		filepath.Join(home, ".agents", "skills"),
		filepath.Join(home, ".copilot", "skills"),
	}
	for _, t := range targets {
		_ = os.MkdirAll(t, 0o755)
	}
	for _, ent := range entries {
		if !ent.IsDir() || strings.HasPrefix(ent.Name(), ".") {
			continue
		}
		skillPath := filepath.Join(srcDir, ent.Name())
		if _, err := os.Stat(filepath.Join(skillPath, "SKILL.md")); err != nil {
			continue
		}
		for _, t := range targets {
			link := filepath.Join(t, ent.Name())
			_ = os.RemoveAll(link)
			_ = os.Symlink(skillPath, link)
		}
	}
}

func buildClaudeArgs(boot BootstrapPayload) []string {
	args := []string{"-p", "--output-format", "stream-json", "--verbose"}
	agentsJSON := buildAgentsJSON(boot.Models)
	if boot.AllowAllTools {
		args = append(args, "--dangerously-skip-permissions", "--agents", agentsJSON)
	} else {
		tools := []string{"Agent", "Read", "Edit", "Write", "Glob", "Grep", "Bash(git *)", "Bash(gh *)", "Bash(nightshift close*)"}
		for _, r := range boot.Repos {
			tools = append(tools, r.AllowedTools...)
		}
		args = append(args, "--permission-mode", "acceptEdits", "--permission-prompts", "none",
			"--allowedTools", strings.Join(tools, ","), "--agents", agentsJSON)
	}
	if boot.SessionID != "" {
		if boot.Resume && boot.HasPVC {
			args = append(args, "--resume", boot.SessionID)
		} else {
			args = append(args, "--session-id", boot.SessionID)
		}
	}
	model := boot.Model
	for _, r := range boot.Repos {
		if r.Model != "" {
			model = r.Model
			break
		}
	}
	if model != "" {
		args = append(args, "--model", model)
	}
	return args
}

func buildAgentsJSON(overrides map[string]string) string {
	m := map[string]string{"simple": "haiku", "standard": "sonnet", "complex": "opus"}
	for k, v := range overrides {
		if v != "" {
			m[k] = v
		}
	}
	type agent struct {
		Model       string `json:"model"`
		Description string `json:"description"`
		Prompt      string `json:"prompt"`
	}
	reply := " Reply with a few lines: files changed, anything unfinished."
	b, _ := json.Marshal(map[string]agent{
		"worker-simple":   {m["simple"], "Small/simple task: single-file edit, rename, config, docs, trivial fix.", "You implement one small, well-scoped change. Follow the instructions given." + reply},
		"worker-standard": {m["standard"], "Medium/large task of easy-to-complex difficulty: features, bugfixes, refactors across a few files.", "You implement one scoped change completely, incl. build/tests where present." + reply},
		"worker-complex":  {m["complex"], "Very large or complex task: architecture, cross-repo design, hard debugging, security-sensitive changes.", "You implement one hard change carefully, incl. build/tests where present." + reply},
		"verifier":        {m["complex"], "Reviews the finished diff against the task. Use once before the PR.", `Review the diff (git diff against base) versus the task. Check correctness, missed requirements, broken builds/tests, interface mismatches between repos. Do not edit files. Reply "OK" or a short list of concrete problems.`},
	})
	return string(b)
}

func runGit(dir string, args ...string) (string, error) {
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	s := strings.TrimSpace(string(out))
	if err != nil {
		return s, fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, s)
	}
	return s, nil
}

func detectBaseBranch(dir string) string {
	if b, err := runGit(dir, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"); err == nil && b != "" {
		return strings.TrimPrefix(b, "origin/")
	}
	return "main"
}

func remoteBranchExists(dir, branch string) bool {
	_, err := runGit(dir, "ls-remote", "--exit-code", "--heads", "origin", branch)
	return err == nil
}

var reUsage = regexp.MustCompile(`^\s*(.+?):\s*(\d+(?:\.\d+)?)%\s*used\s*[·\-]\s*resets\s*(.+?)\s*$`)

// RunUsageCLI probes Claude subscription usage via /usage with a haiku fallback
// and writes store.UsageSnapshot JSON to stdout.
func RunUsageCLI() error {
	if snap := probeUsageCommand(); snap != nil {
		return json.NewEncoder(os.Stdout).Encode(snap)
	}
	if snap := probeUsageHaiku(); snap != nil {
		return json.NewEncoder(os.Stdout).Encode(snap)
	}
	return fmt.Errorf("could not read Claude usage")
}

func probeUsageCommand() *store.UsageSnapshot {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "claude", "-p", "/usage", "--output-format", "json", "--safe-mode", "--no-session-persistence").Output()
	if err != nil {
		return nil
	}
	var obj struct {
		Result string `json:"result"`
	}
	if json.Unmarshal(out, &obj) != nil {
		return nil
	}
	snap := &store.UsageSnapshot{Source: "/usage", CheckedAt: time.Now().UTC()}
	for _, l := range strings.Split(obj.Result, "\n") {
		if m := reUsage.FindStringSubmatch(l); m != nil {
			var pct float64
			_, _ = fmt.Sscanf(m[2], "%f", &pct)
			snap.Windows = append(snap.Windows, store.UsageWindow{Name: strings.TrimSpace(m[1]), Used: pct / 100, Reset: strings.TrimSpace(m[3])})
		}
	}
	if len(snap.Windows) == 0 {
		return nil
	}
	return snap
}

func probeUsageHaiku() *store.UsageSnapshot {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "claude", "-p", "ok", "--model", "haiku", "--output-format", "stream-json", "--verbose", "--tools", "", "--safe-mode", "--no-session-persistence").Output()
	if err != nil {
		return nil
	}
	var rl *Event
	for _, l := range strings.Split(string(out), "\n") {
		l = strings.TrimSpace(l)
		if !strings.HasPrefix(l, "{") {
			continue
		}
		var e Event
		if json.Unmarshal([]byte(l), &e) == nil && e.Type == "rate_limit_event" {
			ev := e
			rl = &ev
		}
	}
	if rl == nil {
		return nil
	}
	names := map[string]string{"five_hour": "Current session", "seven_day": "Current week (all models)"}
	snap := &store.UsageSnapshot{Source: "probe", CheckedAt: time.Now().UTC()}
	for k, w := range rl.RateLimitInfo.UnifiedWindows {
		n := k
		if v, ok := names[k]; ok {
			n = v
		}
		snap.Windows = append(snap.Windows, store.UsageWindow{
			Name:  n,
			Used:  w.Utilization,
			Reset: time.Unix(int64(w.ResetsAt), 0).UTC().Format("2006-01-02 15:04 UTC"),
		})
	}
	if len(snap.Windows) == 0 {
		return nil
	}
	return snap
}

// RunCloseCLI is invoked by Claude inside the agent container to close or comment on a task
// via the Nightshift server's scoped internal callback.
func RunCloseCLI(args []string) error {
	fs := flag.NewFlagSet("close", flag.ContinueOnError)
	id := fs.Int64("id", 0, "work item number")
	comment := fs.String("comment", "", "summary or blocker comment")
	commentOnly := fs.Bool("comment-only", false, "add note without closing")
	noCascade := fs.Bool("no-cascade", false, "do not auto-close parent story")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *id == 0 || *comment == "" {
		return fmt.Errorf("close requires --id and --comment")
	}

	internalURL := strings.TrimRight(os.Getenv("NIGHTSHIFT_INTERNAL_URL"), "/")
	runID := os.Getenv("NIGHTSHIFT_RUN_ID")
	runToken := os.Getenv("NIGHTSHIFT_RUN_TOKEN")
	if internalURL == "" || runID == "" || runToken == "" {
		return fmt.Errorf("missing NIGHTSHIFT_INTERNAL_URL, NIGHTSHIFT_RUN_ID, or NIGHTSHIFT_RUN_TOKEN")
	}

	body, _ := json.Marshal(map[string]any{
		"itemNumber":  *id,
		"comment":     *comment,
		"commentOnly": *commentOnly,
		"noCascade":   *noCascade,
	})
	req, err := http.NewRequest(http.MethodPost, fmt.Sprintf("%s/internal/runs/%s/close", internalURL, runID), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+runToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return fmt.Errorf("close request failed: %w", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("close HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	var out struct {
		Lines []string `json:"lines"`
	}
	if json.Unmarshal(data, &out) == nil && len(out.Lines) > 0 {
		for _, l := range out.Lines {
			fmt.Println(l)
		}
		return nil
	}
	fmt.Println("ok")
	return nil
}
