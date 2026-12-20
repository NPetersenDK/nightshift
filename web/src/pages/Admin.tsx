import { useCallback, useEffect, useState } from "react";
import { api } from "../api";
import { useApp } from "../auth";
import { useConfirm } from "../design/Confirm";
import { Empty } from "../design/Empty";
import { Modal } from "../design/Modal";
import type { AdminUser, Team, TeamMember, TeamRepo } from "../types";

export function Admin() {
  const { me, refreshMe } = useApp();
  const [tab, setTab] = useState<"teams" | "users">("teams");
  const [teams, setTeams] = useState<Team[]>([]);
  const [users, setUsers] = useState<AdminUser[]>([]);
  const [selectedTeamId, setSelectedTeamId] = useState<string>("");
  const [members, setMembers] = useState<TeamMember[]>([]);
  const [error, setError] = useState<string | null>(null);
  const [newTeamOpen, setNewTeamOpen] = useState(false);
  const [memberInput, setMemberInput] = useState("");
  const [memberRole, setMemberRole] = useState<"member" | "lead">("member");
  const [repoAlias, setRepoAlias] = useState("");
  const [repoUrl, setRepoUrl] = useState("");
  const [repoBase, setRepoBase] = useState("main");
  const [webhookUrl, setWebhookUrl] = useState("");
  const [webhookFormat, setWebhookFormat] = useState("json");
  const [skillsRepo, setSkillsRepo] = useState("");
  const [skillsBranch, setSkillsBranch] = useState("main");
  const [aiEnabled, setAiEnabled] = useState(true);
  const [webhookMsg, setWebhookMsg] = useState<string | null>(null);
  const [confirm, confirmDialog] = useConfirm();

  const load = useCallback(async () => {
    try {
      const [ts, us] = await Promise.all([api.listTeams(), api.adminListUsers()]);
      setTeams(ts);
      setUsers(us);
      setSelectedTeamId((prev) => (prev && ts.some((t) => t.id === prev) ? prev : ts[0]?.id ?? ""));
      setError(null);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to load admin data");
    }
  }, []);

  useEffect(() => {
    if (me.role === "admin") void load();
  }, [me.role, load]);

  const selectedTeam = teams.find((t) => t.id === selectedTeamId) ?? null;

  const loadMembers = useCallback(async (teamId: string) => {
    if (!teamId) {
      setMembers([]);
      return;
    }
    setMembers(await api.listMembers(teamId));
  }, []);

  useEffect(() => {
    if (selectedTeam) {
      void loadMembers(selectedTeam.id);
      setWebhookUrl(selectedTeam.webhookUrl ?? "");
      setWebhookFormat(selectedTeam.webhookFormat || "json");
      setSkillsRepo(selectedTeam.skillsRepo ?? "");
      setSkillsBranch(selectedTeam.skillsBranch || "main");
      setAiEnabled(!selectedTeam.aiDisabled);
      setWebhookMsg(null);
    }
  }, [selectedTeam, loadMembers]);

  if (me.role !== "admin") {
    return (
      <div className="stack">
        <h2>Admin</h2>
        <div className="alert err">You need the NIGHTSHIFTADMIN role to access this page.</div>
      </div>
    );
  }

  async function addMember(e: React.FormEvent) {
    e.preventDefault();
    if (!selectedTeam || !memberInput.trim()) return;
    const known = users.find((u) => u.subject === memberInput.trim());
    await api.addMember(
      selectedTeam.id,
      known
        ? { userSub: known.subject, teamRole: memberRole }
        : { identifier: memberInput.trim(), teamRole: memberRole }
    );
    setMemberInput("");
    await loadMembers(selectedTeam.id);
    await load();
  }

  async function removeMember(m: TeamMember) {
    if (!selectedTeam) return;
    await api.removeMember(selectedTeam.id, m.memberKey);
    await loadMembers(selectedTeam.id);
    await load();
  }

  async function addRepo(e: React.FormEvent) {
    e.preventDefault();
    if (!selectedTeam || !repoAlias.trim() || !repoUrl.trim()) return;
    const repos: TeamRepo[] = [
      ...selectedTeam.repos,
      { alias: repoAlias.trim(), url: repoUrl.trim(), defaultBase: repoBase.trim() || "main" },
    ];
    await api.updateTeam(selectedTeam.id, { ...selectedTeam, repos });
    setRepoAlias("");
    setRepoUrl("");
    await load();
    await refreshMe();
  }

  async function removeRepo(alias: string) {
    if (!selectedTeam) return;
    const repos = selectedTeam.repos.filter((r) => r.alias !== alias);
    await api.updateTeam(selectedTeam.id, { ...selectedTeam, repos });
    await load();
    await refreshMe();
  }

  async function saveTeamSettings() {
    if (!selectedTeam) return;
    await api.updateTeam(selectedTeam.id, {
      ...selectedTeam,
      webhookUrl,
      webhookFormat,
      skillsRepo,
      skillsBranch,
      aiDisabled: !aiEnabled,
    });
    await load();
    await refreshMe();
  }

  async function sendTestWebhook() {
    if (!selectedTeam) return;
    setWebhookMsg(null);
    setError(null);
    try {
      await api.testWebhook(selectedTeam.id);
      setWebhookMsg("Test webhook sent.");
    } catch (ex) {
      setError(ex instanceof Error ? ex.message : "Failed to send test webhook");
    }
  }

  async function deleteTeam(t: Team) {
    if (
      !(await confirm(`Delete team "${t.name}" and all its sprints, tasks, and runs?`, {
        danger: true,
        ok: "Delete team",
      }))
    ) {
      return;
    }
    await api.deleteTeam(t.id);
    await load();
    await refreshMe();
  }

  return (
    <div className="stack">
      <div className="row between wrap">
        <h2>Admin</h2>
        <button className="btn primary sm" onClick={() => setNewTeamOpen(true)}>
          <i className="fa-solid fa-plus" aria-hidden="true" /> New Team
        </button>
      </div>
      <p className="muted">
        Build teams, assign Keycloak users (or pre-assign by email/username before first sign-in), and manage repositories.
      </p>

      {error && <div className="alert err">{error}</div>}

      <div className="tabs">
        <button className={`tab${tab === "teams" ? " on" : ""}`} onClick={() => setTab("teams")}>
          Teams
        </button>
        <button className={`tab${tab === "users" ? " on" : ""}`} onClick={() => setTab("users")}>
          Users ({users.length})
        </button>
      </div>

      {tab === "teams" && (
        <div className="grid2">
          <div className="card">
            <h3>Teams</h3>
            {teams.length === 0 ? (
              <Empty>No teams created yet.</Empty>
            ) : (
              <div className="stack tight">
                {teams.map((t) => (
                  <button
                    key={t.id}
                    type="button"
                    className={`item${selectedTeam?.id === t.id ? " on" : ""}`}
                    onClick={() => setSelectedTeamId(t.id)}
                  >
                    <div className="grow">
                      <strong>{t.name}</strong>
                      <div className="small muted">{t.id} - {t.repos.length} repos</div>
                    </div>
                  </button>
                ))}
              </div>
            )}
          </div>

          {selectedTeam && (
            <div className="stack">
              <div className="card">
                <div className="row between wrap">
                  <h3>{selectedTeam.name}</h3>
                  <button
                    className="btn ghost danger sm"
                    onClick={() => void deleteTeam(selectedTeam)}
                  >
                    Delete Team
                  </button>
                </div>
                <div className="row between wrap">
                  <label className="switch">
                    <input
                      type="checkbox"
                      checked={aiEnabled}
                      onChange={(e) => setAiEnabled(e.target.checked)}
                    />
                    <span>Enable AI agents for this team</span>
                  </label>
                  <label className="w-short-lg">
                    Webhook format
                    <select value={webhookFormat} onChange={(e) => setWebhookFormat(e.target.value)}>
                      <option value="json">JSON / Slack</option>
                      <option value="discord">Discord</option>
                      <option value="teams">Teams Adaptive Card</option>
                    </select>
                  </label>
                </div>
                <label>
                  Webhook URL
                  <input
                    placeholder="https://..."
                    value={webhookUrl}
                    onChange={(e) => setWebhookUrl(e.target.value)}
                  />
                </label>
                <div className="row wrap">
                  <label className="grow">
                    Skills repository URL (optional)
                    <input
                      placeholder="https://github.com/org/agent-skills.git"
                      value={skillsRepo}
                      onChange={(e) => setSkillsRepo(e.target.value)}
                    />
                  </label>
                  <label>
                    Branch
                    <input
                      className="w-short"
                      placeholder="main"
                      value={skillsBranch}
                      onChange={(e) => setSkillsBranch(e.target.value)}
                    />
                  </label>
                </div>
                {webhookMsg && <div className="alert ok">{webhookMsg}</div>}
                <div className="row end">
                  <button
                    type="button"
                    className="btn ghost"
                    disabled={!selectedTeam.webhookUrl}
                    onClick={() => void sendTestWebhook()}
                  >
                    Send Test Webhook
                  </button>
                  <button className="btn primary" onClick={() => void saveTeamSettings()}>
                    Save Settings
                  </button>
                </div>
              </div>

              <div className="card">
                <h3>Members</h3>
                <form className="row wrap" onSubmit={(e) => void addMember(e)}>
                  <label className="grow">
                    Email, username, or user
                    <input
                      list="known-users"
                      placeholder="alice@example.com"
                      value={memberInput}
                      onChange={(e) => setMemberInput(e.target.value)}
                    />
                    <datalist id="known-users">
                      {users.map((u) => (
                        <option key={u.subject} value={u.email || u.subject}>
                          {u.name}
                        </option>
                      ))}
                    </datalist>
                  </label>
                  <label>
                    Role
                    <select
                      value={memberRole}
                      onChange={(e) => setMemberRole(e.target.value as "member" | "lead")}
                    >
                      <option value="member">Member</option>
                      <option value="lead">Lead</option>
                    </select>
                  </label>
                  <button type="submit" className="btn primary nowrap">
                    Add
                  </button>
                </form>
                <div className="table-wrap">
                  <table className="table">
                    <thead>
                      <tr>
                        <th>User</th>
                        <th>Role</th>
                        <th>Status</th>
                        <th>Actions</th>
                      </tr>
                    </thead>
                    <tbody>
                      {members.length === 0 ? (
                        <Empty cols={4}>No members assigned yet.</Empty>
                      ) : (
                        members.map((m) => (
                          <tr key={m.memberKey}>
                            <td>
                              {m.userSub ? (
                                <>
                                  <strong>{m.userName}</strong>{" "}
                                  <span className="small muted">{m.userEmail}</span>
                                </>
                              ) : (
                                <span className="muted">{m.pendingIdentifier}</span>
                              )}
                            </td>
                            <td>
                              <span className="badge info">{m.teamRole}</span>
                            </td>
                            <td>
                              <span className={`badge ${m.userSub ? "ok" : "warn"}`}>
                                {m.userSub ? "Linked" : "Pending login"}
                              </span>
                            </td>
                            <td className="row">
                              <button
                                className="btn ghost danger sm"
                                onClick={() => void removeMember(m)}
                              >
                                Remove
                              </button>
                            </td>
                          </tr>
                        ))
                      )}
                    </tbody>
                  </table>
                </div>
              </div>

              <div className="card">
                <h3>Repositories</h3>
                <form className="row wrap" onSubmit={(e) => void addRepo(e)}>
                  <label>
                    Alias
                    <input
                      className="w-short"
                      placeholder="api"
                      value={repoAlias}
                      onChange={(e) => setRepoAlias(e.target.value)}
                      required
                    />
                  </label>
                  <label className="grow">
                    Git URL
                    <input
                      placeholder="https://github.com/org/repo.git"
                      value={repoUrl}
                      onChange={(e) => setRepoUrl(e.target.value)}
                      required
                    />
                  </label>
                  <label>
                    Base
                    <input
                      className="w-short"
                      value={repoBase}
                      onChange={(e) => setRepoBase(e.target.value)}
                    />
                  </label>
                  <button type="submit" className="btn primary nowrap">
                    Add Repo
                  </button>
                </form>
                <div className="table-wrap">
                  <table className="table">
                    <thead>
                      <tr>
                        <th>Alias</th>
                        <th>URL</th>
                        <th>Base</th>
                        <th>Actions</th>
                      </tr>
                    </thead>
                    <tbody>
                      {selectedTeam.repos.length === 0 ? (
                        <Empty cols={4}>No repositories configured.</Empty>
                      ) : (
                        selectedTeam.repos.map((r) => (
                          <tr key={r.alias}>
                            <td>
                              <span className="badge accent">{r.alias}</span>
                            </td>
                            <td className="small mono">{r.url}</td>
                            <td className="small">{r.defaultBase || "main"}</td>
                            <td className="row">
                              <button
                                className="btn ghost danger sm"
                                onClick={() => void removeRepo(r.alias)}
                              >
                                Remove
                              </button>
                            </td>
                          </tr>
                        ))
                      )}
                    </tbody>
                  </table>
                </div>
              </div>
            </div>
          )}
        </div>
      )}

      {tab === "users" && (
        <div className="card">
          <h3>Known Users</h3>
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th>Name</th>
                  <th>Email</th>
                  <th>Role</th>
                  <th>Tokens</th>
                  <th>Teams</th>
                  <th>Last seen</th>
                </tr>
              </thead>
              <tbody>
                {users.length === 0 ? (
                  <Empty cols={6}>No users have signed in yet.</Empty>
                ) : (
                  users.map((u) => (
                    <tr key={u.subject}>
                      <td>{u.name}</td>
                      <td className="small muted">{u.email}</td>
                      <td>
                        <span className={`badge ${u.role === "admin" ? "accent" : "info"}`}>
                          {u.role}
                        </span>
                      </td>
                      <td>
                        <div className="row wrap tight">
                          <span className={`badge ${u.hasClaudeToken ? "ok" : "err"}`}>
                            <i className={`fa-solid ${u.hasClaudeToken ? "fa-check" : "fa-xmark"}`} aria-hidden="true" />{" "}
                            {u.hasClaudeToken ? "Claude" : "No Claude"}
                          </span>
                          <span className={`badge ${u.hasGHToken ? "ok" : "err"}`}>
                            <i className={`fa-solid ${u.hasGHToken ? "fa-check" : "fa-xmark"}`} aria-hidden="true" />{" "}
                            {u.hasGHToken ? "GitHub" : "No GitHub"}
                          </span>
                          <span className={`badge ${u.hasCopilotToken || u.hasGHToken ? "ok" : "err"}`}>
                            <i className={`fa-solid ${u.hasCopilotToken || u.hasGHToken ? "fa-check" : "fa-xmark"}`} aria-hidden="true" />{" "}
                            {u.hasCopilotToken || u.hasGHToken ? "Copilot" : "No Copilot"}
                          </span>
                          <span className={`badge ${u.hasAntigravityToken ? "ok" : "err"}`}>
                            <i className={`fa-solid ${u.hasAntigravityToken ? "fa-check" : "fa-xmark"}`} aria-hidden="true" />{" "}
                            {u.hasAntigravityToken ? "Antigravity" : "No Antigravity"}
                          </span>
                        </div>
                      </td>
                      <td>
                        <div className="row wrap tight">
                          {u.teamIds.length === 0 ? (
                            <span className="muted">-</span>
                          ) : (
                            u.teamIds.map((id) => (
                              <span key={id} className="badge accent">
                                {id}
                              </span>
                            ))
                          )}
                        </div>
                      </td>
                      <td className="small muted">
                        {u.lastSeenAt ? new Date(u.lastSeenAt).toLocaleString() : "-"}
                      </td>
                    </tr>
                  ))
                )}
              </tbody>
            </table>
          </div>
        </div>
      )}

      {newTeamOpen && (
        <NewTeamModal
          onClose={() => setNewTeamOpen(false)}
          onCreated={async (t) => {
            setNewTeamOpen(false);
            await load();
            await refreshMe();
            setSelectedTeamId(t.id);
          }}
        />
      )}
      {confirmDialog}
    </div>
  );
}

