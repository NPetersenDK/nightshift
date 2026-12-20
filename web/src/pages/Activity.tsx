import { useCallback, useEffect, useMemo, useState } from "react";
import { api } from "../api";
import { useApp } from "../auth";
import { useConfirm } from "../design/Confirm";
import { Empty } from "../design/Empty";
import { Modal } from "../design/Modal";
import { SortTh, sortRows, useSort } from "../design/SortTh";
import { Stat } from "../design/Stat";
import type { ActivityEvent, Run, UsageSnapshot } from "../types";

function runBadge(status: string): string {
  switch (status) {
    case "running":
    case "starting":
      return "badge ok live";
    case "paused":
      return "badge warn";
    case "completed":
      return "badge ok";
    case "failed":
      return "badge err";
    case "needs_attention":
      return "badge warn";
    default:
      return "badge muted";
  }
}

export function Activity() {
  const { me, refreshActiveRuns } = useApp();
  const [runs, setRuns] = useState<Run[]>([]);
  const [usage, setUsage] = useState<UsageSnapshot | undefined>(undefined);
  const [loadingUsage, setLoadingUsage] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [watchRun, setWatchRun] = useState<Run | null>(null);
  const [confirm, confirmDialog] = useConfirm();
  const sorter = useSort<"team" | "item" | "user" | "status" | "startedAt">("startedAt", "desc");

  const load = useCallback(async () => {
    try {
      const [rns, u] = await Promise.all([api.listRuns(), api.getUsage()]);
      setRuns(rns);
      setUsage(u.usage);
      setError(null);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to load activity");
    }
  }, []);

  useEffect(() => {
    void load();
    const t = window.setInterval(() => void load(), 10000);
    return () => window.clearInterval(t);
  }, [load]);

  async function refreshUsage() {
    setLoadingUsage(true);
    setError(null);
    try {
      const snap = await api.refreshUsage();
      setUsage(snap);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Usage probe failed");
    } finally {
      setLoadingUsage(false);
    }
  }

  async function stop(run: Run) {
    if (!(await confirm(`Stop agent run on #${run.itemNumber}?`, { danger: true, ok: "Stop run" }))) return;
    await api.stopRun(run.runId);
    await load();
    await refreshActiveRuns();
  }

  async function retry(run: Run) {
    setError(null);
    try {
      await api.startItem(run.teamId, run.itemNumber, {
        agent: run.agent,
        model: run.model,
      });
      await load();
      await refreshActiveRuns();
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to retry run");
    }
  }

  const stats = useMemo(() => {
    return {
      active: runs.filter((r) => r.status === "running" || r.status === "starting").length,
      paused: runs.filter((r) => r.status === "paused").length,
      completed: runs.filter((r) => r.status === "completed").length,
      failed: runs.filter((r) => r.status === "failed").length,
    };
  }, [runs]);

  const sorted = useMemo(
    () =>
      sortRows(runs, sorter.sort, {
        startedAt: (r) => r.startedAt,
        item: (r) => r.itemNumber,
        team: (r) => r.teamId,
        user: (r) => r.userName,
        status: (r) => r.status,
      }),
    [runs, sorter.sort]
  );

  return (
    <div className="stack">
      <div className="row between wrap">
        <h2>Activity</h2>
        <button
          className="btn sm"
          disabled={loadingUsage || !me.hasClaudeToken}
          onClick={() => void refreshUsage()}
        >
          <i className="fa-solid fa-rotate" aria-hidden="true" />{" "}
          {loadingUsage ? "Probing usage..." : "Refresh Claude usage"}
        </button>
      </div>
      <p className="muted">
        Live view of running and recent agent containers. Activity streams stay in memory only and are not stored in the database.
      </p>

      {error && <div className="alert err">{error}</div>}

      <div className="row wrap statrow">
        <Stat label="Active" value={stats.active} tone={stats.active > 0 ? "ok" : undefined} />
        <Stat label="Paused" value={stats.paused} />
        <Stat label="Completed" value={stats.completed} />
        <Stat label="Failed" value={stats.failed} tone={stats.failed > 0 ? "err" : undefined} />
      </div>

      {usage && usage.windows.length > 0 && (
        <div className="card">
          <div className="row between wrap">
            <h3>Your Claude Usage</h3>
            <span className="muted small">
              Source: {usage.source} ({new Date(usage.checkedAt).toLocaleString()})
            </span>
          </div>
          <div className="row wrap">
            {usage.windows.map((w) => {
              const pct = Math.min(100, Math.max(0, Math.round(w.used * 100)));
              return (
                <div key={w.name} className="meter-wrap stack tight">
                  <div className="row between small">
                    <strong>{w.name}</strong>
                    <span>
                      {pct}% (resets {w.reset})
                    </span>
                  </div>
                  <div className="meter" style={{ ["--lvl" as string]: pct }}>
                    <div className="meter-cover" />
                  </div>
                </div>
              );
            })}
          </div>
        </div>
      )}

      <div className="card">
        <h3>Agent Runs</h3>
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <SortTh s={sorter} k="team">
                  Team
                </SortTh>
                <SortTh s={sorter} k="item">
                  Task
                </SortTh>
                <SortTh s={sorter} k="user">
                  Owner
                </SortTh>
                <th>Agent</th>
                <th>Trigger</th>
                <SortTh s={sorter} k="status">
                  Status
                </SortTh>
                <SortTh s={sorter} k="startedAt">
                  Started
                </SortTh>
                <th>Actions</th>
              </tr>
            </thead>
            <tbody>
              {sorted.length === 0 ? (
                <Empty cols={8}>No agent runs yet.</Empty>
              ) : (
                sorted.map((r) => (
                  <tr key={r.runId}>
                    <td>
                      <span className="badge accent">{r.teamId}</span>
                    </td>
                    <td>
                      <span className="mono small">#{r.itemNumber}</span> {r.itemTitle}
                    </td>
                    <td>{r.userName}</td>
                    <td>
                      <span className="badge info" title={r.model || undefined}>
                        {r.agent || "claude"}
                      </span>
                    </td>
                    <td>
                      <span className="badge muted">{r.trigger}</span>
                    </td>
                    <td>
                      <span className={runBadge(r.status)}>{r.status.replace("_", " ")}</span>
                    </td>
                    <td className="small muted">{new Date(r.startedAt).toLocaleString()}</td>
                    <td className="row">
                      <button className="btn ghost sm" onClick={() => setWatchRun(r)}>
                        <i className="fa-solid fa-eye" aria-hidden="true" /> Watch
                      </button>
                      {(r.status === "running" || r.status === "starting") && (
                        <button className="btn ghost danger sm" onClick={() => void stop(r)}>
                          Stop
                        </button>
                      )}
                      {(r.status === "failed" || r.status === "stopped" || r.status === "needs_attention") && (
                        <button className="btn primary sm" onClick={() => void retry(r)}>
                          <i className="fa-solid fa-rotate-right" aria-hidden="true" /> Retry
                        </button>
                      )}
                    </td>
                  </tr>
                ))
              )}
            </tbody>
          </table>
        </div>
      </div>

      {watchRun && <WatchRunModal run={watchRun} onClose={() => setWatchRun(null)} />}
      {confirmDialog}
    </div>
  );
}

