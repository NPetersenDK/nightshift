import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useNavigate, useParams } from "react-router";
import { api } from "../api";
import { useApp } from "../auth";
import { WorkItemModal } from "../components/WorkItemModal";
import { BoardModal } from "../components/whiteboard/BoardModal";
import { ConvertModal } from "../components/whiteboard/ConvertModal";
import {
  WB_COLORS,
  WhiteboardCanvas,
  sortGroupNotes,
  type Viewport,
} from "../components/whiteboard/WhiteboardCanvas";
import { useConfirm } from "../design/Confirm";
import { Empty } from "../design/Empty";
import type {
  AgentProvider,
  ConvertWhiteboardResponse,
  Run,
  Sprint,
  TeamMember,
  Whiteboard as WhiteboardModel,
  WhiteboardColor,
  WhiteboardElement,
  WhiteboardElementPatch,
  WorkItem,
} from "../types";

export function Whiteboard() {
  const { activeTeam, me, refreshActiveRuns } = useApp();
  const { boardId: routeBoardId } = useParams<{ boardId?: string }>();
  const navigate = useNavigate();
  const teamId = activeTeam?.id ?? "";
  const aiEnabled = !activeTeam?.aiDisabled;

  const [boards, setBoards] = useState<WhiteboardModel[]>([]);
  const [elements, setElements] = useState<WhiteboardElement[]>([]);
  const [items, setItems] = useState<WorkItem[]>([]);
  const [sprints, setSprints] = useState<Sprint[]>([]);
  const [members, setMembers] = useState<TeamMember[]>([]);
  const [runs, setRuns] = useState<Run[]>([]);
  const [loadingBoards, setLoadingBoards] = useState(false);

  const [toolMode, setToolMode] = useState<"select" | "pan">("select");
  const [spaceHeld, setSpaceHeld] = useState(false);
  const [defaultColor, setDefaultColor] = useState<WhiteboardColor>("amber");
  const [selectedIds, setSelectedIds] = useState<Set<string>>(() => new Set());
  const [editingId, setEditingId] = useState<string | null>(null);
  const [viewport, setViewport] = useState<Viewport>({ x: 80, y: 60, zoom: 1 });

  const [boardModal, setBoardModal] = useState<"create" | "edit" | null>(null);
  const [convertTarget, setConvertTarget] = useState<WhiteboardElement | null>(null);
  const [selectedWorkItem, setSelectedWorkItem] = useState<WorkItem | null>(null);
  const [recentCreated, setRecentCreated] = useState<WorkItem[]>([]);
  const [error, setError] = useState<string | null>(null);
  const [confirm, confirmDialog] = useConfirm();

  const viewportRef = useRef<HTMLDivElement | null>(null);
  const isDraggingRef = useRef(false);
  const inFlightSavesRef = useRef(0);
  const pendingRefreshRef = useRef(false);
  const staggerRef = useRef(0);

  const activeBoard = useMemo(() => {
    if (boards.length === 0) return null;
    if (routeBoardId) {
      const found = boards.find((b) => b.id === routeBoardId);
      if (found) return found;
    }
    return boards[0];
  }, [boards, routeBoardId]);

  const activeBoardId = activeBoard?.id ?? "";

  const availableAgents = useMemo<AgentProvider[]>(() => {
    const out: AgentProvider[] = [];
    if (!me.hasGHToken) return out;
    if (me.hasClaudeToken) out.push("claude");
    if (me.hasCopilotToken || me.hasGHToken) out.push("copilot");
    if (me.hasAntigravityToken) out.push("antigravity");
    return out;
  }, [me.hasGHToken, me.hasClaudeToken, me.hasCopilotToken, me.hasAntigravityToken]);

  const itemsByNum = useMemo(() => {
    const m = new Map<number, WorkItem>();
    for (const it of items) m.set(it.number, it);
    return m;
  }, [items]);

  const runsById = useMemo(() => {
    const m = new Map<string, Run>();
    for (const r of runs) m.set(r.runId, r);
    return m;
  }, [runs]);

  const loadTeamData = useCallback(async () => {
    if (!teamId) return;
    setLoadingBoards(true);
    try {
      const [wbs, its, sps, rns, mems] = await Promise.all([
        api.listWhiteboards(teamId),
        api.listItems(teamId),
        api.listSprints(teamId),
        api.listRuns(teamId),
        api.listMembers(teamId).catch(() => [] as TeamMember[]),
      ]);
      setBoards(wbs);
      setItems(its);
      setSprints(sps);
      setRuns(rns);
      setMembers(mems);
      setError(null);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to load whiteboards");
    } finally {
      setLoadingBoards(false);
    }
  }, [teamId]);

  const loadElements = useCallback(async () => {
    if (!teamId || !activeBoardId) {
      setElements([]);
      return;
    }
    try {
      const els = await api.listWhiteboardElements(teamId, activeBoardId);
      setElements(els);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to load whiteboard elements");
    }
  }, [teamId, activeBoardId]);

  useEffect(() => {
    setSelectedIds(new Set());
    setEditingId(null);
    setRecentCreated([]);
    void loadTeamData();
  }, [loadTeamData]);

  useEffect(() => {
    setSelectedIds(new Set());
    setEditingId(null);
    void loadElements();
  }, [loadElements]);

  // Keep URL synced when switching team or selecting first board
  useEffect(() => {
    if (activeBoard && routeBoardId !== activeBoard.id) {
      void navigate(`/whiteboard/${encodeURIComponent(activeBoard.id)}`, { replace: true });
    }
  }, [activeBoard, routeBoardId, navigate]);

  // Live SSE updates for whiteboard & linked work items
  useEffect(() => {
    if (!teamId) return;
    const es = new EventSource(`/api/teams/${encodeURIComponent(teamId)}/events`);
    es.onmessage = (e) => {
      let ev: { type?: string; boardId?: string } = {};
      try {
        ev = JSON.parse(e.data) as { type?: string; boardId?: string };
      } catch {
        // ignore
      }
      if (ev.type === "whiteboard_updated") {
        if (isDraggingRef.current || inFlightSavesRef.current > 0) {
          pendingRefreshRef.current = true;
          return;
        }
        void api.listWhiteboards(teamId).then(setBoards).catch(() => {});
        if (!ev.boardId || ev.boardId === activeBoardId) {
          void loadElements();
        }
        return;
      }
      void api.listItems(teamId).then(setItems).catch(() => {});
      void api.listSprints(teamId).then(setSprints).catch(() => {});
      void api.listRuns(teamId).then(setRuns).catch(() => {});
    };
    return () => es.close();
  }, [teamId, activeBoardId, loadElements]);

  const handleDraggingChange = useCallback(
    (dragging: boolean) => {
      isDraggingRef.current = dragging;
      if (!dragging && inFlightSavesRef.current === 0 && pendingRefreshRef.current) {
        pendingRefreshRef.current = false;
        void loadElements();
      }
    },
    [loadElements]
  );

  const viewportCenterWorld = useCallback(() => {
    const rect = viewportRef.current?.getBoundingClientRect();
    const w = rect?.width ?? 900;
    const h = rect?.height ?? 600;
    const offset = (staggerRef.current++ % 5) * 24;
    return {
      x: Math.round((w / 2 - viewport.x) / viewport.zoom - 120 + offset),
      y: Math.round((h / 2 - viewport.y) / viewport.zoom - 75 + offset),
    };
  }, [viewport]);

  const fitView = useCallback(() => {
    const rect = viewportRef.current?.getBoundingClientRect();
    if (!rect || elements.length === 0) {
      setViewport({ x: 80, y: 60, zoom: 1 });
      return;
    }
    let minX = Infinity;
    let minY = Infinity;
    let maxX = -Infinity;
    let maxY = -Infinity;
    for (const el of elements) {
      minX = Math.min(minX, el.x);
      minY = Math.min(minY, el.y);
      maxX = Math.max(maxX, el.x + el.w);
      maxY = Math.max(maxY, el.y + el.h);
    }
    const pad = 64;
    const contentW = Math.max(200, maxX - minX);
    const contentH = Math.max(150, maxY - minY);
    const zoom = Math.min(
      1.1,
      Math.max(0.25, Math.min((rect.width - pad * 2) / contentW, (rect.height - pad * 2) / contentH))
    );
    const roundedZoom = Math.round(zoom * 100) / 100;
    const cx = (minX + maxX) / 2;
    const cy = (minY + maxY) / 2;
    setViewport({
      x: Math.round(rect.width / 2 - cx * roundedZoom),
      y: Math.round(rect.height / 2 - cy * roundedZoom),
      zoom: roundedZoom,
    });
  }, [elements]);

  const createNoteAt = useCallback(
    async (x: number, y: number, color?: WhiteboardColor) => {
      if (!teamId || !activeBoardId) return;
      // Auto-attach if placed directly inside an existing group
      let groupId = "";
      const cx = x + 130;
      const cy = y + 78;
      const groups = elements.filter((e) => e.kind === "group");
      for (let i = groups.length - 1; i >= 0; i--) {
        const g = groups[i];
        if (cx >= g.x && cx <= g.x + g.w && cy >= g.y && cy <= g.y + g.h) {
          groupId = g.id;
          break;
        }
      }
      const existingInGroup = groupId
        ? elements.filter((e) => e.kind === "note" && e.groupId === groupId)
        : [];
      const nextOrder = groupId
        ? existingInGroup.reduce((acc, n, idx) => Math.max(acc, n.order || idx + 1), 0) + 1
        : 0;
      try {
        const created = await api.createWhiteboardElement(teamId, activeBoardId, {
          kind: "note",
          groupId,
          title: "",
          body: "",
          color: color ?? defaultColor,
          x,
          y,
          w: 260,
          h: 155,
          order: nextOrder,
          zIndex: elements.length + 1,
        });
        setElements((prev) => [...prev, created]);
        setSelectedIds(new Set([created.id]));
        setEditingId(created.id);
      } catch (e) {
        setError(e instanceof Error ? e.message : "Failed to create sticky note");
      }
    },
    [teamId, activeBoardId, defaultColor, elements]
  );

  const createNoteInGroup = useCallback(
    async (groupId: string) => {
      if (!teamId || !activeBoardId) return;
      const g = elements.find((e) => e.id === groupId);
      const existing = elements.filter((e) => e.kind === "note" && e.groupId === groupId);
      const nextOrder = existing.reduce((acc, n, idx) => Math.max(acc, n.order || idx + 1), 0) + 1;
      try {
        const created = await api.createWhiteboardElement(teamId, activeBoardId, {
          kind: "note",
          groupId,
          title: "",
          body: "",
          color: defaultColor,
          x: Math.round((g?.x ?? 100) + 20),
          y: Math.round((g?.y ?? 100) + 60),
          w: 260,
          h: 155,
          order: nextOrder,
          zIndex: elements.length + 1,
        });
        setElements((prev) => [...prev, created]);
        setSelectedIds(new Set([created.id]));
        setEditingId(created.id);
      } catch (e) {
        setError(e instanceof Error ? e.message : "Failed to create sticky note");
      }
    },
    [teamId, activeBoardId, defaultColor, elements]
  );

  const createGroupAt = useCallback(
    async (x: number, y: number, w = 480, h = 340, title = "New Group") => {
      if (!teamId || !activeBoardId) return null;
      try {
        const created = await api.createWhiteboardElement(teamId, activeBoardId, {
          kind: "group",
          title,
          color: "blue",
          x,
          y,
          w,
          h,
          zIndex: elements.filter((e) => e.kind === "group").length + 1,
        });
        setElements((prev) => [...prev, created]);
        setSelectedIds(new Set([created.id]));
        setEditingId(created.id);
        return created;
      } catch (e) {
        setError(e instanceof Error ? e.message : "Failed to create group");
        return null;
      }
    },
    [teamId, activeBoardId, elements]
  );

  const groupSelection = useCallback(async () => {
    if (!teamId || !activeBoardId) return;
    const picked = elements.filter((e) => e.kind === "note" && selectedIds.has(e.id));
    if (picked.length === 0) {
      const pos = viewportCenterWorld();
      await createGroupAt(pos.x - 100, pos.y - 80);
      return;
    }
    let minX = Infinity;
    let minY = Infinity;
    let maxX = -Infinity;
    let maxY = -Infinity;
    for (const n of picked) {
      minX = Math.min(minX, n.x);
      minY = Math.min(minY, n.y);
      maxX = Math.max(maxX, n.x + n.w);
      maxY = Math.max(maxY, n.y + n.h);
    }
    const padX = 24;
    const padTop = 64;
    const padBottom = 28;
    const gx = Math.round(minX - padX);
    const gy = Math.round(minY - padTop);
    const gw = Math.round(Math.max(400, maxX - minX + padX * 2));
    const gh = Math.round(Math.max(240, maxY - minY + padTop + padBottom));

    const grp = await createGroupAt(gx, gy, gw, gh, "New Group");
    if (!grp) return;

    // Sort selected notes in natural reading order (top-to-bottom, left-to-right) for initial 1, 2, 3...
    const orderedPicked = [...picked].sort((a, b) =>
      Math.abs(a.y - b.y) > 40 ? a.y - b.y : a.x - b.x
    );
    const orderById = new Map(orderedPicked.map((n, idx) => [n.id, idx + 1]));
    const patches: WhiteboardElementPatch[] = orderedPicked.map((n, idx) => ({
      id: n.id,
      groupId: grp.id,
      order: idx + 1,
    }));
    setElements((prev) =>
      prev.map((el) =>
        orderById.has(el.id)
          ? { ...el, groupId: grp.id, order: orderById.get(el.id) }
          : el
      )
    );
    try {
      await api.batchUpdateWhiteboardElements(teamId, activeBoardId, patches);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to attach notes to group");
      void loadElements();
    }
  }, [teamId, activeBoardId, elements, selectedIds, viewportCenterWorld, createGroupAt, loadElements]);

  const applyLocalPatch = useCallback((patches: WhiteboardElementPatch[]) => {
    const map = new Map(patches.map((p) => [p.id, p]));
    setElements((prev) =>
      prev.map((el) => {
        const p = map.get(el.id);
        if (!p) return el;
        return {
          ...el,
          ...(p.title !== undefined ? { title: p.title } : {}),
          ...(p.body !== undefined ? { body: p.body } : {}),
          ...(p.color !== undefined ? { color: p.color } : {}),
          ...(p.groupId !== undefined ? { groupId: p.groupId } : {}),
          ...(p.x !== undefined ? { x: p.x } : {}),
          ...(p.y !== undefined ? { y: p.y } : {}),
          ...(p.w !== undefined ? { w: p.w } : {}),
          ...(p.h !== undefined ? { h: p.h } : {}),
          ...(p.zIndex !== undefined ? { zIndex: p.zIndex } : {}),
          ...(p.order !== undefined ? { order: p.order } : {}),
          ...(p.collapsed !== undefined ? { collapsed: p.collapsed } : {}),
        };
      })
    );
  }, []);

  const commitPatch = useCallback(
    async (id: string, patch: Omit<WhiteboardElementPatch, "id">) => {
      if (!teamId || !activeBoardId) return;
      applyLocalPatch([{ id, ...patch }]);
      inFlightSavesRef.current += 1;
      try {
        const updated = await api.updateWhiteboardElement(teamId, activeBoardId, id, patch);
        setElements((prev) => prev.map((el) => (el.id === updated.id ? updated : el)));
      } catch (e) {
        setError(e instanceof Error ? e.message : "Failed to save change");
        void loadElements();
      } finally {
        inFlightSavesRef.current = Math.max(0, inFlightSavesRef.current - 1);
        if (inFlightSavesRef.current === 0 && !isDraggingRef.current && pendingRefreshRef.current) {
          pendingRefreshRef.current = false;
          void loadElements();
        }
      }
    },
    [teamId, activeBoardId, applyLocalPatch, loadElements]
  );

  const commitBatch = useCallback(
    async (patches: WhiteboardElementPatch[]) => {
      if (!teamId || !activeBoardId || patches.length === 0) return;
      inFlightSavesRef.current += 1;
      try {
        const updated = await api.batchUpdateWhiteboardElements(teamId, activeBoardId, patches);
        if (updated.length > 0) {
          const map = new Map(updated.map((el) => [el.id, el]));
          setElements((prev) => prev.map((el) => map.get(el.id) ?? el));
        }
      } catch (e) {
        setError(e instanceof Error ? e.message : "Failed to save changes");
        void loadElements();
      } finally {
        inFlightSavesRef.current = Math.max(0, inFlightSavesRef.current - 1);
        if (inFlightSavesRef.current === 0 && !isDraggingRef.current && pendingRefreshRef.current) {
          pendingRefreshRef.current = false;
          void loadElements();
        }
      }
    },
    [teamId, activeBoardId, loadElements]
  );

  const reorderGroupNotes = useCallback(
    async (_groupId: string, orderedIds: string[]) => {
      const patches: WhiteboardElementPatch[] = orderedIds.map((id, idx) => ({
        id,
        order: idx + 1,
      }));
      applyLocalPatch(patches);
      await commitBatch(patches);
    },
    [applyLocalPatch, commitBatch]
  );

  const toggleAllGroupsCollapsed = useCallback(async () => {
    const groups = elements.filter((e) => e.kind === "group");
    if (groups.length === 0) return;
    const anyExpanded = groups.some((g) => !g.collapsed);
    const patches: WhiteboardElementPatch[] = groups.map((g) => ({
      id: g.id,
      collapsed: anyExpanded,
    }));
    applyLocalPatch(patches);
    await commitBatch(patches);
  }, [elements, applyLocalPatch, commitBatch]);

  const ungroupGroup = useCallback(
    async (groupId: string) => {
      if (!teamId || !activeBoardId) return;
      const g = elements.find((el) => el.id === groupId);
      const members = sortGroupNotes(
        elements.filter((el) => el.kind === "note" && el.groupId === groupId)
      );
      try {
        // Place detached notes neatly in a grid starting at the group's position so they never stack.
        if (members.length > 0 && g) {
          const cols = Math.max(1, Math.floor((Math.max(400, g.w) - 24) / 272));
          const patches: WhiteboardElementPatch[] = members.map((m, idx) => ({
            id: m.id,
            groupId: "",
            x: Math.round(g.x + 12 + (idx % cols) * 272),
            y: Math.round(g.y + 56 + Math.floor(idx / cols) * 168),
          }));
          applyLocalPatch(patches);
          await api.batchUpdateWhiteboardElements(teamId, activeBoardId, patches);
        }
        await api.deleteWhiteboardElement(teamId, activeBoardId, groupId, false);
        setElements((prev) =>
          prev
            .filter((el) => el.id !== groupId)
            .map((el) => (el.groupId === groupId ? { ...el, groupId: "" } : el))
        );
        setSelectedIds((prev) => {
          const next = new Set(prev);
          next.delete(groupId);
          return next;
        });
      } catch (e) {
        setError(e instanceof Error ? e.message : "Failed to ungroup");
      }
    },
    [teamId, activeBoardId, elements, applyLocalPatch]
  );

  const deleteElement = useCallback(
    async (el: WhiteboardElement) => {
      if (!teamId || !activeBoardId) return;
      let deleteChildren = false;
      if (el.kind === "group") {
        const kids = elements.filter((n) => n.kind === "note" && n.groupId === el.id);
        if (kids.length > 0) {
          const ok = await confirm(
            `Delete group "${el.title || "Untitled Group"}" and all ${kids.length} sticky note(s) inside it? (Use Ungroup to keep the notes.)`,
            { danger: true, ok: "Delete group & notes" }
          );
          if (!ok) return;
          deleteChildren = true;
        }
      }
      try {
        await api.deleteWhiteboardElement(teamId, activeBoardId, el.id, deleteChildren);
        setElements((prev) =>
          prev
            .filter((x) => x.id !== el.id && !(deleteChildren && x.groupId === el.id))
            .map((x) => (!deleteChildren && x.groupId === el.id ? { ...x, groupId: "" } : x))
        );
        setSelectedIds((prev) => {
          const next = new Set(prev);
          next.delete(el.id);
          return next;
        });
      } catch (e) {
        setError(e instanceof Error ? e.message : "Failed to delete element");
      }
    },
    [teamId, activeBoardId, elements, confirm]
  );

  const deleteSelected = useCallback(async () => {
    if (!teamId || !activeBoardId || selectedIds.size === 0) return;
    const targets = elements.filter((el) => selectedIds.has(el.id));
    if (targets.length === 0) return;
    if (targets.length > 1 || targets[0].kind === "group") {
      const ok = await confirm(`Delete ${targets.length} selected element(s)?`, {
        danger: true,
        ok: "Delete",
      });
      if (!ok) return;
    }
    try {
      await Promise.all(
        targets.map((el) => api.deleteWhiteboardElement(teamId, activeBoardId, el.id, false))
      );
      const removed = new Set(targets.map((t) => t.id));
      setElements((prev) =>
        prev
          .filter((el) => !removed.has(el.id))
          .map((el) => (el.groupId && removed.has(el.groupId) ? { ...el, groupId: "" } : el))
      );
      setSelectedIds(new Set());
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to delete selected items");
      void loadElements();
    }
  }, [teamId, activeBoardId, elements, selectedIds, confirm, loadElements]);

  const colorSelected = useCallback(
    async (color: WhiteboardColor) => {
      if (!teamId || !activeBoardId || selectedIds.size === 0) return;
      const patches: WhiteboardElementPatch[] = Array.from(selectedIds).map((id) => ({
        id,
        color,
      }));
      applyLocalPatch(patches);
      await commitBatch(patches);
    },
    [teamId, activeBoardId, selectedIds, applyLocalPatch, commitBatch]
  );

  // Keyboard shortcuts
  useEffect(() => {
    const isTyping = (target: EventTarget | null) => {
      const el = target as HTMLElement | null;
      if (!el) return false;
      const tag = el.tagName;
      return tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT" || el.isContentEditable;
    };

    const onKeyDown = (e: KeyboardEvent) => {
      if (boardModal || convertTarget || selectedWorkItem) return;
      if (isTyping(e.target)) return;

      if (e.code === "Space") {
        e.preventDefault();
        setSpaceHeld(true);
        return;
      }
      if (e.key === "Escape") {
        setSelectedIds(new Set());
        setEditingId(null);
        return;
      }
      if ((e.key === "n" || e.key === "N") && !e.ctrlKey && !e.metaKey) {
        e.preventDefault();
        const pos = viewportCenterWorld();
        void createNoteAt(pos.x, pos.y);
        return;
      }
      if ((e.key === "g" || e.key === "G") && !e.ctrlKey && !e.metaKey) {
        e.preventDefault();
        void groupSelection();
        return;
      }
      if (e.key === "0") {
        e.preventDefault();
        fitView();
        return;
      }
      if ((e.key === "Delete" || e.key === "Backspace") && selectedIds.size > 0) {
        e.preventDefault();
        void deleteSelected();
      }
    };

    const onKeyUp = (e: KeyboardEvent) => {
      if (e.code === "Space") setSpaceHeld(false);
    };

    window.addEventListener("keydown", onKeyDown);
    window.addEventListener("keyup", onKeyUp);
    return () => {
      window.removeEventListener("keydown", onKeyDown);
      window.removeEventListener("keyup", onKeyUp);
    };
  }, [
    boardModal,
    convertTarget,
    selectedWorkItem,
    selectedIds,
    viewportCenterWorld,
    createNoteAt,
    groupSelection,
    fitView,
    deleteSelected,
  ]);

  async function handleCreateBoard(data: { name: string; description: string }) {
    if (!teamId) return;
    const wb = await api.createWhiteboard(teamId, data);
    setBoards((prev) => [wb, ...prev]);
    setElements([]);
    setViewport({ x: 80, y: 60, zoom: 1 });
    void navigate(`/whiteboard/${encodeURIComponent(wb.id)}`);
  }

  async function handleUpdateBoard(data: { name: string; description: string }) {
    if (!teamId || !activeBoard) return;
    const wb = await api.updateWhiteboard(teamId, activeBoard.id, data);
    setBoards((prev) => prev.map((b) => (b.id === wb.id ? wb : b)));
  }

  async function handleDeleteBoard() {
    if (!teamId || !activeBoard) return;
    const ok = await confirm(
      `Delete whiteboard "${activeBoard.name}" and all its sticky notes and groups? (Linked Work Items in Backlog/Board will NOT be deleted.)`,
      { danger: true, ok: "Delete Whiteboard" }
    );
    if (!ok) return;
    try {
      await api.deleteWhiteboard(teamId, activeBoard.id);
      const remaining = boards.filter((b) => b.id !== activeBoard.id);
      setBoards(remaining);
      setElements([]);
      if (remaining.length > 0) {
        void navigate(`/whiteboard/${encodeURIComponent(remaining[0].id)}`, { replace: true });
      } else {
        void navigate("/whiteboard", { replace: true });
      }
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to delete whiteboard");
    }
  }

  function handleConverted(res: ConvertWhiteboardResponse) {
    setConvertTarget(null);
    setRecentCreated(res.created);
    if (res.updatedElements.length > 0) {
      const upd = new Map(res.updatedElements.map((el) => [el.id, el]));
      setElements((prev) => prev.map((el) => upd.get(el.id) ?? el));
    }
    setItems((prev) => {
      const byNum = new Map(prev.map((it) => [it.number, it]));
      for (const created of res.created) byNum.set(created.number, created);
      return Array.from(byNum.values());
    });
  }

  async function startAgentRun(it: WorkItem, agent?: AgentProvider, model?: string) {
    if (!teamId) return;
    if (!me.hasGHToken) {
      setError("Please configure your GitHub token and agent credentials in Credentials first.");
      return;
    }
    await api.startItem(teamId, it.number, { agent, model });
    void loadTeamData();
    void refreshActiveRuns();
  }

  async function toggleQueue(it: WorkItem) {
    if (!teamId) return;
    if (!it.queuedForAuto && !me.hasGHToken) {
      setError("Please configure your GitHub token and agent credentials in Credentials first.");
      return;
    }
    await api.queueItem(teamId, it.number, !it.queuedForAuto);
    void loadTeamData();
  }

  async function stopRun(runId: string) {
    if (!(await confirm("Stop this running agent container?", { danger: true, ok: "Stop run" }))) return;
    await api.stopRun(runId);
    void loadTeamData();
    void refreshActiveRuns();
  }

  const stats = useMemo(() => {
    const groups = elements.filter((e) => e.kind === "group").length;
    const notes = elements.filter((e) => e.kind === "note").length;
    const promoted = elements.filter((e) => Boolean(e.linkedItemNumber)).length;
    return { groups, notes, promoted };
  }, [elements]);

  const convertGroupNotes = useMemo(() => {
    if (!convertTarget || convertTarget.kind !== "group") return [];
    return sortGroupNotes(
      elements.filter((e) => e.kind === "note" && e.groupId === convertTarget.id)
    );
  }, [convertTarget, elements]);

  const anyGroupExpanded = useMemo(
    () => elements.some((e) => e.kind === "group" && !e.collapsed),
    [elements]
  );

  if (!activeTeam) {
    return (
      <div className="stack">
        <h2>Whiteboard</h2>
        <Empty>Select or create a team to use brainstorming whiteboards.</Empty>
      </div>
    );
  }

  return (
    <div className="wb-shell">
      <div className="wb-topbar">
        <div className="toolbar">
          <div className="row tight">
            <i className="fa-solid fa-chalkboard-user feature-icon" aria-hidden="true" />
            {boards.length > 0 ? (
              <select
                className="wb-board-select"
                aria-label="Active whiteboard"
                value={activeBoardId}
                onChange={(e) => void navigate(`/whiteboard/${encodeURIComponent(e.target.value)}`)}
              >
                {boards.map((b) => (
                  <option key={b.id} value={b.id}>
                    {b.name}
                  </option>
                ))}
              </select>
            ) : (
              <strong>Whiteboard</strong>
            )}
          </div>
          <button type="button" className="btn sm" onClick={() => setBoardModal("create")}>
            <i className="fa-solid fa-plus" aria-hidden="true" /> New Board
          </button>
          {activeBoard && (
            <>
              <button
                type="button"
                className="btn ghost sm icon"
                title="Rename / edit whiteboard"
                aria-label="Edit whiteboard"
                onClick={() => setBoardModal("edit")}
              >
                <i className="fa-solid fa-pen" aria-hidden="true" />
              </button>
              <button
                type="button"
                className="btn ghost danger sm icon"
                title="Delete whiteboard"
                aria-label="Delete whiteboard"
                onClick={() => void handleDeleteBoard()}
              >
                <i className="fa-solid fa-trash" aria-hidden="true" />
              </button>
            </>
          )}
        </div>

        {activeBoard && (
          <div className="toolbar">
            <div className="segmented sm">
              <button
                type="button"
                className={toolMode === "select" ? "on" : ""}
                onClick={() => setToolMode("select")}
                title="Select & drag items (drag empty area to marquee-select)"
              >
                <i className="fa-solid fa-arrow-pointer" aria-hidden="true" /> Select
              </button>
              <button
                type="button"
                className={toolMode === "pan" ? "on" : ""}
                onClick={() => setToolMode("pan")}
                title="Pan canvas (or hold Space)"
              >
                <i className="fa-solid fa-hand" aria-hidden="true" /> Pan
              </button>
            </div>

            <button
              type="button"
              className="btn primary sm"
              onClick={() => {
                const pos = viewportCenterWorld();
                void createNoteAt(pos.x, pos.y);
              }}
              title="Add sticky note (shortcut: N)"
            >
              <i className="fa-solid fa-note-sticky" aria-hidden="true" /> + Note
            </button>

            <button
              type="button"
              className="btn sm"
              onClick={() => void groupSelection()}
              title={
                selectedIds.size > 0
                  ? "Group selected notes (shortcut: G)"
                  : "Add empty group frame (shortcut: G)"
              }
            >
              <i className="fa-solid fa-object-group" aria-hidden="true" />{" "}
              {selectedIds.size > 0 ? "Group Selected" : "+ Group"}
            </button>

            {stats.groups > 0 && (
              <button
                type="button"
                className="btn ghost sm"
                onClick={() => void toggleAllGroupsCollapsed()}
                title={
                  anyGroupExpanded
                    ? "Collapse all groups into compact title view"
                    : "Expand all groups to full note view"
                }
              >
                <i
                  className={`fa-solid ${anyGroupExpanded ? "fa-compress" : "fa-expand"}`}
                  aria-hidden="true"
                />{" "}
                {anyGroupExpanded ? "Compact all" : "Expand all"}
              </button>
            )}

            <div className="wb-swatches" title="Default sticky note color">
              {WB_COLORS.map((c) => (
                <button
                  key={c.id}
                  type="button"
                  className={`wb-swatch wb-sw-${c.id}${defaultColor === c.id ? " on" : ""}`}
                  aria-label={`Default color ${c.label}`}
                  onClick={() => setDefaultColor(c.id)}
                />
              ))}
            </div>

            <span className="small muted nowrap">
              {stats.groups} {stats.groups === 1 ? "group" : "groups"} · {stats.notes}{" "}
              {stats.notes === 1 ? "note" : "notes"}
              {stats.promoted > 0 ? ` · ${stats.promoted} linked` : ""}
            </span>
          </div>
        )}
      </div>

      {error && (
        <div className="alert err row between">
          <span>{error}</span>
          <button type="button" className="btn ghost sm icon" onClick={() => setError(null)} aria-label="Dismiss">
            <i className="fa-solid fa-xmark" aria-hidden="true" />
          </button>
        </div>
      )}

      {recentCreated.length > 0 && (
        <div className="alert ok row between wrap">
          <div className="row tight wrap">
            <span>
              <i className="fa-solid fa-check-circle" aria-hidden="true" /> Created{" "}
              {recentCreated.length} work item{recentCreated.length === 1 ? "" : "s"}:
            </span>
            {recentCreated.map((it) => (
              <button
                key={it.number}
                type="button"
                className="wb-link-pill"
                onClick={() => setSelectedWorkItem(itemsByNum.get(it.number) ?? it)}
              >
                #{it.number} {it.title}
              </button>
            ))}
          </div>
          <button
            type="button"
            className="btn ghost sm icon"
            onClick={() => setRecentCreated([])}
            aria-label="Dismiss"
          >
            <i className="fa-solid fa-xmark" aria-hidden="true" />
          </button>
        </div>
      )}

      {!activeBoard ? (
        <div className="card wb-empty-card">
          <Empty>
            {loadingBoards ? (
              "Loading whiteboards..."
            ) : (
              <div className="stack tight center-text">
                <strong>No whiteboards yet for {activeTeam.name}</strong>
                <span className="muted">
                  Create a whiteboard to capture ideas, group them visually, and promote groups into Features, User Stories, and Tasks.
                </span>
                <div className="empty-actions">
                  <button
                    type="button"
                    className="btn primary"
                    onClick={() => setBoardModal("create")}
                  >
                    <i className="fa-solid fa-plus" aria-hidden="true" /> Create your first whiteboard
                  </button>
                </div>
              </div>
            )}
          </Empty>
        </div>
      ) : (
        <WhiteboardCanvas
          elements={elements}
          itemsByNum={itemsByNum}
          toolMode={toolMode}
          spaceHeld={spaceHeld}
          selectedIds={selectedIds}
          editingId={editingId}
          viewport={viewport}
          viewportRef={viewportRef}
          onViewportChange={setViewport}
          onSelectIds={setSelectedIds}
          onEditId={setEditingId}
          onDraggingChange={handleDraggingChange}
          onCreateNoteAt={(x, y) => void createNoteAt(x, y)}
          onCreateNoteInGroup={(gid) => void createNoteInGroup(gid)}
          onLocalPatch={applyLocalPatch}
          onCommitPatch={(id, patch) => void commitPatch(id, patch)}
          onCommitBatch={(patches) => void commitBatch(patches)}
          onReorderGroupNotes={(gid, ids) => void reorderGroupNotes(gid, ids)}
          onGroupSelection={() => void groupSelection()}
          onUngroupGroup={(gid) => void ungroupGroup(gid)}
          onDeleteElement={(el) => void deleteElement(el)}
          onDeleteSelected={() => void deleteSelected()}
          onColorSelected={(c) => void colorSelected(c)}
          onConvertElement={(el) => setConvertTarget(el)}
          onOpenWorkItem={(num) => {
            const found = itemsByNum.get(num);
            if (found) setSelectedWorkItem(found);
            else setError(`Work item #${num} was not found (it may have been deleted).`);
          }}
          onFitView={fitView}
        />
      )}

      {boardModal && (
        <BoardModal
          board={boardModal === "edit" ? activeBoard ?? undefined : undefined}
          onClose={() => setBoardModal(null)}
          onSubmit={boardModal === "edit" ? handleUpdateBoard : handleCreateBoard}
        />
      )}

      {convertTarget && activeBoard && (
        <ConvertModal
          teamId={teamId}
          boardId={activeBoard.id}
          target={convertTarget}
          groupNotes={convertGroupNotes}
          allItems={items}
          sprints={sprints}
          repos={activeTeam.repos.map((r) => r.alias)}
          onClose={() => setConvertTarget(null)}
          onConverted={handleConverted}
        />
      )}

      {selectedWorkItem && (
        <WorkItemModal
          teamId={teamId}
          item={selectedWorkItem}
          allItems={items}
          sprints={sprints}
          members={members}
          repos={activeTeam.repos.map((r) => r.alias)}
          run={selectedWorkItem.activeRunId ? runsById.get(selectedWorkItem.activeRunId) : undefined}
          aiEnabled={aiEnabled}
          availableAgents={availableAgents}
          defaultAgent={me.defaultAgent}
          onClose={() => setSelectedWorkItem(null)}
          onChanged={() => {
            void loadTeamData();
            void refreshActiveRuns();
          }}
          onSelectItem={(next) => setSelectedWorkItem(next)}
          onStart={startAgentRun}
          onQueue={toggleQueue}
          onStop={stopRun}
        />
      )}

      {confirmDialog}
    </div>
  );
}
