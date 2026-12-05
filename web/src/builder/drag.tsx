// Dragging blocks onto a canvas, shared by the email designer and the form
// builder (MG-151). A drag never has to hit a thin target: anywhere over the
// canvas picks the nearest open gap and draws one "Drop here" line there.
import type { DragEvent } from "react";

import type { Drag, Zone } from "./tree";

/** A zone's key: its test id, and how the canvas says which zone a drag is over. */
export const zoneKey = (z: Zone) => `zone-${z.parent ?? "top"}-${z.column ?? "x"}-${z.after ?? "start"}`;

/**
 * The open drop zone nearest a point, so a drag never has to hit a thin
 * target: anywhere over the canvas picks the closest gap between blocks.
 */
export function nearestZone(root: HTMLElement, x: number, y: number): Zone | undefined {
  let best: { zone: Zone; score: number } | undefined;
  for (const el of Array.from(root.querySelectorAll<HTMLElement>(".drop-zone.open"))) {
    const r = el.getBoundingClientRect();
    if (r.width === 0) continue;
    const dx = x < r.left ? r.left - x : x > r.right ? x - r.right : 0;
    const dy = y < r.top ? r.top - y : y > r.bottom ? y - r.bottom : 0;
    // Being outside a column counts for more than being a little further down.
    const score = dy + dx * 3;
    if (!best || score < best.score) best = { zone: JSON.parse(el.dataset.zone ?? "null") as Zone, score };
  }
  return best?.zone;
}

export function startDrag<D extends Drag>(e: DragEvent, d: D, setDrag: (d: D) => void, image?: Element | null) {
  // Firefox starts a drag only once something is set.
  e.dataTransfer?.setData("text/plain", d.kind === "new" ? d.type : d.id);
  if (e.dataTransfer) e.dataTransfer.effectAllowed = d.kind === "new" ? "copy" : "move";
  // Dragging by the handle still shows the whole block under the pointer.
  if (image && e.dataTransfer?.setDragImage) e.dataTransfer.setDragImage(image, 24, 16);
  setDrag(d);
}

/**
 * A place between blocks that a drag can drop on, drawn as a line when it's
 * the nearest one. It takes no room, so nothing moves under the pointer.
 * Mouse only: each block's buttons do the same by keyboard.
 */
export function DropZone<D extends Drag>({
  zone,
  drag,
  accepts,
  over,
  setOver,
  onDrop,
  fill = false,
  empty = "Drop blocks here",
}: {
  zone: Zone;
  drag?: D;
  /** Whether the drag may drop here (the editor's own rules). */
  accepts: (drag: D, zone: Zone) => boolean;
  over?: string;
  setOver: (key?: string) => void;
  onDrop: (z: Zone) => void;
  /** An empty list's zone covers the whole list (an email's empty column). */
  fill?: boolean;
  /** What a filled zone says. */
  empty?: string;
}) {
  const key = zoneKey(zone);
  const ok = drag !== undefined && accepts(drag, zone);
  return (
    <div
      className={`drop-zone${fill ? " fill" : ""}${ok ? " open" : ""}${over === key && ok ? " over" : ""}`}
      data-testid={key}
      data-zone={JSON.stringify(zone)}
      aria-hidden="true"
      onDragOver={(e) => {
        if (!ok) return;
        e.preventDefault();
        e.stopPropagation();
        setOver(key);
      }}
      onDrop={(e) => {
        e.preventDefault();
        e.stopPropagation();
        onDrop(zone);
      }}
    >
      {fill && <span className="canvas-empty">{empty}</span>}
    </div>
  );
}
