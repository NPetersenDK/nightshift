import { useCallback, useEffect, useMemo, useState } from "react";
import { api } from "../api";
import { useApp } from "../auth";
import { WorkItemModal } from "../components/WorkItemModal";
import { useConfirm } from "../design/Confirm";
import { Empty } from "../design/Empty";
import { Modal } from "../design/Modal";
import type { ItemType, Run, Sprint, SprintStatus, WorkItem } from "../types";

export function Backlog() {
  const { activeTeam, me, refreshActiveRuns } = useApp();
  const teamId = activeTeam?.id ?? "";
  const [items, setItems] = useState<WorkItem[]>([]);
  const [sprints, setSprints] = useState<Sprint[]>([]);
  const [runs, setRuns] = useState<Run[]>([]);
  const [error, setError] = useState<string | null>(null);
  const [sprintOpen, setSprintOpen] = useState(false);
  const [selected, setSelected] = useState<WorkItem | null>(null);
  const [createTarget, setCreateTarget] = useState<{
    type: ItemType;
    parentNumber: number;
    sprintId?: string;
  } | null>(null);
  const [confirm, confirmDialog] = useConfirm();

  const load = useCallback(async () => {
    if (!teamId) return;
    try {
      const [its, sps, rns] = await Promise.all([
        api.listItems(teamId),
        api.listSprints(teamId),
        api.listRuns(teamId),
      ]);
      setItems(its);
      setSprints(sps);
      setRuns(rns);
      setError(null);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to load backlog");
    }
  }, [teamId]);

  useEffect(() => {
    void load();
  }, [load]);

  const runsById = useMemo(() => {
    const m = new Map<string, Run>();
    for (const r of runs) m.set(r.runId, r);
    return m;
  }, [runs]);

  const features = useMemo(() => items.filter((i) => i.type === "feature"), [items]);
  const childrenOf = useCallback(
    (num: number) => items.filter((i) => i.parentNumber === num),
    [items]
  );
  const orphanStories = useMemo(
    () => items.filter((i) => i.type === "story" && !i.parentNumber),
    [items]
  );
  const orphanTasks = useMemo(
    () => items.filter((i) => i.type === "task" && !i.parentNumber),
    [items]
  );

  async function setSprintStatus(sp: Sprint, status: SprintStatus) {
    await api.updateSprint(teamId, sp.id, { status });
    await load();
  }

  async function toggleKeepOpen(f: WorkItem) {
    await api.updateItem(teamId, f.number, { keepOpen: !f.keepOpen });
    await load();
  }

  async function removeItem(it: WorkItem) {
    if (!(await confirm(`Delete ${it.type} #${it.number} "${it.title}"?`, { danger: true, ok: "Delete" }))) return;
    await api.deleteItem(teamId, it.number);
    await load();
  }

  async function startWithClaude(it: WorkItem) {
    if (!teamId) return;
    if (!me.hasClaudeToken || !me.hasGHToken) {
      setError("Please configure both your Claude OAuth token and GitHub token in Credentials first.");
      return;
    }
    try {
      await api.startItem(teamId, it.number);
      await load();
      await refreshActiveRuns();
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to start Claude run");
    }
  }

  async function toggleQueue(it: WorkItem) {
    if (!teamId) return;
    if (!it.queuedForAuto && (!me.hasClaudeToken || !me.hasGHToken)) {
      setError("Please configure both your Claude OAuth token and GitHub token in Credentials first.");
      return;
    }
    try {
      await api.queueItem(teamId, it.number, !it.queuedForAuto);
      await load();
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to update queue state");
    }
  }

  async function stopRun(runId: string) {
    if (!(await confirm("Stop this running Claude container?", { danger: true, ok: "Stop run" }))) return;
    await api.stopRun(runId);
    await load();
    await refreshActiveRuns();
  }

  const openOnRowClick = (e: React.MouseEvent, it: WorkItem) => {
    const target = e.target as HTMLElement;
    if (target.closest("button, a, input, select")) return;
    setSelected(it);
  };

  if (!activeTeam) {
    return (
      <div className="stack">
        <h2>Backlog</h2>
        <Empty>Select or create a team to manage sprints and backlog hierarchy.</Empty>
      </div>
    );
  }

  const renderTaskRow = (t: WorkItem) => (
    <div key={t.number} className="tree-item" onClick={(e) => openOnRowClick(e, t)}>
      <div className="row between wrap">
        <div className="row tight wrap">
          <i className="fa-solid fa-clipboard-check task-icon" aria-hidden="true" />
          <span className="mono small muted">#{t.number}</span>
          <button type="button" className="card-title-btn" onClick={() => setSelected(t)}>
            {t.title}
          </button>
          <span className={`badge ${t.status === "done" ? "ok" : t.status === "in_progress" ? "info" : "muted"}`}>
            {t.status.replace("_", " ")}
          </span>
          {(t.repos ?? []).map((r) => (
            <span key={r} className="badge accent">
              {r}
            </span>
          ))}
        </div>
        <button className="btn ghost danger sm icon" onClick={() => void removeItem(t)} aria-label="Delete task">
          <i className="fa-solid fa-trash" aria-hidden="true" />
        </button>
      </div>
    </div>
  );

  const renderStoryNode = (st: WorkItem) => {
    const tasks = childrenOf(st.number);
    return (
      <div key={st.number} className="tree-item" onClick={(e) => openOnRowClick(e, st)}>
        <div className="row between wrap">
          <div className="row tight wrap">
            <i className="fa-solid fa-book-open story-icon" aria-hidden="true" />
            <span className="mono small muted">#{st.number}</span>
            <button type="button" className="card-title-btn" onClick={() => setSelected(st)}>
              {st.title}
            </button>
            <span className={`badge ${st.status === "done" ? "ok" : st.status === "in_progress" ? "info" : "muted"}`}>
              {st.status.replace("_", " ")}
            </span>
            {(st.repos ?? []).map((r) => (
              <span key={r} className="badge accent">
                {r}
              </span>
            ))}
          </div>
          <div className="row tight">
            <button
              className="btn sm"
              onClick={() => setCreateTarget({ type: "task", parentNumber: st.number, sprintId: st.sprintId })}
            >
              <i className="fa-solid fa-plus" aria-hidden="true" /> Task
            </button>
            <button className="btn ghost danger sm icon" onClick={() => void removeItem(st)} aria-label="Delete story">
              <i className="fa-solid fa-trash" aria-hidden="true" />
            </button>
          </div>
        </div>
        {tasks.length > 0 && <div className="tree-children">{tasks.map(renderTaskRow)}</div>}
      </div>
    );
  };

  return (
    <div className="stack">
      <div className="row between wrap">
        <h2>{activeTeam.name} Backlog &amp; Sprints</h2>
        <div className="toolbar end">
          <button className="btn sm" onClick={() => setSprintOpen(true)}>
            <i className="fa-solid fa-calendar-plus" aria-hidden="true" /> New Sprint
          </button>
          <button
            className="btn primary sm"
            onClick={() => setCreateTarget({ type: "feature", parentNumber: 0 })}
          >
            <i className="fa-solid fa-plus" aria-hidden="true" /> New Feature
          </button>
        </div>
      </div>
      <p className="muted">
        Click any Feature, Story, or Task to view and edit details. Repositories inherit from Feature to Story to Task.
      </p>
      {error && <div className="alert err">{error}</div>}

      <div className="card">
        <h3>Sprints</h3>
        {sprints.length === 0 ? (
          <Empty>No sprints created yet.</Empty>
        ) : (
          <div className="grid3">
            {sprints.map((sp) => {
              const spTasks = items.filter((i) => i.type === "task" && i.sprintId === sp.id);
              const done = spTasks.filter((t) => t.status === "done").length;
              const pct = spTasks.length > 0 ? Math.round((done / spTasks.length) * 100) : 0;
              return (
                <div key={sp.id} className="tree-item">
                  <div className="row between">
                    <strong>{sp.name}</strong>
                    <span
                      className={`badge ${sp.status === "active" ? "ok" : sp.status === "completed" ? "muted" : "info"}`}
                    >
                      {sp.status}
                    </span>
                  </div>
                  {sp.goal && <p className="muted small">{sp.goal}</p>}
                  {(sp.startDate || sp.endDate) && (
                    <span className="muted small">
                      {sp.startDate || "-"} to {sp.endDate || "-"}
                    </span>
                  )}
                  <div className="progress">
                    <div className="progress-fill" style={{ width: `${pct}%` }} />
                  </div>
                  <div className="row between small">
                    <span className="muted">
                      {done}/{spTasks.length} tasks done ({pct}%)
                    </span>
                    <div className="row tight">
                      {sp.status === "planned" && (
                        <button className="btn sm" onClick={() => void setSprintStatus(sp, "active")}>
                          Activate
                        </button>
                      )}
                      {sp.status === "active" && (
                        <button className="btn sm" onClick={() => void setSprintStatus(sp, "completed")}>
                          Complete
                        </button>
                      )}
                    </div>
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </div>

      <div className="card">
        <div className="row between wrap">
          <h3>Hierarchy</h3>
          <div className="row tight">
            <button
              className="btn sm"
              onClick={() => setCreateTarget({ type: "story", parentNumber: 0 })}
            >
              <i className="fa-solid fa-plus" aria-hidden="true" /> Story
            </button>
            <button
              className="btn sm"
              onClick={() => setCreateTarget({ type: "task", parentNumber: 0 })}
            >
              <i className="fa-solid fa-plus" aria-hidden="true" /> Task
            </button>
          </div>
        </div>

        {features.length === 0 && orphanStories.length === 0 && orphanTasks.length === 0 ? (
          <Empty>No work items yet. Create a Feature, Story, or Task.</Empty>
        ) : (
          <div className="stack tight">
            {features.map((f) => {
              const kids = childrenOf(f.number);
              return (
                <div key={f.number} className="tree-item" onClick={(e) => openOnRowClick(e, f)}>
                  <div className="row between wrap">
                    <div className="row tight wrap">
                      <i className="fa-solid fa-trophy feature-icon" aria-hidden="true" />
                      <span className="mono small muted">#{f.number}</span>
                      <button type="button" className="card-title-btn" onClick={() => setSelected(f)}>
                        {f.title}
                      </button>
                      {f.keepOpen && <span className="badge warn">keep-open</span>}
                      {(f.repos ?? []).map((r) => (
                        <span key={r} className="badge accent">
                          {r}
                        </span>
                      ))}
                    </div>
                    <div className="row tight wrap">
                      <button
                        className={`btn sm${f.keepOpen ? " on" : ""}`}
                        onClick={() => void toggleKeepOpen(f)}
                      >
                        Keep open
                      </button>
                      <button
                        className="btn sm"
                        onClick={() => setCreateTarget({ type: "story", parentNumber: f.number })}
                      >
                        <i className="fa-solid fa-plus" aria-hidden="true" /> Story
                      </button>
                      <button
                        className="btn sm"
                        onClick={() => setCreateTarget({ type: "task", parentNumber: f.number })}
                      >
                        <i className="fa-solid fa-plus" aria-hidden="true" /> Task
                      </button>
                      <button
                        className="btn ghost danger sm icon"
                        onClick={() => void removeItem(f)}
                        aria-label="Delete feature"
                      >
                        <i className="fa-solid fa-trash" aria-hidden="true" />
                      </button>
                    </div>
                  </div>
                  {kids.length > 0 && (
                    <div className="tree-children">
                      {kids.map((k) => (k.type === "story" ? renderStoryNode(k) : renderTaskRow(k)))}
                    </div>
                  )}
                </div>
              );
            })}
            {orphanStories.map(renderStoryNode)}
            {orphanTasks.map(renderTaskRow)}
          </div>
        )}
      </div>

      {sprintOpen && (
        <NewSprintModal
          teamId={teamId}
          onClose={() => setSprintOpen(false)}
          onCreated={() => {
            setSprintOpen(false);
            void load();
          }}
        />
      )}

      {createTarget && (
        <CreateHierarchyModal
          teamId={teamId}
          type={createTarget.type}
          parentNumber={createTarget.parentNumber}
          initialSprintId={createTarget.sprintId ?? ""}
          sprints={sprints}
          repos={activeTeam.repos.map((r) => r.alias)}
          onClose={() => setCreateTarget(null)}
          onCreated={() => {
            setCreateTarget(null);
            void load();
          }}
        />
      )}

      {selected && (
        <WorkItemModal
          teamId={teamId}
          item={selected}
          allItems={items}
          sprints={sprints}
          repos={activeTeam.repos.map((r) => r.alias)}
          run={selected.activeRunId ? runsById.get(selected.activeRunId) : undefined}
          onClose={() => setSelected(null)}
          onChanged={() => {
            void load();
            void refreshActiveRuns();
          }}
          onSelectItem={(next) => setSelected(next)}
          onCreateChild={(type, parentNumber, sprintId) => {
            setSelected(null);
            setCreateTarget({ type, parentNumber, sprintId });
          }}
          onStart={(it) => void startWithClaude(it)}
          onQueue={(it) => void toggleQueue(it)}
          onStop={(runId) => void stopRun(runId)}
        />
      )}
      {confirmDialog}
    </div>
  );
}

function NewSprintModal({
  teamId,
  onClose,
  onCreated,
}: {
  teamId: string;
  onClose: () => void;
  onCreated: () => void;
}) {
  const [name, setName] = useState("");
  const [goal, setGoal] = useState("");
  const [startDate, setStartDate] = useState("");
  const [endDate, setEndDate] = useState("");

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    await api.createSprint(teamId, { name, goal, startDate, endDate, status: "planned" });
    onCreated();
  }

  return (
    <Modal className="dialog-md">
      <h2>New Sprint</h2>
      <form className="modal-form" onSubmit={(e) => void submit(e)}>
        <label>
          Name
          <input value={name} onChange={(e) => setName(e.target.value)} required autoFocus />
        </label>
        <label>
          Goal
          <textarea rows={3} value={goal} onChange={(e) => setGoal(e.target.value)} />
        </label>
        <div className="grid2">
          <label>
            Start date
            <input type="date" value={startDate} onChange={(e) => setStartDate(e.target.value)} />
          </label>
          <label>
            End date
            <input type="date" value={endDate} onChange={(e) => setEndDate(e.target.value)} />
          </label>
        </div>
        <div className="row end">
          <button type="button" className="btn ghost" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="btn primary">
            Create Sprint
          </button>
        </div>
      </form>
    </Modal>
  );
}

function CreateHierarchyModal({
  teamId,
  type,
  parentNumber,
  initialSprintId,
  sprints,
  repos,
  onClose,
  onCreated,
}: {
  teamId: string;
  type: ItemType;
  parentNumber: number;
  initialSprintId: string;
  sprints: Sprint[];
  repos: string[];
  onClose: () => void;
  onCreated: () => void;
}) {
  const [title, setTitle] = useState("");
  const [description, setDescription] = useState("");
  const [sprintId, setSprintId] = useState(initialSprintId);
  const [keepOpen, setKeepOpen] = useState(type === "feature");
  const [selRepos, setSelRepos] = useState<string[]>([]);

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    await api.createItem(teamId, {
      type,
      parentNumber,
      title,
      description,
      sprintId: type === "feature" ? "" : sprintId,
      keepOpen: type === "feature" ? keepOpen : false,
      repos: selRepos,
    });
    onCreated();
  }

  const label = type.charAt(0).toUpperCase() + type.slice(1);
  return (
    <Modal className="dialog-md">
      <h2>
        New {label} {parentNumber > 0 ? `(under #${parentNumber})` : ""}
      </h2>
      <form className="modal-form" onSubmit={(e) => void submit(e)}>
        <label>
          Title
          <input value={title} onChange={(e) => setTitle(e.target.value)} required autoFocus />
        </label>
        <label>
          Description
          <textarea rows={4} value={description} onChange={(e) => setDescription(e.target.value)} />
        </label>
        {type !== "feature" && sprints.length > 0 && (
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
        )}
        {type === "feature" && (
          <label className="checkbox">
            <input type="checkbox" checked={keepOpen} onChange={(e) => setKeepOpen(e.target.checked)} />
            Keep open (never auto-close when child stories finish)
          </label>
        )}
        {repos.length > 0 && (
          <div className="chips">
            {repos.map((r) => {
              const on = selRepos.includes(r);
              return (
                <button
                  type="button"
                  key={r}
                  className={`chip${on ? " on" : ""}`}
                  onClick={() => setSelRepos((prev) => (on ? prev.filter((x) => x !== r) : [...prev, r]))}
                >
                  {r}
                </button>
              );
            })}
          </div>
        )}
        <div className="row end">
          <button type="button" className="btn ghost" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="btn primary">
            Create {label}
          </button>
        </div>
      </form>
    </Modal>
  );
}
