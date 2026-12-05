// The flowchart's words and its keyboard map (MG-145): what each card says,
// where it is ("Step 3", "Yes path, step 1"), and which card the arrow keys
// move to. Kept apart from the components so MG-146's editing can share it.
import type { components } from "../api/schema";
import { triggerTarget, type Named, type Trigger } from "./automation";

export type Definition = components["schemas"]["AutomationDefinition"];
export type Step = components["schemas"]["AutomationStep"];
export type BranchStep = components["schemas"]["BranchStep"];
export type Condition = components["schemas"]["AutomationCondition"];
export type Problem = components["schemas"]["AutomationProblem"];

/** The account's tags, forms, contact fields and emails, to name what steps point at. */
export type FlowRefs = { tags: Named[]; forms: Named[]; fields: Named[]; emails: Named[] };

/**
 * What a card or the selection points at: the trigger, or a step by its id.
 * Step ids start "st_", so they never clash with "trigger".
 */
export type FlowItem = "trigger" | string;

/** A run of words; strong ones are names (a tag, an email), drawn bold. */
export type Part = string | { strong: string };

/** A card's words: its kind ("Send email") and its sentence, which is a note ("No email chosen yet") when nothing's named. */
export type CardWords = { kind: string; sentence: Part[]; note?: boolean };

export function partsText(parts: Part[]): string {
  return parts.map((p) => (typeof p === "string" ? p : p.strong)).join("");
}

/** The trigger card's sentence: "When a contact gains the tag Customers". */
export function triggerWords(t: Trigger | null, refs: FlowRefs): CardWords {
  if (!t) return { kind: "Trigger", sentence: ["Choose a trigger"], note: true };
  const target = triggerTarget(t, refs.tags, refs.forms);
  const verb = t.type === "tag_removed" ? "loses" : "gains";
  switch (target.kind) {
    case "any_form":
      return { kind: "Trigger", sentence: ["When a contact signs up through ", { strong: "any form" }] };
    case "form":
      return { kind: "Trigger", sentence: ["When a contact signs up through ", { strong: target.name }] };
    case "deleted_form":
      return { kind: "Trigger", sentence: ["When a contact signs up through a form that was deleted"] };
    case "tag":
      return { kind: "Trigger", sentence: [`When a contact ${verb} the tag `, { strong: target.name }] };
    case "no_tag":
      return { kind: "Trigger", sentence: [`When a contact ${verb} a tag, not chosen yet`] };
    case "deleted_tag":
      return { kind: "Trigger", sentence: [`When a contact ${verb} a tag that was deleted`] };
  }
}

/** What a step names: its name, none yet, one that was deleted, or one not in the lists (shown plainly). */
type Ref = { name: string } | { state: "unset" | "deleted" | "unknown" };

function lookup(id: string | null, list: Named[], deleted: boolean): Ref {
  if (!id) return { state: "unset" };
  const found = list.find((x) => x.id === id);
  if (found) return { name: found.name };
  return { state: deleted ? "deleted" : "unknown" };
}

const unitWords: Record<string, [string, string]> = {
  minutes: ["minute", "minutes"],
  hours: ["hour", "hours"],
  days: ["day", "days"],
};

/** "2 days", "1 hour". */
export function waitLength(amount: number, unit: string): string {
  const [one, many] = unitWords[unit] ?? [unit, unit];
  return `${amount.toLocaleString()} ${amount === 1 ? one : many}`;
}

/** Every step of a definition in reading order: each path, an if/else's Yes path before its No path. */
export function allSteps(steps: Step[]): Step[] {
  return steps.flatMap((s) => (s.type === "branch" ? [s, ...allSteps(s.yes), ...allSteps(s.no)] : [s]));
}

/**
 * A step card's words. problems are the draft's, to tell a deleted tag,
 * field or email from one missing from refs; steps are the whole
 * definition's, for the email an if/else's opened or clicked looks at.
 */
export function stepWords(step: Step, refs: FlowRefs, problems: Problem[], steps: Step[]): CardWords {
  const has = (code: Problem["code"], id: string = step.id) => problems.some((p) => p.step_id === id && p.code === code);
  switch (step.type) {
    case "send_email": {
      const email = lookup(step.email_id, refs.emails, has("email_deleted"));
      if ("name" in email) return { kind: "Send email", sentence: [{ strong: email.name }] };
      return {
        kind: "Send email",
        sentence: [{ unset: "No email chosen yet", deleted: "The email was deleted", unknown: "An email" }[email.state]],
        note: true,
      };
    }
    case "wait":
      if (step.amount === null) return { kind: "Wait", sentence: ["Length not set yet"], note: true };
      return { kind: "Wait", sentence: [{ strong: waitLength(step.amount, step.unit) }] };
    case "add_tag":
    case "remove_tag": {
      const kind = step.type === "add_tag" ? "Add tag" : "Remove tag";
      const tag = lookup(step.tag_id, refs.tags, has("tag_deleted"));
      if ("name" in tag) return { kind, sentence: [{ strong: tag.name }] };
      return { kind, sentence: [{ unset: "No tag chosen yet", deleted: "The tag was deleted", unknown: "A tag" }[tag.state]], note: true };
    }
    case "branch":
      return { kind: "If", ...conditionWords(step, refs, has, steps) };
  }
}

