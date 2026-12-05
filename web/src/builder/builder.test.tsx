// The shared builder parts (MG-151), on a flat list shaped like a form's:
// email, names, a text block, and a button that stays last. The email
// designer's own tests cover them nested, with columns.
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Heading, Type } from "lucide-react";
import { useState } from "react";
import { MemoryRouter } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";

import { DropZone, nearestZone, zoneKey } from "./drag";
import { NumberField } from "./fields";
import { BlockFrame } from "./frame";
import { RichText } from "./inline";
import { Palette, type PaletteSection } from "./palette";
import { EditorShell } from "./shell";
import { isNoop, locate, placeOf, zoneDown, zoneUp, type Drag, type Shape, type Zone } from "./tree";

afterEach(cleanup);

type ItemType = "email" | "heading" | "text" | "button";
type Item = { id: string; type: ItemType };
type New = { type: "heading" | "text" };
type FormDrag = Drag<New, ItemType>;

const labels: Record<ItemType, string> = { email: "Email", heading: "Heading", text: "Text", button: "Button" };
const shape: Shape<Item> = { last: (b) => b.type === "button" };
const top = (after: string | null): Zone => ({ parent: null, column: null, after });

const starting: Item[] = [
  { id: "a", type: "email" },
  { id: "b", type: "heading" },
  { id: "c", type: "text" },
  { id: "z", type: "button" },
];

/** The list with id moved to zone, as an editor's save would leave it. */
function moved(list: Item[], id: string, zone: Zone): Item[] {
  const item = list.find((b) => b.id === id)!;
  const rest = list.filter((b) => b.id !== id);
  rest.splice(zone.after ? rest.findIndex((b) => b.id === zone.after) + 1 : 0, 0, item);
  return rest;
}

const sections: PaletteSection<New>[] = [
  {
    title: "Content",
    about: "Drag one onto the form, or click to add it at the end.",
    items: [
      { key: "heading", item: { type: "heading" }, icon: Heading, label: "Heading" },
      { key: "text", item: { type: "text" }, icon: Type, label: "Text" },
    ],
  },
];

/** A small editor on the shared parts: the button is locked last, the email block can't be deleted. */
function Editor({ added, onMove }: { added: (n: New, zone?: Zone) => void; onMove?: (id: string, zone: Zone) => void }) {
  const [blocks, setBlocks] = useState(starting);
  const [drag, setDrag] = useState<FormDrag>();
  const [over, setOver] = useState<string>();
  const [selected, setSelected] = useState<string>();
  const endDrag = () => {
    setDrag(undefined);
    setOver(undefined);
  };
  const accepts = (d: FormDrag, z: Zone) => d.kind === "new" || !isNoop(blocks, d.id, z, shape);
  const move = (id: string, zone: Zone) => {
    onMove?.(id, zone);
    setBlocks((list) => moved(list, id, zone));
  };
  const drop = (zone: Zone) => {
    const d = drag;
    endDrag();
    if (!d || !accepts(d, zone)) return;
    if (d.kind === "new") added({ type: d.type }, zone);
    else move(d.id, zone);
  };
  const zoneProps = { drag, accepts, over, setOver, onDrop: drop };
  return (
    <MemoryRouter>
      <EditorShell
        back="/forms"
        backLabel="Back to forms"
        title="Newsletter"
        bar={null}
        palette={<Palette label="Blocks" sections={sections} busy={false} setDrag={setDrag} endDrag={endDrag} add={(n) => added(n)} />}
        properties={<p>{selected ? `Selected ${selected}` : "Form settings"}</p>}
        dragging={!!drag}
        setOver={setOver}
        onDrop={drop}
        deselect={() => setSelected(undefined)}
      >
        <div className={`canvas${drag ? " dragging" : ""}`} role="list" aria-label="Form content">
          <DropZone zone={top(null)} {...zoneProps} />
          {blocks.map((b) => {
            const up = zoneUp(blocks, b.id, shape);
            const down = zoneDown(blocks, b.id, shape);
            return (
              <div key={b.id} role="listitem">
                <BlockFrame
                  id={b.id}
                  type={b.type}
                  label={labels[b.type]}
                  busy={false}
                  selected={selected === b.id}
                  moving={drag?.kind === "move" && drag.id === b.id}
                  select={() => setSelected(b.id)}
                  setDrag={setDrag}
                  endDrag={endDrag}
                  locked={b.type === "button" ? { title: "Button, locked: it stays last" } : undefined}
                  hide={b.type === "email" ? { delete: true, duplicate: true } : undefined}
                  up={up && (() => move(b.id, up))}
                  down={down && (() => move(b.id, down))}
                  duplicate={() => added({ type: b.type as New["type"] }, top(b.id))}
                  remove={async () => true}
                >
                  <p>{labels[b.type]} here</p>
                </BlockFrame>
                {b.type !== "button" && <DropZone zone={top(b.id)} {...zoneProps} />}
              </div>
            );
          })}
        </div>
      </EditorShell>
    </MemoryRouter>
  );
}

