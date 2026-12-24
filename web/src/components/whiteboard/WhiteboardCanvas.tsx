import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type {
  ItemType,
  WhiteboardColor,
  WhiteboardElement,
  WhiteboardElementPatch,
  WorkItem,
} from "../../types";

export const WB_COLORS: { id: WhiteboardColor; label: string }[] = [
  { id: "amber", label: "Amber" },
  { id: "blue", label: "Blue" },
  { id: "green", label: "Green" },
  { id: "purple", label: "Purple" },
  { id: "rose", label: "Rose" },
  { id: "slate", label: "Slate" },
];

export interface Viewport {
  x: number;
  y: number;
  zoom: number;
}

export function sortGroupNotes(list: WhiteboardElement[]): WhiteboardElement[] {
  return [...list].sort((a, b) => {
    const ao = a.order && a.order > 0 ? a.order : Number.MAX_SAFE_INTEGER;
    const bo = b.order && b.order > 0 ? b.order : Number.MAX_SAFE_INTEGER;
    if (ao !== bo) return ao - bo;
    const at = a.createdAt || "";
    const bt = b.createdAt || "";
    if (at !== bt) return at.localeCompare(bt);
    return a.id.localeCompare(b.id);
  });
}

type ToolMode = "select" | "pan";

type DragSession =
  | {
      kind: "pan";
      startClientX: number;
      startClientY: number;
      origX: number;
      origY: number;
    }
  | {
      kind: "move";
      startWorldX: number;
      startWorldY: number;
      ids: string[];
      origins: Record<string, { x: number; y: number }>;
      isGroupMove: boolean;
      moved: boolean;
    }
  | {
      kind: "grouped-note";
      id: string;
      groupId: string;
      title: string;
      color: WhiteboardColor;
      startClientX: number;
      startClientY: number;
      curClientX: number;
      curClientY: number;
      moved: boolean;
      overNoteId: string | null;
      overGroupId: string | null;
      outsideGroup: boolean;
    }
  | {
      kind: "resize";
      id: string;
      elemKind: "note" | "group";
      startWorldX: number;
      startWorldY: number;
      origW: number;
      origH: number;
      moved: boolean;
    }
  | {
      kind: "marquee";
      startWorldX: number;
      startWorldY: number;
      curWorldX: number;
      curWorldY: number;
    };

interface PendingGroupAssign {
  groupId: string;
  noteIds: string[];
}

interface FloatingDragGhost {
  x: number;
  y: number;
  title: string;
  color: WhiteboardColor;
  hint: string;
}

function itemTypeIcon(type?: ItemType): { icon: string; cls: string } {
  switch (type) {
    case "feature":
      return { icon: "fa-solid fa-trophy", cls: "feature-icon" };
    case "story":
      return { icon: "fa-solid fa-book-open", cls: "story-icon" };
    case "bug":
      return { icon: "fa-solid fa-bug", cls: "bug-icon" };
    default:
      return { icon: "fa-solid fa-clipboard-check", cls: "task-icon" };
  }
}

function clampZoom(z: number): number {
  return Math.min(2, Math.max(0.25, Math.round(z * 100) / 100));
}

