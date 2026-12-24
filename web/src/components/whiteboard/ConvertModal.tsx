import { useMemo, useState } from "react";
import { api } from "../../api";
import { Modal } from "../../design/Modal";
import type {
  ConvertWhiteboardItemSpec,
  ConvertWhiteboardResponse,
  ItemPriority,
  ItemType,
  Sprint,
  WhiteboardElement,
  WorkItem,
} from "../../types";

type ParentMode = "feature" | "story" | "existing";

interface ChildDraft {
  sourceElementId: string;
  included: boolean;
  alreadyLinkedNumber?: number;
  title: string;
  description: string;
  type: ItemType;
  priority: ItemPriority;
}

export function ConvertModal({
  teamId,
  boardId,
  target,
  groupNotes,
  allItems,
  sprints,
  repos,
  onClose,
  onConverted,
}: {
  teamId: string;
  boardId: string;
  target: WhiteboardElement;
  groupNotes: WhiteboardElement[];
  allItems: WorkItem[];
  sprints: Sprint[];
  repos: string[];
  onClose: () => void;
  onConverted: (res: ConvertWhiteboardResponse) => void;
}) {
  const isGroup = target.kind === "group";
  const existingLinkedParent = useMemo(
    () =>
      target.linkedItemNumber
        ? allItems.find((i) => i.number === target.linkedItemNumber)
        : undefined,
    [target.linkedItemNumber, allItems]
  );

  // For group conversion
  const [parentMode, setParentMode] = useState<ParentMode>(() => {
    if (isGroup && existingLinkedParent && (existingLinkedParent.type === "feature" || existingLinkedParent.type === "story")) {
      return "existing";
    }
    return "story";
  });

  // For single-note conversion
  const [singleType, setSingleType] = useState<ItemType>("task");

  const [title, setTitle] = useState(target.title || (isGroup ? "New Group" : "New Idea"));
  const [description, setDescription] = useState(target.body ?? "");
  const [ac, setAc] = useState("");
  const [priority, setPriority] = useState<ItemPriority>("medium");
  const [sprintId, setSprintId] = useState(() => sprints.find((s) => s.status === "active")?.id ?? "");
  const [parentNumber, setParentNumber] = useState<string>("");
  const [keepOpen, setKeepOpen] = useState(true);
  const [selRepos, setSelRepos] = useState<string[]>([]);

  const [children, setChildren] = useState<ChildDraft[]>(() => {
    const defaultChildType: ItemType =
      existingLinkedParent?.type === "feature" ? "story" : "task";
    return groupNotes.map((n) => ({
      sourceElementId: n.id,
      included: !n.linkedItemNumber,
      alreadyLinkedNumber: n.linkedItemNumber,
      title: n.title || (n.body ? n.body.split("\n")[0].slice(0, 80) : "Untitled note"),
      description: n.body ?? "",
      type: defaultChildType,
      priority: "medium",
    }));
  });

  const [submitting, setSubmitting] = useState(false);
  const [err, setErr] = useState<string | null>(null);

  const features = useMemo(() => allItems.filter((i) => i.type === "feature"), [allItems]);
  const parentCandidates = useMemo(() => {
    if (isGroup) return features;
    if (singleType === "story") return features;
    if (singleType === "task" || singleType === "bug") {
      return allItems.filter((i) => i.type === "story" || i.type === "feature");
    }
    return [];
  }, [isGroup, singleType, allItems, features]);

  const effectiveParentType: ItemType = isGroup
    ? parentMode === "existing"
      ? existingLinkedParent?.type ?? "story"
      : parentMode
    : singleType;

  const allowedChildTypes: ItemType[] =
    effectiveParentType === "feature" ? ["story", "task", "bug"] : ["task", "bug"];

  function switchParentMode(next: ParentMode) {
    setParentMode(next);
    const nextParentType: ItemType =
      next === "existing" ? existingLinkedParent?.type ?? "story" : next;
    const defaultChild: ItemType = nextParentType === "feature" ? "story" : "task";
    setChildren((prev) =>
      prev.map((ch) => ({
        ...ch,
        type:
          nextParentType === "story" && ch.type === "story"
            ? "task"
            : nextParentType === "feature" && !ch.alreadyLinkedNumber
              ? defaultChild
              : ch.type,
      }))
    );
  }

  function setAllChildrenType(nextType: ItemType) {
    setChildren((prev) => prev.map((ch) => ({ ...ch, type: nextType })));
  }

  function updateChild(id: string, patch: Partial<ChildDraft>) {
    setChildren((prev) => prev.map((ch) => (ch.sourceElementId === id ? { ...ch, ...patch } : ch)));
  }

  const includedChildren = children.filter((c) => c.included);

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setErr(null);

    if (!isGroup) {
      if (!title.trim()) {
        setErr("Title is required.");
        return;
      }
      setSubmitting(true);
      try {
        const res = await api.convertWhiteboard(teamId, boardId, {
          parent: {
            sourceElementId: target.id,
            type: singleType,
            parentNumber: singleType === "feature" ? 0 : parentNumber ? Number(parentNumber) : 0,
            sprintId: singleType === "feature" ? "" : sprintId,
            title: title.trim(),
            description: description.trim(),
            acceptanceCriteria: singleType === "feature" ? "" : ac.trim(),
            priority,
            keepOpen: singleType === "feature" ? keepOpen : false,
            repos: selRepos,
          },
        });
        onConverted(res);
      } catch (ex) {
        setErr(ex instanceof Error ? ex.message : "Failed to create work item");
      } finally {
        setSubmitting(false);
      }
      return;
    }

    // Group conversion
    if (parentMode === "existing") {
      if (!existingLinkedParent) {
        setErr("Linked parent item no longer exists.");
        return;
      }
      if (includedChildren.length === 0) {
        setErr("Select at least one note to create under the existing item.");
        return;
      }
    } else if (!title.trim()) {
      setErr("Title is required.");
      return;
    }

    for (const ch of includedChildren) {
      if (!ch.title.trim()) {
        setErr("Every selected note must have a title.");
        return;
      }
    }

    setSubmitting(true);
    try {
      const childSpecs: ConvertWhiteboardItemSpec[] = includedChildren.map((ch) => ({
        sourceElementId: ch.sourceElementId,
        type: ch.type,
        sprintId,
        title: ch.title.trim(),
        description: ch.description.trim(),
        priority: ch.priority,
        repos: selRepos,
      }));

      const payload =
        parentMode === "existing" && existingLinkedParent
          ? {
              existingParentNumber: existingLinkedParent.number,
              children: childSpecs,
            }
          : {
              parent: {
                sourceElementId: target.id,
                type: parentMode as ItemType,
                parentNumber: parentMode === "story" && parentNumber ? Number(parentNumber) : 0,
                sprintId: parentMode === "feature" ? "" : sprintId,
                title: title.trim(),
                description: description.trim(),
                acceptanceCriteria: parentMode === "story" ? ac.trim() : "",
                priority,
                keepOpen: parentMode === "feature" ? keepOpen : false,
                repos: selRepos,
              },
              children: childSpecs,
            };

      const res = await api.convertWhiteboard(teamId, boardId, payload);
      onConverted(res);
    } catch (ex) {
      setErr(ex instanceof Error ? ex.message : "Failed to convert group");
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <Modal className="dialog-lg">
      <form className="stack" onSubmit={(e) => void submit(e)}>
        <div className="row between wrap">
          <div>
            <h2>
              <i className="fa-solid fa-wand-magic-sparkles" aria-hidden="true" />{" "}
              {isGroup ? "Create Work Items from Group" : "Create Work Item from Note"}
            </h2>
            <p className="muted small">
              {isGroup
                ? "Promote this brainstorm group into a Feature or User Story with linked child items."
                : "Promote this sticky note into a Work Item on your team's Backlog or Board."}
            </p>
          </div>
          <button type="button" className="btn ghost sm icon" onClick={onClose} aria-label="Close">
            <i className="fa-solid fa-xmark" aria-hidden="true" />
          </button>
        </div>

        {err && <div className="alert err">{err}</div>}

        {isGroup ? (
          <div className="wb-conv-modes">
            <button
              type="button"
              className={`btn choice${parentMode === "story" ? " on" : ""}`}
              onClick={() => switchParentMode("story")}
            >
              <i className="fa-solid fa-book-open story-icon" aria-hidden="true" />
              <b>User Story + Tasks</b>
              <span className="choice-hint">Group becomes a User Story; notes become Tasks or Bugs</span>
            </button>
            <button
              type="button"
              className={`btn choice${parentMode === "feature" ? " on" : ""}`}
              onClick={() => switchParentMode("feature")}
            >
              <i className="fa-solid fa-trophy feature-icon" aria-hidden="true" />
              <b>Feature + Stories / Tasks</b>
              <span className="choice-hint">Group becomes a Feature; notes become Stories or Tasks</span>
            </button>
            {existingLinkedParent && (
              <button
                type="button"
                className={`btn choice${parentMode === "existing" ? " on" : ""}`}
                onClick={() => switchParentMode("existing")}
              >
                <i className="fa-solid fa-link" aria-hidden="true" />
                <b>Attach to #{existingLinkedParent.number}</b>
                <span className="choice-hint">
                  Add selected notes under existing {existingLinkedParent.type} "{existingLinkedParent.title}"
                </span>
              </button>
            )}
          </div>
        ) : (
          <div className="grid2">
            <label>
              Work Item Type
              <select value={singleType} onChange={(e) => setSingleType(e.target.value as ItemType)}>
                <option value="task">Task</option>
                <option value="story">User Story</option>
                <option value="feature">Feature</option>
                <option value="bug">Bug</option>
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
        )}

        {(!isGroup || parentMode !== "existing") && (
          <div className="wi-section">
            <div className="row between wrap">
              <strong>
                {isGroup
                  ? parentMode === "feature"
                    ? "Parent Feature"
                    : "Parent User Story"
                  : "Work Item Details"}
              </strong>
              {target.linkedItemNumber && (
                <span className="badge warn">
                  Already linked to #{target.linkedItemNumber} (creating new will replace the link)
                </span>
              )}
            </div>
            <label>
              Title
              <input value={title} onChange={(e) => setTitle(e.target.value)} required autoFocus />
            </label>
            <label>
              Description
              <textarea
                rows={3}
                value={description}
                onChange={(e) => setDescription(e.target.value)}
                placeholder="Optional description..."
              />
            </label>
            {effectiveParentType === "story" && (
              <label>
                Acceptance Criteria (optional)
                <textarea
                  rows={2}
                  value={ac}
                  onChange={(e) => setAc(e.target.value)}
                  placeholder="- [ ] Criteria..."
                />
              </label>
            )}
            <div className="grid3">
              {isGroup && (
                <label>
                  Priority
                  <select value={priority} onChange={(e) => setPriority(e.target.value as ItemPriority)}>
                    <option value="low">Low</option>
                    <option value="medium">Medium</option>
                    <option value="high">High</option>
                    <option value="critical">Critical</option>
                  </select>
                </label>
              )}
              {(effectiveParentType !== "feature" || isGroup) && (
                <label>
                  {isGroup && parentMode === "feature" ? "Sprint (for child items)" : "Sprint"}
                  <select value={sprintId} onChange={(e) => setSprintId(e.target.value)}>
                    <option value="">Backlog</option>
                    {sprints.map((sp) => (
                      <option key={sp.id} value={sp.id}>
                        {sp.name} ({sp.status})
                      </option>
                    ))}
                  </select>
                </label>
              )}
              {effectiveParentType !== "feature" && parentCandidates.length > 0 && (
                <label>
                  Parent ({effectiveParentType === "story" ? "Feature" : "Story / Feature"})
                  <select value={parentNumber} onChange={(e) => setParentNumber(e.target.value)}>
                    <option value="">None</option>
                    {parentCandidates.map((p) => (
                      <option key={p.number} value={p.number}>
                        #{p.number} [{p.type}] {p.title}
                      </option>
                    ))}
                  </select>
                </label>
              )}
            </div>
            {effectiveParentType === "feature" && (
              <label className="checkbox">
                <input type="checkbox" checked={keepOpen} onChange={(e) => setKeepOpen(e.target.checked)} />
                Keep open (never auto-close when child items finish)
              </label>
            )}
            {repos.length > 0 && (
              <div className="wi-group">
                <span className="wi-label">Repositories</span>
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
              </div>
            )}
          </div>
        )}

        {isGroup && parentMode === "existing" && (
          <div className="wi-section">
            <div className="grid2">
              <label>
                Sprint (for new child items)
                <select value={sprintId} onChange={(e) => setSprintId(e.target.value)}>
                  <option value="">Backlog</option>
                  {sprints.map((sp) => (
                    <option key={sp.id} value={sp.id}>
                      {sp.name} ({sp.status})
                    </option>
                  ))}
                </select>
              </label>
              {repos.length > 0 && (
                <div className="wi-group">
                  <span className="wi-label">Repositories (optional override)</span>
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
                </div>
              )}
            </div>
          </div>
        )}

        {isGroup && (
          <div className="wi-group">
            <div className="row between wrap">
              <strong>
                Child Items from Notes ({includedChildren.length} of {children.length} selected)
              </strong>
              {children.length > 0 && (
                <div className="row tight wrap">
                  {allowedChildTypes.includes("story") && (
                    <button
                      type="button"
                      className="btn ghost sm"
                      onClick={() => setAllChildrenType("story")}
                    >
                      All Stories
                    </button>
                  )}
                  <button
                    type="button"
                    className="btn ghost sm"
                    onClick={() => setAllChildrenType("task")}
                  >
                    All Tasks
                  </button>
                  <button
                    type="button"
                    className="btn ghost sm"
                    onClick={() =>
                      setChildren((prev) => prev.map((ch) => ({ ...ch, included: true })))
                    }
                  >
                    Select all
                  </button>
                  <button
                    type="button"
                    className="btn ghost sm"
                    onClick={() =>
                      setChildren((prev) => prev.map((ch) => ({ ...ch, included: false })))
                    }
                  >
                    None
                  </button>
                </div>
              )}
            </div>

            {children.length === 0 ? (
              <div className="wi-empty">
                No sticky notes inside this group yet. You can still create the parent {effectiveParentType} now.
              </div>
            ) : (
              <div className="wb-conv-list">
                {children.map((ch, idx) => (
                  <div key={ch.sourceElementId} className={`wb-conv-row${ch.included ? "" : " muted-row"}`}>
                    <div className="wb-conv-check-col">
                      <input
                        type="checkbox"
                        aria-label={`Include ${ch.title || "note"}`}
                        checked={ch.included}
                        onChange={(e) =>
                          updateChild(ch.sourceElementId, { included: e.target.checked })
                        }
                      />
                      <span className="wb-order-num">{idx + 1}.</span>
                    </div>
                    <div className="wb-conv-fields">
                      <div className="wb-conv-top">
                        <input
                          className="wb-conv-title"
                          value={ch.title}
                          disabled={!ch.included}
                          onChange={(e) =>
                            updateChild(ch.sourceElementId, { title: e.target.value })
                          }
                          placeholder="Child item title..."
                        />
                        {ch.alreadyLinkedNumber && (
                          <span className="badge ok nowrap">Linked #{ch.alreadyLinkedNumber}</span>
                        )}
                        <select
                          className="wb-conv-select"
                          aria-label="Child item type"
                          value={ch.type}
                          disabled={!ch.included}
                          onChange={(e) =>
                            updateChild(ch.sourceElementId, { type: e.target.value as ItemType })
                          }
                        >
                          {allowedChildTypes.map((t) => (
                            <option key={t} value={t}>
                              {t === "story" ? "Story" : t === "bug" ? "Bug" : "Task"}
                            </option>
                          ))}
                        </select>
                        <select
                          className="wb-conv-select"
                          aria-label="Child priority"
                          value={ch.priority}
                          disabled={!ch.included}
                          onChange={(e) =>
                            updateChild(ch.sourceElementId, {
                              priority: e.target.value as ItemPriority,
                            })
                          }
                        >
                          <option value="low">Low</option>
                          <option value="medium">Medium</option>
                          <option value="high">High</option>
                          <option value="critical">Critical</option>
                        </select>
                      </div>
                      {ch.included && (
                        <textarea
                          rows={2}
                          className="wb-conv-desc"
                          value={ch.description}
                          onChange={(e) =>
                            updateChild(ch.sourceElementId, { description: e.target.value })
                          }
                          placeholder="Optional description..."
                        />
                      )}
                    </div>
                  </div>
                ))}
              </div>
            )}
          </div>
        )}

        <div className="row between wrap">
          <span className="muted small">
            {isGroup
              ? parentMode === "existing"
                ? `Will create ${includedChildren.length} item(s) under #${existingLinkedParent?.number}.`
                : `Will create 1 ${parentMode} and ${includedChildren.length} child item(s).`
              : `Will create 1 ${singleType}.`}
          </span>
          <div className="row tight">
            <button type="button" className="btn ghost" onClick={onClose} disabled={submitting}>
              Cancel
            </button>
            <button type="submit" className="btn primary" disabled={submitting}>
              <i className="fa-solid fa-check" aria-hidden="true" />{" "}
              {submitting ? "Creating..." : "Create Work Items"}
            </button>
          </div>
        </div>
      </form>
    </Modal>
  );
}
