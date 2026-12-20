package runner

import (
	"context"
	"io"
	"time"

	"nightshift/internal/store"
)

// StartAgentSpec defines one containerized agent invocation.
type StartAgentSpec struct {
	RunID            string
	UserSub          string
	Agent            string
	ClaudeToken      string
	GHToken          string
	CopilotToken     string
	AntigravityToken string
	RunToken         string
	InternalURL      string
	GitName          string
	GitEmail         string
	Timeout          time.Duration
}

// AgentRepo describes one repository the agent container should clone into /work/<alias>.
type AgentRepo struct {
	Alias        string   `json:"alias"`
	URL          string   `json:"url"`
	DefaultBase  string   `json:"defaultBase,omitempty"`
	AllowedTools []string `json:"allowedTools,omitempty"`
	Model        string   `json:"model,omitempty"`
}

// BootstrapPayload is returned to the agent container via GET /internal/runs/{runId}/bootstrap.
type BootstrapPayload struct {
	RunID         string            `json:"runId"`
	TeamID        string            `json:"teamId"`
	ItemNumber    int64             `json:"itemNumber"`
	Branch        string            `json:"branch"`
	Agent         string            `json:"agent,omitempty"`
	Repos         []AgentRepo       `json:"repos"`
	SkillsRepo    string            `json:"skillsRepo,omitempty"`
	SkillsBranch  string            `json:"skillsBranch,omitempty"`
	Prompt        string            `json:"prompt"`
	Model         string            `json:"model,omitempty"`
	Models        map[string]string `json:"models,omitempty"`
	AllowAllTools bool              `json:"allowAllTools"`
	SessionID     string            `json:"sessionId,omitempty"`
	Resume        bool              `json:"resume"`
	HasPVC        bool              `json:"hasPVC"`
}

// Runtime abstracts container execution (Kubernetes Jobs in prod, Docker locally).
type Runtime interface {
	StartAgent(ctx context.Context, spec StartAgentSpec) (runtimeRef string, logs io.ReadCloser, waitFn func() error, err error)
	StopAgent(ctx context.Context, runtimeRef string) error
	RunUsageProbe(ctx context.Context, userSub, claudeToken string) (*store.UsageSnapshot, error)
}
