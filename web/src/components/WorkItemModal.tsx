import { useEffect, useState } from "react";
import { api } from "../api";
import { useConfirm } from "../design/Confirm";
import { Modal } from "../design/Modal";
import type { ActivityEvent, AgentProvider, ItemPriority, ItemStatus, ItemType, Run, Sprint, TeamMember, WorkItem } from "../types";

const AGENT_LABELS: Record<AgentProvider, string> = {
  claude: "Claude Code",
  copilot: "GitHub Copilot",
  antigravity: "Antigravity (agy)",
};

function typeMeta(type: ItemType): { label: string; icon: string; iconCls: string; headCls: string } {
  switch (type) {
    case "feature":
      return { label: "FEATURE", icon: "fa-solid fa-trophy", iconCls: "feature-icon", headCls: "wi-head-feature" };
    case "story":
      return { label: "USER STORY", icon: "fa-solid fa-book-open", iconCls: "story-icon", headCls: "wi-head-story" };
    default:
      return { label: "TASK", icon: "fa-solid fa-clipboard-check", iconCls: "task-icon", headCls: "wi-head-task" };
  }
}

export function WorkItemModal({
  teamId,
  item,
  allItems,
  sprints,
  members = [],
  repos,
  run,
  aiEnabled = true,
  availableAgents = [],
  defaultAgent,
  onClose,
  onChanged,
  onSelectItem,
  onCreateChild,
  onStart,
  onQueue,
  onStop,
}: {
  teamId: string;
  item: WorkItem;
  allItems: WorkItem[];
  sprints: Sprint[];
  members?: TeamMember[];
  repos: string[];
  run?: Run;
  aiEnabled?: boolean;
  availableAgents?: AgentProvider[];
  defaultAgent?: AgentProvider;
  onClose: () => void;
  onChanged: () => void;
  onSelectItem: (next: WorkItem) => void;
  onCreateChild?: (type: ItemType, parentNumber: number, sprintId: string) => void;
  onStart?: (it: WorkItem, agent?: AgentProvider, model?: string) => Promise<void> | void;
  onQueue?: (it: WorkItem) => Promise<void> | void;
  onStop?: (runId: string) => Promise<void> | void;
}) {
  const [title, setTitle] = useState(item.title);
  const [description, setDescription] = useState(item.description ?? "");
  const [ac, setAc] = useState(item.acceptanceCriteria ?? "");
  const [status, setStatus] = useState<ItemStatus>(item.status);
  const [priority, setPriority] = useState<ItemPriority>(item.priority);
  const [sprintId, setSprintId] = useState(item.sprintId ?? "");
  const [parentNumber, setParentNumber] = useState(item.parentNumber ? String(item.parentNumber) : "");
  const [assigneeSub, setAssigneeSub] = useState(item.assigneeSub ?? "");
  const [keepOpen, setKeepOpen] = useState(Boolean(item.keepOpen));
  const [selRepos, setSelRepos] = useState<string[]>(item.repos ?? []);
  const [noteText, setNoteText] = useState("");
  const [notes, setNotes] = useState(item.notes ?? []);
  const [bottomTab, setBottomTab] = useState<"discussion" | "history" | "prompt">("discussion");
  const [promptPreview, setPromptPreview] = useState<{ branch: string; repos: string[]; prompt: string } | null>(null);
  const [promptLoading, setPromptLoading] = useState(false);
  const [promptCopied, setPromptCopied] = useState(false);
  const [selectedAgent, setSelectedAgent] = useState<AgentProvider>(
    defaultAgent && availableAgents.includes(defaultAgent)
      ? defaultAgent
      : availableAgents[0] ?? "claude"
  );
  const [modelOverride, setModelOverride] = useState("");
  const [activity, setActivity] = useState<ActivityEvent[]>([]);
  const [confirm, confirmDialog] = useConfirm();
  const [saving, setSaving] = useState(false);
  const [err, setErr] = useState<string | null>(null);

  // Reset local form fields when navigating between Parent/Child items inside the modal.
  useEffect(() => {
    setTitle(item.title);
    setDescription(item.description ?? "");
    setAc(item.acceptanceCriteria ?? "");
    setStatus(item.status);
    setPriority(item.priority);
    setSprintId(item.sprintId ?? "");
    setParentNumber(item.parentNumber ? String(item.parentNumber) : "");
    setAssigneeSub(item.assigneeSub ?? "");
    setKeepOpen(Boolean(item.keepOpen));
    setSelRepos(item.repos ?? []);
    setNotes(item.notes ?? []);
    setNoteText("");
    setErr(null);
    setPromptPreview(null);
    setPromptCopied(false);
  }, [item.number, item.title, item.description, item.acceptanceCriteria, item.status, item.priority, item.sprintId, item.parentNumber, item.keepOpen, item.repos, item.notes]);

  useEffect(() => {
    if (bottomTab !== "prompt") return;
    let active = true;
    setPromptLoading(true);
    api
      .getItemPrompt(teamId, item.number)
      .then((res) => {
        if (active) setPromptPreview(res);
      })
      .catch((ex) => {
        if (active) setErr(ex instanceof Error ? ex.message : "Failed to load prompt preview");
      })
      .finally(() => {
        if (active) setPromptLoading(false);
      });
    return () => {
      active = false;
    };
  }, [bottomTab, teamId, item.number]);

  useEffect(() => {
    if (!item.activeRunId) {
      setActivity([]);
      return;
    }
    const es = new EventSource(`/api/runs/${encodeURIComponent(item.activeRunId)}/stream`);
    es.onmessage = (e) => {
      try {
        const ev = JSON.parse(e.data) as ActivityEvent;
        setActivity((prev) => [...prev.slice(-299), ev]);
      } catch {
        // ignore
      }
    };
    return () => es.close();
  }, [item.activeRunId]);

  const meta = typeMeta(item.type);
  const isTask = item.type === "task";
  const isFeature = item.type === "feature";
  const isRunning = run && (run.status === "running" || run.status === "starting");

  const parentItem = item.parentNumber ? allItems.find((i) => i.number === item.parentNumber) : undefined;
  const childItems = allItems.filter((i) => i.parentNumber === item.number);
  const parentCandidates = allItems.filter((i) =>
    item.type === "story"
      ? i.type === "feature" && i.number !== item.number
      : (i.type === "story" || i.type === "feature") && i.number !== item.number
  );

  const inheritedRepos = (() => {
    if (selRepos.length > 0) return [];
    const p = parentNumber ? allItems.find((i) => i.number === Number(parentNumber)) : undefined;
    if (p?.repos && p.repos.length > 0) return p.repos;
    const gp = p?.parentNumber ? allItems.find((i) => i.number === p.parentNumber) : undefined;
    if (gp?.repos && gp.repos.length > 0) return gp.repos;
    return [];
  })();

  async function save(e: React.FormEvent) {
    e.preventDefault();
    setSaving(true);
    setErr(null);
    try {
      const assigned = members.find((m) => m.userSub === assigneeSub);
      await api.updateItem(teamId, item.number, {
        title,
        description,
        acceptanceCriteria: isFeature ? "" : ac,
        status,
        priority,
        sprintId: isFeature ? "" : sprintId,
        parentNumber: isFeature ? 0 : parentNumber ? Number(parentNumber) : 0,
        assigneeSub: assigneeSub || "",
        assigneeName: assigned?.userName || assigned?.pendingIdentifier || "",
        keepOpen: isFeature ? keepOpen : false,
        repos: selRepos,
      });
      onChanged();
      onClose();
    } catch (ex) {
      setErr(ex instanceof Error ? ex.message : "Failed to save changes");
    } finally {
      setSaving(false);
    }
  }

  async function handleStart() {
    if (!onStart) return;
    setErr(null);
    try {
      await onStart(item, availableAgents.length > 0 ? selectedAgent : undefined, modelOverride.trim() || undefined);
    } catch (ex) {
      setErr(ex instanceof Error ? ex.message : "Failed to start agent run");
    }
  }

  async function handleQueue() {
    if (!onQueue) return;
    setErr(null);
    try {
      await onQueue(item);
    } catch (ex) {
      setErr(ex instanceof Error ? ex.message : "Failed to update queue state");
    }
  }

  async function handleStop(runId: string) {
    if (!onStop) return;
    setErr(null);
    try {
      await onStop(runId);
    } catch (ex) {
      setErr(ex instanceof Error ? ex.message : "Failed to stop run");
    }
  }

  async function submitNote() {
    if (!noteText.trim()) return;
    try {
      const updated = await api.addNote(teamId, item.number, noteText);
      setNotes(updated.notes ?? []);
      setNoteText("");
      onChanged();
    } catch (ex) {
      setErr(ex instanceof Error ? ex.message : "Failed to add note");
    }
  }

  async function del() {
    if (!(await confirm(`Delete ${item.type} #${item.number} "${item.title}"?`, { danger: true, ok: "Delete" }))) {
      return;
    }
    try {
      await api.deleteItem(teamId, item.number);
      onChanged();
      onClose();
    } catch (ex) {
      setErr(ex instanceof Error ? ex.message : "Failed to delete item");
    }
  }

  return (
    <Modal className="dialog-xl">
      <form className="stack" onSubmit={(e) => void save(e)}>
        <div className={`wi-head ${meta.headCls}`}>
          <div className="row between wrap">
            <div className="row tight">
              <i className={`${meta.icon} ${meta.iconCls}`} aria-hidden="true" />
              <span className="small muted mono">
                {meta.label} {item.number}
              </span>
              {isRunning && (
                <span className="badge ok live">
                  <i className="fa-solid fa-robot" aria-hidden="true" /> Claude running
                </span>
              )}
              {item.queuedForAuto && !item.activeRunId && (
                <span className="badge info">
                  <i className="fa-solid fa-clock" aria-hidden="true" /> Queued
                </span>
              )}
            </div>
            <div className="row tight wrap">
              {isTask && aiEnabled && onStart && onQueue && onStop && (
                isRunning ? (
                  <button type="button" className="btn danger sm" onClick={() => void handleStop(run.runId)}>
                    <i className="fa-solid fa-stop" aria-hidden="true" /> Stop Agent
                  </button>
                ) : (
                  <>
                    {availableAgents.length > 0 && (
                      <>
                        <select
                          className="wi-agent-select"
                          aria-label="Agent"
                          value={selectedAgent}
                          onChange={(e) => setSelectedAgent(e.target.value as AgentProvider)}
                        >
                          {availableAgents.map((a) => (
                            <option key={a} value={a}>
                              {AGENT_LABELS[a]}
                            </option>
                          ))}
                        </select>
                        <input
                          className="wi-model-input"
                          placeholder="Model (default)"
                          aria-label="Model override"
                          value={modelOverride}
                          onChange={(e) => setModelOverride(e.target.value)}
                        />
                      </>
                    )}
                    <button type="button" className="btn primary sm" onClick={() => void handleStart()}>
                      <i className="fa-solid fa-play" aria-hidden="true" /> Start Agent
                    </button>
                    <button
                      type="button"
                      className={`btn sm${item.queuedForAuto ? " on" : ""}`}
                      onClick={() => void handleQueue()}
                    >
                      <i className="fa-solid fa-clock" aria-hidden="true" />{" "}
                      {item.queuedForAuto ? "Queued" : "Queue"}
                    </button>
                  </>
                )
              )}
              <button type="submit" className="btn primary sm" disabled={saving}>
                <i className="fa-solid fa-floppy-disk" aria-hidden="true" />{" "}
                {saving ? "Saving..." : "Save & Close"}
              </button>
              <button type="button" className="btn ghost danger sm" onClick={() => void del()}>
                Delete
              </button>
              <button type="button" className="btn ghost sm icon" onClick={onClose} aria-label="Close">
                <i className="fa-solid fa-xmark" aria-hidden="true" />
              </button>
            </div>
          </div>
          <input
            className="wi-title-input"
            value={title}
            onChange={(e) => setTitle(e.target.value)}
            aria-label="Title"
            required
          />
        </div>

        <div className="wi-meta">
          <label>
            Status
            <select value={status} onChange={(e) => setStatus(e.target.value as ItemStatus)}>
              <option value="start">Start</option>
              <option value="in_progress">In Progress</option>
              <option value="done">Done</option>
            </select>
          </label>
          <label>
            Priority
            <select value={priority} onChange={(e) => setPriority(e.target.value as ItemPriority)}>
              <option value="low">Low</option>
              <option value="medium">Medium</option>
              <option value="high">High</option>
              <option value="critical">Critical</option>
            </select>
          </label>
          <label>
            Assignee
            <select value={assigneeSub} onChange={(e) => setAssigneeSub(e.target.value)}>
              <option value="">Unassigned</option>
              {members
                .filter((m) => m.userSub)
                .map((m) => (
                  <option key={m.memberKey} value={m.userSub}>
                    {m.userName || m.userEmail || m.userSub}
                  </option>
                ))}
            </select>
          </label>
          {!isFeature && (
            <>
              <label>
                Sprint
                <select value={sprintId} onChange={(e) => setSprintId(e.target.value)}>
                  <option value="">Backlog</option>
                  {sprints.map((sp) => (
                    <option key={sp.id} value={sp.id}>
                      {sp.name}
                    </option>
                  ))}
                </select>
              </label>
              <label>
                Parent ({item.type === "story" ? "Feature" : "Story / Feature"})
                <select value={parentNumber} onChange={(e) => setParentNumber(e.target.value)}>
                  <option value="">None</option>
                  {parentCandidates.map((p) => (
                    <option key={p.number} value={p.number}>
                      #{p.number} [{p.type}] {p.title}
                    </option>
                  ))}
                </select>
              </label>
            </>
          )}
          {isFeature && (
            <label className="checkbox">
              <input type="checkbox" checked={keepOpen} onChange={(e) => setKeepOpen(e.target.checked)} />
              Keep open (never auto-close)
            </label>
          )}
        </div>

        {err && <div className="alert err">{err}</div>}

        <div className="wi-body">
          <div className="wi-main">
            <label>
              Description
              <textarea
                rows={7}
                placeholder="Add description..."
                value={description}
                onChange={(e) => setDescription(e.target.value)}
              />
            </label>
            {!isFeature && (
              <label>
                Acceptance Criteria
                <textarea
                  rows={4}
                  placeholder="Add acceptance criteria..."
                  value={ac}
                  onChange={(e) => setAc(e.target.value)}
                />
              </label>
            )}

            {activity.length > 0 && (
              <div className="wi-group">
                <span className="wi-label">Live Claude Activity</span>
                <div className="log activity-log">
                  {activity.map((ev) => (
                    <div
                      key={ev.seq}
                      className={`log-entry${ev.kind === "error" ? " err" : ev.kind === "result" ? " ok" : ev.kind === "rate_limit" ? " warn" : ""}`}
                    >
                      <span className="muted">{new Date(ev.timestamp).toLocaleTimeString()}</span> [{ev.kind}] {ev.message}
                    </div>
                  ))}
                </div>
              </div>
            )}

            {run && run.status === "failed" && run.errorLog && (
              <div className="wi-group">
                <span className="wi-label">Last Run Error</span>
                <pre className="prompt-preview">{run.errorLog}</pre>
              </div>
            )}

            <div className="wi-group">
              <div className="tabs">
                <button
                  type="button"
                  className={`tab${bottomTab === "discussion" ? " on" : ""}`}
                  onClick={() => setBottomTab("discussion")}
                >
                  Discussion ({notes.length})
                </button>
                <button
                  type="button"
                  className={`tab${bottomTab === "history" ? " on" : ""}`}
                  onClick={() => setBottomTab("history")}
                >
                  History ({item.history?.length ?? 0})
                </button>
                {isTask && (
                  <button
                    type="button"
                    className={`tab${bottomTab === "prompt" ? " on" : ""}`}
                    onClick={() => setBottomTab("prompt")}
                  >
                    Prompt
                  </button>
                )}
              </div>
              {bottomTab === "discussion" ? (
                <>
                  <div className="row">
                    <input
                      className="grow"
                      placeholder="Add a comment, status note, or blocker..."
                      value={noteText}
                      onChange={(e) => setNoteText(e.target.value)}
                      onKeyDown={(e) => {
                        if (e.key === "Enter") {
                          e.preventDefault();
                          void submitNote();
                        }
                      }}
                    />
                    <button type="button" className="btn nowrap" onClick={() => void submitNote()}>
                      Add comment
                    </button>
                  </div>
                  {notes.length > 0 ? (
                    <div className="note-list">
                      {notes.map((n) => (
                        <div key={n.id} className="note-entry">
                          <div className="row between small muted">
                            <strong>{n.author}</strong>
                            <span>{new Date(n.createdAt).toLocaleString()}</span>
                          </div>
                          <p>{n.text}</p>
                        </div>
                      ))}
                    </div>
                  ) : (
                    <div className="wi-empty">No comments yet.</div>
                  )}
                </>
              ) : bottomTab === "prompt" ? (
                promptLoading ? (
                  <div className="wi-empty">Loading generated prompt...</div>
                ) : promptPreview ? (
                  <div className="stack tight">
                    <div className="row between wrap">
                      <span className="wi-muted">
                        Branch: <code>{promptPreview.branch}</code>
                      </span>
                      <button
                        type="button"
                        className="btn sm"
                        onClick={() => {
                          void navigator.clipboard.writeText(promptPreview.prompt);
                          setPromptCopied(true);
                          window.setTimeout(() => setPromptCopied(false), 1800);
                        }}
                      >
                        <i className={`fa-solid ${promptCopied ? "fa-check" : "fa-copy"}`} aria-hidden="true" />{" "}
                        {promptCopied ? "Copied" : "Copy prompt"}
                      </button>
                    </div>
                    <pre className="prompt-preview">{promptPreview.prompt}</pre>
                  </div>
                ) : (
                  <div className="wi-empty">Prompt preview unavailable.</div>
                )
              ) : item.history && item.history.length > 0 ? (
                <div className="history-list">
                  {[...item.history].reverse().map((h) => (
                    <div key={h.id} className="history-entry">
                      <div className="row between small">
                        <strong>{h.actor}</strong>
                        <span className="wi-muted">{new Date(h.createdAt).toLocaleString()}</span>
                      </div>
                      <span className="wi-muted">{h.detail || h.action}</span>
                    </div>
                  ))}
                </div>
              ) : (
                <div className="wi-empty">No history recorded yet.</div>
              )}
            </div>
          </div>

          <div className="wi-side">
            <div className="wi-group">
              <span className="wi-label">Repositories</span>
              <div className="wi-section">
                {repos.length === 0 ? (
                  <p className="wi-muted">No repositories configured on this team.</p>
                ) : (
                  <div className="chips">
                    {repos.map((r) => {
                      const on = selRepos.includes(r);
                      return (
                        <button
                          type="button"
                          key={r}
                          className={`chip${on ? " on" : ""}`}
                          onClick={() =>
                            setSelRepos((prev) => (on ? prev.filter((x) => x !== r) : [...prev, r]))
                          }
                        >
                          {r}
                        </button>
                      );
                    })}
                  </div>
                )}
                {inheritedRepos.length > 0 && (
                  <p className="wi-muted">
                    Inherited from parent: {inheritedRepos.join(", ")}
                  </p>
                )}
              </div>
            </div>

            <div className="wi-group">
              <span className="wi-label">Development</span>
              <div className="wi-section">
                {item.branch ? (
                  <div className="stack tight">
                    <span className="wi-muted">Branch</span>
                    <code>{item.branch}</code>
                  </div>
                ) : (
                  <p className="wi-muted">No branch created yet.</p>
                )}
                {item.prLinks && item.prLinks.length > 0 ? (
                  <div className="stack tight">
                    <span className="wi-muted">Pull Requests</span>
                    {item.prLinks.map((u) => (
                      <a key={u} className="badge ok truncate" href={u} target="_blank" rel="noreferrer">
                        <i className="fa-solid fa-code-pull-request" aria-hidden="true" /> {u}
                      </a>
                    ))}
                  </div>
                ) : (
                  <p className="wi-muted">No pull requests linked.</p>
                )}
              </div>
            </div>

            <div className="wi-group">
              <div className="row between">
                <span className="wi-label">Related Work</span>
                {!isTask && onCreateChild && (
                  <button
                    type="button"
                    className="btn sm"
                    onClick={() => onCreateChild(isFeature ? "story" : "task", item.number, item.sprintId ?? "")}
                  >
                    <i className="fa-solid fa-plus" aria-hidden="true" /> {isFeature ? "Story" : "Task"}
                  </button>
                )}
              </div>
              <div className="wi-section">
                {parentItem && (
                  <div className="stack tight">
                    <span className="wi-muted">Parent</span>
                    <button type="button" className="item" onClick={() => onSelectItem(parentItem)}>
                      <i className={`${typeMeta(parentItem.type).icon} ${typeMeta(parentItem.type).iconCls}`} aria-hidden="true" />
                      <span className="mono small">#{parentItem.number}</span>
                      <span className="truncate grow">{parentItem.title}</span>
                    </button>
                  </div>
                )}
                {!isTask && (
                  <div className="stack tight">
                    <span className="wi-muted">Children ({childItems.length})</span>
                    {childItems.length === 0 ? (
                      <p className="wi-muted">No child items yet.</p>
                    ) : (
                      childItems.map((ch) => (
                        <button
                          type="button"
                          key={ch.number}
                          className="item"
                          onClick={() => onSelectItem(ch)}
                        >
                          <i className={`${typeMeta(ch.type).icon} ${typeMeta(ch.type).iconCls}`} aria-hidden="true" />
                          <span className="mono small">#{ch.number}</span>
                          <span className="truncate grow">{ch.title}</span>
                          <span className={`badge ${ch.status === "done" ? "ok" : ch.status === "in_progress" ? "info" : "muted"}`}>
                            {ch.status.replace("_", " ")}
                          </span>
                        </button>
                      ))
                    )}
                  </div>
                )}
                {isTask && !parentItem && (
                  <p className="wi-muted">No parent item linked.</p>
                )}
              </div>
            </div>
          </div>
        </div>
      </form>
      {confirmDialog}
    </Modal>
  );
}
