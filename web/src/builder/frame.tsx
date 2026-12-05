// A block on the canvas, shared by the email designer and the form builder
// (MG-151): its selection outline, the tab that names it and drags it, and
// its buttons.
import { ArrowDown, ArrowUp, Copy, GripVertical, Lock, Trash2, type LucideIcon } from "lucide-react";
import { useState, type MouseEvent, type ReactNode } from "react";

import { startDrag } from "./drag";

/** A block's buttons, each of which an editor can leave off a block. */
export type FrameAction = "up" | "down" | "duplicate" | "delete";

/**
 * A block on the canvas. Selected (or hovered), it shows a tab that names it
 * and drags it, and its buttons: move up and down, duplicate, delete. They
 * float above the block, so the canvas keeps its real spacing. A locked block
 * (an email's footer) has only its tab: it can be selected, not moved.
 */
export function BlockFrame<T extends string>({
  id,
  type,
  label,
  busy,
  selected,
  moving,
  select,
  setDrag,
  endDrag,
  locked,
  dragByTab = false,
  hide = {},
  up,
  down,
  duplicate,
  remove,
  deleteLabel = "Delete block",
  children,
}: {
  id: string;
  type: T;
  /** The block's name, on its tab and in its group's name ("Heading block"). */
  label: string;
  busy: boolean;
  selected: boolean;
  moving: boolean;
  select: () => void;
  setDrag: (d: { kind: "move"; id: string; type: T }) => void;
  endDrag: () => void;
  /** A locked block, with the tab's title saying why ("Footer, locked: it stays last"). */
  locked?: { title: string };
  /** Blocks you type on are dragged by their tab, so the mouse can select words. */
  dragByTab?: boolean;
  /** Buttons this block doesn't have. */
  hide?: Partial<Record<FrameAction, boolean>>;
  /** Moves the block one place up; undefined when it can't go up. */
  up?: () => void;
  /** Moves the block one place down; undefined when it can't go down. */
  down?: () => void;
  duplicate?: () => void;
  remove?: () => Promise<boolean>;
  /** The confirming button's words ("Delete with its contents"). */
  deleteLabel?: string;
  children: ReactNode;
}) {
  const [confirming, setConfirming] = useState(false);
  const pick = (e: MouseEvent) => {
    e.stopPropagation();
    select();
  };
  const cls = `canvas-block canvas-block-${type}${selected ? " selected" : ""}${moving ? " moving" : ""}`;
  if (locked) {
    return (
      <div className={`${cls} locked`} role="group" aria-label={`${label} block`} onClick={pick}>
        <div className="block-bar">
          <button type="button" className="block-tab" aria-label={`Edit ${label}`} aria-pressed={selected} title={locked.title} onClick={pick}>
            <Lock size={12} aria-hidden="true" />
            <span aria-hidden="true">{label}</span>
          </button>
        </div>
        {children}
      </div>
    );
  }
  const act = (name: string, Icon: LucideIcon, run: () => void, disabled: boolean) => (
    <button type="button" className="tool" aria-label={name} title={name} disabled={disabled} onClick={run}>
      <Icon size={15} aria-hidden="true" />
    </button>
  );
  const shown = (a: FrameAction) => !hide[a];
  return (
    <div
      className={cls}
      role="group"
      aria-label={`${label} block`}
      onClick={pick}
      draggable={!busy && !dragByTab ? true : undefined}
      onDragStart={(e) => {
        e.stopPropagation();
        startDrag(e, { kind: "move", id, type }, setDrag, e.currentTarget);
      }}
      onDragEnd={endDrag}
    >
      <div className="block-bar" onClick={(e) => e.stopPropagation()}>
        <button
          type="button"
          className="block-tab"
          aria-label={`Edit ${label}`}
          aria-pressed={selected}
          title="Drag to move"
          draggable={!busy}
          onClick={pick}
        >
          <GripVertical size={12} aria-hidden="true" />
          <span aria-hidden="true">{label}</span>
        </button>
        <div className="block-actions">
          {confirming && remove ? (
            <>
              <button
                type="button"
                className="button small danger"
                disabled={busy}
                onClick={async () => {
                  if (await remove()) setConfirming(false);
                }}
              >
                {deleteLabel}
              </button>
              <button type="button" className="button small" onClick={() => setConfirming(false)}>
                Keep
              </button>
            </>
          ) : (
            <>
              {shown("up") && act("Move up", ArrowUp, () => up?.(), busy || !up)}
              {shown("down") && act("Move down", ArrowDown, () => down?.(), busy || !down)}
              {shown("duplicate") && duplicate && act("Duplicate", Copy, duplicate, busy)}
              {shown("delete") && remove && act("Delete", Trash2, () => setConfirming(true), busy)}
            </>
          )}
        </div>
      </div>
      {children}
    </div>
  );
}
