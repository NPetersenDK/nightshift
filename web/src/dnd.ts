import { useState } from "react";
import type { DragEvent } from "react";

// useDragBetween drags an item from one bucket (e.g. a team) to another.
export function useDragBetween<B, I>(onMove: (from: { bucket: B; item: I }, to: B) => void) {
  const [dragging, setDragging] = useState<{ bucket: B; item: I } | null>(null);
  const [over, setOver] = useState<B | null>(null);

  const clear = () => {
    setDragging(null);
    setOver(null);
  };

  return {
    itemProps: (bucket: B, item: I) => ({
      draggable: true,
      className: dragging?.bucket === bucket && dragging.item === item ? "dragging" : "",
      onDragStart: (e: DragEvent) => {
        e.dataTransfer.effectAllowed = "move";
        setDragging({ bucket, item });
      },
      onDragEnd: clear,
    }),
    bucketProps: (bucket: B) => {
      const incoming = dragging !== null && dragging.bucket !== bucket;
      return {
        "data-over": incoming && over === bucket ? "" : undefined,
        onDragOver: (e: DragEvent) => {
          if (!incoming) return;
          e.preventDefault();
          if (over !== bucket) setOver(bucket);
        },
        onDragLeave: (e: DragEvent) => {
          // Fires for child elements too; ignore those.
          if (e.currentTarget.contains(e.relatedTarget as Node)) return;
          setOver((b) => (b === bucket ? null : b));
        },
        onDrop: (e: DragEvent) => {
          if (!incoming || !dragging) return;
          e.preventDefault();
          const from = dragging;
          clear();
          onMove(from, bucket);
        },
      };
    },
  };
}
