// A small popup menu for the automation builder (MG-146): the + buttons'
// step kinds and each card's Move up, Move down and Delete. A button opens
// it; it follows the ARIA menu button pattern: focus goes to its first item,
// Up and Down (and Home and End) move between items, Enter or a click picks
// one, and Escape, Tab or a click outside closes it and gives focus back to
// the button. It's drawn over the page (a portal), so the chart's frame and
// zoom never clip or scale it.
import { useCallback, useEffect, useId, useLayoutEffect, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { createPortal } from "react-dom";

export type MenuItem = {
  label: string;
  /** A line under the label. */
  about?: string;
  /** Shown, but can't be picked; about then says why. */
  disabled?: boolean;
  /** Danger items (Delete) read in the danger color. */
  danger?: boolean;
  onSelect: () => void;
};

const menuWidth = 256;

export function MenuButton({
  label,
  className,
  items,
  children,
  menuLabel = label,
}: {
  /** The button's accessible name. */
  label: string;
  className: string;
  items: MenuItem[];
  children: ReactNode;
  /** The menu's name; the button's by default. */
  menuLabel?: string;
}) {
  const [open, setOpen] = useState(false);
  const [pos, setPos] = useState<{ top: number; left: number }>({ top: 0, left: 0 });
  const button = useRef<HTMLButtonElement>(null);
  const menu = useRef<HTMLDivElement>(null);
  const id = useId();

  const place = useCallback(() => {
    const r = button.current?.getBoundingClientRect();
    if (!r) return;
    const left = Math.max(8, Math.min(r.left + r.width / 2 - menuWidth / 2, window.innerWidth - menuWidth - 8));
    // Below the button when it fits, else above it, else as low as the
    // window allows: a + near the bottom of the window never opens a menu
    // that runs off the screen, where nothing could scroll it into view.
    const height = menu.current?.offsetHeight ?? 0;
    const room = window.innerHeight - 8;
    let top = r.bottom + 4;
    if (top + height > room) top = r.top - 4 - height >= 8 ? r.top - 4 - height : Math.max(8, room - height);
    setPos({ top, left });
  }, []);

  const close = useCallback((refocus: boolean) => {
    setOpen(false);
    if (refocus) button.current?.focus();
  }, []);

  useLayoutEffect(() => {
    if (!open) return;
    place();
    menu.current?.querySelector<HTMLElement>('[role="menuitem"]:not([aria-disabled="true"])')?.focus();
  }, [open, place]);

  useEffect(() => {
    if (!open) return;
    const outside = (e: MouseEvent) => {
      const t = e.target as Node;
      if (menu.current?.contains(t) || button.current?.contains(t)) return;
      close(false);
    };
    window.addEventListener("mousedown", outside);
    window.addEventListener("resize", place);
    window.addEventListener("scroll", place, true);
    return () => {
      window.removeEventListener("mousedown", outside);
      window.removeEventListener("resize", place);
      window.removeEventListener("scroll", place, true);
    };
  }, [open, close, place]);

  function onMenuKey(e: KeyboardEvent<HTMLDivElement>) {
    const all = Array.from(menu.current?.querySelectorAll<HTMLElement>('[role="menuitem"]') ?? []);
    const at = all.indexOf(document.activeElement as HTMLElement);
    const go = (i: number) => all[(i + all.length) % all.length]?.focus();
    switch (e.key) {
      case "ArrowDown":
        e.preventDefault();
        return go(at + 1);
      case "ArrowUp":
        e.preventDefault();
        return go(at - 1);
      case "Home":
        e.preventDefault();
        return go(0);
      case "End":
        e.preventDefault();
        return go(all.length - 1);
      case "Escape":
      case "Tab":
        e.preventDefault();
        e.stopPropagation();
        return close(true);
    }
  }

  function pick(item: MenuItem) {
    if (item.disabled) return;
    close(true);
    item.onSelect();
  }

  return (
    <>
      <button
        ref={button}
        type="button"
        className={className}
        aria-label={label}
        aria-haspopup="menu"
        aria-expanded={open}
        aria-controls={open ? id : undefined}
        onClick={() => (open ? close(false) : setOpen(true))}
        onKeyDown={(e) => {
          if (e.key === "ArrowDown" && !open) {
            e.preventDefault();
            e.stopPropagation();
            setOpen(true);
          }
        }}
      >
        {children}
      </button>
      {open &&
        createPortal(
          <div
            ref={menu}
            id={id}
            className="menu"
            role="menu"
            aria-label={menuLabel}
            style={{ top: pos.top, left: pos.left, width: menuWidth }}
            onKeyDown={onMenuKey}
          >
            {items.map((item) => (
              <MenuRow key={item.label} item={item} onPick={() => pick(item)} />
            ))}
          </div>,
          // Inside the page's main landmark, so nothing on the page sits outside one.
          document.querySelector("main") ?? document.body,
        )}
    </>
  );
}

function MenuRow({ item, onPick }: { item: MenuItem; onPick: () => void }) {
  // The item's name is its label alone, and the line under it describes it.
  // The line sits beside the button, not in it, so the button's visible text
  // is its whole name; the button's ::after covers the row, so a click on the
  // line still picks the item.
  const aboutId = useId();
  return (
    <div role="none" className={["menu-row", item.danger ? "danger" : ""].filter(Boolean).join(" ")}>
      <button
        type="button"
        role="menuitem"
        tabIndex={-1}
        className="menu-item"
        aria-disabled={item.disabled || undefined}
        aria-describedby={item.about ? aboutId : undefined}
        onClick={onPick}
      >
        {item.label}
      </button>
      {item.about && (
        <span id={aboutId} className="menu-about">
          {item.about}
        </span>
      )}
    </div>
  );
}
