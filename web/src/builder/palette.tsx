// The block palette, shared by the email designer and the form builder
// (MG-151): sections of items that drag onto the canvas, or add at the end
// on a click.
import { Fragment, type ReactNode } from "react";
import type { LucideIcon } from "lucide-react";

import { startDrag } from "./drag";

/**
 * One thing the palette adds. `item` is what a drag of it carries and what
 * a click adds: the block type, and anything else (a columns layout).
 * Shown as an icon over its label, named "Add <label>"; or, with a `glyph`,
 * as the glyph and `shown`, named `name` for screen readers only. A
 * `disabled` item is greyed (a form's field already on it), and its `note`
 * says why, as its tooltip and after its name ("Add email, already on the
 * form").
 */
export type PaletteItem<N extends { type: string }> = { key: string; item: N; disabled?: boolean; note?: string } & (
  | { icon: LucideIcon; label: string }
  | { glyph: ReactNode; shown: string; name: string }
);

export type PaletteSection<N extends { type: string }> = {
  title: string;
  /** A line under the title on what the section's items do. */
  about: string;
  /** The list's own class, for a section laid out differently. */
  className?: string;
  /** Added to each item's class. */
  itemClassName?: string;
  items: PaletteItem<N>[];
  /** Shown under the items, such as a link to make more of them. */
  footer?: ReactNode;
};

export function Palette<N extends { type: string }>({
  label,
  sections,
  busy,
  setDrag,
  endDrag,
  add,
}: {
  /** The palette's accessible name ("Blocks"). */
  label: string;
  sections: PaletteSection<N>[];
  busy: boolean;
  setDrag: (d: { kind: "new" } & N) => void;
  endDrag: () => void;
  /** Adds an item at the end, on a click. */
  add: (item: N) => void;
}) {
  return (
    <aside className="palette" aria-label={label}>
      {sections.map((section, i) => (
        <Fragment key={section.title}>
          <h2 className={i > 0 ? "palette-section" : undefined}>{section.title}</h2>
          <p className="muted small">{section.about}</p>
          <ul className={section.className}>
            {section.items.map((it) => (
              <li key={it.key}>
                <button
                  type="button"
                  className={`palette-item${section.itemClassName ? ` ${section.itemClassName}` : ""}`}
                  draggable={!busy && !it.disabled}
                  disabled={busy || it.disabled}
                  title={it.note}
                  aria-label={"icon" in it ? `Add ${it.label.toLowerCase()}${it.note ? `, ${it.note}` : ""}` : undefined}
                  onDragStart={(e) => startDrag(e, { kind: "new" as const, ...it.item }, setDrag)}
                  onDragEnd={endDrag}
                  onClick={() => add(it.item)}
                >
                  {"icon" in it ? (
                    <>
                      <it.icon size={20} strokeWidth={1.75} aria-hidden="true" />
                      <span>{it.label}</span>
                    </>
                  ) : (
                    <>
                      {it.glyph}
                      {/* Named in words, shown otherwise. With no aria-label the two needn't match (axe). */}
                      <span className="visually-hidden">{it.name}</span>
                      <span aria-hidden="true">{it.shown}</span>
                    </>
                  )}
                </button>
              </li>
            ))}
          </ul>
          {section.footer && <div className="palette-footer">{section.footer}</div>}
        </Fragment>
      ))}
    </aside>
  );
}
