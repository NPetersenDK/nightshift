package config

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"nightshift/internal/crypto"
)

// LoginProvider describes a Keycloak SSO button shown on the login screen.
type LoginProvider struct {
	Name string `json:"name"`
	Hint string `json:"hint,omitempty"`
	Icon string `json:"icon,omitempty"`
}

// Config holds all runtime settings loaded from environment variables.
type Config struct {
	HTTPAddr        string
	PublicURL       string
	InternalURL     string
	InsecureCookies bool

	SessionKey    []byte
	EncryptionKey []byte

	OIDCIssuer       string
	OIDCClientID     string
	OIDCClientSecret string
	OIDCRedirectURL  string
	OIDCRolesClaim   string
	OIDCRoleMap      string
	OIDCDefaultRole  string
	OIDCGroupsClaim  string
	LoginProviders   []LoginProvider

	StoreBackend      string // "aztable" or "memory"
	AzureConnString   string
	AzureTablesURL    string
	AzureTablePrefix  string

	Runtime                string // "k8s" or "docker"
	K8sNamespace           string
	K8sAgentServiceAccount string
	K8sImagePullSecrets    []string
	K8sClaudeHomePVC       string
	K8sJobTTLSeconds       int32

	AgentImage          string
	SkillsRepo          string
	SkillsBranch        string
	DockerNetwork       string
	DockerMemory        string
	DockerCPUs          string
	DockerAllowAllTools bool

	AgentCPURequest string
	AgentCPULimit   string
	AgentMemRequest string
	AgentMemLimit   string

	TaskTimeoutMinutes int
	DataDir            string
	HostDataDir        string
	SchedulerInterval  time.Duration
	MaxUserRuns        int
	MaxAutoUserRuns    int
}

func envStr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func envBool(key string, def bool) bool {
	v := strings.TrimSpace(strings.ToLower(os.Getenv(key)))
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return def
	}
	return b
}

func envInt(key string, def int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

func envDuration(key string, def time.Duration) time.Duration {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return def
	}
	return d
}

