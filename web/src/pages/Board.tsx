import { useCallback, useEffect, useMemo, useState } from "react";
import { Link } from "react-router";
import { api } from "../api";
import { useApp } from "../auth";
import { useConfirm } from "../design/Confirm";
import { Empty } from "../design/Empty";
import { Modal } from "../design/Modal";
import { useDragBetween } from "../dnd";
import type { ActivityEvent, ItemPriority, ItemStatus, ItemType, Run, Sprint, WorkItem } from "../types";

type BoardView = "flat" | "features" | "stories";

const COLUMNS: { id: ItemStatus; label: string; icon: string }[] = [
  { id: "start", label: "Start", icon: "fa-solid fa-inbox" },
  { id: "in_progress", label: "In Progress", icon: "fa-solid fa-spinner" },
  { id: "done", label: "Done", icon: "fa-solid fa-check" },
];

function priorityBadge(p: ItemPriority): string {
  switch (p) {
    case "critical":
      return "badge err";
    case "high":
      return "badge warn";
    case "low":
      return "badge muted";
    default:
      return "badge info";
  }
}

export function Board() {
  const { activeTeam, me, refreshActiveRuns } = useApp();
  const [items, setItems] = useState<WorkItem[]>([]);
  const [sprints, setSprints] = useState<Sprint[]>([]);
  const [runs, setRuns] = useState<Run[]>([]);
  const [sprintFilter, setSprintFilter] = useState<string>("all");
  const [featureFilter, setFeatureFilter] = useState<number | null>(null);
  const [search, setSearch] = useState("");
  const [viewMode, setViewMode] = useState<BoardView>("flat");
  const [error, setError] = useState<string | null>(null);
  const [busyItem, setBusyItem] = useState<number | null>(null);
  const [selected, setSelected] = useState<WorkItem | null>(null);
  const [createTarget, setCreateTarget] = useState<{ type: ItemType; parentNumber: number } | null>(null);
  const [confirm, confirmDialog] = useConfirm();

  const teamId = activeTeam?.id ?? "";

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
      setError(e instanceof Error ? e.message : "Failed to load board");
    }
  }, [teamId]);

  useEffect(() => {
    void load();
  }, [load]);

  // Live board updates over SSE.
  useEffect(() => {
    if (!teamId) return;
    const es = new EventSource(`/api/teams/${encodeURIComponent(teamId)}/events`);
    es.onmessage = () => {
      void load();
      void refreshActiveRuns();
    };
    return () => es.close();
  }, [teamId, load, refreshActiveRuns]);

  const byNum = useMemo(() => {
    const m = new Map<number, WorkItem>();
    for (const it of items) m.set(it.number, it);
    return m;
  }, [items]);

  const runsById = useMemo(() => {
    const m = new Map<string, Run>();
    for (const r of runs) m.set(r.runId, r);
    return m;
  }, [runs]);

  const features = useMemo(() => items.filter((i) => i.type === "feature"), [items]);

  const resolvedRepos = useCallback(
    (it: WorkItem): string[] => {
      if (it.repos && it.repos.length > 0) return it.repos;
      const p = it.parentNumber ? byNum.get(it.parentNumber) : undefined;
      if (p?.repos && p.repos.length > 0) return p.repos;
      const gp = p?.parentNumber ? byNum.get(p.parentNumber) : undefined;
      if (gp?.repos && gp.repos.length > 0) return gp.repos;
      return [];
    },
    [byNum]
  );

  const featureOfTask = useCallback(
    (it: WorkItem): number => {
      const p = it.parentNumber ? byNum.get(it.parentNumber) : undefined;
      if (!p) return 0;
      if (p.type === "feature") return p.number;
      const gp = p.parentNumber ? byNum.get(p.parentNumber) : undefined;
      if (gp?.type === "feature") return gp.number;
      return 0;
    },
    [byNum]
  );

  const visibleTasks = useMemo(() => {
    const q = search.trim().toLowerCase();
    return items.filter((it) => {
      if (it.type !== "task") return false;
      if (sprintFilter !== "all") {
        if (sprintFilter === "none" && it.sprintId) return false;
        if (sprintFilter !== "none" && it.sprintId !== sprintFilter) return false;
      }
      if (featureFilter !== null) {
        if (featureOfTask(it) !== featureFilter) return false;
      }
      if (q) {
        const hay = `#${it.number} ${it.title} ${it.description ?? ""}`.toLowerCase();
        if (!hay.includes(q)) return false;
      }
      return true;
    });
  }, [items, sprintFilter, featureFilter, search, featureOfTask]);

  const moveTask = useCallback(
    async (from: { bucket: ItemStatus; item: number }, to: ItemStatus) => {
      if (!teamId) return;
      setItems((prev) =>
        prev.map((it) =>
          it.number === from.item
            ? { ...it, status: to, queuedForAuto: to === "done" ? false : it.queuedForAuto }
            : it
        )
      );
      try {
        await api.updateItem(teamId, from.item, { status: to });
        await load();
      } catch (e) {
        setError(e instanceof Error ? e.message : "Move failed");
        await load();
      }
    },
    [teamId, load]
  );

  const dnd = useDragBetween<ItemStatus, number>(moveTask);

  async function startWithClaude(it: WorkItem) {
    if (!teamId) return;
    if (!me.hasClaudeToken || !me.hasGHToken) {
      setError("Please configure both your Claude OAuth token and GitHub token in Credentials first.");
      return;
    }
    setBusyItem(it.number);
    try {
      await api.startItem(teamId, it.number);
      await load();
      await refreshActiveRuns();
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to start Claude run");
    } finally {
      setBusyItem(null);
    }
  }

  async function toggleQueue(it: WorkItem) {
    if (!teamId) return;
    if (!it.queuedForAuto && (!me.hasClaudeToken || !me.hasGHToken)) {
      setError("Please configure both your Claude OAuth token and GitHub token in Credentials first.");
      return;
    }
    setBusyItem(it.number);
    try {
      await api.queueItem(teamId, it.number, !it.queuedForAuto);
      await load();
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to update queue state");
    } finally {
      setBusyItem(null);
    }
  }

  async function stopRun(runId: string) {
    if (!(await confirm("Stop this running Claude container?", { danger: true, ok: "Stop run" }))) return;
    try {
      await api.stopRun(runId);
      await load();
      await refreshActiveRuns();
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to stop run");
    }
  }

  if (!activeTeam) {
    return (
      <div className="stack">
        <h2>Board</h2>
        <div className="card">
          <Empty>
            {me.role === "admin"
              ? "No teams exist yet. Create your first team in the Admin panel."
              : "You are not assigned to any team yet. Ask a Nightshift admin to add you."}
          </Empty>
          {me.role === "admin" && (
            <div className="empty-actions">
              <Link className="btn primary" to="/admin">
                Open Admin
              </Link>
            </div>
          )}
        </div>
      </div>
    );
  }

  const storiesInBoard = (() => {
    const map = new Map<number, WorkItem[]>();
    for (const t of visibleTasks) {
      const sid = t.parentNumber ?? 0;
      const list = map.get(sid) ?? [];
      list.push(t);
      map.set(sid, list);
    }
    return Array.from(map.entries());
  })();

  const featureLanes = (() => {
    const list: { feature: WorkItem | null; tasks: WorkItem[] }[] = [];
    const shownFeatures = featureFilter !== null ? features.filter((f) => f.number === featureFilter) : features;
    for (const f of shownFeatures) {
      list.push({ feature: f, tasks: visibleTasks.filter((t) => featureOfTask(t) === f.number) });
    }
    const unassigned = visibleTasks.filter((t) => featureOfTask(t) === 0);
    if (featureFilter === null && unassigned.length > 0) {
      list.push({ feature: null, tasks: unassigned });
    }
    return list;
  })();

  const renderCard = (it: WorkItem) => {
    const parent = it.parentNumber ? byNum.get(it.parentNumber) : undefined;
    const repos = resolvedRepos(it);
    const activeRun = it.activeRunId ? runsById.get(it.activeRunId) : undefined;
    const isRunning = activeRun && (activeRun.status === "running" || activeRun.status === "starting");
    const isPaused = activeRun?.status === "paused";
    const drag = dnd.itemProps(it.status, it.number);

    return (
      <div
        key={it.number}
        draggable={drag.draggable}
        className={`board-card ${drag.className}`}
        onDragStart={drag.onDragStart}
        onDragEnd={drag.onDragEnd}
      >
        <div className="row between tight">
          <span className="muted small mono">#{it.number}</span>
          <div className="row tight wrap">
            <span className={priorityBadge(it.priority)}>{it.priority}</span>
            {isRunning && (
              <span className="badge ok live">
                <i className="fa-solid fa-robot" aria-hidden="true" /> Claude running
              </span>
            )}
            {isPaused && (
              <span className="badge warn">
                <i className="fa-solid fa-pause" aria-hidden="true" /> Paused
              </span>
            )}
            {it.queuedForAuto && !it.activeRunId && (
              <span className="badge info">
                <i className="fa-solid fa-clock" aria-hidden="true" /> Queued
              </span>
            )}
          </div>
        </div>
        <button type="button" className="btn ghost sm" onClick={() => setSelected(it)}>
          <span className="board-card-title">{it.title}</span>
        </button>
        {parent && (
          <div className="small muted truncate">
            <i className="fa-solid fa-bookmark" aria-hidden="true" /> #{parent.number} {parent.title}
          </div>
        )}
        <div className="row wrap tight">
          {repos.map((r) => (
            <span key={r} className="badge accent">
              {r}
            </span>
          ))}
          {it.prLinks && it.prLinks.length > 0 && (
            <a className="badge ok" href={it.prLinks[0]} target="_blank" rel="noreferrer">
              <i className="fa-solid fa-code-pull-request" aria-hidden="true" /> {it.prLinks.length} PR
            </a>
          )}
        </div>
        {it.status !== "done" && (
          <div className="row wrap tight">
            {isRunning ? (
              <button
                type="button"
                className="btn danger sm"
                onClick={() => void stopRun(activeRun.runId)}
              >
                <i className="fa-solid fa-stop" aria-hidden="true" /> Stop
              </button>
            ) : (
              <>
                <button
                  type="button"
                  className="btn primary sm"
                  disabled={busyItem === it.number}
                  onClick={() => void startWithClaude(it)}
                >
                  <i className="fa-solid fa-play" aria-hidden="true" /> Start with Claude
                </button>
                <button
                  type="button"
                  className={`btn sm${it.queuedForAuto ? " on" : ""}`}
                  disabled={busyItem === it.number}
                  onClick={() => void toggleQueue(it)}
                  title="Run automatically when your Claude usage allows"
                >
                  <i className="fa-solid fa-clock" aria-hidden="true" />{" "}
                  {it.queuedForAuto ? "Queued" : "Queue"}
                </button>
              </>
            )}
          </div>
        )}
      </div>
    );
  };

  const renderGrid = (tasks: WorkItem[]) => (
    <div className="board-grid">
      {COLUMNS.map((col) => {
        const colTasks = tasks.filter((t) => t.status === col.id);
        const bp = dnd.bucketProps(col.id);
        return (
          <div
            key={col.id}
            className="board-col"
            data-over={bp["data-over"]}
            onDragOver={bp.onDragOver}
            onDragLeave={bp.onDragLeave}
            onDrop={bp.onDrop}
          >
            <div className="board-col-head">
              <h3>
                <i className={col.icon} aria-hidden="true" /> {col.label}
              </h3>
              <span className="badge muted">{colTasks.length}</span>
            </div>
            {colTasks.length === 0 ? (
              <p className="empty small">Drop tasks here</p>
            ) : (
              colTasks.map(renderCard)
            )}
          </div>
        );
      })}
    </div>
  );

  return (
    <div className="stack">
      <div className="row between wrap">
        <h2>{activeTeam.name} Board</h2>
        <div className="toolbar end">
          <button
            className="btn sm"
            onClick={() => setCreateTarget({ type: "feature", parentNumber: 0 })}
          >
            <i className="fa-solid fa-plus" aria-hidden="true" /> New Feature
          </button>
          <button
            className="btn sm"
            onClick={() => setCreateTarget({ type: "story", parentNumber: featureFilter ?? 0 })}
          >
            <i className="fa-solid fa-plus" aria-hidden="true" /> New Story
          </button>
          <button
            className="btn primary sm"
            onClick={() => setCreateTarget({ type: "task", parentNumber: featureFilter ?? 0 })}
          >
            <i className="fa-solid fa-plus" aria-hidden="true" /> New Task
          </button>
        </div>
      </div>
      <p className="muted">
        Drag tasks across Start, In Progress, and Done, start Claude immediately, or queue tasks to run when usage allows.
      </p>

      {(!me.hasClaudeToken || !me.hasGHToken) && (
        <div className="alert warn">
          Add your personal Claude OAuth token and GitHub token in{" "}
          <Link to="/settings/tokens">Credentials</Link> before starting or queueing tasks.
        </div>
      )}
      {error && <div className="alert err">{error}</div>}

      <div className="toolbar">
        <select
          aria-label="Filter by sprint"
          value={sprintFilter}
          onChange={(e) => setSprintFilter(e.target.value)}
        >
          <option value="all">All sprints</option>
          <option value="none">Backlog (no sprint)</option>
          {sprints.map((sp) => (
            <option key={sp.id} value={sp.id}>
              {sp.name} ({sp.status})
            </option>
          ))}
        </select>
        <input
          className="search"
          type="search"
          placeholder="Search tasks..."
          value={search}
          onChange={(e) => setSearch(e.target.value)}
        />
        <div className="segmented sm">
          <button className={viewMode === "flat" ? "on" : ""} onClick={() => setViewMode("flat")}>
            Flat
          </button>
          <button className={viewMode === "features" ? "on" : ""} onClick={() => setViewMode("features")}>
            Feature lanes
          </button>
          <button className={viewMode === "stories" ? "on" : ""} onClick={() => setViewMode("stories")}>
            Story lanes
          </button>
        </div>
      </div>

      {features.length > 0 && (
        <div className="chips">
          <button
            className={`chip${featureFilter === null ? " on" : ""}`}
            onClick={() => setFeatureFilter(null)}
          >
            All features
          </button>
          {features.map((f) => (
            <button
              key={f.number}
              className={`chip${featureFilter === f.number ? " on" : ""}`}
              onClick={() => setFeatureFilter(featureFilter === f.number ? null : f.number)}
            >
              #{f.number} {f.title}
            </button>
          ))}
        </div>
      )}

      {viewMode === "features" ? (
        featureLanes.length === 0 ? (
          <Empty>No features yet. Click New Feature to create one.</Empty>
        ) : (
          featureLanes.map(({ feature, tasks }) => (
            <div key={feature?.number ?? 0} className="swimlane">
              <div className="swimlane-head">
                <span className="badge accent">{feature ? "Feature" : "Unassigned"}</span>
                <h3>{feature ? `#${feature.number} ${feature.title}` : "Tasks without a Feature"}</h3>
                {feature?.keepOpen && <span className="badge warn">keep-open</span>}
                {(feature?.repos ?? []).map((r) => (
                  <span key={r} className="badge accent">
                    {r}
                  </span>
                ))}
                <span className="badge muted">{tasks.length}</span>
                <div className="spacer" />
                {feature && (
                  <div className="row tight">
                    <button
                      className="btn sm"
                      onClick={() => setCreateTarget({ type: "story", parentNumber: feature.number })}
                    >
                      <i className="fa-solid fa-plus" aria-hidden="true" /> Story
                    </button>
                    <button
                      className="btn primary sm"
                      onClick={() => setCreateTarget({ type: "task", parentNumber: feature.number })}
                    >
                      <i className="fa-solid fa-plus" aria-hidden="true" /> Task
                    </button>
                  </div>
                )}
              </div>
              {renderGrid(tasks)}
            </div>
          ))
        )
      ) : viewMode === "stories" ? (
        storiesInBoard.length === 0 ? (
          <Empty>No tasks match the current filters.</Empty>
        ) : (
          storiesInBoard.map(([storyNum, tasks]) => {
            const story = storyNum ? byNum.get(storyNum) : undefined;
            return (
              <div key={storyNum} className="swimlane">
                <div className="swimlane-head">
                  <span className="badge info">{story ? "Story" : "Direct"}</span>
                  <h3>{story ? `#${story.number} ${story.title}` : "Unparented tasks"}</h3>
                  <span className="badge muted">{tasks.length}</span>
                  <div className="spacer" />
                  {story && (
                    <button
                      className="btn primary sm"
                      onClick={() => setCreateTarget({ type: "task", parentNumber: story.number })}
                    >
                      <i className="fa-solid fa-plus" aria-hidden="true" /> Task
                    </button>
                  )}
                </div>
                {renderGrid(tasks)}
              </div>
            );
          })
        )
      ) : (
        renderGrid(visibleTasks)
      )}

      {createTarget && (
        <NewWorkItemModal
          teamId={teamId}
          initialType={createTarget.type}
          initialParentNumber={createTarget.parentNumber}
          items={items}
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
        <TaskDetailModal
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
          onStart={() => void startWithClaude(selected)}
          onQueue={() => void toggleQueue(selected)}
          onStop={(id) => void stopRun(id)}
        />
      )}
      {confirmDialog}
    </div>
  );
}