export function WhiteboardCanvas({
  elements,
  itemsByNum,
  toolMode,
  spaceHeld,
  selectedIds,
  editingId,
  viewport,
  viewportRef,
  onViewportChange,
  onSelectIds,
  onEditId,
  onDraggingChange,
  onCreateNoteAt,
  onCreateNoteInGroup,
  onLocalPatch,
  onCommitPatch,
  onCommitBatch,
  onReorderGroupNotes,
  onGroupSelection,
  onUngroupGroup,
  onDeleteElement,
  onDeleteSelected,
  onColorSelected,
  onConvertElement,
  onOpenWorkItem,
  onFitView,
}: {
  elements: WhiteboardElement[];
  itemsByNum: Map<number, WorkItem>;
  toolMode: ToolMode;
  spaceHeld: boolean;
  selectedIds: Set<string>;
  editingId: string | null;
  viewport: Viewport;
  viewportRef: React.RefObject<HTMLDivElement | null>;
  onViewportChange: React.Dispatch<React.SetStateAction<Viewport>>;
  onSelectIds: (ids: Set<string>) => void;
  onEditId: (id: string | null) => void;
  onDraggingChange: (dragging: boolean) => void;
  onCreateNoteAt: (x: number, y: number) => void;
  onCreateNoteInGroup: (groupId: string) => void;
  onLocalPatch: (patches: WhiteboardElementPatch[]) => void;
  onCommitPatch: (id: string, patch: Omit<WhiteboardElementPatch, "id">) => void;
  onCommitBatch: (patches: WhiteboardElementPatch[]) => void;
  onReorderGroupNotes: (groupId: string, orderedIds: string[]) => void;
  onGroupSelection: () => void;
  onUngroupGroup: (groupId: string) => void;
  onDeleteElement: (el: WhiteboardElement) => void;
  onDeleteSelected: () => void;
  onColorSelected: (color: WhiteboardColor) => void;
  onConvertElement: (el: WhiteboardElement) => void;
  onOpenWorkItem: (num: number) => void;
  onFitView: () => void;
}) {
  const [isPanning, setIsPanning] = useState(false);
  const [marquee, setMarquee] = useState<{
    left: number;
    top: number;
    width: number;
    height: number;
  } | null>(null);
  const [dropGroupId, setDropGroupId] = useState<string | null>(null);
  const [draggingNoteId, setDraggingNoteId] = useState<string | null>(null);
  const [reorderTargetId, setReorderTargetId] = useState<string | null>(null);
  const [dragGhost, setDragGhost] = useState<FloatingDragGhost | null>(null);
  const [pendingAssign, setPendingAssign] = useState<PendingGroupAssign | null>(null);
  const [draftTitle, setDraftTitle] = useState("");
  const [draftBody, setDraftBody] = useState("");

  // Mutable refs so active drag sessions are NEVER reset or torn down by React re-renders.
  const dragRef = useRef<DragSession | null>(null);
  const elementsRef = useRef(elements);
  elementsRef.current = elements;
  const viewportValRef = useRef(viewport);
  viewportValRef.current = viewport;
  const cbRef = useRef({
    onViewportChange,
    onSelectIds,
    onDraggingChange,
    onLocalPatch,
    onCommitPatch,
    onCommitBatch,
    onReorderGroupNotes,
  });
  cbRef.current = {
    onViewportChange,
    onSelectIds,
    onDraggingChange,
    onLocalPatch,
    onCommitPatch,
    onCommitBatch,
    onReorderGroupNotes,
  };

  const groups = useMemo(() => elements.filter((e) => e.kind === "group"), [elements]);
  const groupIdSet = useMemo(() => new Set(groups.map((g) => g.id)), [groups]);
  const notes = useMemo(() => elements.filter((e) => e.kind === "note"), [elements]);

  const freeNotes = useMemo(
    () => notes.filter((n) => !n.groupId || !groupIdSet.has(n.groupId)),
    [notes, groupIdSet]
  );

  const notesByGroup = useMemo(() => {
    const raw = new Map<string, WhiteboardElement[]>();
    for (const n of notes) {
      if (!n.groupId || !groupIdSet.has(n.groupId)) continue;
      const arr = raw.get(n.groupId);
      if (arr) arr.push(n);
      else raw.set(n.groupId, [n]);
    }
    const sorted = new Map<string, WhiteboardElement[]>();
    for (const [gid, arr] of raw.entries()) {
      sorted.set(gid, sortGroupNotes(arr));
    }
    return sorted;
  }, [notes, groupIdSet]);

  const notesByGroupRef = useRef(notesByGroup);
  notesByGroupRef.current = notesByGroup;

  const screenToWorld = useCallback(
    (clientX: number, clientY: number) => {
      const rect = viewportRef.current?.getBoundingClientRect();
      const vp = viewportValRef.current;
      if (!rect) return { x: 0, y: 0 };
      return {
        x: (clientX - rect.left - vp.x) / vp.zoom,
        y: (clientY - rect.top - vp.y) / vp.zoom,
      };
    },
    [viewportRef]
  );

  // Measure actual rendered group DOM bounding boxes in client coords for 100% accurate hit-testing
  // (works even when groups auto-expand vertically or collapse to compact mode).
  const findGroupAtClientPoint = useCallback(
    (clientX: number, clientY: number): string => {
      const root = viewportRef.current;
      if (!root) return "";
      const nodes = Array.from(root.querySelectorAll<HTMLElement>("[data-group-id]"));
      for (let i = nodes.length - 1; i >= 0; i--) {
        const rect = nodes[i].getBoundingClientRect();
        if (
          clientX >= rect.left &&
          clientX <= rect.right &&
          clientY >= rect.top &&
          clientY <= rect.bottom
        ) {
          return nodes[i].dataset.groupId ?? "";
        }
      }
      return "";
    },
    [viewportRef]
  );

  const findGroupForFreeNote = useCallback(
    (noteWorld: { x: number; y: number; w: number; h: number }): string => {
      const root = viewportRef.current;
      const vp = viewportValRef.current;
      if (!root) return "";
      const vRect = root.getBoundingClientRect();
      const noteLeft = vRect.left + vp.x + noteWorld.x * vp.zoom;
      const noteTop = vRect.top + vp.y + noteWorld.y * vp.zoom;
      const noteRight = noteLeft + noteWorld.w * vp.zoom;
      const noteBottom = noteTop + noteWorld.h * vp.zoom;
      const cx = (noteLeft + noteRight) / 2;
      const cy = (noteTop + noteBottom) / 2;
      const noteArea = Math.max(1, (noteRight - noteLeft) * (noteBottom - noteTop));

      const nodes = Array.from(root.querySelectorAll<HTMLElement>("[data-group-id]"));
      for (let i = nodes.length - 1; i >= 0; i--) {
        const r = nodes[i].getBoundingClientRect();
        if (cx >= r.left && cx <= r.right && cy >= r.top && cy <= r.bottom) {
          return nodes[i].dataset.groupId ?? "";
        }
        const ox = Math.max(0, Math.min(noteRight, r.right) - Math.max(noteLeft, r.left));
        const oy = Math.max(0, Math.min(noteBottom, r.bottom) - Math.max(noteTop, r.top));
        if ((ox * oy) / noteArea >= 0.3) {
          return nodes[i].dataset.groupId ?? "";
        }
      }
      return "";
    },
    [viewportRef]
  );

  const findGroupedNoteAtClientPoint = useCallback(
    (clientX: number, clientY: number, groupId: string): string | null => {
      const root = viewportRef.current;
      if (!root) return null;
      const nodes = Array.from(
        root.querySelectorAll<HTMLElement>(`[data-group-note-id][data-parent-group="${groupId}"]`)
      );
      for (const el of nodes) {
        const r = el.getBoundingClientRect();
        if (clientX >= r.left && clientX <= r.right && clientY >= r.top && clientY <= r.bottom) {
          return el.dataset.groupNoteId ?? null;
        }
      }
      return null;
    },
    [viewportRef]
  );

  const beginEdit = useCallback(
    (el: WhiteboardElement) => {
      setDraftTitle(el.title);
      setDraftBody(el.body ?? "");
      onEditId(el.id);
    },
    [onEditId]
  );

  useEffect(() => {
    if (!editingId) return;
    const el = elementsRef.current.find((e) => e.id === editingId);
    if (el) {
      setDraftTitle(el.title);
      setDraftBody(el.body ?? "");
    }
  }, [editingId]);

  const saveEdit = useCallback(
    (el: WhiteboardElement) => {
      const nextTitle = draftTitle.trim();
      const nextBody = draftBody.trim();
      onEditId(null);
      if (nextTitle !== el.title || nextBody !== (el.body ?? "")) {
        onCommitPatch(el.id, { title: nextTitle, body: nextBody });
      }
    },
    [draftTitle, draftBody, onEditId, onCommitPatch]
  );

  const shiftNoteOrder = useCallback((groupId: string, noteId: string, delta: -1 | 1) => {
    const list = notesByGroupRef.current.get(groupId) ?? [];
    const idx = list.findIndex((n) => n.id === noteId);
    const nextIdx = idx + delta;
    if (idx < 0 || nextIdx < 0 || nextIdx >= list.length) return;
    const nextIds = list.map((n) => n.id);
    const [moved] = nextIds.splice(idx, 1);
    nextIds.splice(nextIdx, 0, moved);
    cbRef.current.onReorderGroupNotes(groupId, nextIds);
  }, []);

  // Confirm or cancel pending group assignment prompt
  const confirmPendingAssign = useCallback(() => {
    if (!pendingAssign) return;
    const { groupId, noteIds } = pendingAssign;
    setPendingAssign(null);
    const existing = notesByGroupRef.current.get(groupId) ?? [];
    let maxOrder = existing.reduce((acc, n, idx) => Math.max(acc, n.order || idx + 1), 0);
    const patches: WhiteboardElementPatch[] = noteIds.map((id) => {
      maxOrder += 1;
      return { id, groupId, order: maxOrder };
    });
    cbRef.current.onLocalPatch(patches);
    if (patches.length === 1) {
      const { id, ...rest } = patches[0];
      cbRef.current.onCommitPatch(id, rest);
    } else if (patches.length > 1) {
      cbRef.current.onCommitBatch(patches);
    }
  }, [pendingAssign]);

  const cancelPendingAssign = useCallback(() => {
    setPendingAssign(null);
  }, []);

  useEffect(() => {
    if (!pendingAssign) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Enter") {
        e.preventDefault();
        confirmPendingAssign();
      } else if (e.key === "Escape") {
        e.preventDefault();
        cancelPendingAssign();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [pendingAssign, confirmPendingAssign, cancelPendingAssign]);

  // Non-passive wheel listener for smooth Ctrl+wheel zoom & scroll pan
  useEffect(() => {
    const node = viewportRef.current;
    if (!node) return;
    const handleWheel = (e: WheelEvent) => {
      const target = e.target as HTMLElement | null;
      if (target && target.closest("textarea")) return;
      e.preventDefault();
      if (e.ctrlKey || e.metaKey) {
        const rect = node.getBoundingClientRect();
        const cursorX = e.clientX - rect.left;
        const cursorY = e.clientY - rect.top;
        cbRef.current.onViewportChange((vp) => {
          const factor = e.deltaY < 0 ? 1.1 : 1 / 1.1;
          const nextZoom = clampZoom(vp.zoom * factor);
          const ratio = nextZoom / vp.zoom;
          return {
            x: cursorX - (cursorX - vp.x) * ratio,
            y: cursorY - (cursorY - vp.y) * ratio,
            zoom: nextZoom,
          };
        });
      } else {
        cbRef.current.onViewportChange((vp) => ({
          ...vp,
          x: vp.x - e.deltaX,
          y: vp.y - e.deltaY,
        }));
      }
    };
    node.addEventListener("wheel", handleWheel, { passive: false });
    return () => node.removeEventListener("wheel", handleWheel);
  }, [viewportRef]);

  // Attach stable window pointer listeners for a single drag gesture
  const beginDragSession = useCallback(
    (session: DragSession) => {
      dragRef.current = session;
      if (session.kind === "pan") setIsPanning(true);
      cbRef.current.onDraggingChange(true);

      const onMove = (e: PointerEvent) => {
        const cur = dragRef.current;
        if (!cur) return;

        if (cur.kind === "pan") {
          const dx = e.clientX - cur.startClientX;
          const dy = e.clientY - cur.startClientY;
          cbRef.current.onViewportChange((vp) => ({
            ...vp,
            x: cur.origX + dx,
            y: cur.origY + dy,
          }));
          return;
        }

        if (cur.kind === "grouped-note") {
          const dx = e.clientX - cur.startClientX;
          const dy = e.clientY - cur.startClientY;
          if (!cur.moved && Math.hypot(dx, dy) < 6) return;
          cur.moved = true;
          cur.curClientX = e.clientX;
          cur.curClientY = e.clientY;
          setDraggingNoteId(cur.id);

          const groupUnder = findGroupAtClientPoint(e.clientX, e.clientY);
          const vRect = viewportRef.current?.getBoundingClientRect();
          const gx = e.clientX - (vRect?.left ?? 0);
          const gy = e.clientY - (vRect?.top ?? 0);

          if (groupUnder === cur.groupId) {
            cur.outsideGroup = false;
            cur.overGroupId = null;
            const siblingId = findGroupedNoteAtClientPoint(e.clientX, e.clientY, cur.groupId);
            const targetId = siblingId && siblingId !== cur.id ? siblingId : null;
            cur.overNoteId = targetId;
            setReorderTargetId(targetId);
            setDropGroupId(null);

            let hint = "Drop on another note to reorder";
            if (targetId) {
              const siblings = notesByGroupRef.current.get(cur.groupId) ?? [];
              const targetIdx = siblings.findIndex((s) => s.id === targetId);
              if (targetIdx >= 0) hint = `Move to #${targetIdx + 1}`;
            }
            setDragGhost({ x: gx, y: gy, title: cur.title, color: cur.color, hint });
          } else if (groupUnder) {
            cur.outsideGroup = true;
            cur.overNoteId = null;
            cur.overGroupId = groupUnder;
            setReorderTargetId(null);
            setDropGroupId(groupUnder);
            const gObj = elementsRef.current.find((x) => x.id === groupUnder);
            setDragGhost({
              x: gx,
              y: gy,
              title: cur.title,
              color: cur.color,
              hint: `Move to "${gObj?.title || "Untitled Group"}"`,
            });
          } else {
            cur.outsideGroup = true;
            cur.overNoteId = null;
            cur.overGroupId = null;
            setReorderTargetId(null);
            setDropGroupId(null);
            setDragGhost({
              x: gx,
              y: gy,
              title: cur.title,
              color: cur.color,
              hint: "Release to ungroup onto canvas",
            });
          }
          return;
        }

        const world = screenToWorld(e.clientX, e.clientY);

        if (cur.kind === "marquee") {
          cur.curWorldX = world.x;
          cur.curWorldY = world.y;
          setMarquee({
            left: Math.min(cur.startWorldX, cur.curWorldX),
            top: Math.min(cur.startWorldY, cur.curWorldY),
            width: Math.abs(cur.curWorldX - cur.startWorldX),
            height: Math.abs(cur.curWorldY - cur.startWorldY),
          });
          return;
        }

        if (cur.kind === "move") {
          const dx = world.x - cur.startWorldX;
          const dy = world.y - cur.startWorldY;
          if (!cur.moved && Math.abs(dx) < 2 && Math.abs(dy) < 2) return;
          cur.moved = true;

          const patches: WhiteboardElementPatch[] = cur.ids.map((id) => ({
            id,
            x: Math.round(cur.origins[id].x + dx),
            y: Math.round(cur.origins[id].y + dy),
          }));
          cbRef.current.onLocalPatch(patches);

          if (!cur.isGroupMove && cur.ids.length > 0) {
            const primary = elementsRef.current.find((el) => el.id === cur.ids[0]);
            if (primary && primary.kind === "note") {
              const targetG = findGroupForFreeNote({
                x: Math.round(cur.origins[primary.id].x + dx),
                y: Math.round(cur.origins[primary.id].y + dy),
                w: Math.max(240, primary.w),
                h: Math.max(140, primary.h),
              });
              setDropGroupId(targetG || null);
            }
          }
          return;
        }

        if (cur.kind === "resize") {
          const dx = world.x - cur.startWorldX;
          const dy = world.y - cur.startWorldY;
          const minW = cur.elemKind === "group" ? 400 : 240;
          const minH = cur.elemKind === "group" ? 220 : 140;
          const nextW = Math.round(Math.max(minW, cur.origW + dx));
          const nextH = Math.round(Math.max(minH, cur.origH + dy));
          cur.moved = true;
          cbRef.current.onLocalPatch([{ id: cur.id, w: nextW, h: nextH }]);
        }
      };

      const finish = () => {
        window.removeEventListener("pointermove", onMove);
        window.removeEventListener("pointerup", finish);
        window.removeEventListener("pointercancel", finish);

        const cur = dragRef.current;
        dragRef.current = null;
        setIsPanning(false);
        setMarquee(null);
        setDropGroupId(null);
        setDraggingNoteId(null);
        setReorderTargetId(null);
        setDragGhost(null);
        cbRef.current.onDraggingChange(false);
        if (!cur) return;

        if (cur.kind === "grouped-note" && cur.moved) {
          if (cur.overNoteId && cur.overNoteId !== cur.id) {
            const siblings = notesByGroupRef.current.get(cur.groupId) ?? [];
            const ids = siblings.map((s) => s.id);
            const fromIdx = ids.indexOf(cur.id);
            const toIdx = ids.indexOf(cur.overNoteId);
            if (fromIdx >= 0 && toIdx >= 0 && fromIdx !== toIdx) {
              ids.splice(fromIdx, 1);
              ids.splice(toIdx, 0, cur.id);
              cbRef.current.onReorderGroupNotes(cur.groupId, ids);
            }
            return;
          }
          if (cur.overGroupId && cur.overGroupId !== cur.groupId) {
            const world = screenToWorld(cur.curClientX, cur.curClientY);
            const targetGroupId = cur.overGroupId;
            const patch = {
              groupId: "",
              x: Math.round(world.x - 130),
              y: Math.round(world.y - 60),
            };
            cbRef.current.onLocalPatch([{ id: cur.id, ...patch }]);
            cbRef.current.onCommitPatch(cur.id, patch);
            setPendingAssign({ groupId: targetGroupId, noteIds: [cur.id] });
            return;
          }
          if (cur.outsideGroup) {
            const world = screenToWorld(cur.curClientX, cur.curClientY);
            const patch = {
              groupId: "",
              x: Math.round(world.x - 130),
              y: Math.round(world.y - 60),
            };
            cbRef.current.onLocalPatch([{ id: cur.id, ...patch }]);
            cbRef.current.onCommitPatch(cur.id, patch);
          }
          return;
        }

        if (cur.kind === "marquee") {
          const minX = Math.min(cur.startWorldX, cur.curWorldX);
          const maxX = Math.max(cur.startWorldX, cur.curWorldX);
          const minY = Math.min(cur.startWorldY, cur.curWorldY);
          const maxY = Math.max(cur.startWorldY, cur.curWorldY);
          if (maxX - minX > 6 || maxY - minY > 6) {
            const hit = new Set<string>();
            for (const el of elementsRef.current) {
              if (el.kind !== "note" || el.groupId) continue;
              const overlaps =
                el.x < maxX && el.x + el.w > minX && el.y < maxY && el.y + el.h > minY;
              if (overlaps) hit.add(el.id);
            }
            cbRef.current.onSelectIds(hit);
          }
          return;
        }

        if (cur.kind === "move" && cur.moved) {
          const byId = new Map(elementsRef.current.map((el) => [el.id, el]));
          const patches: WhiteboardElementPatch[] = [];
          const candidateByGroup = new Map<string, string[]>();

          for (const id of cur.ids) {
            const el = byId.get(id);
            if (!el) continue;
            patches.push({ id, x: el.x, y: el.y });

            if (!cur.isGroupMove && el.kind === "note") {
              const targetG = findGroupForFreeNote({
                x: el.x,
                y: el.y,
                w: Math.max(240, el.w),
                h: Math.max(140, el.h),
              });
              if (targetG && targetG !== (el.groupId ?? "")) {
                const list = candidateByGroup.get(targetG) ?? [];
                list.push(el.id);
                candidateByGroup.set(targetG, list);
              }
            }
          }

          if (patches.length === 1) {
            const { id, ...rest } = patches[0];
            cbRef.current.onLocalPatch(patches);
            cbRef.current.onCommitPatch(id, rest);
          } else if (patches.length > 1) {
            cbRef.current.onLocalPatch(patches);
            cbRef.current.onCommitBatch(patches);
          }

          if (candidateByGroup.size > 0) {
            const [groupId, noteIds] = Array.from(candidateByGroup.entries())[0];
            setPendingAssign({ groupId, noteIds });
          }
          return;
        }

        if (cur.kind === "resize" && cur.moved) {
          const el = elementsRef.current.find((x) => x.id === cur.id);
          if (el) {
            cbRef.current.onCommitPatch(el.id, { w: el.w, h: el.h });
          }
        }
      };

      window.addEventListener("pointermove", onMove);
      window.addEventListener("pointerup", finish);
      window.addEventListener("pointercancel", finish);
    },
    [
      viewportRef,
      screenToWorld,
      findGroupAtClientPoint,
      findGroupForFreeNote,
      findGroupedNoteAtClientPoint,
    ]
  );

  const handleViewportPointerDown = (e: React.PointerEvent<HTMLDivElement>) => {
    const target = e.target as HTMLElement;
    if (target.closest(".wb-float, .wb-group-prompt")) return;

    if (e.button === 1 || toolMode === "pan" || spaceHeld) {
      e.preventDefault();
      beginDragSession({
        kind: "pan",
        startClientX: e.clientX,
        startClientY: e.clientY,
        origX: viewport.x,
        origY: viewport.y,
      });
      return;
    }

    if (e.button === 0 && !target.closest(".wb-note, .wb-group-head, .wb-group")) {
      setPendingAssign(null);
      if (editingId) {
        const curEl = elements.find((x) => x.id === editingId);
        if (curEl) saveEdit(curEl);
      }
      onSelectIds(new Set());
      const world = screenToWorld(e.clientX, e.clientY);
      beginDragSession({
        kind: "marquee",
        startWorldX: world.x,
        startWorldY: world.y,
        curWorldX: world.x,
        curWorldY: world.y,
      });
    }
  };

  const handleViewportDoubleClick = (e: React.MouseEvent<HTMLDivElement>) => {
    const target = e.target as HTMLElement;
    if (
      target.closest(
        ".wb-note, .wb-group-head, .wb-float, .wb-group-prompt, button, input, textarea"
      )
    ) {
      return;
    }
    const groupEl = target.closest<HTMLElement>("[data-group-id]");
    if (groupEl?.dataset.groupId) {
      onCreateNoteInGroup(groupEl.dataset.groupId);
      return;
    }
    const world = screenToWorld(e.clientX, e.clientY);
    onCreateNoteAt(Math.round(world.x - 130), Math.round(world.y - 78));
  };

  const startFreeMove = (e: React.PointerEvent, el: WhiteboardElement) => {
    if (e.button !== 0 || toolMode === "pan" || spaceHeld) return;
    const target = e.target as HTMLElement;
    if (target.closest("button, a, input, textarea, .wb-resize, .wb-group-prompt")) return;
    e.stopPropagation();
    setPendingAssign(null);

    let nextSel = new Set(selectedIds);
    if (e.shiftKey) {
      if (nextSel.has(el.id)) nextSel.delete(el.id);
      else nextSel.add(el.id);
      onSelectIds(nextSel);
      return;
    } else if (!nextSel.has(el.id)) {
      nextSel = new Set([el.id]);
      onSelectIds(nextSel);
    }

    const moveIds = new Set<string>();
    const isGroupMove = el.kind === "group";
    if (isGroupMove) {
      // Grouped notes live inside the group's DOM grid, so moving the group moves all of them automatically!
      moveIds.add(el.id);
    } else {
      for (const id of nextSel) {
        const item = elements.find((x) => x.id === id);
        if (item?.kind === "note" && !item.groupId) moveIds.add(id);
      }
      moveIds.add(el.id);
    }

    const origins: Record<string, { x: number; y: number }> = {};
    for (const id of moveIds) {
      const item = elements.find((x) => x.id === id);
      if (item) origins[id] = { x: item.x, y: item.y };
    }

    const world = screenToWorld(e.clientX, e.clientY);
    beginDragSession({
      kind: "move",
      startWorldX: world.x,
      startWorldY: world.y,
      ids: Array.from(moveIds),
      origins,
      isGroupMove,
      moved: false,
    });
  };

  const startGroupedNoteDrag = (e: React.PointerEvent, note: WhiteboardElement, groupId: string) => {
    if (e.button !== 0 || toolMode === "pan" || spaceHeld) return;
    const target = e.target as HTMLElement;
    if (target.closest("button, a, input, textarea")) return;
    e.stopPropagation();
    setPendingAssign(null);
    onSelectIds(new Set([note.id]));

    beginDragSession({
      kind: "grouped-note",
      id: note.id,
      groupId,
      title: note.title || "Untitled note",
      color: note.color,
      startClientX: e.clientX,
      startClientY: e.clientY,
      curClientX: e.clientX,
      curClientY: e.clientY,
      moved: false,
      overNoteId: null,
      overGroupId: null,
      outsideGroup: false,
    });
  };

  const startResize = (e: React.PointerEvent, el: WhiteboardElement) => {
    if (e.button !== 0) return;
    e.stopPropagation();
    const world = screenToWorld(e.clientX, e.clientY);
    beginDragSession({
      kind: "resize",
      id: el.id,
      elemKind: el.kind,
      startWorldX: world.x,
      startWorldY: world.y,
      origW: el.w,
      origH: el.h,
      moved: false,
    });
  };

  const selectedFreeNotesCount = useMemo(
    () => freeNotes.filter((n) => selectedIds.has(n.id)).length,
    [freeNotes, selectedIds]
  );

  const gridSize = 24 * viewport.zoom;
  const cursorClass = isPanning
    ? "wb-cursor-grabbing"
    : toolMode === "pan" || spaceHeld
      ? "wb-cursor-grab"
      : "";

  const renderNoteEditor = (n: WhiteboardElement) => (
    <div className="wb-note-edit" onClick={(e) => e.stopPropagation()}>
      <input
        className="wb-note-title-input"
        value={draftTitle}
        onChange={(e) => setDraftTitle(e.target.value)}
        placeholder="Idea title..."
        autoFocus
        onKeyDown={(e) => {
          if (e.key === "Enter" && !e.shiftKey) {
            e.preventDefault();
            saveEdit(n);
          } else if (e.key === "Escape") {
            onEditId(null);
          }
        }}
      />
      <textarea
        className="wb-note-body-input"
        rows={3}
        value={draftBody}
        onChange={(e) => setDraftBody(e.target.value)}
        placeholder="Details, notes, acceptance ideas..."
        onKeyDown={(e) => {
          if (e.key === "Escape") {
            onEditId(null);
          } else if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) {
            e.preventDefault();
            saveEdit(n);
          }
        }}
      />
      <div className="wb-note-edit-foot">
        <div className="wb-swatches">
          {WB_COLORS.map((c) => (
            <button
              key={c.id}
              type="button"
              className={`wb-swatch wb-sw-${c.id}${n.color === c.id ? " on" : ""}`}
              aria-label={`Color ${c.label}`}
              onClick={() => onCommitPatch(n.id, { color: c.id })}
            />
          ))}
        </div>
        <button
          type="button"
          className="btn primary sm wb-note-done-btn"
          onClick={() => saveEdit(n)}
        >
          Done
        </button>
      </div>
    </div>
  );

  return (
    <div
      ref={viewportRef}
      className={`wb-viewport ${cursorClass}`}
      style={{
        backgroundPosition: `${viewport.x}px ${viewport.y}px`,
        backgroundSize: `${gridSize}px ${gridSize}px`,
      }}
      onPointerDown={handleViewportPointerDown}
      onDoubleClick={handleViewportDoubleClick}
    >
      <div
        className="wb-world"
        style={{
          transform: `translate(${viewport.x}px, ${viewport.y}px) scale(${viewport.zoom})`,
        }}
      >
        {/* Groups layer (with aligned CSS grid of numbered notes inside) */}
        {groups.map((g) => {
          const isSelected = selectedIds.has(g.id);
          const isEditing = editingId === g.id;
          const isDropTarget = dropGroupId === g.id;
          const isCollapsed = Boolean(g.collapsed);
          const memberNotes = notesByGroup.get(g.id) ?? [];
          const unlinkedCount = memberNotes.filter((n) => !n.linkedItemNumber).length;
          const linkedItem = g.linkedItemNumber ? itemsByNum.get(g.linkedItemNumber) : undefined;
          const linkedMeta = g.linkedItemNumber
            ? itemTypeIcon(linkedItem?.type ?? g.linkedItemType)
            : null;
          const groupPrompt = pendingAssign?.groupId === g.id ? pendingAssign : null;
          const promptNotes = groupPrompt
            ? groupPrompt.noteIds
                .map((id) => elements.find((e) => e.id === id))
                .filter((e): e is WhiteboardElement => Boolean(e))
            : [];

          return (
            <div
              key={g.id}
              data-group-id={g.id}
              className={`wb-group wb-c-${g.color}${isSelected ? " wb-selected" : ""}${isDropTarget ? " wb-drop-target" : ""}${isCollapsed ? " wb-collapsed" : ""}`}
              style={{
                left: g.x,
                top: g.y,
                width: Math.max(400, g.w),
                minHeight: isCollapsed ? undefined : Math.max(220, g.h),
              }}
              onPointerDown={(e) => {
                if ((e.target as HTMLElement).closest(".wb-group-head")) {
                  startFreeMove(e, g);
                }
              }}
            >
              <div
                className="wb-group-head"
                onDoubleClick={(e) => {
                  e.stopPropagation();
                  beginEdit(g);
                }}
              >
                <div className="wb-group-title-wrap">
                  <button
                    type="button"
                    className="wb-collapse-btn"
                    onClick={(e) => {
                      e.stopPropagation();
                      onCommitPatch(g.id, { collapsed: !isCollapsed });
                    }}
                    title={
                      isCollapsed
                        ? "Expand notes (show full descriptions)"
                        : "Collapse notes (compact title view)"
                    }
                    aria-label={isCollapsed ? "Expand notes" : "Collapse notes"}
                  >
                    <i
                      className={`fa-solid ${isCollapsed ? "fa-chevron-right" : "fa-chevron-down"}`}
                      aria-hidden="true"
                    />
                  </button>
                  <i className="fa-solid fa-layer-group wb-group-icon" aria-hidden="true" />
                  {isEditing ? (
                    <input
                      className="wb-inline-title"
                      value={draftTitle}
                      onChange={(e) => setDraftTitle(e.target.value)}
                      onBlur={() => saveEdit(g)}
                      onKeyDown={(e) => {
                        if (e.key === "Enter") {
                          e.preventDefault();
                          saveEdit(g);
                        } else if (e.key === "Escape") {
                          onEditId(null);
                        }
                      }}
                      autoFocus
                    />
                  ) : (
                    <span className="wb-group-title" title="Double-click to rename">
                      {g.title || "Untitled Group"}
                    </span>
                  )}
                  <span className="wb-count-pill">
                    {memberNotes.length} {memberNotes.length === 1 ? "note" : "notes"}
                  </span>
                  {g.linkedItemNumber && linkedMeta && (
                    <button
                      type="button"
                      className={`wb-link-pill${linkedItem?.status === "done" ? " done" : ""}`}
                      onClick={(e) => {
                        e.stopPropagation();
                        onOpenWorkItem(g.linkedItemNumber!);
                      }}
                      title={
                        linkedItem
                          ? `Open #${linkedItem.number} ${linkedItem.title} (${linkedItem.status})`
                          : `Linked work item #${g.linkedItemNumber}`
                      }
                    >
                      <i className={`${linkedMeta.icon} ${linkedMeta.cls}`} aria-hidden="true" /> #
                      {g.linkedItemNumber}
                    </button>
                  )}
                </div>

                <div className="wb-group-actions">
                  <div className="wb-swatches">
                    {WB_COLORS.map((c) => (
                      <button
                        key={c.id}
                        type="button"
                        className={`wb-swatch wb-sw-${c.id}${g.color === c.id ? " on" : ""}`}
                        aria-label={`Set group color ${c.label}`}
                        title={c.label}
                        onClick={(e) => {
                          e.stopPropagation();
                          onCommitPatch(g.id, { color: c.id });
                        }}
                      />
                    ))}
                  </div>
                  <button
                    type="button"
                    className="btn ghost sm icon"
                    onClick={(e) => {
                      e.stopPropagation();
                      onCreateNoteInGroup(g.id);
                    }}
                    title="Add note to this group"
                    aria-label="Add note to group"
                  >
                    <i className="fa-solid fa-plus" aria-hidden="true" />
                  </button>
                  <button
                    type="button"
                    className="btn primary sm wb-conv-btn"
                    onClick={(e) => {
                      e.stopPropagation();
                      onConvertElement(g);
                    }}
                    title="Convert this group and its notes into Feature / User Story and Tasks"
                  >
                    <i className="fa-solid fa-wand-magic-sparkles" aria-hidden="true" />{" "}
                    {g.linkedItemNumber && unlinkedCount > 0
                      ? `Promote +${unlinkedCount}`
                      : "Create Work Items"}
                  </button>
                  <button
                    type="button"
                    className="btn ghost sm icon"
                    onClick={(e) => {
                      e.stopPropagation();
                      onUngroupGroup(g.id);
                    }}
                    title="Ungroup (remove frame, keep notes)"
                    aria-label="Ungroup"
                  >
                    <i className="fa-solid fa-object-ungroup" aria-hidden="true" />
                  </button>
                  <button
                    type="button"
                    className="btn ghost danger sm icon"
                    onClick={(e) => {
                      e.stopPropagation();
                      onDeleteElement(g);
                    }}
                    title="Delete group"
                    aria-label="Delete group"
                  >
                    <i className="fa-solid fa-trash" aria-hidden="true" />
                  </button>
                </div>
              </div>

              {/* Aligned Grid of Grouped Notes (both Expanded and Compact/Collapsed modes) */}
              {memberNotes.length > 0 ? (
                <div className={`wb-group-grid${isCollapsed ? " compact" : ""}`}>
                  {memberNotes.map((n, idx) => {
                    const noteSelected = selectedIds.has(n.id);
                    const noteEditing = editingId === n.id;
                    const noteDragging = draggingNoteId === n.id;
                    const isReorderTarget = reorderTargetId === n.id;
                    const noteLinkedItem = n.linkedItemNumber
                      ? itemsByNum.get(n.linkedItemNumber)
                      : undefined;
                    const noteLinkedMeta = n.linkedItemNumber
                      ? itemTypeIcon(noteLinkedItem?.type ?? n.linkedItemType)
                      : null;
                    const compactCard = isCollapsed && !noteEditing;

                    return (
                      <div
                        key={n.id}
                        data-group-note-id={n.id}
                        data-parent-group={g.id}
                        className={`wb-note wb-note-in-group wb-c-${n.color}${compactCard ? " wb-note-compact" : ""}${noteSelected ? " wb-selected" : ""}${noteEditing ? " wb-editing" : ""}${noteDragging ? " wb-dragging" : ""}${isReorderTarget ? " wb-reorder-target" : ""}`}
                        onPointerDown={(e) => {
                          if (noteEditing) {
                            e.stopPropagation();
                            return;
                          }
                          startGroupedNoteDrag(e, n, g.id);
                        }}
                        onDoubleClick={(e) => {
                          e.stopPropagation();
                          if (!noteEditing) beginEdit(n);
                        }}
                      >
                        {compactCard ? (
                          <div className="wb-compact-row">
                            <span className="wb-order-num">{idx + 1}.</span>
                            <span className="wb-compact-title" title={n.title || "Untitled note"}>
                              {n.title || <span className="muted">Untitled note</span>}
                            </span>
                            {n.linkedItemNumber && noteLinkedMeta && (
                              <button
                                type="button"
                                className={`wb-link-pill${noteLinkedItem?.status === "done" ? " done" : ""}`}
                                onClick={(e) => {
                                  e.stopPropagation();
                                  onOpenWorkItem(n.linkedItemNumber!);
                                }}
                                title={
                                  noteLinkedItem
                                    ? `Open #${noteLinkedItem.number} ${noteLinkedItem.title}`
                                    : `Linked #${n.linkedItemNumber}`
                                }
                              >
                                <i
                                  className={`${noteLinkedMeta.icon} ${noteLinkedMeta.cls}`}
                                  aria-hidden="true"
                                />{" "}
                                #{n.linkedItemNumber}
                              </button>
                            )}
                            <div className="wb-note-tools">
                              <button
                                type="button"
                                className="wb-mini-btn"
                                disabled={idx === 0}
                                onClick={(e) => {
                                  e.stopPropagation();
                                  shiftNoteOrder(g.id, n.id, -1);
                                }}
                                title="Move earlier"
                                aria-label="Move earlier"
                              >
                                <i className="fa-solid fa-chevron-left" aria-hidden="true" />
                              </button>
                              <button
                                type="button"
                                className="wb-mini-btn"
                                disabled={idx === memberNotes.length - 1}
                                onClick={(e) => {
                                  e.stopPropagation();
                                  shiftNoteOrder(g.id, n.id, 1);
                                }}
                                title="Move later"
                                aria-label="Move later"
                              >
                                <i className="fa-solid fa-chevron-right" aria-hidden="true" />
                              </button>
                              <button
                                type="button"
                                className="wb-mini-btn"
                                onClick={(e) => {
                                  e.stopPropagation();
                                  beginEdit(n);
                                }}
                                title="Edit note"
                                aria-label="Edit note"
                              >
                                <i className="fa-solid fa-pen" aria-hidden="true" />
                              </button>
                              <button
                                type="button"
                                className="wb-mini-btn danger"
                                onClick={(e) => {
                                  e.stopPropagation();
                                  onDeleteElement(n);
                                }}
                                title="Delete note"
                                aria-label="Delete note"
                              >
                                <i className="fa-solid fa-xmark" aria-hidden="true" />
                              </button>
                            </div>
                          </div>
                        ) : (
                          <>
                            <div className="wb-note-top">
                              <div className="wb-note-badges">
                                <span className="wb-order-num">{idx + 1}.</span>
                                {!noteEditing && memberNotes.length > 1 && (
                                  <span className="wb-order-btns">
                                    <button
                                      type="button"
                                      className="wb-mini-btn"
                                      disabled={idx === 0}
                                      onClick={(e) => {
                                        e.stopPropagation();
                                        shiftNoteOrder(g.id, n.id, -1);
                                      }}
                                      title="Move earlier"
                                      aria-label="Move earlier"
                                    >
                                      <i className="fa-solid fa-chevron-left" aria-hidden="true" />
                                    </button>
                                    <button
                                      type="button"
                                      className="wb-mini-btn"
                                      disabled={idx === memberNotes.length - 1}
                                      onClick={(e) => {
                                        e.stopPropagation();
                                        shiftNoteOrder(g.id, n.id, 1);
                                      }}
                                      title="Move later"
                                      aria-label="Move later"
                                    >
                                      <i className="fa-solid fa-chevron-right" aria-hidden="true" />
                                    </button>
                                  </span>
                                )}
                                {n.linkedItemNumber && noteLinkedMeta && (
                                  <button
                                    type="button"
                                    className={`wb-link-pill${noteLinkedItem?.status === "done" ? " done" : ""}`}
                                    onClick={(e) => {
                                      e.stopPropagation();
                                      onOpenWorkItem(n.linkedItemNumber!);
                                    }}
                                    title={
                                      noteLinkedItem
                                        ? `Open #${noteLinkedItem.number} ${noteLinkedItem.title} (${noteLinkedItem.status})`
                                        : `Linked work item #${n.linkedItemNumber}`
                                    }
                                  >
                                    <i
                                      className={`${noteLinkedMeta.icon} ${noteLinkedMeta.cls}`}
                                      aria-hidden="true"
                                    />{" "}
                                    #{n.linkedItemNumber}
                                  </button>
                                )}
                              </div>

                              <div className="wb-note-tools">
                                {!noteEditing && (
                                  <>
                                    <button
                                      type="button"
                                      className="wb-mini-btn"
                                      onClick={(e) => {
                                        e.stopPropagation();
                                        beginEdit(n);
                                      }}
                                      title="Edit note"
                                      aria-label="Edit note"
                                    >
                                      <i className="fa-solid fa-pen" aria-hidden="true" />
                                    </button>
                                    <button
                                      type="button"
                                      className="wb-mini-btn"
                                      onClick={(e) => {
                                        e.stopPropagation();
                                        onConvertElement(n);
                                      }}
                                      title="Create Work Item from this note"
                                      aria-label="Convert note to work item"
                                    >
                                      <i
                                        className="fa-solid fa-arrow-up-right-from-square"
                                        aria-hidden="true"
                                      />
                                    </button>
                                    <button
                                      type="button"
                                      className="wb-mini-btn"
                                      onClick={(e) => {
                                        e.stopPropagation();
                                        onCommitPatch(n.id, {
                                          groupId: "",
                                          x: Math.round(g.x + g.w + 24),
                                          y: Math.round(g.y + idx * 32),
                                        });
                                      }}
                                      title="Detach from group"
                                      aria-label="Detach from group"
                                    >
                                      <i className="fa-solid fa-link-slash" aria-hidden="true" />
                                    </button>
                                    <button
                                      type="button"
                                      className="wb-mini-btn danger"
                                      onClick={(e) => {
                                        e.stopPropagation();
                                        onDeleteElement(n);
                                      }}
                                      title="Delete note"
                                      aria-label="Delete note"
                                    >
                                      <i className="fa-solid fa-xmark" aria-hidden="true" />
                                    </button>
                                  </>
                                )}
                              </div>
                            </div>

                            {noteEditing ? (
                              renderNoteEditor(n)
                            ) : (
                              <>
                                <div className="wb-note-content">
                                  <div className="wb-note-title">
                                    {n.title || (
                                      <span className="muted">Double-click to edit...</span>
                                    )}
                                  </div>
                                  {n.body && <div className="wb-note-body">{n.body}</div>}
                                </div>
                                <div className="wb-note-foot">
                                  <span className="wb-note-author">{n.createdByName || ""}</span>
                                  {noteSelected && (
                                    <div className="wb-swatches">
                                      {WB_COLORS.map((c) => (
                                        <button
                                          key={c.id}
                                          type="button"
                                          className={`wb-swatch wb-sw-${c.id}${n.color === c.id ? " on" : ""}`}
                                          aria-label={`Color ${c.label}`}
                                          onClick={(e) => {
                                            e.stopPropagation();
                                            onCommitPatch(n.id, { color: c.id });
                                          }}
                                        />
                                      ))}
                                    </div>
                                  )}
                                </div>
                              </>
                            )}
                          </>
                        )}
                      </div>
                    );
                  })}
                </div>
              ) : (
                !isDropTarget &&
                !groupPrompt && (
                  <div className="wb-group-empty">
                    Drag sticky notes here, or double-click / click + to add one
                  </div>
                )
              )}

              {isDropTarget && (
                <div className="wb-group-drop-hint">
                  <i className="fa-solid fa-plus" aria-hidden="true" /> Drop to add to "
                  {g.title || "Untitled Group"}"
                </div>
              )}

              {groupPrompt && promptNotes.length > 0 && (
                <div
                  className="wb-group-prompt"
                  onPointerDown={(e) => e.stopPropagation()}
                  onClick={(e) => e.stopPropagation()}
                >
                  <span className="wb-group-prompt-text">
                    <i className="fa-solid fa-layer-group" aria-hidden="true" />{" "}
                    {promptNotes.length === 1 ? (
                      <>
                        Add <strong>"{promptNotes[0].title || "Untitled note"}"</strong> to this
                        group?
                      </>
                    ) : (
                      <>
                        Add <strong>{promptNotes.length} notes</strong> to this group?
                      </>
                    )}
                  </span>
                  <div className="row tight">
                    <button
                      type="button"
                      className="btn primary sm"
                      onClick={confirmPendingAssign}
                    >
                      <i className="fa-solid fa-check" aria-hidden="true" /> Add to group
                    </button>
                    <button type="button" className="btn ghost sm" onClick={cancelPendingAssign}>
                      Keep ungrouped
                    </button>
                  </div>
                </div>
              )}

              <div
                className="wb-resize"
                onPointerDown={(e) => startResize(e, g)}
                title="Drag to resize group (adjusts grid columns)"
              />
            </div>
          );
        })}

        {/* Free (ungrouped) Sticky Notes layer */}
        {freeNotes.map((n) => {
          const isSelected = selectedIds.has(n.id);
          const isEditing = editingId === n.id;
          const linkedItem = n.linkedItemNumber ? itemsByNum.get(n.linkedItemNumber) : undefined;
          const linkedMeta = n.linkedItemNumber
            ? itemTypeIcon(linkedItem?.type ?? n.linkedItemType)
            : null;

          return (
            <div
              key={n.id}
              className={`wb-note wb-c-${n.color}${isSelected ? " wb-selected" : ""}${isEditing ? " wb-editing" : ""}`}
              style={{
                left: n.x,
                top: n.y,
                width: Math.max(isEditing ? 260 : 240, n.w),
                minHeight: Math.max(140, n.h),
              }}
              onPointerDown={(e) => {
                if (isEditing) {
                  e.stopPropagation();
                  return;
                }
                startFreeMove(e, n);
              }}
              onDoubleClick={(e) => {
                e.stopPropagation();
                if (!isEditing) beginEdit(n);
              }}
            >
              <div className="wb-note-top">
                <div className="wb-note-badges">
                  {n.linkedItemNumber && linkedMeta && (
                    <button
                      type="button"
                      className={`wb-link-pill${linkedItem?.status === "done" ? " done" : ""}`}
                      onClick={(e) => {
                        e.stopPropagation();
                        onOpenWorkItem(n.linkedItemNumber!);
                      }}
                      title={
                        linkedItem
                          ? `Open #${linkedItem.number} ${linkedItem.title} (${linkedItem.status})`
                          : `Linked work item #${n.linkedItemNumber}`
                      }
                    >
                      <i className={`${linkedMeta.icon} ${linkedMeta.cls}`} aria-hidden="true" /> #
                      {n.linkedItemNumber}
                    </button>
                  )}
                </div>

                <div className="wb-note-tools">
                  {!isEditing && (
                    <>
                      <button
                        type="button"
                        className="wb-mini-btn"
                        onClick={(e) => {
                          e.stopPropagation();
                          beginEdit(n);
                        }}
                        title="Edit note"
                        aria-label="Edit note"
                      >
                        <i className="fa-solid fa-pen" aria-hidden="true" />
                      </button>
                      <button
                        type="button"
                        className="wb-mini-btn"
                        onClick={(e) => {
                          e.stopPropagation();
                          onConvertElement(n);
                        }}
                        title="Create Work Item from this note"
                        aria-label="Convert note to work item"
                      >
                        <i className="fa-solid fa-arrow-up-right-from-square" aria-hidden="true" />
                      </button>
                      <button
                        type="button"
                        className="wb-mini-btn danger"
                        onClick={(e) => {
                          e.stopPropagation();
                          onDeleteElement(n);
                        }}
                        title="Delete note"
                        aria-label="Delete note"
                      >
                        <i className="fa-solid fa-xmark" aria-hidden="true" />
                      </button>
                    </>
                  )}
                </div>
              </div>

              {isEditing ? (
                renderNoteEditor(n)
              ) : (
                <>
                  <div className="wb-note-content">
                    <div className="wb-note-title">
                      {n.title || <span className="muted">Double-click to edit...</span>}
                    </div>
                    {n.body && <div className="wb-note-body">{n.body}</div>}
                  </div>
                  <div className="wb-note-foot">
                    <span className="wb-note-author">{n.createdByName || ""}</span>
                    {isSelected && (
                      <div className="wb-swatches">
                        {WB_COLORS.map((c) => (
                          <button
                            key={c.id}
                            type="button"
                            className={`wb-swatch wb-sw-${c.id}${n.color === c.id ? " on" : ""}`}
                            aria-label={`Color ${c.label}`}
                            onClick={(e) => {
                              e.stopPropagation();
                              onCommitPatch(n.id, { color: c.id });
                            }}
                          />
                        ))}
                      </div>
                    )}
                  </div>
                </>
              )}

              {!isEditing && (
                <div
                  className="wb-resize"
                  onPointerDown={(e) => startResize(e, n)}
                  title="Drag to resize note"
                />
              )}
            </div>
          );
        })}

        {/* Marquee selection rectangle */}
        {marquee && (
          <div
            className="wb-marquee"
            style={{
              left: marquee.left,
              top: marquee.top,
              width: marquee.width,
              height: marquee.height,
            }}
          />
        )}
      </div>

      {/* Floating ghost when dragging a grouped note to reorder or detach */}
      {dragGhost && (
        <div
          className={`wb-drag-ghost wb-c-${dragGhost.color}`}
          style={{ left: dragGhost.x + 14, top: dragGhost.y + 14 }}
        >
          <strong>{dragGhost.title}</strong>
          <span className="small muted">{dragGhost.hint}</span>
        </div>
      )}

      {/* Empty canvas hint */}
      {elements.length === 0 && (
        <div className="wb-canvas-empty">
          <i className="fa-solid fa-lightbulb" aria-hidden="true" />
          <strong>Start brainstorming</strong>
          <span className="muted small">
            Double-click anywhere to drop a sticky note, or use <code>+ Note</code> and{" "}
            <code>+ Group</code> above.
          </span>
        </div>
      )}

      {/* Floating multi-select action bar (for ungrouped free notes) */}
      {selectedFreeNotesCount >= 2 && (
        <div className="wb-float wb-selection-bar">
          <span className="small muted">{selectedFreeNotesCount} notes selected</span>
          <button type="button" className="btn primary sm" onClick={onGroupSelection}>
            <i className="fa-solid fa-object-group" aria-hidden="true" /> Group{" "}
            {selectedFreeNotesCount} notes
          </button>
          <div className="wb-swatches">
            {WB_COLORS.map((c) => (
              <button
                key={c.id}
                type="button"
                className={`wb-swatch wb-sw-${c.id}`}
                aria-label={`Color selected ${c.label}`}
                title={`Set color to ${c.label}`}
                onClick={() => onColorSelected(c.id)}
              />
            ))}
          </div>
          <button type="button" className="btn ghost danger sm" onClick={onDeleteSelected}>
            <i className="fa-solid fa-trash" aria-hidden="true" /> Delete
          </button>
        </div>
      )}

      {/* Floating zoom controls */}
      <div className="wb-float wb-zoom-bar">
        <button
          type="button"
          className="btn ghost sm icon"
          aria-label="Zoom out"
          title="Zoom out"
          onClick={() =>
            onViewportChange((vp) => ({ ...vp, zoom: clampZoom(vp.zoom / 1.15) }))
          }
        >
          <i className="fa-solid fa-minus" aria-hidden="true" />
        </button>
        <button
          type="button"
          className="btn ghost sm wb-zoom-pct"
          title="Reset to 100%"
          onClick={() => onViewportChange((vp) => ({ ...vp, zoom: 1 }))}
        >
          {Math.round(viewport.zoom * 100)}%
        </button>
        <button
          type="button"
          className="btn ghost sm icon"
          aria-label="Zoom in"
          title="Zoom in"
          onClick={() =>
            onViewportChange((vp) => ({ ...vp, zoom: clampZoom(vp.zoom * 1.15) }))
          }
        >
          <i className="fa-solid fa-plus" aria-hidden="true" />
        </button>
        <button
          type="button"
          className="btn ghost sm"
          title="Fit all items in view (shortcut: 0)"
          onClick={onFitView}
        >
          <i className="fa-solid fa-expand" aria-hidden="true" /> Fit
        </button>
      </div>
    </div>
  );
}
