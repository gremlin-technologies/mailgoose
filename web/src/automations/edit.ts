// Editing the automation builder (MG-146): where a step sits, where the +
// buttons insert, where Move up and Move down take a step, what each card is
// called in the menus and the panel, and the words for what to fix. Kept
// apart from the components so they can be tested on their own.
import { allSteps, stepPlace, stepWords, triggerWords, partsText, type Definition, type FlowItem, type FlowRefs, type Problem, type Step } from "./flow";

export type StepType = Step["type"];

/** A path's name as the API takes it: "trigger" for the main path, or an if/else's id and ":yes" or ":no". */
export type PathName = string;

/** Where a step goes: right after a step, or first on a path. */
export type Place = { after: string } | { path: PathName };

/** Where a step is: its path, the steps on that path and its place on it. */
export type Located = {
  step: Step;
  path: PathName;
  side: "main" | "yes" | "no";
  index: number;
  siblings: Step[];
};

/** Finds a step anywhere in the definition, with its path and place. */
export function locate(def: Definition, id: string): Located | null {
  const walk = (steps: Step[], path: PathName, side: Located["side"]): Located | null => {
    for (let i = 0; i < steps.length; i++) {
      const s = steps[i];
      if (s.id === id) return { step: s, path, side, index: i, siblings: steps };
      if (s.type === "branch") {
        const found = walk(s.yes, `${s.id}:yes`, "yes") ?? walk(s.no, `${s.id}:no`, "no");
        if (found) return found;
      }
    }
    return null;
  };
  return walk(def.steps, "trigger", "main");
}

/** Where Move up takes a step, or null when it can't go up (first on its path, or an if/else, which stays last). */
export function moveUpPlace(loc: Located): Place | null {
  if (loc.step.type === "branch" || loc.index === 0) return null;
  if (loc.index === 1) return { path: loc.path };
  return { after: loc.siblings[loc.index - 2].id };
}

/** Where Move down takes a step, or null when it can't go down (last on its path, just above an if/else, or an if/else). */
export function moveDownPlace(loc: Located): Place | null {
  if (loc.step.type === "branch") return null;
  const next = loc.siblings[loc.index + 1];
  if (!next || next.type === "branch") return null;
  return { after: next.id };
}

/** How many steps an if/else's Yes and No paths hold, nested ones included; 0 for any other step. */
export function stepsInside(step: Step): number {
  return step.type === "branch" ? allSteps(step.yes).length + allSteps(step.no).length : 0;
}

/**
 * The send steps an if/else on opened or clicked can check: those before
 * it on its path, and on each path it's on, before the if/else that path
 * belongs to (the API's step_not_before rule).
 */
export function earlierSends(def: Definition, branchId: string): Step[] {
  const walk = (steps: Step[], before: Step[]): Step[] | null => {
    const here = [...before];
    for (const s of steps) {
      if (s.id === branchId) return here;
      if (s.type === "send_email") here.push(s);
      if (s.type === "branch") {
        const found = walk(s.yes, here) ?? walk(s.no, here);
        if (found) return found;
      }
    }
    return null;
  };
  return walk(def.steps, []) ?? [];
}

/**
 * What a card is called in words, as its button reads without ", needs a
 * fix": "Trigger, When a contact gains the tag VIP", "Step 2, Wait 2 days",
 * "Step 1, Send email, No email chosen yet".
 */
export function itemName(def: Definition, item: FlowItem, refs: FlowRefs, problems: Problem[]): string {
  if (item === "trigger") return `Trigger, ${partsText(triggerWords(def.trigger, refs).sentence)}`;
  const loc = locate(def, item);
  if (!loc) return "Step";
  const words = stepWords(loc.step, refs, problems, def.steps);
  return `${stepPlace(loc.side, loc.index)}, ${words.kind}${words.note ? ", " : " "}${partsText(words.sentence)}`;
}

/**
 * The name of a + button: "Add a step after Step 2, Wait 2 days", "Add a
 * step after the trigger", or on an if/else's path with no step before it,
 * "Add the first step on the Yes path of Step 3, If opened Welcome".
 */
export function insertName(def: Definition, place: Place, refs: FlowRefs, problems: Problem[]): string {
  if ("after" in place) return `Add a step after ${itemName(def, place.after, refs, problems)}`;
  if (place.path === "trigger") return "Add a step after the trigger";
  const [branch, side] = place.path.split(":");
  return `Add the first step on the ${side === "yes" ? "Yes" : "No"} path of ${itemName(def, branch, refs, problems)}`;
}

/** The five step kinds the + menu offers, in its order, each with its one line. */
export const stepKinds: { type: StepType; label: string; about: string }[] = [
  { type: "send_email", label: "Send email", about: "Send one of your emails." },
  { type: "wait", label: "Wait", about: "Hold the contact for minutes, hours or days." },
  { type: "add_tag", label: "Add tag", about: "Put a tag on the contact." },
  { type: "remove_tag", label: "Remove tag", about: "Take a tag off the contact." },
  { type: "branch", label: "If/else", about: "Split into a Yes and a No path by a tag, a field or an email." },
];

/** What the + menu says instead of an if/else's line where one can't go. */
export const branchOnlyAtEnd = "Goes at the end of a path";

/** The panel's title for each kind. */
export const kindTitle: Record<StepType, string> = {
  send_email: "Send email",
  wait: "Wait",
  add_tag: "Add tag",
  remove_tag: "Remove tag",
  branch: "If/else",
};

/** A new step's body for the API: settings left to choose, except a wait, which starts at 1 day. */
export function newStep(type: StepType): { type: StepType } & Record<string, unknown> {
  switch (type) {
    case "send_email":
      return { type, email_id: null, tracking: true };
    case "wait":
      return { type, amount: 1, unit: "days" };
    case "add_tag":
    case "remove_tag":
      return { type, tag_id: null };
    case "branch":
      return { type, condition: null, yes: [], no: [] };
  }
}

/** The longest a wait can be in each unit: 365 days. */
export const waitMax: Record<"minutes" | "hours" | "days", number> = { minutes: 525600, hours: 8760, days: 365 };

/**
 * What to fix, in the web app's words. The API's messages are written for
 * every client; the two that name a step by its id are worded here by the
 * panel's own controls instead.
 */
export function problemText(p: Problem): string {
  switch (p.code) {
    case "step_not_before":
      return "Choose an email sent earlier on this path. The step this if/else looked at was moved or removed.";
    case "tracking_off":
      return "The email this if/else looks at is sent with open and click tracking off. Turn tracking on in that send step, or check something else.";
    default:
      return p.message;
  }
}

/** "1 thing to fix", "3 things to fix". */
export function fixCount(n: number): string {
  return `${n.toLocaleString()} ${n === 1 ? "thing" : "things"} to fix`;
}

/** The card a problem is on. */
export function problemItem(p: Problem): FlowItem {
  return p.step_id ?? "trigger";
}
