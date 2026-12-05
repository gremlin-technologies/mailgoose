// Shared helpers for the automation pages (MG-144).
import type { components } from "../api/schema";
import type { Tone } from "../components";

export type Automation = components["schemas"]["Automation"];
export type AutomationListItem = components["schemas"]["AutomationListItem"];
export type AutomationStatus = components["schemas"]["AutomationStatus"];
export type Trigger = components["schemas"]["AutomationTrigger"];
export type TriggerType = Trigger["type"];

export const statusBadge: Record<AutomationStatus, { label: string; tone: Tone }> = {
  draft: { label: "Draft", tone: "neutral" },
  active: { label: "Active", tone: "good" },
  paused: { label: "Paused", tone: "warn" },
};

/** The three triggers, in the order the new automation dialog offers them. */
export const triggerChoices: { type: TriggerType; label: string; about: string }[] = [
  {
    type: "signed_up",
    label: "Signs up through a form",
    about: "A contact subscribes through one of your signup forms, once confirmed when the form asks.",
  },
  { type: "tag_added", label: "Tag is added", about: "A contact gets a tag it didn't have." },
  { type: "tag_removed", label: "Tag is removed", about: "A tag is taken off a contact." },
];

export type Named = { id: string; name: string };

/** "Newsletter form" for a form named Newsletter, without doubling "form". */
export function formName(name: string): string {
  return /\bform$/i.test(name.trim()) ? name : `${name} form`;
}

/**
 * What a trigger points at, shared by the list's words (triggerText) and the
 * flowchart's trigger card (MG-145): any form, a form or tag by name, one
 * not chosen yet, or one the account no longer has.
 */
export type TriggerTarget =
  | { kind: "any_form" }
  | { kind: "form" | "tag"; name: string }
  | { kind: "no_tag" }
  | { kind: "deleted_form" | "deleted_tag" };

export function triggerTarget(t: Trigger, tags: Named[], forms: Named[]): TriggerTarget {
  if (t.type === "signed_up") {
    if (!t.form_id) return { kind: "any_form" };
    const form = forms.find((f) => f.id === t.form_id);
    return form ? { kind: "form", name: formName(form.name) } : { kind: "deleted_form" };
  }
  if (!t.tag_id) return { kind: "no_tag" };
  const tag = tags.find((x) => x.id === t.tag_id);
  return tag ? { kind: "tag", name: tag.name } : { kind: "deleted_tag" };
}

/**
 * A trigger in words, for the list and the automation's page: "Signs up
 * through Newsletter form", "Tag VIP added", "Tag VIP removed". Tags and
 * forms are the account's, to name the ones the trigger points at.
 */
export function triggerText(t: Trigger | null, tags: Named[], forms: Named[]): string {
  if (!t) return "No trigger yet";
  const target = triggerTarget(t, tags, forms);
  const verb = t.type === "tag_added" ? "added" : "removed";
  switch (target.kind) {
    case "any_form":
      return "Signs up through any form";
    case "form":
      return `Signs up through ${target.name}`;
    case "deleted_form":
      return "Signs up through a deleted form";
    case "no_tag":
      return `Tag ${verb}, no tag chosen yet`;
    case "tag":
      return `Tag ${target.name} ${verb}`;
    case "deleted_tag":
      return `Tag ${verb}, but the tag was deleted`;
  }
}

/** "3 of 20 automations", or the limit's message once the account is at it. */
export function limitText(count: number, limit: number): string {
  if (count >= limit) {
    return `You have ${count.toLocaleString()} automations, the most an account can have. Delete one you no longer use to add another.`;
  }
  return `${count.toLocaleString()} of ${limit.toLocaleString()} automations`;
}
