// The form builder's block logic (MG-152), kept apart from React so it can be
// tested on its own: what each block is called, what a new one starts as,
// where a drop or a move puts a block, and what a save sends. A form's list
// is flat, and its button stays last; where blocks are and where a move puts
// them is the shared builder's (web/src/builder/tree.ts). Nothing is saved
// as you go: every change edits the page's own copy, and Save sends the whole
// layout (docs/form-builder.md, "Saving").
import type { components } from "../api/schema";
import type { Shape, Zone } from "../builder/tree";

export type Form = components["schemas"]["Form"];
export type FormBlock = components["schemas"]["FormBlock"];
export type FormBlockType = FormBlock["type"];
export type ContactField = components["schemas"]["ContactField"];
export type TagRef = { id: string; name: string };

/** A form's list is flat, and its button stays last. */
export const shape: Shape<FormBlock> = { last: (b) => b.type === "button" };

/** The most blocks a form holds, hidden values included. */
export const maxBlocks = 30;
/** The most tags one tag choices block offers. */
export const maxChoices = 20;
/** The most options a dropdown has. */
export const maxOptions = 50;

/** What a field's label falls back to when it's left empty. */
export const defaultLabels = { email: "Email", first_name: "First name", last_name: "Last name" } as const;
export const defaultQuestion = "I'm interested in";

const typeLabels: Record<FormBlockType, string> = {
  email: "Email",
  first_name: "First name",
  last_name: "Last name",
  field: "Contact field",
  tag_choices: "Tag choices",
  consent: "Consent",
  hidden: "Hidden value",
  heading: "Heading",
  text: "Text",
  image: "Image",
  divider: "Divider",
  spacer: "Spacer",
  button: "Button",
};

/** A block's name on its tab and in its group's name: a contact field by the field's own name. */
export function blockLabel(b: FormBlock, fields: ContactField[]): string {
  if (b.type === "field") return fields.find((f) => f.key === b.key)?.name ?? b.key;
  return typeLabels[b.type];
}

/**
 * What the palette adds: a block type, and a contact field's key. The email
 * is listed but never added: every form has it already.
 */
export type PaletteNew = { type: Exclude<FormBlockType, "button">; key?: string };

/** Blocks that need something from the person before they're added: which field, which tags, which picture. */
export const needsDetails = (n: PaletteNew): boolean =>
  n.type === "field" || n.type === "tag_choices" || n.type === "hidden" || n.type === "image";

/** Content blocks, which a form may hold any number of; field blocks are each on a form at most once. */
export const isContent = (t: FormBlockType) => t === "heading" || t === "text" || t === "image" || t === "divider" || t === "spacer";

/** A field block someone fills in, with its words typed on the canvas. */
export const isField = (t: FormBlockType) =>
  t === "email" || t === "first_name" || t === "last_name" || t === "field" || t === "tag_choices" || t === "consent";

/** Starter consent words, typed over on the canvas. */
export const starterConsent = "Yes, send me emails. I can unsubscribe at any time.";

let made = 0;
/**
 * An id for a block made on this page. It's left out when the form is
 * saved, so the server gives the block its own id.
 */
export function newId(): string {
  made += 1;
  return `new_${Date.now().toString(36)}_${made}`;
}

/** A new block that needs nothing more than its type: names, consent and the content blocks. */
export function starterBlock(type: "first_name" | "last_name" | "consent" | "heading" | "text" | "divider" | "spacer"): FormBlock {
  const id = newId();
  switch (type) {
    case "first_name":
    case "last_name":
      return { id, type, label: defaultLabels[type], placeholder: "", required: false };
    case "consent":
      return { id, type, text: starterConsent };
    case "heading":
      return { id, type, text: "A heading", level: 1, align: "left" };
    case "text":
      return { id, type, text: "Write something here.", align: "left" };
    case "divider":
      return { id, type, color: "#e4e4e7", thickness: 1 };
    case "spacer":
      return { id, type, height: 24 };
  }
}

/** A copy of a content block, with a new id. Field blocks aren't copied: each is on a form once. */
export function copyOf(b: FormBlock): FormBlock {
  return { ...structuredClone(b), id: newId() };
}

/** The list with block put at zone, or just before the button when there's no zone. */
export function insert(blocks: FormBlock[], block: FormBlock, zone?: Zone): FormBlock[] {
  const out = [...blocks];
  const at = zone ? (zone.after ? out.findIndex((b) => b.id === zone.after) + 1 : 0) : out.findIndex((b) => b.type === "button");
  out.splice(at < 0 ? out.length : at, 0, block);
  return out;
}

/** The list with the block id moved to zone. */
export function move(blocks: FormBlock[], id: string, zone: Zone): FormBlock[] {
  const block = blocks.find((b) => b.id === id);
  if (!block) return blocks;
  return insert(
    blocks.filter((b) => b.id !== id),
    block,
    zone,
  );
}