const order = () =>
  within(screen.getByRole("list", { name: "Form content" }))
    .getAllByRole("group")
    .map((g) => g.getAttribute("aria-label"));

/** Puts each drop zone on its own line: y = 100 for the first, 200 for the next, and so on. */
function layOutZones() {
  vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
    const zones = Array.from(document.querySelectorAll(".drop-zone"));
    const i = zones.indexOf(this);
    const y = i < 0 ? 0 : (i + 1) * 100;
    const width = i < 0 ? 0 : 400;
    return { left: 0, right: width, width, top: y, bottom: y, height: 0, x: 0, y, toJSON: () => ({}) } as DOMRect;
  });
}

/** A drag event at a point: jsdom has no DragEvent, and React reads the point from the native event. */
function dragAt(el: Element, type: "dragover" | "drop", y: number) {
  fireEvent(el, new MouseEvent(type, { bubbles: true, cancelable: true, clientX: 50, clientY: y }));
}

describe("tree helpers on a flat list", () => {
  it("locates blocks and works out moves, keeping the last block last", () => {
    expect(locate(starting, "c", shape)).toMatchObject({ parent: null, column: null, index: 2 });
    expect(locate(starting, "nope", shape)).toBeUndefined();
    expect(zoneUp(starting, "a", shape)).toBeUndefined();
    expect(zoneUp(starting, "b", shape)).toEqual(top(null));
    expect(zoneUp(starting, "c", shape)).toEqual(top("a"));
    expect(zoneDown(starting, "b", shape)).toEqual(top("c"));
    // The button stays last, so nothing moves below it, and it has nowhere to go.
    expect(zoneDown(starting, "c", shape)).toBeUndefined();
    expect(zoneDown(starting, "z", shape)).toBeUndefined();
    // With no shape, the last block is like any other.
    expect(zoneDown(starting, "c")).toEqual(top("z"));
    expect(isNoop(starting, "c", top("b"))).toBe(true);
    expect(isNoop(starting, "c", top("c"))).toBe(true);
    expect(isNoop(starting, "c", top(null))).toBe(false);
    expect(placeOf(top("b"))).toEqual({ after: "b" });
  });

  it("looks inside a block's own lists when the shape nests", () => {
    type Box = { id: string; type: string; lists?: Box[][] };
    const nested: Box[] = [
      { id: "p", type: "box", lists: [[{ id: "q", type: "leaf" }], [{ id: "r", type: "leaf" }, { id: "s", type: "leaf" }]] },
    ];
    const nest: Shape<Box> = { nest: (b) => b.lists };
    expect(locate(nested, "s", nest)).toMatchObject({ parent: "p", column: 1, index: 1 });
    expect(zoneUp(nested, "s", nest)).toEqual({ parent: "p", column: 1, after: null });
    expect(zoneDown(nested, "q", nest)).toBeUndefined();
    // Without nest, a flat list doesn't look inside blocks.
    expect(locate(nested, "s")).toBeUndefined();
  });
});