function conditionWords(
  step: BranchStep,
  refs: FlowRefs,
  has: (code: Problem["code"], id?: string) => boolean,
  steps: Step[],
): { sentence: Part[]; note?: boolean } {
  const c = step.condition;
  if (!c) return { sentence: ["No condition chosen yet"], note: true };
  switch (c.type) {
    case "has_tag": {
      const tag = lookup(c.tag_id, refs.tags, has("tag_deleted"));
      if ("name" in tag) return { sentence: ["has tag ", { strong: tag.name }] };
      return { sentence: [{ unset: "has a tag, not chosen yet", deleted: "has a tag that was deleted", unknown: "has a tag" }[tag.state]] };
    }
    case "field_set":
    case "field_empty":
    case "field_equals": {
      const field = lookup(c.field_id, refs.fields, has("field_deleted"));
      const subject: Part =
        "name" in field
          ? { strong: field.name }
          : { unset: "a field not chosen yet", deleted: "a deleted field", unknown: "a field" }[field.state];
      if (c.type !== "field_equals") return { sentence: [subject, c.type === "field_set" ? " is set" : " is empty"] };
      const value = c.value ? { strong: `“${c.value}”` } : "a value not set yet";
      return { sentence: [subject, " is ", value] };
    }
    case "opened":
    case "clicked": {
      const verb = c.type === "opened" ? "opened " : "clicked a link in ";
      if (!c.step_id) return { sentence: [`${verb}an email, not chosen yet`] };
      const sent = allSteps(steps).find((s) => s.id === c.step_id);
      if (sent?.type !== "send_email") return { sentence: [`${verb}an email from an earlier step`] };
      const email = lookup(sent.email_id, refs.emails, has("email_deleted", sent.id));
      if ("name" in email) return { sentence: [verb, { strong: email.name }] };
      return {
        sentence: [
          `${verb}${{ unset: "an email not chosen yet", deleted: "an email that was deleted", unknown: "an email" }[email.state]}`,
        ],
      };
    }
  }
}

/** Where a step sits on its path, as a card's name gives it: "Step 3", or "Yes path, step 1" on an if/else's path. */
export function stepPlace(side: "main" | "yes" | "no", index: number): string {
  if (side === "main") return `Step ${index + 1}`;
  return `${side === "yes" ? "Yes" : "No"} path, step ${index + 1}`;
}

/** Where the arrow keys go from a card. */
export type Moves = { up?: FlowItem; down?: FlowItem; left?: FlowItem; right?: FlowItem };

/** One if/else a card sits under: which of its paths, and where on that path the card (or the if/else holding it) is. */
type Arm = { branch: BranchStep; side: "yes" | "no"; index: number };

/**
 * The arrow keys' map: Up and Down along a path (Up from a path's first
 * card goes to its if/else, Down from an if/else to its Yes path's first
 * card, or its No path's when Yes is empty); Left and Right between the Yes
 * and No paths of the nearest if/else the card is under, to the card at the
 * same place on the other path (or its last one), or of the next if/else
 * out when that other path is empty.
 */
export function flowMoves(def: Definition): Map<FlowItem, Moves> {
  const moves = new Map<FlowItem, Moves>();
  moves.set("trigger", { down: def.steps[0]?.id });
  const across = (arms: Arm[], from: "yes" | "no"): FlowItem | undefined => {
    for (let k = arms.length - 1; k >= 0; k--) {
      const a = arms[k];
      if (a.side !== from) continue;
      const path = from === "yes" ? a.branch.no : a.branch.yes;
      const to = path[Math.min(a.index, path.length - 1)]?.id;
      if (to) return to;
    }
    return undefined;
  };
  const walk = (steps: Step[], above: FlowItem, arms: Arm[]) => {
    steps.forEach((s, i) => {
      const here = arms.length ? [...arms.slice(0, -1), { ...arms[arms.length - 1], index: i }] : [];
      const down = s.type === "branch" ? (s.yes[0] ?? s.no[0])?.id : steps[i + 1]?.id;
      moves.set(s.id, { up: i === 0 ? above : steps[i - 1].id, down, left: across(here, "no"), right: across(here, "yes") });
      if (s.type === "branch") {
        walk(s.yes, s.id, [...here, { branch: s, side: "yes", index: 0 }]);
        walk(s.no, s.id, [...here, { branch: s, side: "no", index: 0 }]);
      }
    });
  };
  walk(def.steps, "trigger", []);
  return moves;
}

/** The zoom steps of −, + and the wheel's limits. */
export const zoomLevels = [0.25, 0.33, 0.5, 0.67, 0.75, 0.9, 1, 1.1, 1.25, 1.5];
export const minZoom = zoomLevels[0];
export const maxZoom = zoomLevels[zoomLevels.length - 1];

/** The next zoom step in or out from scale. */
export function zoomStep(scale: number, dir: 1 | -1): number {
  if (dir > 0) return zoomLevels.find((z) => z > scale + 0.001) ?? maxZoom;
  return [...zoomLevels].reverse().find((z) => z < scale - 0.001) ?? minZoom;
}

export function clampZoom(scale: number): number {
  return Math.min(maxZoom, Math.max(minZoom, scale));
}

/**
 * The scale that fits a chart of the given size into the room given, never
 * past 100% (a small chart isn't blown up). With nothing measured, 100%.
 */
export function fitZoom(chart: { w: number; h: number }, room: { w: number; h: number }): number {
  if (chart.w <= 0 || chart.h <= 0 || room.w <= 0 || room.h <= 0) return 1;
  return clampZoom(Math.min(1, room.w / chart.w, room.h / chart.h));
}
