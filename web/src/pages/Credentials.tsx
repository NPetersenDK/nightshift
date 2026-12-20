import { useCallback, useEffect, useState } from "react";
import { api } from "../api";
import { useApp } from "../auth";
import { useConfirm } from "../design/Confirm";
import type { AgentProvider, CredentialsView } from "../types";

export function Credentials() {
  const { refreshMe } = useApp();
  const [creds, setCreds] = useState<CredentialsView | null>(null);
  const [claudeToken, setClaudeToken] = useState("");
  const [ghToken, setGhToken] = useState("");
  const [copilotToken, setCopilotToken] = useState("");
  const [antigravityToken, setAntigravityToken] = useState("");
  const [defaultAgent, setDefaultAgent] = useState<AgentProvider>("claude");
  const [defaultModel, setDefaultModel] = useState("");
  const [gitName, setGitName] = useState("");
  const [gitEmail, setGitEmail] = useState("");
  const [sessionLimit, setSessionLimit] = useState(90);
  const [weekLimit, setWeekLimit] = useState(95);
  const [msg, setMsg] = useState<string | null>(null);
  const [err, setErr] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const [probing, setProbing] = useState(false);
  const [confirm, confirmDialog] = useConfirm();

  const load = useCallback(async () => {
    const c = await api.getCredentials();
    setCreds(c);
    setDefaultAgent(c.defaultAgent || "claude");
    setDefaultModel(c.defaultModel || "");
    setGitName(c.gitName);
    setGitEmail(c.gitEmail);
    setSessionLimit(Math.round((c.sessionLimit || 0.9) * 100));
    setWeekLimit(Math.round((c.weekLimit || 0.95) * 100));
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  async function save(e: React.FormEvent) {
    e.preventDefault();
    setSaving(true);
    setErr(null);
    setMsg(null);
    try {
      await api.updateCredentials({
        claudeToken: claudeToken.trim() || undefined,
        ghToken: ghToken.trim() || undefined,
        copilotToken: copilotToken.trim() || undefined,
        antigravityToken: antigravityToken.trim() || undefined,
        defaultAgent,
        defaultModel,
        gitName,
        gitEmail,
        sessionLimit: sessionLimit / 100,
        weekLimit: weekLimit / 100,
      });
      setClaudeToken("");
      setGhToken("");
      setCopilotToken("");
      setAntigravityToken("");
      await load();
      await refreshMe();
      setMsg("Credentials saved and encrypted.");
    } catch (ex) {
      setErr(ex instanceof Error ? ex.message : "Failed to save credentials");
    } finally {
      setSaving(false);
    }
  }

  async function clearToken(kind: "claude" | "github" | "copilot" | "antigravity") {
    const labels: Record<typeof kind, string> = {
      claude: "Claude OAuth token",
      github: "GitHub token",
      copilot: "GitHub Copilot token",
      antigravity: "Antigravity CLI token",
    };
    if (!(await confirm(`Remove your stored ${labels[kind]}?`, { danger: true, ok: "Remove" }))) return;
    await api.deleteCredential(kind);
    await load();
    await refreshMe();
    setMsg(`Removed ${labels[kind]}.`);
  }

  async function checkUsage() {
    setProbing(true);
    setErr(null);
    setMsg(null);
    try {
      await api.refreshUsage();
      await load();
      setMsg("Usage updated.");
    } catch (ex) {
      setErr(ex instanceof Error ? ex.message : "Usage probe failed");
    } finally {
      setProbing(false);
    }
  }

  return (
    <div className="stack">
      <h2>Credentials</h2>
      <p className="muted">
        Choose your default AI agent and model, and bring your own encrypted tokens. Tokens are encrypted with AES-256-GCM at rest and never shown again.
      </p>

      {msg && <div className="alert ok">{msg}</div>}
      {err && <div className="alert err">{err}</div>}

      <form className="card" onSubmit={(e) => void save(e)}>
        <h3>Default Agent &amp; Model</h3>
        <div className="grid2">
          <label>
            Default agent
            <select
              value={defaultAgent}
              onChange={(e) => setDefaultAgent(e.target.value as AgentProvider)}
            >
              <option value="claude">Claude Code</option>
              <option value="copilot">GitHub Copilot CLI</option>
              <option value="antigravity">Antigravity CLI (agy)</option>
            </select>
          </label>
          <label>
            Default model (optional)
            <input
              placeholder="Leave blank for agent default"
              value={defaultModel}
              onChange={(e) => setDefaultModel(e.target.value)}
            />
          </label>
        </div>

        <hr />

        <div className="row between wrap">
          <h3>Claude Code OAuth Token</h3>
          <div className="row tight">
            <span className={`badge ${creds?.hasClaudeToken ? "ok" : "err"}`}>
              <i className={`fa-solid ${creds?.hasClaudeToken ? "fa-check" : "fa-xmark"}`} aria-hidden="true" />{" "}
              {creds?.hasClaudeToken ? "Configured" : "Not configured"}
            </span>
            {creds?.hasClaudeToken && (
              <button
                type="button"
                className="btn ghost danger sm"
                onClick={() => void clearToken("claude")}
              >
                Remove
              </button>
            )}
          </div>
        </div>
        <p className="note">
          Run <code>claude setup-token</code> on your machine and paste the token here.
        </p>
        <label>
          {creds?.hasClaudeToken ? "Replace token (leave blank to keep current)" : "Claude token"}
          <input
            type="password"
            placeholder="sk-ant-oat01-..."
            value={claudeToken}
            onChange={(e) => setClaudeToken(e.target.value)}
            autoComplete="off"
          />
        </label>

        <hr />

        <div className="row between wrap">
          <h3>GitHub Token</h3>
          <div className="row tight">
            <span className={`badge ${creds?.hasGHToken ? "ok" : "err"}`}>
              <i className={`fa-solid ${creds?.hasGHToken ? "fa-check" : "fa-xmark"}`} aria-hidden="true" />{" "}
              {creds?.hasGHToken ? "Configured" : "Not configured"}
            </span>
            {creds?.hasGHToken && (
              <button
                type="button"
                className="btn ghost danger sm"
                onClick={() => void clearToken("github")}
              >
                Remove
              </button>
            )}
          </div>
        </div>
        <p className="note">
          Fine-grained token with repository contents and pull requests permissions for cloning and opening PRs. Also used as fallback for GitHub Copilot CLI.
        </p>
        <label>
          {creds?.hasGHToken ? "Replace GitHub token (leave blank to keep current)" : "GitHub token"}
          <input
            type="password"
            placeholder="github_pat_..."
            value={ghToken}
            onChange={(e) => setGhToken(e.target.value)}
            autoComplete="off"
          />
        </label>

        <hr />

        <div className="row between wrap">
          <h3>GitHub Copilot CLI Token (optional)</h3>
          <div className="row tight">
            <span className={`badge ${creds?.hasCopilotToken ? "ok" : creds?.hasGHToken ? "info" : "err"}`}>
              {creds?.hasCopilotToken
                ? "Dedicated token"
                : creds?.hasGHToken
                  ? "Using GitHub token"
                  : "Not configured"}
            </span>
            {creds?.hasCopilotToken && (
              <button
                type="button"
                className="btn ghost danger sm"
                onClick={() => void clearToken("copilot")}
              >
                Remove
              </button>
            )}
          </div>
        </div>
        <p className="note">
          Optional separate token for <code>COPILOT_GITHUB_TOKEN</code> (needs Copilot Requests permission). Leave blank to reuse your GitHub token.
        </p>
        <label>
          {creds?.hasCopilotToken ? "Replace Copilot token (leave blank to keep current)" : "Copilot token"}
          <input
            type="password"
            placeholder="github_pat_..."
            value={copilotToken}
            onChange={(e) => setCopilotToken(e.target.value)}
            autoComplete="off"
          />
        </label>

        <hr />

        <div className="row between wrap">
          <h3>Antigravity CLI Token</h3>
          <div className="row tight">
            <span className={`badge ${creds?.hasAntigravityToken ? "ok" : "err"}`}>
              <i className={`fa-solid ${creds?.hasAntigravityToken ? "fa-check" : "fa-xmark"}`} aria-hidden="true" />{" "}
              {creds?.hasAntigravityToken ? "Configured" : "Not configured"}
            </span>
            {creds?.hasAntigravityToken && (
              <button
                type="button"
                className="btn ghost danger sm"
                onClick={() => void clearToken("antigravity")}
              >
                Remove
              </button>
            )}
          </div>
        </div>
        <p className="note">
          API key or token passed to <code>agy</code> inside the agent container as <code>GEMINI_API_KEY</code>.
        </p>
        <label>
          {creds?.hasAntigravityToken ? "Replace Antigravity token (leave blank to keep current)" : "Antigravity token"}
          <input
            type="password"
            placeholder="AIza..."
            value={antigravityToken}
            onChange={(e) => setAntigravityToken(e.target.value)}
            autoComplete="off"
          />
        </label>

        <hr />

        <h3>Git Identity &amp; Auto-Queue Thresholds</h3>
        <div className="grid2">
          <label>
            Git author name
            <input value={gitName} onChange={(e) => setGitName(e.target.value)} placeholder="Defaults to your OIDC name" />
          </label>
          <label>
            Git author email
            <input value={gitEmail} onChange={(e) => setGitEmail(e.target.value)} placeholder="Defaults to your OIDC email" />
          </label>
        </div>
        <div className="grid2">
          <label>
            5-hour session limit (%)
            <input
              className="w-short"
              type="number"
              min={10}
              max={100}
              value={sessionLimit}
              onChange={(e) => setSessionLimit(Number(e.target.value))}
            />
          </label>
          <label>
            Weekly limit (%)
            <input
              className="w-short"
              type="number"
              min={10}
              max={100}
              value={weekLimit}
              onChange={(e) => setWeekLimit(Number(e.target.value))}
            />
          </label>
        </div>

        <div className="row between wrap">
          <button
            type="button"
            className="btn"
            disabled={!creds?.hasClaudeToken || probing}
            onClick={() => void checkUsage()}
          >
            <i className="fa-solid fa-gauge-high" aria-hidden="true" />{" "}
            {probing ? "Checking..." : "Check Claude Usage"}
          </button>
          <button type="submit" className="btn primary" disabled={saving}>
            {saving ? "Saving..." : "Save Credentials"}
          </button>
        </div>
      </form>
      {confirmDialog}
    </div>
  );
}