describe("dragging", () => {
  it("drops on the nearest gap, wherever the pointer is over the canvas", () => {
    layOutZones();
    const added = vi.fn();
    render(<Editor added={added} />);
    const wrap = document.querySelector(".canvas-wrap")!;

    // Zones sit at y = 100 (top), 200 (after email), 300 (after heading), 400 (after text).
    fireEvent.dragStart(screen.getByRole("button", { name: "Add text" }));
    dragAt(wrap, "dragover", 280);
    expect(screen.getByTestId(zoneKey(top("b"))).className).toContain("over");
    expect(document.querySelectorAll(".drop-zone.over")).toHaveLength(1);

    dragAt(wrap, "drop", 370);
    expect(added).toHaveBeenCalledWith({ type: "text" }, top("c"));
    expect(document.querySelectorAll(".drop-zone.open")).toHaveLength(0);
  });

  it("skips gaps a move can't use, such as either side of the block itself", () => {
    layOutZones();
    const onMove = vi.fn();
    render(<Editor added={vi.fn()} onMove={onMove} />);
    const wrap = document.querySelector(".canvas-wrap")!;

    fireEvent.dragStart(screen.getByRole("group", { name: "Heading block" }));
    // Right after the email and right after the heading leave it where it is.
    expect(screen.getByTestId(zoneKey(top("a"))).className).not.toContain("open");
    expect(screen.getByTestId(zoneKey(top("b"))).className).not.toContain("open");
    expect(screen.getByRole("group", { name: "Heading block" }).className).toContain("moving");
    dragAt(wrap, "drop", 260);
    // The nearest open gap to y = 260 is after the text (400) or the top (100): 140 against 160.
    expect(onMove).toHaveBeenCalledWith("b", top("c"));
    expect(order()).toEqual(["Email block", "Text block", "Heading block", "Button block"]);
  });

  it("picks the nearest open zone, weighing being beside a column more than being below", () => {
    document.body.innerHTML = `<div id="root">
      <div class="drop-zone open" data-zone='{"parent":null,"column":null,"after":"near"}'></div>
      <div class="drop-zone open" data-zone='{"parent":"cols","column":1,"after":null}'></div>
      <div class="drop-zone" data-zone='{"parent":null,"column":null,"after":"closed"}'></div>
    </div>`;
    const rects = [
      { left: 0, right: 200, top: 100, bottom: 100 },
      { left: 300, right: 500, top: 60, bottom: 60 },
      { left: 0, right: 500, top: 80, bottom: 80 },
    ];
    const els = Array.from(document.querySelectorAll(".drop-zone"));
    vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
      const r = rects[els.indexOf(this)];
      return { ...r, width: r.right - r.left, height: 0, x: r.left, y: r.top, toJSON: () => ({}) } as DOMRect;
    });
    const root = document.getElementById("root")!;
    // Over the first zone's width, 20px above it: it wins over the column, 150px to the side.
    expect(nearestZone(root, 150, 80)).toEqual(top("near"));
    // Over the column, 35px above it, against 5px below the first but 150px to its side: the column wins.
    expect(nearestZone(root, 350, 95)).toEqual({ parent: "cols", column: 1, after: null });
    // A closed zone is never picked, however near.
    expect(nearestZone(root, 100, 80)).toEqual(top("near"));
  });
});

