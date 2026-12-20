import { useCallback, useEffect, useState } from "react";
import { api } from "../api";
import { useConfirm } from "../design/Confirm";
import { Empty } from "../design/Empty";
import type { APIKey } from "../types";

export function ApiKeys() {
  const [keys, setKeys] = useState<APIKey[]>([]);
  const [name, setName] = useState("");
  const [newToken, setNewToken] = useState<string | null>(null);
  const [err, setErr] = useState<string | null>(null);
  const [confirm, confirmDialog] = useConfirm();

  const mcpUrl = `${window.location.origin}/mcp`;

  const load = useCallback(async () => {
    try {
      setKeys(await api.listAPIKeys());
    } catch (e) {
      setErr(e instanceof Error ? e.message : "Failed to load API keys");
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  async function create(e: React.FormEvent) {
    e.preventDefault();
    setErr(null);
    try {
      const res = await api.createAPIKey(name);
      setNewToken(res.token);
      setName("");
      await load();
    } catch (ex) {
      setErr(ex instanceof Error ? ex.message : "Failed to create API key");
    }
  }

  async function revoke(k: APIKey) {
    if (!(await confirm(`Revoke API key "${k.name}"?`, { danger: true, ok: "Revoke" }))) return;
    await api.revokeAPIKey(k.id);
    await load();
  }

  const oauthSnippet = JSON.stringify(
    {
      mcpServers: {
        nightshift: {
          type: "http",
          url: mcpUrl,
        },
      },
    },
    null,
    2
  );

  const keySnippet = JSON.stringify(
    {
      mcpServers: {
        nightshift: {
          type: "http",
          url: mcpUrl,
          headers: {
            Authorization: `Bearer ${newToken ?? "ns_YOUR_KEY"}`,
          },
        },
      },
    },
    null,
    2
  );

  return (
    <div className="stack">
      <h2>API Keys &amp; MCP</h2>
      <p className="muted">
        Connect local AI tools (Claude Code, Cursor, Antigravity) to Nightshift over MCP with OAuth browser login or a Personal API Key.
      </p>

      {err && <div className="alert err">{err}</div>}
      {newToken && (
        <div className="alert ok stack tight">
          <strong>New API key created (copy now, it will not be shown again):</strong>
          <code>{newToken}</code>
        </div>
      )}

      <div className="card">
        <h3>OAuth Browser Login (Recommended)</h3>
        <p className="muted">
          No API key needed. Add the endpoint below and your AI client will open a Keycloak login popup automatically.
        </p>
        <p className="note">
          Claude Code CLI: <code>claude mcp add --transport http nightshift {mcpUrl}</code>
        </p>
        <pre className="code-block">{oauthSnippet}</pre>
      </div>

      <div className="card">
        <h3>Personal API Keys (Headless / Scripts)</h3>
        <form className="row wrap" onSubmit={(e) => void create(e)}>
          <label className="grow">
            Key name
            <input
              placeholder="e.g. CI script or headless client"
              value={name}
              onChange={(e) => setName(e.target.value)}
              required
            />
          </label>
          <button type="submit" className="btn primary">
            Create API Key
          </button>
        </form>
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th>Name</th>
                <th>Prefix</th>
                <th>Status</th>
                <th>Created</th>
                <th>Last used</th>
                <th>Actions</th>
              </tr>
            </thead>
            <tbody>
              {keys.length === 0 ? (
                <Empty cols={6}>No API keys created yet.</Empty>
              ) : (
                keys.map((k) => (
                  <tr key={k.id}>
                    <td>{k.name}</td>
                    <td>
                      <code>{k.prefix}</code>
                    </td>
                    <td>
                      <span className={`badge ${k.revoked ? "err" : "ok"}`}>
                        {k.revoked ? "Revoked" : "Active"}
                      </span>
                    </td>
                    <td className="small muted">{new Date(k.createdAt).toLocaleString()}</td>
                    <td className="small muted">
                      {k.lastUsedAt ? new Date(k.lastUsedAt).toLocaleString() : "-"}
                    </td>
                    <td className="row">
                      {!k.revoked && (
                        <button className="btn ghost danger sm" onClick={() => void revoke(k)}>
                          Revoke
                        </button>
                      )}
                    </td>
                  </tr>
                ))
              )}
            </tbody>
          </table>
        </div>
        <pre className="code-block">{keySnippet}</pre>
      </div>
      {confirmDialog}
    </div>
  );
}