function WatchRunModal({ run, onClose }: { run: Run; onClose: () => void }) {
  const [events, setEvents] = useState<ActivityEvent[]>([]);

  useEffect(() => {
    const es = new EventSource(`/api/runs/${encodeURIComponent(run.runId)}/stream`);
    es.onmessage = (e) => {
      try {
        const ev = JSON.parse(e.data) as ActivityEvent;
        setEvents((prev) => [...prev.slice(-499), ev]);
      } catch {
        // ignore
      }
    };
    return () => es.close();
  }, [run.runId]);

  return (
    <Modal className="dialog-lg">
      <div className="row between wrap">
        <h2>
          #{run.itemNumber} {run.itemTitle}
        </h2>
        <button className="btn ghost sm icon" onClick={onClose} aria-label="Close">
          <i className="fa-solid fa-xmark" aria-hidden="true" />
        </button>
      </div>
      <div className="row wrap tight">
        <span className={runBadge(run.status)}>{run.status.replace("_", " ")}</span>
        <span className="badge accent">{run.teamId}</span>
        {run.branch && <code className="small">{run.branch}</code>}
      </div>
      {run.summary && <p className="muted">{run.summary}</p>}
      {run.errorLog && (
        <div className="wi-group">
          <span className="wi-label">Saved Error Tail</span>
          <pre className="prompt-preview">{run.errorLog}</pre>
        </div>
      )}
      <div className="log activity-log">
        {events.length === 0 ? (
          <div className="log-entry debug">No live events buffered for this run.</div>
        ) : (
          events.map((ev) => (
            <div
              key={ev.seq}
              className={`log-entry${ev.kind === "error" ? " err" : ev.kind === "result" ? " ok" : ev.kind === "rate_limit" ? " warn" : ""}`}
            >
              <span className="muted">{new Date(ev.timestamp).toLocaleTimeString()}</span> [{ev.kind}] {ev.message}
            </div>
          ))
        )}
      </div>
      <div className="row end">
        <button className="btn" onClick={onClose}>
          Close
        </button>
      </div>
    </Modal>
  );
}