/** The fields a form already shows or sets, by key, so the palette greys them. */
export function usedKeys(blocks: FormBlock[]): Set<string> {
  const keys = new Set<string>();
  for (const b of blocks) if (b.type === "field" || b.type === "hidden") keys.add(b.key);
  return keys;
}

/** The tags a form already offers, so a second tag choices block doesn't offer them again. */
export function offeredTags(blocks: FormBlock[]): Set<string> {
  const ids = new Set<string>();
  for (const b of blocks) if (b.type === "tag_choices") for (const c of b.choices) ids.add(c.tag_id);
  return ids;
}

/** Whether a block is one someone must fill in: consent always, the others when marked. */
function isRequired(b: FormBlock): boolean {
  if (b.type === "consent") return true;
  if (b.type === "first_name" || b.type === "last_name" || b.type === "field" || b.type === "tag_choices") return b.required;
  return false;
}

/**
 * Whether the layout asks for something the saved form didn't: a new
 * required field or consent, or a field made required. Code already on a
 * site lacks it, so the save warns first (docs/form-builder.md, "Saving").
 * The email is always required and always there, so it never counts.
 */
export function addsRequired(saved: FormBlock[], blocks: FormBlock[]): boolean {
  return blocks.some((b) => {
    if (!isRequired(b)) return false;
    const before = saved.find((s) => s.id === b.id);
    return !before || !isRequired(before);
  });
}

/**
 * Whether required fields' labels say "(required)", as the embed code draws
 * them (MG-150): on a form that mixes required and optional fields, unless
 * it's a plain form of email, names and a button.
 */
export function marksRequired(blocks: FormBlock[]): boolean {
  let plain = true;
  let required = false;
  let optional = false;
  for (const b of blocks) {
    if (b.type !== "email" && b.type !== "first_name" && b.type !== "last_name" && b.type !== "button") plain = false;
    const shown =
      b.type === "email" || b.type === "first_name" || b.type === "last_name" || b.type === "field" || b.type === "consent" || (b.type === "tag_choices" && b.choices.length > 0);
    if (!shown) continue;
    if (b.type === "email" || isRequired(b)) required = true;
    else optional = true;
  }
  return !plain && required && optional;
}

/** The layout as a save sends it: blocks made on this page go without an id, so the server makes one. */
export function layoutBody(blocks: FormBlock[], saved: FormBlock[]): FormBlock[] {
  const ids = new Set(saved.map((b) => b.id));
  return blocks.map((b) => {
    if (ids.has(b.id)) return b;
    const rest: Partial<FormBlock> = { ...b };
    delete rest.id;
    return rest as FormBlock;
  });
}

/** The ids after a save, for a selection that was a block made on this page: the block in its place. */
export function sameBlock(before: FormBlock[], after: FormBlock[], id: string | undefined): string | undefined {
  if (!id) return undefined;
  if (after.some((b) => b.id === id)) return id;
  const i = before.findIndex((b) => b.id === id);
  return i >= 0 && after[i]?.type === before[i].type ? after[i].id : undefined;
}

/** The email check's words for an image with no alt text (`missing_alt`): on the image's panel, and on the form's page. */
export const missingAlt = "The image has no alt text, so people who don't load images, or use a screen reader, get nothing.";
export const missingAltOnForm = "An image has no alt text, so people who don't load images, or use a screen reader, get nothing.";

/** Whether a form has an image with no alt text, which is a warning, as in emails. */
export const lacksAlt = (blocks: FormBlock[]) => blocks.some((b) => b.type === "image" && !b.alt.trim());

/**
 * What a block needs before the form can be saved, in the panel's words, or
 * nothing: the server refuses these, so the builder says so first (MG-153).
 */
export function blockProblem(b: FormBlock): string | undefined {
  switch (b.type) {
    case "field": {
      if (b.input !== "dropdown") return undefined;
      if (b.options.length === 0) return "A dropdown needs at least one option.";
      if (b.options.length > maxOptions) return `A dropdown has at most ${maxOptions} options.`;
      const seen = new Set<string>();
      for (const [i, raw] of b.options.entries()) {
        const o = raw.trim();
        if (!o) return `Option ${i + 1} is empty. Type it, or remove it.`;
        if (seen.has(o)) return `“${o}” is in the options twice.`;
        seen.add(o);
      }
      return undefined;
    }
    case "tag_choices":
      return b.choices.length === 0 ? "Pick at least one tag to offer." : undefined;
    case "consent":
      return b.text.trim() ? undefined : "Write what people agree to.";
    case "hidden":
      return b.value.trim() ? undefined : "Give it a value to set.";
    case "image":
      return b.src.trim() ? undefined : "Choose a picture.";
    case "button":
      return b.text.trim() ? undefined : "Give the button some words.";
    default:
      return undefined;
  }
}
