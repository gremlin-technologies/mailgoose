// The designer's block logic, kept apart from React so it can be tested on
// its own: what a new block starts as, where a drop puts a block, and which
// moves are allowed. Every change itself goes through the block operations
// API (MG-20); nothing here edits a document. Where blocks are and where a
// move puts them is the shared builder's (web/src/builder/tree.ts), shaped
// here for an email: a columns block nests a list per column, and the footer
// stays last.
import type { components } from "../api/schema";
import * as tree from "../builder/tree";
import type { Zone } from "../builder/tree";

export { placeOf, type Zone } from "../builder/tree";

export type Block = components["schemas"]["Block"];
export type ColumnBlock = components["schemas"]["ColumnContentBlock"];
export type BlockDocument = components["schemas"]["BlockDocument"];
export type BlockType = Block["type"];

/** The column layouts a columns block can have (MG-110), in the order the palette offers them. */
export const columnLayouts = ["1", "1:1", "1:1:1", "1:1:1:1", "1:2", "2:1", "1:3", "3:1"] as const;
export type ColumnLayout = (typeof columnLayouts)[number];

/** A layout's relative column widths, such as [1, 2] for 1:2. */
export const layoutWidths = (layout: string): number[] => layout.split(":").map(Number);

/** How a layout is named: by its column count when they're equal, else by its split. */
export function layoutLabel(layout: string): string {
  const widths = layoutWidths(layout);
  if (widths.every((w) => w === widths[0])) return widths.length === 1 ? "1 column" : `${widths.length} columns`;
  return layout;
}

/** The CSS grid columns that draw a columns block at its proportions. */
export function layoutGrid(layout: string, count: number): string {
  const widths = layoutWidths(layout);
  // While a layout change is still saving, the columns may not match it yet.
  return (widths.length === count ? widths : Array<number>(count).fill(1)).map((w) => `minmax(0, ${w}fr)`).join(" ");
}

/** How a column is named to a screen reader. */
export function columnLabel(c: number, count: number): string {
  if (count === 1) return "Column";
  if (count === 2) return c === 0 ? "Left column" : "Right column";
  return `Column ${c + 1} of ${count}`;
}

/** The blocks the palette offers, in order. The footer is never added; columns have a section of their own. */
export const paletteTypes = ["heading", "text", "image", "button", "divider", "spacer", "columns", "social"] as const;
export type PaletteType = (typeof paletteTypes)[number];

export const blockLabels: Record<BlockType, string> = {
  heading: "Heading",
  text: "Text",
  image: "Image",
  button: "Button",
  divider: "Divider",
  spacer: "Spacer",
  columns: "Columns",
  social: "Social links",
  footer: "Footer",
};

/** Blocks that need something from the person before they can be added. */
export const needsDetails = (type: PaletteType): type is "image" | "button" | "social" =>
  type === "image" || type === "button" || type === "social";

/** A new block of a type that needs nothing more; the API fills the rest, a columns block's empty columns too. */
export function starterBlock(type: Exclude<PaletteType, "image" | "button" | "social">, layout: ColumnLayout = "1:1"): NewBlock {
  switch (type) {
    case "heading":
      return { type, text: "A heading" };
    case "text":
      return { type, text: "Write something here." };
    case "columns":
      return { type, layout };
    default:
      return { type };
  }
}

/** A block as the add operation takes it: a type, and any fields. */
export type NewBlock = { type: string } & Record<string, unknown>;

/** An email's shape: a columns block holds a list per column; the footer stays last. */
const shape: tree.Shape<Block> = {
  nest: (b) => (b.type === "columns" ? b.columns.map((col) => col.blocks as Block[]) : undefined),
  last: (b) => b.type === "footer",
};

/** Where a block is: its list, the list's owner, and its index in it. */
export type Location = tree.Location<Block>;

export function locate(doc: BlockDocument, id: string): Location | undefined {
  return tree.locate(doc.blocks, id, shape);
}

/** The block with an id, wherever it is. */
export function findBlock(doc: BlockDocument, id: string): Block | undefined {
  const at = locate(doc, id);
  return at ? at.list[at.index] : undefined;
}

/** What is being dragged: a new block from the palette, or a block on the canvas. */
export type Drag = tree.Drag<{ type: PaletteType; layout?: ColumnLayout }, BlockType>;

/** Whether a drag may drop in a zone. Columns don't go inside columns. */
export function canDrop(drag: Drag, zone: Zone, doc: BlockDocument): boolean {
  if (drag.type === "footer") return false;
  if (zone.parent && drag.type === "columns") return false;
  if (drag.kind === "move") return !isNoop(drag.id, zone, doc);
  return true;
}

/** Whether moving id to zone would leave it where it is. */
export function isNoop(id: string, zone: Zone, doc: BlockDocument): boolean {
  return tree.isNoop(doc.blocks, id, zone, shape);
}

/** The zone one place up in a block's own list, or undefined at the top. */
export function zoneUp(doc: BlockDocument, id: string): Zone | undefined {
  return tree.zoneUp(doc.blocks, id, shape);
}

/** The zone one place down in a block's own list; the footer stays last. */
export function zoneDown(doc: BlockDocument, id: string): Zone | undefined {
  return tree.zoneDown(doc.blocks, id, shape);
}

/** A copy of a block for adding: the same fields, with no ids, so the API gives new ones. */
export function copyOf(block: Block): NewBlock {
  const strip = (b: Record<string, unknown>): Record<string, unknown> => {
    const { id: _id, ...rest } = b;
    void _id;
    if (Array.isArray(rest.columns)) {
      rest.columns = (rest.columns as { blocks: Record<string, unknown>[] }[]).map((col) => ({
        blocks: col.blocks.map(strip),
      }));
    }
    return rest;
  };
  return strip(block as unknown as Record<string, unknown>) as NewBlock;
}