function NewWorkItemModal({
  teamId,
  initialType,
  initialParentNumber,
  items,
  sprints,
  repos,
  onClose,
  onCreated,
}: {
  teamId: string;
  initialType: ItemType;
  initialParentNumber: number;
  items: WorkItem[];
  sprints: Sprint[];
  repos: string[];
  onClose: () => void;
  onCreated: () => void;
}) {
  const [itemType, setItemType] = useState<ItemType>(initialType);
  const [title, setTitle] = useState("");
  const [description, setDescription] = useState("");
  const [acceptanceCriteria, setAcceptanceCriteria] = useState("");
  const [priority, setPriority] = useState<ItemPriority>("medium");
  const [parentNumber, setParentNumber] = useState<string>(initialParentNumber ? String(initialParentNumber) : "");
  const [sprintId, setSprintId] = useState<string>("");
  const [keepOpen, setKeepOpen] = useState(initialType === "feature");
  const [selectedRepos, setSelectedRepos] = useState<string[]>([]);
  const [err, setErr] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);

  const label = itemType.charAt(0).toUpperCase() + itemType.slice(1);
  const parents = items.filter((i) =>
    itemType === "story" ? i.type === "feature" : i.type === "story" || i.type === "feature"
  );

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setSaving(true);
    setErr(null);
    try {
      await api.createItem(teamId, {
        type: itemType,
        title,
        description,
        acceptanceCriteria: itemType === "task" ? acceptanceCriteria : "",
        priority,
        parentNumber: itemType === "feature" ? 0 : parentNumber ? Number(parentNumber) : 0,
        sprintId: itemType === "feature" ? "" : sprintId,
        keepOpen: itemType === "feature" ? keepOpen : false,
        repos: selectedRepos,
      });
      onCreated();
    } catch (ex) {
      setErr(ex instanceof Error ? ex.message : "Create failed");
    } finally {
      setSaving(false);
    }
  }

  return (
    <Modal className="lg dialog-lg">
      <div className="row between wrap">
        <h2>New {label}</h2>
        <div className="row tight">
          <div className="segmented sm">
            <button
              type="button"
              className={itemType === "feature" ? "on" : ""}
              onClick={() => {
                setItemType("feature");
                setKeepOpen(true);
              }}
            >
              Feature
            </button>
            <button
              type="button"
              className={itemType === "story" ? "on" : ""}
              onClick={() => setItemType("story")}
            >
              Story
            </button>
            <button
              type="button"
              className={itemType === "task" ? "on" : ""}
              onClick={() => setItemType("task")}
            >
              Task
            </button>
          </div>
          <button type="button" className="btn ghost sm icon" onClick={onClose} aria-label="Close">
            <i className="fa-solid fa-xmark" aria-hidden="true" />
          </button>
        </div>
      </div>
      <form className="modal-form" onSubmit={(e) => void submit(e)}>
        <label>
          Title
          <input value={title} onChange={(e) => setTitle(e.target.value)} required autoFocus />
        </label>
        <label>
          Description
          <textarea rows={4} value={description} onChange={(e) => setDescription(e.target.value)} />
        </label>
        {itemType === "task" && (
          <label>
            Acceptance Criteria
            <textarea rows={3} value={acceptanceCriteria} onChange={(e) => setAcceptanceCriteria(e.target.value)} />
          </label>
        )}
        {itemType === "feature" ? (
          <label className="checkbox">
            <input type="checkbox" checked={keepOpen} onChange={(e) => setKeepOpen(e.target.checked)} />
            Keep open (never auto-close when child stories finish)
          </label>
        ) : (
          <div className="grid3">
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
              Parent ({itemType === "story" ? "Feature" : "Story / Feature"})
              <select value={parentNumber} onChange={(e) => setParentNumber(e.target.value)}>
                <option value="">None</option>
                {parents.map((p) => (
                  <option key={p.number} value={p.number}>
                    #{p.number} [{p.type}] {p.title}
                  </option>
                ))}
              </select>
            </label>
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
          </div>
        )}
        {repos.length > 0 && (
          <div className="stack tight">
            <span className="muted small">
              Repositories {itemType === "feature" ? "" : "(leave empty to inherit from parent)"}
            </span>
            <div className="chips">
              {repos.map((r) => {
                const on = selectedRepos.includes(r);
                return (
                  <button
                    type="button"
                    key={r}
                    className={`chip${on ? " on" : ""}`}
                    onClick={() =>
                      setSelectedRepos((prev) => (on ? prev.filter((x) => x !== r) : [...prev, r]))
                    }
                  >
                    {r}
                  </button>
                );
              })}
            </div>
          </div>
        )}
        {err && <div className="error">{err}</div>}
        <div className="row end">
          <button type="button" className="btn ghost" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="btn primary" disabled={saving}>
            {saving ? "Creating..." : `Create ${label}`}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function TaskDetailModal({
  teamId,
  item,
  allItems,
  sprints,
  repos,
  run,
  onClose,
  onChanged,
  onStart,
  onQueue,
  onStop,
}: {
  teamId: string;
  item: WorkItem;
  allItems: WorkItem[];
  sprints: Sprint[];
  repos: string[];
  run?: Run;
  onClose: () => void;
  onChanged: () => void;
  onStart: () => void;
  onQueue: () => void;
  onStop: (runId: string) => void;
}) {
  const [title, setTitle] = useState(item.title);
  const [description, setDescription] = useState(item.description ?? "");
  const [ac, setAc] = useState(item.acceptanceCriteria ?? "");
  const [status, setStatus] = useState<ItemStatus>(item.status);
  const [priority, setPriority] = useState<ItemPriority>(item.priority);
  const [sprintId, setSprintId] = useState(item.sprintId ?? "");
  const [parentNumber, setParentNumber] = useState(item.parentNumber ? String(item.parentNumber) : "");
  const [selRepos, setSelRepos] = useState<string[]>(item.repos ?? []);
  const [noteText, setNoteText] = useState("");
  const [activity, setActivity] = useState<ActivityEvent[]>([]);
  const [confirm, confirmDialog] = useConfirm();
  const [saving, setSaving] = useState(false);

  const parents = allItems.filter((i) => (i.type === "story" || i.type === "feature") && i.number !== item.number);
  const isRunning = run && (run.status === "running" || run.status === "starting");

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

  async function save(e: React.FormEvent) {
    e.preventDefault();
    setSaving(true);
    try {
      await api.updateItem(teamId, item.number, {
        title,
        description,
        acceptanceCriteria: ac,
        status,
        priority,
        sprintId,
        parentNumber: parentNumber ? Number(parentNumber) : 0,
        repos: selRepos,
      });
      onChanged();
      onClose();
    } finally {
      setSaving(false);
    }
  }

  async function submitNote() {
    if (!noteText.trim()) return;
    await api.addNote(teamId, item.number, noteText);
    setNoteText("");
    onChanged();
  }

  async function del() {
    if (!(await confirm(`Delete task #${item.number}?`, { danger: true, ok: "Delete" }))) return;
    await api.deleteItem(teamId, item.number);
    onChanged();
    onClose();
  }

  return (
    <Modal className="lg dialog-lg">
      <div className="row between wrap">
        <h2>
          #{item.number} {item.title}
        </h2>
        <div className="row tight">
          {isRunning ? (
            <button className="btn danger sm" onClick={() => onStop(run.runId)}>
              <i className="fa-solid fa-stop" aria-hidden="true" /> Stop Claude
            </button>
          ) : (
            <>
              <button className="btn primary sm" onClick={onStart}>
                <i className="fa-solid fa-play" aria-hidden="true" /> Start with Claude
              </button>
              <button className={`btn sm${item.queuedForAuto ? " on" : ""}`} onClick={onQueue}>
                <i className="fa-solid fa-clock" aria-hidden="true" />{" "}
                {item.queuedForAuto ? "Queued" : "Queue"}
              </button>
            </>
          )}
          <button className="btn ghost sm icon" onClick={onClose} aria-label="Close">
            <i className="fa-solid fa-xmark" aria-hidden="true" />
          </button>
        </div>
      </div>

      <form className="modal-form" onSubmit={(e) => void save(e)}>
        <label>
          Title
          <input value={title} onChange={(e) => setTitle(e.target.value)} required />
        </label>
        <div className="grid2">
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
        </div>
        <div className="grid2">
          <label>
            Parent
            <select value={parentNumber} onChange={(e) => setParentNumber(e.target.value)}>
              <option value="">None</option>
              {parents.map((p) => (
                <option key={p.number} value={p.number}>
                  #{p.number} [{p.type}] {p.title}
                </option>
              ))}
            </select>
          </label>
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
        </div>
        <label>
          Description
          <textarea rows={4} value={description} onChange={(e) => setDescription(e.target.value)} />
        </label>
        <label>
          Acceptance Criteria
          <textarea rows={3} value={ac} onChange={(e) => setAc(e.target.value)} />
        </label>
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
        <div className="row between">
          <button type="button" className="btn ghost danger sm" onClick={() => void del()}>
            Delete
          </button>
          <div className="row tight">
            <button type="button" className="btn ghost" onClick={onClose}>
              Cancel
            </button>
            <button type="submit" className="btn primary" disabled={saving}>
              Save
            </button>
          </div>
        </div>
      </form>

      {item.prLinks && item.prLinks.length > 0 && (
        <div className="stack tight">
          <h3>Pull Requests</h3>
          <div className="row wrap tight">
            {item.prLinks.map((u) => (
              <a key={u} className="badge ok" href={u} target="_blank" rel="noreferrer">
                <i className="fa-solid fa-code-pull-request" aria-hidden="true" /> {u}
              </a>
            ))}
          </div>
        </div>
      )}

      {activity.length > 0 && (
        <div className="stack tight">
          <h3>Live Claude Activity</h3>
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

      <div className="stack tight">
        <h3>Notes</h3>
        <div className="row">
          <input
            className="grow"
            placeholder="Add a short status note or blocker..."
            value={noteText}
            onChange={(e) => setNoteText(e.target.value)}
          />
          <button type="button" className="btn sm" onClick={() => void submitNote()}>
            Add note
          </button>
        </div>
        {item.notes && item.notes.length > 0 ? (
          <div className="note-list">
            {item.notes.map((n) => (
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
          <p className="muted small">No notes yet.</p>
        )}
      </div>
      {confirmDialog}
    </Modal>
  );
}
