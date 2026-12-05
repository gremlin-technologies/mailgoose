// The full-window editor, shared by the email designer and the form builder
// (MG-151): a bar on top, then the palette, the canvas and the properties
// panel, each scrolling on its own. The app's side menu is hidden while it's
// open (styles.css, ".app:has(.editor)").
import { ArrowLeft, type LucideIcon } from "lucide-react";
import type { CSSProperties, MouseEvent, ReactNode } from "react";
import { Link } from "react-router";

import type { Failure } from "../api/result";
import { FailureNotice } from "../components";
import { nearestZone, zoneKey } from "./drag";
import type { Zone } from "./tree";

export function EditorShell({
  className,
  back,
  backLabel,
  onBack,
  title,
  bar,
  failure,
  notice,
  preview,
  palette,
  properties,
  canvasStyle,
  dragging,
  setOver,
  onDrop,
  deselect,
  children,
}: {
  /** Added to the shell's class, for an editor's own rules. */
  className?: string;
  /** Where the back arrow goes, and its name. */
  back: string;
  backLabel: string;
  /** A click on the back arrow, which can stop it to ask first (unsaved changes). */
  onBack?: (e: MouseEvent<HTMLAnchorElement>) => void;
  title: ReactNode;
  /** The rest of the top bar, after the title: save state, view switch, the primary button. */
  bar: ReactNode;
  failure?: Failure;
  /** Notices of the editor's own, under the bar (a conflict, a warning). */
  notice?: ReactNode;
  /** Shown in place of the palette, canvas and properties (a preview). */
  preview?: ReactNode;
  palette: ReactNode;
  properties: ReactNode;
  /** The canvas's surround, such as an email's background color. */
  canvasStyle?: CSSProperties;
  /** Whether a block is being dragged, so the canvas looks for the nearest zone. */
  dragging: boolean;
  /** The key of the zone a drag is over, or none. */
  setOver: (key?: string) => void;
  /** A drop anywhere on the canvas, at its nearest open zone. */
  onDrop: (zone: Zone) => void;
  /** A click on the canvas's empty space, or Escape. */
  deselect: () => void;
  /** The canvas. */
  children: ReactNode;
}) {
  return (
    <section className={className ? `editor ${className}` : "editor"}>
      <header className="editor-bar">
        <Link to={back} className="editor-back" aria-label={backLabel} title={backLabel} onClick={onBack}>
          <ArrowLeft size={18} aria-hidden="true" />
        </Link>
        <h1>{title}</h1>
        {bar}
      </header>
      {failure && (
        <div className="editor-notice">
          <FailureNotice failure={failure} />
        </div>
      )}
      {notice && <div className="editor-notice">{notice}</div>}
      {preview ? (
        <div className="editor-preview">{preview}</div>
      ) : (
        <div className="editor-body">
          {palette}
          <div
            className="canvas-wrap"
            style={canvasStyle}
            onClick={deselect}
            onKeyDown={(e) => {
              if (e.key !== "Escape") return;
              (document.activeElement as HTMLElement | null)?.blur?.();
              deselect();
            }}
            onDragOver={(e) => {
              if (!dragging) return;
              const zone = nearestZone(e.currentTarget, e.clientX, e.clientY);
              if (!zone) return;
              e.preventDefault();
              setOver(zoneKey(zone));
            }}
            onDragLeave={(e) => {
              if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setOver(undefined);
            }}
            onDrop={(e) => {
              const zone = nearestZone(e.currentTarget, e.clientX, e.clientY);
              if (!zone) return;
              e.preventDefault();
              onDrop(zone);
            }}
          >
            {children}
          </div>
          <aside className="inspector" aria-label="Properties">
            {properties}
          </aside>
        </div>
      )}
    </section>
  );
}

/** One of the views a top bar switches between: its name, icon and short label. */
export type View<M extends string> = { mode: M; label: string; icon: LucideIcon; short: string };

/** The top bar's switch between designing and previews. */
export function ViewSwitch<M extends string>({ views, mode, choose }: { views: readonly View<M>[]; mode: M; choose: (m: M) => void }) {
  return (
    <div className="segmented" role="group" aria-label="View">
      {views.map(({ mode: m, label, icon: Icon, short }) => (
        <button key={m} type="button" aria-label={label} aria-pressed={mode === m} onClick={() => choose(m)}>
          <Icon size={15} aria-hidden="true" />
          {short}
        </button>
      ))}
    </div>
  );
}
