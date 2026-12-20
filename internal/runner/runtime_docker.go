package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"nightshift/internal/config"
	"nightshift/internal/store"
)

// DockerRuntime launches Nightshift agent runs as local Docker containers (used for local dev).
type DockerRuntime struct {
	cfg *config.Config
}

// NewDockerRuntime constructs a DockerRuntime.
func NewDockerRuntime(cfg *config.Config) *DockerRuntime {
	return &DockerRuntime{cfg: cfg}
}

func (d *DockerRuntime) StartAgent(ctx context.Context, spec StartAgentSpec) (string, io.ReadCloser, func() error, error) {
	shortID := spec.RunID
	if len(shortID) > 12 {
		shortID = shortID[:12]
	}
	name := fmt.Sprintf("nightshift-%s-%d", strings.ToLower(shortID), time.Now().Unix())

	homeDir := filepath.Join(d.cfg.DataDir, "claude-home", store.EncodeKey(spec.UserSub))
	hostHomeDir := filepath.Join(d.cfg.HostDataDir, "claude-home", store.EncodeKey(spec.UserSub))
	_ = os.MkdirAll(homeDir, 0o755)

	args := []string{
		"run", "--rm", "--name", name,
		"--add-host=host.docker.internal:host-gateway",
		"-e", "CLAUDE_CODE_OAUTH_TOKEN",
		"-e", "GH_TOKEN",
		"-e", "COPILOT_GITHUB_TOKEN",
		"-e", "GEMINI_API_KEY",
		"-e", "NIGHTSHIFT_AGENT=" + spec.Agent,
		"-e", "NIGHTSHIFT_RUN_TOKEN",
		"-e", "NIGHTSHIFT_RUN_ID=" + spec.RunID,
		"-e", "NIGHTSHIFT_INTERNAL_URL=" + spec.InternalURL,
		"-v", hostHomeDir + ":/home/agent/.claude",
	}
	if d.cfg.DockerNetwork != "" {
		args = append(args, "--network", d.cfg.DockerNetwork)
	}
	if d.cfg.DockerMemory != "" {
		args = append(args, "--memory", d.cfg.DockerMemory)
	}
	if d.cfg.DockerCPUs != "" {
		args = append(args, "--cpus", d.cfg.DockerCPUs)
	}
	if spec.GitName != "" {
		args = append(args, "-e", "NIGHTSHIFT_GIT_NAME="+spec.GitName)
	}
	if spec.GitEmail != "" {
		args = append(args, "-e", "NIGHTSHIFT_GIT_EMAIL="+spec.GitEmail)
	}
	args = append(args, d.cfg.AgentImage, "nightshift", "agent-run")

	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Env = append(os.Environ(),
		"CLAUDE_CODE_OAUTH_TOKEN="+spec.ClaudeToken,
		"GH_TOKEN="+spec.GHToken,
		"COPILOT_GITHUB_TOKEN="+spec.CopilotToken,
		"GEMINI_API_KEY="+spec.AntigravityToken,
		"NIGHTSHIFT_RUN_TOKEN="+spec.RunToken,
	)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", nil, nil, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return "", nil, nil, fmt.Errorf("docker start: %w", err)
	}
	waitFn := func() error {
		werr := cmd.Wait()
		if werr != nil && stderr.Len() > 0 {
			return fmt.Errorf("%w: %s", werr, clip(stderr.String(), 300))
		}
		return werr
	}
	return name, stdout, waitFn, nil
}

func (d *DockerRuntime) StopAgent(_ context.Context, runtimeRef string) error {
	return exec.Command("docker", "kill", runtimeRef).Run()
}

func (d *DockerRuntime) RunUsageProbe(ctx context.Context, _, claudeToken string) (*store.UsageSnapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()

	args := []string{
		"run", "--rm",
		"-e", "CLAUDE_CODE_OAUTH_TOKEN",
		d.cfg.AgentImage, "nightshift", "agent-usage",
	}
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Env = append(os.Environ(), "CLAUDE_CODE_OAUTH_TOKEN="+claudeToken)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("usage probe failed: %w (%s)", err, clip(stderr.String(), 300))
	}
	var snap store.UsageSnapshot
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &snap); err != nil {
		return nil, fmt.Errorf("parse usage probe: %w (%s)", err, clip(stdout.String(), 300))
	}
	if snap.CheckedAt.IsZero() {
		snap.CheckedAt = time.Now().UTC()
	}
	return &snap, nil
}
