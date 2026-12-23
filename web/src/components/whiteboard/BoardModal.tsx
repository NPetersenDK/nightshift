import { useState } from "react";
import { Modal } from "../../design/Modal";
import type { Whiteboard } from "../../types";

export function BoardModal({
  board,
  onClose,
  onSubmit,
}: {
  board?: Whiteboard;
  onClose: () => void;
  onSubmit: (data: { name: string; description: string }) => Promise<void>;
}) {
  const [name, setName] = useState(board?.name ?? "");
  const [description, setDescription] = useState(board?.description ?? "");
  const [saving, setSaving] = useState(false);
  const [err, setErr] = useState<string | null>(null);

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (!name.trim()) return;
    setSaving(true);
    setErr(null);
    try {
      await onSubmit({ name: name.trim(), description: description.trim() });
      onClose();
    } catch (ex) {
      setErr(ex instanceof Error ? ex.message : "Failed to save whiteboard");
    } finally {
      setSaving(false);
    }
  }

  return (
    <Modal className="dialog-md">
      <h2>{board ? "Edit Whiteboard" : "New Whiteboard"}</h2>
      <form className="modal-form" onSubmit={(e) => void handleSubmit(e)}>
        {err && <div className="alert err">{err}</div>}
        <label>
          Name
          <input
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder="e.g. Q2 Roadmap Brainstorm"
            required
            autoFocus
          />
        </label>
        <label>
          Description (optional)
          <textarea
            rows={3}
            value={description}
            onChange={(e) => setDescription(e.target.value)}
            placeholder="Topic, workshop goal, or context..."
          />
        </label>
        <div className="row end">
          <button type="button" className="btn ghost" onClick={onClose} disabled={saving}>
            Cancel
          </button>
          <button type="submit" className="btn primary" disabled={saving || !name.trim()}>
            {saving ? "Saving..." : board ? "Save" : "Create Whiteboard"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
