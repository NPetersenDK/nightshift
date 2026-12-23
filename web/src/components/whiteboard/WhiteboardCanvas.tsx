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
  onLocalPatch,
  onCommitPatch,
  onCommitBatch,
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
  onLocalPatch: (patches: WhiteboardElementPatch[]) => void;
  onCommitPatch: (id: string, patch: Omit<WhiteboardElementPatch, "id">) => void;
  onCommitBatch: (patches: WhiteboardElementPatch[]) => void;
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
  });
  cbRef.current = {
    onViewportChange,
    onSelectIds,
    onDraggingChange,
    onLocalPatch,
    onCommitPatch,
    onCommitBatch,
  };

  const groups = useMemo(() => elements.filter((e) => e.kind === "group"), [elements]);
  const notes = useMemo(() => elements.filter((e) => e.kind === "note"), [elements]);
  const notesByGroup = useMemo(() => {
    const m = new Map<string, WhiteboardElement[]>();
    for (const n of notes) {
      if (!n.groupId) continue;
      const arr = m.get(n.groupId);
      if (arr) arr.push(n);
      else m.set(n.groupId, [n]);
    }
    return m;
  }, [notes]);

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

  // Generous hit detection: center point inside group OR >= 30% of note area overlapping group.
  const findEnclosingGroup = useCallback(
    (note: { x: number; y: number; w: number; h: number }): string => {
      const cx = note.x + note.w / 2;
      const cy = note.y + note.h / 2;
      const noteArea = Math.max(1, note.w * note.h);
      const gs = elementsRef.current.filter((e) => e.kind === "group");
      for (let i = gs.length - 1; i >= 0; i--) {
        const g = gs[i];
        if (cx >= g.x && cx <= g.x + g.w && cy >= g.y && cy <= g.y + g.h) {
          return g.id;
        }
        const ox = Math.max(0, Math.min(note.x + note.w, g.x + g.w) - Math.max(note.x, g.x));
        const oy = Math.max(0, Math.min(note.y + note.h, g.y + g.h) - Math.max(note.y, g.y));
        if ((ox * oy) / noteArea >= 0.3) {
          return g.id;
        }
      }
      return "";
    },
    []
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

  // Confirm or cancel pending group assignment prompt
  const confirmPendingAssign = useCallback(() => {
    if (!pendingAssign) return;
    const { groupId, noteIds } = pendingAssign;
    setPendingAssign(null);
    const patches: WhiteboardElementPatch[] = noteIds.map((id) => ({ id, groupId }));
    cbRef.current.onLocalPatch(patches);
    if (patches.length === 1) {
      cbRef.current.onCommitPatch(patches[0].id, { groupId });
    } else if (patches.length > 1) {
      cbRef.current.onCommitBatch(patches);
    }
  }, [pendingAssign]);

  const cancelPendingAssign = useCallback(() => {
    setPendingAssign(null);
  }, []);

  // Keyboard shortcuts for the pending group-assign mini-modal (Enter / Escape)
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
              const targetG = findEnclosingGroup({
                x: Math.round(cur.origins[primary.id].x + dx),
                y: Math.round(cur.origins[primary.id].y + dy),
                w: primary.w,
                h: primary.h,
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
        cbRef.current.onDraggingChange(false);
        if (!cur) return;

        if (cur.kind === "marquee") {
          const minX = Math.min(cur.startWorldX, cur.curWorldX);
          const maxX = Math.max(cur.startWorldX, cur.curWorldX);
          const minY = Math.min(cur.startWorldY, cur.curWorldY);
          const maxY = Math.max(cur.startWorldY, cur.curWorldY);
          if (maxX - minX > 6 || maxY - minY > 6) {
            const hit = new Set<string>();
            for (const el of elementsRef.current) {
              if (el.kind !== "note") continue;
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
            const patch: WhiteboardElementPatch = { id, x: el.x, y: el.y };

            if (!cur.isGroupMove && el.kind === "note") {
              const targetG = findEnclosingGroup(el);
              const prevG = el.groupId ?? "";
              if (!targetG && prevG) {
                // Dragged out of its group -> detach immediately
                patch.groupId = "";
              } else if (targetG && targetG !== prevG) {
                // Dropped into a new group -> save position first and ask user via in-group mini-modal!
                const list = candidateByGroup.get(targetG) ?? [];
                list.push(el.id);
                candidateByGroup.set(targetG, list);
              }
            }
            patches.push(patch);
          }

          if (patches.length === 1) {
            const { id, ...rest } = patches[0];
            cbRef.current.onLocalPatch(patches);
            cbRef.current.onCommitPatch(id, rest);
          } else if (patches.length > 1) {
            cbRef.current.onLocalPatch(patches);
            cbRef.current.onCommitBatch(patches);
          }

          // Prompt inside the target group box if note(s) were dropped into a new group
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
    [screenToWorld, findEnclosingGroup]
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

    if (e.button === 0 && !target.closest(".wb-note, .wb-group-head")) {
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
    const world = screenToWorld(e.clientX, e.clientY);
    onCreateNoteAt(Math.round(world.x - 130), Math.round(world.y - 78));
  };

  const startElementMove = (e: React.PointerEvent, el: WhiteboardElement) => {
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
    let isGroupMove = false;
    if (el.kind === "group") {
      isGroupMove = true;
      moveIds.add(el.id);
      for (const n of notesByGroup.get(el.id) ?? []) {
        moveIds.add(n.id);
      }
    } else {
      for (const id of nextSel) {
        const item = elements.find((x) => x.id === id);
        if (item?.kind === "note") moveIds.add(id);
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

  const selectedNotesCount = useMemo(
    () => elements.filter((e) => e.kind === "note" && selectedIds.has(e.id)).length,
    [elements, selectedIds]
  );

  const gridSize = 24 * viewport.zoom;
  const cursorClass = isPanning
    ? "wb-cursor-grabbing"
    : toolMode === "pan" || spaceHeld
      ? "wb-cursor-grab"
      : "";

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
        {/* Groups layer (rendered underneath notes) */}
        {groups.map((g) => {
          const isSelected = selectedIds.has(g.id);
          const isEditing = editingId === g.id;
          const isDropTarget = dropGroupId === g.id;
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
              className={`wb-group wb-c-${g.color}${isSelected ? " wb-selected" : ""}${isDropTarget ? " wb-drop-target" : ""}`}
              style={{
                left: g.x,
                top: g.y,
                width: Math.max(400, g.w),
                height: Math.max(220, g.h),
              }}
              onPointerDown={(e) => {
                if ((e.target as HTMLElement).closest(".wb-group-head")) {
                  startElementMove(e, g);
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
                        Add <strong>"{promptNotes[0].title || "Untitled note"}"</strong> to this group?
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
                    <button
                      type="button"
                      className="btn ghost sm"
                      onClick={cancelPendingAssign}
                    >
                      Keep ungrouped
                    </button>
                  </div>
                </div>
              )}

              {memberNotes.length === 0 && !isDropTarget && !groupPrompt && (
                <div className="wb-group-empty">
                  Drag sticky notes here, or double-click to add one
                </div>
              )}

              <div
                className="wb-resize"
                onPointerDown={(e) => startResize(e, g)}
                title="Drag to resize group"
              />
            </div>
          );
        })}

        {/* Sticky Notes layer */}
        {notes.map((n) => {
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
                startElementMove(e, n);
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
                      {n.groupId && (
                        <button
                          type="button"
                          className="wb-mini-btn"
                          onClick={(e) => {
                            e.stopPropagation();
                            onCommitPatch(n.id, { groupId: "" });
                          }}
                          title="Detach from group"
                          aria-label="Detach from group"
                        >
                          <i className="fa-solid fa-link-slash" aria-hidden="true" />
                        </button>
                      )}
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
              ) : (
                <div className="wb-note-content">
                  <div className="wb-note-title">
                    {n.title || <span className="muted">Double-click to edit...</span>}
                  </div>
                  {n.body && <div className="wb-note-body">{n.body}</div>}
                </div>
              )}

              {!isEditing && (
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

      {/* Floating multi-select action bar */}
      {selectedNotesCount >= 2 && (
        <div className="wb-float wb-selection-bar">
          <span className="small muted">{selectedNotesCount} notes selected</span>
          <button type="button" className="btn primary sm" onClick={onGroupSelection}>
            <i className="fa-solid fa-object-group" aria-hidden="true" /> Group {selectedNotesCount} notes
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