function NewTeamModal({
  onClose,
  onCreated,
}: {
  onClose: () => void;
  onCreated: (t: Team) => void;
}) {
  const [name, setName] = useState("");
  const [id, setId] = useState("");
  const [description, setDescription] = useState("");
  const [err, setErr] = useState<string | null>(null);

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setErr(null);
    try {
      const created = await api.createTeam({ name, id: id || undefined, description });
      onCreated(created);
    } catch (ex) {
      setErr(ex instanceof Error ? ex.message : "Failed to create team");
    }
  }

  return (
    <Modal className="dialog-md">
      <h2>New Team</h2>
      <form className="modal-form" onSubmit={(e) => void submit(e)}>
        <label>
          Team name
          <input value={name} onChange={(e) => setName(e.target.value)} required autoFocus />
        </label>
        <label>
          Slug (optional)
          <input value={id} onChange={(e) => setId(e.target.value)} placeholder="auto-generated" />
        </label>
        <label>
          Description
          <textarea rows={3} value={description} onChange={(e) => setDescription(e.target.value)} />
        </label>
        {err && <div className="error">{err}</div>}
        <div className="row end">
          <button type="button" className="btn ghost" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="btn primary">
            Create Team
          </button>
        </div>
      </form>
    </Modal>
  );
}
