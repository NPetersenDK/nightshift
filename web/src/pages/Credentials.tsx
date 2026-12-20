import { useCallback, useEffect, useState } from "react";
import { api } from "../api";
import { useApp } from "../auth";
import { useConfirm } from "../design/Confirm";
import type { CredentialsView } from "../types";

export function Credentials() {
  const { refreshMe } = useApp();
  const [creds, setCreds] = useState<CredentialsView | null>(null);
  const [claudeToken, setClaudeToken] = useState("");
  const [ghToken, setGhToken] = useState("");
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
        gitName,
        gitEmail,
        sessionLimit: sessionLimit / 100,
        weekLimit: weekLimit / 100,
      });
      setClaudeToken("");
      setGhToken("");
      await load();
      await refreshMe();
      setMsg("Credentials saved and encrypted.");
    } catch (ex) {
      setErr(ex instanceof Error ? ex.message : "Failed to save credentials");
    } finally {
      setSaving(false);
    }
  }

  async function clearToken(kind: "claude" | "github") {
    const label = kind === "claude" ? "Claude OAuth token" : "GitHub token";
    if (!(await confirm(`Remove your stored ${label}?`, { danger: true, ok: "Remove" }))) return;
    await api.deleteCredential(kind);
    await load();
    await refreshMe();
    setMsg(`Removed ${label}.`);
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
        Bring your own Claude OAuth token and GitHub token. Tokens are encrypted with AES-256-GCM at rest and never shown again.
      </p>

      {msg && <div className="alert ok">{msg}</div>}
      {err && <div className="alert err">{err}</div>}

      <form className="card" onSubmit={(e) => void save(e)}>
        <div className="row between wrap">
          <h3>Claude Code OAuth Token</h3>
          <div className="row tight">
            <span className={`badge ${creds?.hasClaudeToken ? "ok" : "warn"}`}>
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
            <span className={`badge ${creds?.hasGHToken ? "ok" : "warn"}`}>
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
          Fine-grained token with repository contents and pull requests permissions for your team repositories.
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
            {probing ? "Checking..." : "Check Usage"}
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