describe("block frames", () => {
  it("moves a block by keyboard, never below the block that stays last", async () => {
    const onMove = vi.fn();
    render(<Editor added={vi.fn()} onMove={onMove} />);
    const heading = screen.getByRole("group", { name: "Heading block" });
    const down = within(heading).getByRole("button", { name: "Move down" }) as HTMLButtonElement;
    down.focus();
    await userEvent.keyboard("{Enter}");
    expect(onMove).toHaveBeenCalledWith("b", top("c"));
    expect(order()).toEqual(["Email block", "Text block", "Heading block", "Button block"]);
    // Now just above the button: it can't go further down, but it can go back up.
    expect(down.disabled).toBe(true);
    const up = within(heading).getByRole("button", { name: "Move up" }) as HTMLButtonElement;
    up.focus();
    await userEvent.keyboard(" ");
    expect(order()).toEqual(["Email block", "Heading block", "Text block", "Button block"]);
    // The first block can't go up.
    expect((within(screen.getByRole("group", { name: "Email block" })).getByRole("button", { name: "Move up" }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("leaves off the buttons a block doesn't have, and all of them on a locked block", () => {
    render(<Editor added={vi.fn()} />);
    const names = (group: string) =>
      within(screen.getByRole("group", { name: group }))
        .getAllByRole("button")
        .map((b) => b.getAttribute("aria-label"));
    expect(names("Text block")).toEqual(["Edit Text", "Move up", "Move down", "Duplicate", "Delete"]);
    expect(names("Email block")).toEqual(["Edit Email", "Move up", "Move down"]);
    expect(names("Button block")).toEqual(["Edit Button"]);
    const locked = screen.getByRole("group", { name: "Button block" });
    expect(locked.className).toContain("locked");
    expect(locked.getAttribute("draggable")).toBeNull();
    expect(within(locked).getByRole("button", { name: /^Edit / }).getAttribute("title")).toBe("Button, locked: it stays last");
  });

  it("asks before deleting, with the editor's words", async () => {
    const remove = vi.fn(async () => true);
    render(
      <BlockFrame
        id="x"
        type="text"
        label="Text"
        busy={false}
        selected
        moving={false}
        select={() => {}}
        setDrag={() => {}}
        endDrag={() => {}}
        remove={remove}
        deleteLabel="Delete with its contents"
      >
        <p>Words</p>
      </BlockFrame>,
    );
    await userEvent.click(screen.getByRole("button", { name: "Delete" }));
    expect(remove).not.toHaveBeenCalled();
    await userEvent.click(screen.getByRole("button", { name: "Delete with its contents" }));
    expect(remove).toHaveBeenCalledOnce();
    expect(screen.getByRole("button", { name: "Delete" })).toBeTruthy();
  });
});

describe("palette and shell", () => {
  it("adds a palette item at the end on a click", async () => {
    const added = vi.fn();
    render(<Editor added={added} />);
    const palette = screen.getByRole("complementary", { name: "Blocks" });
    expect(within(palette).getByRole("heading", { name: "Content" })).toBeTruthy();
    await userEvent.click(within(palette).getByRole("button", { name: "Add heading" }));
    expect(added).toHaveBeenCalledWith({ type: "heading" });
  });

  it("selects a block on a click, and Escape or a click on empty canvas deselects", async () => {
    render(<Editor added={vi.fn()} />);
    const text = screen.getByRole("group", { name: "Text block" });
    const tab = within(text).getByRole("button", { name: /^Edit / });
    await userEvent.click(text);
    expect(tab.getAttribute("aria-pressed")).toBe("true");
    expect(screen.getByText("Selected c")).toBeTruthy();
    tab.focus();
    await userEvent.keyboard("{Escape}");
    expect(tab.getAttribute("aria-pressed")).toBe("false");
    expect(document.activeElement).not.toBe(tab);
    expect(screen.getByText("Form settings")).toBeTruthy();

    await userEvent.click(text);
    await userEvent.click(document.querySelector(".canvas-wrap")!);
    expect(screen.getByText("Form settings")).toBeTruthy();
    expect(screen.getByRole("link", { name: "Back to forms" }).getAttribute("href")).toBe("/forms");
    expect(screen.getByRole("heading", { level: 1, name: "Newsletter" })).toBeTruthy();
  });
});

describe("inline editing and fields", () => {
  it("shows the toolbar's extra control only when the editor gives one", () => {
    const { rerender } = render(<RichText value="Hello" active onChange={() => {}} />);
    expect(screen.getByRole("toolbar", { name: "Formatting" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Insert" })).toBeNull();
    rerender(
      <RichText
        value="Hello"
        active
        onChange={() => {}}
        Inserter={({ onInsert }) => (
          <button type="button" onClick={() => onInsert("{{x}}")}>
            Insert
          </button>
        )}
      />,
    );
    expect(screen.getByRole("button", { name: "Insert" })).toBeTruthy();
    expect(screen.getByRole("textbox", { name: "Text" }).textContent).toBe("Hello");
  });

  it("reports a number only when it's whole and in range", async () => {
    const onChange = vi.fn();
    render(<NumberField label="Width" value={420} min={280} max={720} onChange={onChange} />);
    const input = screen.getByRole("textbox", { name: "Width" });
    await userEvent.clear(input);
    await userEvent.type(input, "5");
    expect(onChange).not.toHaveBeenCalled();
    expect(screen.getByText("A whole number from 280 to 720.")).toBeTruthy();
    await userEvent.type(input, "00");
    expect(onChange).toHaveBeenLastCalledWith(500);
    expect(screen.queryByText("A whole number from 280 to 720.")).toBeNull();
  });
});
