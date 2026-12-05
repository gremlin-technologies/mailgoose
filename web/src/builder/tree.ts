// Where blocks are and where a drop or a move puts them, for any editor whose
// blocks are a list with at most one level of nesting: an email's columns
// block holds a list per column, a form's list is flat (MG-151). Kept apart
// from React so it can be tested on its own. Nothing here edits a list; each
// editor makes its own changes.

/** What every block has. */
export type Item = { id: string; type: string };

/**
 * How an editor's list is shaped. `nest` gives the lists a block holds (one
 * per column), or undefined for a block that holds none; a flat list has no
 * `nest`. `last` marks a block that stays last in its list (an email's
 * footer), so nothing moves down past it.
 */
export type Shape<B> = { nest?: (block: B) => B[][] | undefined; last?: (block: B) => boolean };

/**
 * Where a drop lands: in the top level (parent null) or in one list of a
 * nesting block, after a block, or first in that list when after is null.
 */
export type Zone = { parent: string | null; column: number | null; after: string | null };

/**
 * What is being dragged: a new block from the palette (its type, and
 * anything else the palette item carries), or a block on the canvas.
 */
export type Drag<New extends { type: string } = { type: string }, Type extends string = string> =
  | ({ kind: "new" } & New)
  | { kind: "move"; id: string; type: Type };

/** The place fields of an add or move request for a zone. */
export function placeOf(zone: Zone): { after?: string; index?: number; parent_id?: string; column?: number } {
  if (zone.after) return { after: zone.after };
  if (zone.parent) return { parent_id: zone.parent, column: zone.column ?? 0, index: 0 };
  return { index: 0 };
}

/** Where a block is: its list, the list's owner, and its index in it. */
export type Location<B> = { list: B[]; parent: string | null; column: number | null; index: number };

export function locate<B extends Item>(blocks: B[], id: string, shape: Shape<B> = {}): Location<B> | undefined {
  for (let i = 0; i < blocks.length; i++) {
    const b = blocks[i];
    if (b.id === id) return { list: blocks, parent: null, column: null, index: i };
    const lists = shape.nest?.(b);
    if (!lists) continue;
    for (let c = 0; c < lists.length; c++) {
      const list = lists[c];
      const j = list.findIndex((x) => x.id === id);
      if (j >= 0) return { list, parent: b.id, column: c, index: j };
    }
  }
  return undefined;
}

/** Whether moving id to zone would leave it where it is. */
export function isNoop<B extends Item>(blocks: B[], id: string, zone: Zone, shape: Shape<B> = {}): boolean {
  if (zone.after === id) return true;
  const at = locate(blocks, id, shape);
  if (!at || at.parent !== zone.parent || at.column !== zone.column) return false;
  const before = at.index === 0 ? null : at.list[at.index - 1].id;
  return before === zone.after;
}

/** The zone one place up in a block's own list, or undefined at the top. */
export function zoneUp<B extends Item>(blocks: B[], id: string, shape: Shape<B> = {}): Zone | undefined {
  const at = locate(blocks, id, shape);
  if (!at || at.index === 0) return undefined;
  const after = at.index === 1 ? null : at.list[at.index - 2].id;
  return { parent: at.parent, column: at.column, after };
}

/** The zone one place down in a block's own list; a block that stays last stays last. */
export function zoneDown<B extends Item>(blocks: B[], id: string, shape: Shape<B> = {}): Zone | undefined {
  const at = locate(blocks, id, shape);
  if (!at) return undefined;
  const next = at.list[at.index + 1];
  if (!next || shape.last?.(next)) return undefined;
  return { parent: at.parent, column: at.column, after: next.id };
}
