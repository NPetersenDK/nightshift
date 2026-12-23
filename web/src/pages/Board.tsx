import { useCallback, useEffect, useMemo, useState } from "react";
import { Link } from "react-router";
import { api } from "../api";
import { useApp } from "../auth";
import { WorkItemModal } from "../components/WorkItemModal";
import { useConfirm } from "../design/Confirm";
import { Empty } from "../design/Empty";
import { Modal } from "../design/Modal";
import { useDragBetween } from "../dnd";
import type { AgentProvider, ItemPriority, ItemStatus, ItemType, Run, Sprint, TeamMember, WorkItem } from "../types";

type BoardView = "taskboard" | "flat";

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

function statusBadge(s: ItemStatus): string {
  switch (s) {
    case "done":
      return "badge ok";
    case "in_progress":
      return "badge info";
    default:
      return "badge muted";
  }
}

function bucketKey(storyNum: number, status: ItemStatus): string {
  return `${storyNum}:${status}`;
}

function parseBucketKey(key: string): { storyNum: number; status: ItemStatus } {
  const idx = key.indexOf(":");
  return {
    storyNum: Number(key.slice(0, idx)),
    status: key.slice(idx + 1) as ItemStatus,
  };
}

export function Board() {
  const { activeTeam, me, refreshActiveRuns } = useApp();
  const [items, setItems] = useState<WorkItem[]>([]);
  const [sprints, setSprints] = useState<Sprint[]>([]);
  const [members, setMembers] = useState<TeamMember[]>([]);
  const [runs, setRuns] = useState<Run[]>([]);
  const [sprintFilter, setSprintFilter] = useState<string>("all");
  const [featureFilter, setFeatureFilter] = useState<number | null>(null);
  const [labelFilter, setLabelFilter] = useState<string>("all");
  const [search, setSearch] = useState("");
  const [showDone, setShowDone] = useState(true);
  const [viewMode, setViewMode] = useState<BoardView>("taskboard");
  const [collapsed, setCollapsed] = useState<Set<number>>(() => new Set());
  const [error, setError] = useState<string | null>(null);
  const [busyItem, setBusyItem] = useState<number | null>(null);
  const [selected, setSelected] = useState<WorkItem | null>(null);
  const [createTarget, setCreateTarget] = useState<{
    type: ItemType;
    parentNumber: number;
    sprintId?: string;
  } | null>(null);
  const [confirm, confirmDialog] = useConfirm();

  const teamId = activeTeam?.id ?? "";
  const aiEnabled = !activeTeam?.aiDisabled;

  const availableAgents = useMemo<AgentProvider[]>(() => {
    const out: AgentProvider[] = [];
    if (!me.hasGHToken) return out;
    if (me.hasClaudeToken) out.push("claude");
    if (me.hasCopilotToken || me.hasGHToken) out.push("copilot");
    if (me.hasAntigravityToken) out.push("antigravity");
    return out;
  }, [me.hasGHToken, me.hasClaudeToken, me.hasCopilotToken, me.hasAntigravityToken]);

  const load = useCallback(async () => {
    if (!teamId) return;
    try {
      const [its, sps, rns, mems] = await Promise.all([
        api.listItems(teamId),
        api.listSprints(teamId),
        api.listRuns(teamId),
        api.listMembers(teamId).catch(() => [] as TeamMember[]),
      ]);
      setItems(its);
      setSprints(sps);
      setRuns(rns);
      setMembers(mems);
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
    es.onmessage = (e) => {
      try {
        const ev = JSON.parse(e.data) as { type?: string };
        if (ev.type === "whiteboard_updated") return;
      } catch {
        // ignore parse errors
      }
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

  const featureOfItem = useCallback(
    (it: WorkItem): number => {
      if (it.type === "feature") return it.number;
      const p = it.parentNumber ? byNum.get(it.parentNumber) : undefined;
      if (!p) return 0;
      if (p.type === "feature") return p.number;
      const gp = p.parentNumber ? byNum.get(p.parentNumber) : undefined;
      if (gp?.type === "feature") return gp.number;
      return 0;
    },
    [byNum]
  );

  const storyOfTask = useCallback(
    (it: WorkItem): number => {
      const p = it.parentNumber ? byNum.get(it.parentNumber) : undefined;
      if (p?.type === "story") return p.number;
      return 0;
    },
    [byNum]
  );

  const allLabels = useMemo(() => {
    const s = new Set<string>();
    for (const it of items) {
      for (const l of it.labels ?? []) s.add(l);
    }
    return Array.from(s).sort();
  }, [items]);

  const visibleTasks = useMemo(() => {
    const q = search.trim().toLowerCase();
    return items.filter((it) => {
      if (it.type !== "task" && it.type !== "bug") return false;
      if (!showDone && it.status === "done") return false;
      if (sprintFilter !== "all") {
        if (sprintFilter === "none" && it.sprintId) return false;
        if (sprintFilter !== "none" && it.sprintId !== sprintFilter) return false;
      }
      if (featureFilter !== null && featureOfItem(it) !== featureFilter) return false;
      if (labelFilter !== "all" && !(it.labels ?? []).includes(labelFilter)) return false;
      if (q) {
        const hay = `#${it.number} ${it.title} ${it.description ?? ""} ${(it.labels ?? []).join(" ")}`.toLowerCase();
        if (!hay.includes(q)) return false;
      }
      return true;
    });
  }, [items, sprintFilter, featureFilter, labelFilter, search, featureOfItem, showDone]);

  const visibleStories = useMemo(() => {
    const q = search.trim().toLowerCase();
    return items.filter((it) => {
      if (it.type !== "story") return false;
      if (sprintFilter !== "all") {
        if (sprintFilter === "none" && it.sprintId) return false;
        if (sprintFilter !== "none" && it.sprintId !== sprintFilter) return false;
      }
      if (featureFilter !== null && featureOfItem(it) !== featureFilter) return false;
      if (q) {
        const storyMatch = `#${it.number} ${it.title} ${it.description ?? ""}`.toLowerCase().includes(q);
        const childMatch = visibleTasks.some((t) => storyOfTask(t) === it.number);
        if (!storyMatch && !childMatch) return false;
      }
      return true;
    });
  }, [items, sprintFilter, featureFilter, search, featureOfItem, visibleTasks, storyOfTask]);

  const taskboardRows = useMemo(() => {
    const rows: { key: number; story: WorkItem | null; tasks: WorkItem[] }[] = visibleStories.map((st) => ({
      key: st.number,
      story: st,
      tasks: visibleTasks.filter((t) => storyOfTask(t) === st.number),
    }));
    const unparented = visibleTasks.filter((t) => storyOfTask(t) === 0);
    if (unparented.length > 0) {
      rows.push({ key: 0, story: null, tasks: unparented });
    }
    return rows;
  }, [visibleStories, visibleTasks, storyOfTask]);

  const moveTask = useCallback(
    async (from: { bucket: string; item: number }, to: string) => {
      if (!teamId) return;
      const src = parseBucketKey(from.bucket);
      const dst = parseBucketKey(to);
      const patch: Partial<WorkItem> = { status: dst.status };
      if (viewMode === "taskboard" && dst.storyNum !== src.storyNum) {
        patch.parentNumber = dst.storyNum;
      }
      setItems((prev) =>
        prev.map((it) =>
          it.number === from.item
            ? {
                ...it,
                status: dst.status,
                parentNumber: patch.parentNumber !== undefined ? patch.parentNumber : it.parentNumber,
                queuedForAuto: dst.status === "done" ? false : it.queuedForAuto,
              }
            : it
        )
      );
      try {
        await api.updateItem(teamId, from.item, patch);
        await load();
      } catch (e) {
        setError(e instanceof Error ? e.message : "Move failed");
        await load();
      }
    },
    [teamId, viewMode, load]
  );

  const dnd = useDragBetween<string, number>(moveTask);

  const toggleRow = (key: number) => {
    setCollapsed((prev) => {
      const next = new Set(prev);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });
  };

  const allCollapsed = taskboardRows.length > 0 && taskboardRows.every((r) => collapsed.has(r.key));
  const toggleAllRows = () => {
    if (allCollapsed) {
      setCollapsed(new Set());
    } else {
      setCollapsed(new Set(taskboardRows.map((r) => r.key)));
    }
  };

  async function startAgentRun(it: WorkItem, agent?: AgentProvider, model?: string, rethrow = false) {
    if (!teamId) return;
    if (!aiEnabled) {
      const msg = "AI agents are disabled for this team.";
      if (rethrow) throw new Error(msg);
      setError(msg);
      return;
    }
    const chosen = agent || (availableAgents.includes(me.defaultAgent) ? me.defaultAgent : availableAgents[0]);
    if (!chosen) {
      const msg = "Configure your GitHub token and at least one agent token in Credentials first.";
      if (rethrow) throw new Error(msg);
      setError(msg);
      return;
    }
    setBusyItem(it.number);
    try {
      await api.startItem(teamId, it.number, { agent: chosen, model: model?.trim() || undefined });
      await load();
      await refreshActiveRuns();
    } catch (e) {
      const msg = e instanceof Error ? e.message : "Failed to start agent run";
      if (rethrow) throw new Error(msg);
      setError(msg);
    } finally {
      setBusyItem(null);
    }
  }

  async function toggleQueue(it: WorkItem, rethrow = false) {
    if (!teamId) return;
    if (!aiEnabled) {
      const msg = "AI agents are disabled for this team.";
      if (rethrow) throw new Error(msg);
      setError(msg);
      return;
    }
    if (!it.queuedForAuto && availableAgents.length === 0) {
      const msg = "Configure your GitHub token and at least one agent token in Credentials first.";
      if (rethrow) throw new Error(msg);
      setError(msg);
      return;
    }
    setBusyItem(it.number);
    try {
      await api.queueItem(teamId, it.number, !it.queuedForAuto);
      await load();
    } catch (e) {
      const msg = e instanceof Error ? e.message : "Failed to update queue state";
      if (rethrow) throw new Error(msg);
      setError(msg);
    } finally {
      setBusyItem(null);
    }
  }

  async function stopRun(runId: string, rethrow = false) {
    if (!(await confirm("Stop this running agent container?", { danger: true, ok: "Stop run" }))) return;
    try {
      await api.stopRun(runId);
      await load();
      await refreshActiveRuns();
    } catch (e) {
      const msg = e instanceof Error ? e.message : "Failed to stop run";
      if (rethrow) throw new Error(msg);
      setError(msg);
    }
  }

  const openCard = (e: React.MouseEvent, it: WorkItem) => {
    const target = e.target as HTMLElement;
    if (target.closest("button, a, input, select")) return;
    setSelected(it);
  };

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

  const renderTaskCard = (it: WorkItem, dragBucket: string, showParent: boolean) => {
    const parent = showParent && it.parentNumber ? byNum.get(it.parentNumber) : undefined;
    const repos = resolvedRepos(it);
    const activeRun = it.activeRunId ? runsById.get(it.activeRunId) : undefined;
    const isRunning = activeRun && (activeRun.status === "running" || activeRun.status === "starting");
    const isPaused = activeRun?.status === "paused";
    const drag = dnd.itemProps(dragBucket, it.number);
    const isBug = it.type === "bug";
    const openBlockers = (it.blockedBy ?? []).filter((b) => {
      const target = byNum.get(b);
      return target && target.status !== "done";
    });

    return (
      <div
        key={it.number}
        draggable={drag.draggable}
        className={`board-card${isBug ? " board-card-bug" : ""} ${drag.className}`}
        onDragStart={drag.onDragStart}
        onDragEnd={drag.onDragEnd}
        onClick={(e) => openCard(e, it)}
      >
        <div className="row tight">
          <i
            className={`fa-solid ${isBug ? "fa-bug bug-icon" : "fa-clipboard-check task-icon"}`}
            aria-hidden="true"
          />
          <span className="small mono muted">{it.number}</span>
          <button type="button" className="card-title-btn grow" onClick={() => setSelected(it)}>
            {it.title}
          </button>
        </div>
        <div className="row wrap tight">
          <span className={priorityBadge(it.priority)}>{it.priority}</span>
          {openBlockers.length > 0 && (
            <span className="badge err" title={`Blocked by #${openBlockers.join(", #")}`}>
              <i className="fa-solid fa-ban" aria-hidden="true" /> Blocked #{openBlockers[0]}
              {openBlockers.length > 1 ? ` +${openBlockers.length - 1}` : ""}
            </span>
          )}
          {(it.labels ?? []).map((l) => (
            <span key={l} className="badge info">
              {l}
            </span>
          ))}
          {repos.map((r) => (
            <span key={r} className="badge accent">
              {r}
            </span>
          ))}
          {isRunning && (
            <span className="badge ok live">
              <i className="fa-solid fa-robot" aria-hidden="true" /> Running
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
          {it.prLinks && it.prLinks.length > 0 && (
            <a className="badge ok" href={it.prLinks[0]} target="_blank" rel="noreferrer">
              <i className="fa-solid fa-code-pull-request" aria-hidden="true" /> {it.prLinks.length} PR
            </a>
          )}
        </div>
        {parent && (
          <div className="small muted truncate">
            <i className="fa-solid fa-bookmark" aria-hidden="true" /> #{parent.number} {parent.title}
          </div>
        )}
        {aiEnabled && it.status !== "done" && (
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
                  onClick={() => void startAgentRun(it)}
                >
                  <i className="fa-solid fa-play" aria-hidden="true" /> Start Agent
                </button>
                <button
                  type="button"
                  className={`btn sm${it.queuedForAuto ? " on" : ""}`}
                  disabled={busyItem === it.number}
                  onClick={() => void toggleQueue(it)}
                  title="Run automatically when usage allows"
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

  const renderTaskboard = () => {
    if (taskboardRows.length === 0) {
      return (
        <div className="card">
          <Empty>No User Stories or Tasks yet. Create a Story to start organizing your board.</Empty>
          <div className="empty-actions">
            <button
              className="btn primary sm"
              onClick={() => setCreateTarget({ type: "story", parentNumber: featureFilter ?? 0 })}
            >
              <i className="fa-solid fa-plus" aria-hidden="true" /> New Story
            </button>
          </div>
        </div>
      );
    }

    return (
      <div className="tb-board">
        <div className="tb-head">
          <div className="tb-head-story">
            <button type="button" className="btn ghost sm" onClick={toggleAllRows}>
              <i
                className={`fa-solid ${allCollapsed ? "fa-angles-down" : "fa-angles-up"}`}
                aria-hidden="true"
              />{" "}
              {allCollapsed ? "Expand all" : "Collapse all"}
            </button>
          </div>
          {COLUMNS.map((col) => {
            const count = visibleTasks.filter((t) => t.status === col.id).length;
            return (
              <div key={col.id} className="tb-head-cell">
                <span>
                  <i className={col.icon} aria-hidden="true" /> {col.label}
                </span>
                <span className="badge muted">{count}</span>
              </div>
            );
          })}
        </div>

        {taskboardRows.map(({ key, story, tasks }) => {
          const isCollapsed = collapsed.has(key);
          const parentFeat = story?.parentNumber ? byNum.get(story.parentNumber) : undefined;
          const storyRepos = story ? resolvedRepos(story) : [];
          const counts = {
            start: tasks.filter((t) => t.status === "start").length,
            in_progress: tasks.filter((t) => t.status === "in_progress").length,
            done: tasks.filter((t) => t.status === "done").length,
          };

          if (isCollapsed) {
            return (
              <div key={key} className="tb-collapsed">
                <button
                  type="button"
                  className="btn ghost sm icon"
                  onClick={() => toggleRow(key)}
                  aria-label="Expand story"
                >
                  <i className="fa-solid fa-caret-right" aria-hidden="true" />
                </button>
                {story ? (
                  <>
                    <i className="fa-solid fa-book-open story-icon" aria-hidden="true" />
                    <span className="small mono muted">{story.number}</span>
                    <button
                      type="button"
                      className="card-title-btn"
                      onClick={() => setSelected(story)}
                    >
                      {story.title}
                    </button>
                    <span className={statusBadge(story.status)}>{story.status.replace("_", " ")}</span>
                    {parentFeat && (
                      <span className="badge muted">
                        #{parentFeat.number} {parentFeat.title}
                      </span>
                    )}
                    {storyRepos.map((r) => (
                      <span key={r} className="badge accent">
                        {r}
                      </span>
                    ))}
                  </>
                ) : (
                  <strong>Tasks without a Story</strong>
                )}
                <div className="spacer" />
                <div className="row tight">
                  <span className="badge muted">{counts.start} Start</span>
                  <span className="badge info">{counts.in_progress} In Progress</span>
                  <span className="badge ok">{counts.done} Done</span>
                  {story && (
                    <button
                      type="button"
                      className="btn sm"
                      onClick={() =>
                        setCreateTarget({
                          type: "task",
                          parentNumber: story.number,
                          sprintId: story.sprintId,
                        })
                      }
                    >
                      <i className="fa-solid fa-plus" aria-hidden="true" /> Task
                    </button>
                  )}
                </div>
              </div>
            );
          }

          return (
            <div key={key} className="tb-row">
              <div className="tb-story-cell">
                <button
                  type="button"
                  className="btn ghost sm icon"
                  onClick={() => toggleRow(key)}
                  aria-label="Collapse story"
                >
                  <i className="fa-solid fa-caret-down" aria-hidden="true" />
                </button>
                <div
                  className="story-card"
                  onClick={(e) => {
                    if (story) openCard(e, story);
                  }}
                >
                  {story ? (
                    <>
                      <div className="row tight">
                        <i className="fa-solid fa-book-open story-icon" aria-hidden="true" />
                        <span className="small mono muted">{story.number}</span>
                        <button
                          type="button"
                          className="card-title-btn grow"
                          onClick={() => setSelected(story)}
                        >
                          {story.title}
                        </button>
                      </div>
                      <div className="row wrap tight">
                        <span className={statusBadge(story.status)}>
                          {story.status.replace("_", " ")}
                        </span>
                        {storyRepos.map((r) => (
                          <span key={r} className="badge accent">
                            {r}
                          </span>
                        ))}
                      </div>
                      {parentFeat && (
                        <div className="small muted truncate">
                          <i className="fa-solid fa-trophy feature-icon" aria-hidden="true" /> #{parentFeat.number}{" "}
                          {parentFeat.title}
                        </div>
                      )}
                      <div>
                        <button
                          type="button"
                          className="btn sm"
                          onClick={() =>
                            setCreateTarget({
                              type: "task",
                              parentNumber: story.number,
                              sprintId: story.sprintId,
                            })
                          }
                        >
                          <i className="fa-solid fa-plus" aria-hidden="true" /> Task
                        </button>
                      </div>
                    </>
                  ) : (
                    <>
                      <div className="row tight">
                        <strong>Unparented tasks</strong>
                        <span className="badge muted">{tasks.length}</span>
                      </div>
                      <p className="small muted">
                        Tasks not yet assigned to a User Story. Drag them into a Story row to group them.
                      </p>
                    </>
                  )}
                </div>
              </div>

              {COLUMNS.map((col) => {
                const bk = bucketKey(key, col.id);
                const bp = dnd.bucketProps(bk);
                const colTasks = tasks.filter((t) => t.status === col.id);
                return (
                  <div
                    key={col.id}
                    className="tb-col-cell"
                    data-over={bp["data-over"]}
                    onDragOver={bp.onDragOver}
                    onDragLeave={bp.onDragLeave}
                    onDrop={bp.onDrop}
                  >
                    {colTasks.map((t) => renderTaskCard(t, bk, false))}
                  </div>
                );
              })}
            </div>
          );
        })}
      </div>
    );
  };

  const renderFlat = () => (
    <div className="board-grid">
      {COLUMNS.map((col) => {
        const bk = bucketKey(0, col.id);
        const bp = dnd.bucketProps(bk);
        const colTasks = visibleTasks.filter((t) => t.status === col.id);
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
              colTasks.map((t) => renderTaskCard(t, bk, true))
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
            className="btn sm"
            onClick={() => setCreateTarget({ type: "bug", parentNumber: featureFilter ?? 0 })}
          >
            <i className="fa-solid fa-bug bug-icon" aria-hidden="true" /> New Bug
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
        User Stories sit on the left with their Tasks grouped across Start, In Progress, and Done. Click any card for details, or drag Tasks across columns and Stories.
      </p>

      {aiEnabled && availableAgents.length === 0 && (
        <div className="alert warn">
          Add your GitHub token and agent credentials in{" "}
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
        {allLabels.length > 0 && (
          <select
            aria-label="Filter by tag"
            value={labelFilter}
            onChange={(e) => setLabelFilter(e.target.value)}
          >
            <option value="all">All tags</option>
            {allLabels.map((l) => (
              <option key={l} value={l}>
                {l}
              </option>
            ))}
          </select>
        )}
        <input
          className="search"
          type="search"
          placeholder="Search stories or tasks..."
          value={search}
          onChange={(e) => setSearch(e.target.value)}
        />
        <div className="segmented sm">
          <button
            className={viewMode === "taskboard" ? "on" : ""}
            onClick={() => setViewMode("taskboard")}
          >
            Taskboard
          </button>
          <button
            className={viewMode === "flat" ? "on" : ""}
            onClick={() => setViewMode("flat")}
          >
            Flat
          </button>
        </div>
        <label className="switch">
          <input
            type="checkbox"
            checked={showDone}
            onChange={(e) => setShowDone(e.target.checked)}
          />
          <span>Show done tasks</span>
        </label>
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

      {viewMode === "taskboard" ? renderTaskboard() : renderFlat()}

      {createTarget && (
        <NewWorkItemModal
          teamId={teamId}
          initialType={createTarget.type}
          initialParentNumber={createTarget.parentNumber}
          initialSprintId={createTarget.sprintId ?? ""}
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
        <WorkItemModal
          teamId={teamId}
          item={selected}
          allItems={items}
          sprints={sprints}
          members={members}
          repos={activeTeam.repos.map((r) => r.alias)}
          run={selected.activeRunId ? runsById.get(selected.activeRunId) : runs.find((r) => r.itemNumber === selected.number)}
          aiEnabled={aiEnabled}
          availableAgents={availableAgents}
          defaultAgent={me.defaultAgent}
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
          onStart={(it, agent, model) => startAgentRun(it, agent, model, true)}
          onQueue={(it) => toggleQueue(it, true)}
          onStop={(runId) => stopRun(runId, true)}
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
  initialSprintId,
  items,
  sprints,
  repos,
  onClose,
  onCreated,
}: {
  teamId: string;
  initialType: ItemType;
  initialParentNumber: number;
  initialSprintId: string;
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
  const [sprintId, setSprintId] = useState<string>(initialSprintId);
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
        acceptanceCriteria: itemType === "task" || itemType === "bug" ? acceptanceCriteria : "",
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
    <Modal className="dialog-lg">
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
            <button
              type="button"
              className={itemType === "bug" ? "on" : ""}
              onClick={() => setItemType("bug")}
            >
              Bug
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
          <textarea rows={5} value={description} onChange={(e) => setDescription(e.target.value)} />
        </label>
        {(itemType === "task" || itemType === "bug") && (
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