func splitCSV(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// Load reads and validates server configuration from environment variables.
func Load() (*Config, error) {
	inK8s := os.Getenv("KUBERNETES_SERVICE_HOST") != ""
	runtime := strings.ToLower(envStr("NIGHTSHIFT_RUNTIME", "auto"))
	if runtime == "auto" {
		if inK8s {
			runtime = "k8s"
		} else {
			runtime = "docker"
		}
	}
	if runtime != "k8s" && runtime != "docker" {
		return nil, fmt.Errorf("NIGHTSHIFT_RUNTIME must be auto, k8s, or docker, got %q", runtime)
	}

	defaultInternal := "http://host.docker.internal:8080"
	if runtime == "k8s" {
		defaultInternal = "http://nightshift:80"
	}

	insecure := envBool("NIGHTSHIFT_INSECURE_COOKIES", false)

	// Session key
	var sessionKey []byte
	if raw := os.Getenv("NIGHTSHIFT_SESSION_KEY"); raw != "" {
		if len(raw) < 32 {
			return nil, errors.New("NIGHTSHIFT_SESSION_KEY must be at least 32 bytes")
		}
		sessionKey = []byte(raw)
	} else if insecure {
		sessionKey = make([]byte, 32)
		_, _ = rand.Read(sessionKey)
		slog.Warn("NIGHTSHIFT_SESSION_KEY not set; generated random dev key (sessions reset on restart)")
	} else {
		return nil, errors.New("NIGHTSHIFT_SESSION_KEY is required (at least 32 bytes)")
	}

	// Encryption key
	var encKey []byte
	if raw := os.Getenv("NIGHTSHIFT_ENCRYPTION_KEY"); raw != "" {
		k, err := crypto.ParseKey(raw)
		if err != nil {
			return nil, fmt.Errorf("NIGHTSHIFT_ENCRYPTION_KEY: %w", err)
		}
		encKey = k
	} else if insecure {
		encKey = make([]byte, 32)
		_, _ = rand.Read(encKey)
		slog.Warn("NIGHTSHIFT_ENCRYPTION_KEY not set; generated random dev key (stored tokens cannot survive restart)")
	} else {
		return nil, errors.New("NIGHTSHIFT_ENCRYPTION_KEY is required (at least 32 bytes or base64-encoded 32 bytes)")
	}

	var providers []LoginProvider
	if raw := strings.TrimSpace(os.Getenv("NIGHTSHIFT_LOGIN_PROVIDERS")); raw != "" {
		if err := json.Unmarshal([]byte(raw), &providers); err != nil {
			return nil, fmt.Errorf("NIGHTSHIFT_LOGIN_PROVIDERS: %w", err)
		}
	}

	storeBackend := strings.ToLower(envStr("NIGHTSHIFT_STORE_BACKEND", "aztable"))
	if storeBackend != "aztable" && storeBackend != "memory" {
		return nil, fmt.Errorf("NIGHTSHIFT_STORE_BACKEND must be aztable or memory, got %q", storeBackend)
	}
	connStr := strings.TrimSpace(os.Getenv("AZURE_STORAGE_CONNECTION_STRING"))
	tablesURL := strings.TrimSpace(os.Getenv("AZURE_TABLES_ENDPOINT"))
	if storeBackend == "aztable" && connStr == "" && tablesURL == "" {
		return nil, errors.New("AZURE_STORAGE_CONNECTION_STRING or AZURE_TABLES_ENDPOINT is required when NIGHTSHIFT_STORE_BACKEND=aztable")
	}

	ns := envStr("NIGHTSHIFT_K8S_NAMESPACE", "")
	if ns == "" {
		if b, err := os.ReadFile("/var/run/secrets/kubernetes.io/serviceaccount/namespace"); err == nil {
			ns = strings.TrimSpace(string(b))
		}
	}
	if ns == "" {
		ns = "default"
	}

	dataDir := envStr("NIGHTSHIFT_DATA_DIR", "./data")
	hostDataDir := envStr("NIGHTSHIFT_HOST_DATA_DIR", dataDir)

	return &Config{
		HTTPAddr:               envStr("HTTP_ADDR", ":8080"),
		PublicURL:              strings.TrimRight(envStr("NIGHTSHIFT_PUBLIC_URL", "http://localhost:8080"), "/"),
		InternalURL:            strings.TrimRight(envStr("NIGHTSHIFT_INTERNAL_URL", defaultInternal), "/"),
		InsecureCookies:        insecure,
		SessionKey:             sessionKey,
		EncryptionKey:          encKey,
		OIDCIssuer:             strings.TrimSpace(os.Getenv("NIGHTSHIFT_OIDC_ISSUER")),
		OIDCClientID:           strings.TrimSpace(os.Getenv("NIGHTSHIFT_OIDC_CLIENT_ID")),
		OIDCClientSecret:       strings.TrimSpace(os.Getenv("NIGHTSHIFT_OIDC_CLIENT_SECRET")),
		OIDCRedirectURL:        strings.TrimSpace(os.Getenv("NIGHTSHIFT_OIDC_REDIRECT_URL")),
		OIDCRolesClaim:         envStr("NIGHTSHIFT_OIDC_ROLES_CLAIM", "roles"),
		OIDCRoleMap:            envStr("NIGHTSHIFT_OIDC_ROLE_MAP", "NIGHTSHIFTADMIN=admin,NightshiftUsers=member"),
		OIDCDefaultRole:        envStr("NIGHTSHIFT_OIDC_DEFAULT_ROLE", "deny"),
		OIDCGroupsClaim:        strings.TrimSpace(os.Getenv("NIGHTSHIFT_OIDC_GROUPS_CLAIM")),
		LoginProviders:         providers,
		StoreBackend:           storeBackend,
		AzureConnString:        connStr,
		AzureTablesURL:         tablesURL,
		AzureTablePrefix:       envStr("AZURE_TABLE_PREFIX", "nightshift"),
		Runtime:                runtime,
		K8sNamespace:           ns,
		K8sAgentServiceAccount: strings.TrimSpace(os.Getenv("NIGHTSHIFT_K8S_AGENT_SERVICE_ACCOUNT")),
		K8sImagePullSecrets:    splitCSV(os.Getenv("NIGHTSHIFT_K8S_IMAGE_PULL_SECRETS")),
		K8sClaudeHomePVC:       strings.TrimSpace(os.Getenv("NIGHTSHIFT_K8S_CLAUDE_HOME_PVC")),
		K8sJobTTLSeconds:       int32(envInt("NIGHTSHIFT_K8S_JOB_TTL_SECONDS", 300)),
		AgentImage:             envStr("NIGHTSHIFT_AGENT_IMAGE", "ghcr.io/npetersendk/nightshift-agent:latest"),
		SkillsRepo:             strings.TrimSpace(os.Getenv("NIGHTSHIFT_SKILLS_REPO")),
		SkillsBranch:           envStr("NIGHTSHIFT_SKILLS_BRANCH", "main"),
		DockerNetwork:          strings.TrimSpace(os.Getenv("NIGHTSHIFT_DOCKER_NETWORK")),
		DockerMemory:           envStr("NIGHTSHIFT_DOCKER_MEMORY", "8g"),
		DockerCPUs:             envStr("NIGHTSHIFT_DOCKER_CPUS", "4"),
		DockerAllowAllTools:    envBool("NIGHTSHIFT_DOCKER_ALLOW_ALL_TOOLS", true),
		AgentCPURequest:        envStr("NIGHTSHIFT_AGENT_CPU_REQUEST", "500m"),
		AgentCPULimit:          envStr("NIGHTSHIFT_AGENT_CPU_LIMIT", "4"),
		AgentMemRequest:        envStr("NIGHTSHIFT_AGENT_MEM_REQUEST", "1Gi"),
		AgentMemLimit:          envStr("NIGHTSHIFT_AGENT_MEM_LIMIT", "8Gi"),
		TaskTimeoutMinutes:     envInt("NIGHTSHIFT_TASK_TIMEOUT_MINUTES", 360),
		DataDir:                dataDir,
		HostDataDir:            hostDataDir,
		SchedulerInterval:      envDuration("NIGHTSHIFT_SCHEDULER_INTERVAL", 2*time.Minute),
		MaxUserRuns:            envInt("NIGHTSHIFT_MAX_USER_RUNS", 2),
		MaxAutoUserRuns:        envInt("NIGHTSHIFT_MAX_AUTO_USER_RUNS", 1),
	}, nil
}
