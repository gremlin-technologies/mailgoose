// Turning an automation on, publishing its changes and resuming it
// (MG-147): which of the three the top bar offers, and the summary and
// problems the API answers with, read from its error details as the
// campaign launch reads its own (campaigns/steps.tsx).
import { webWords } from "../api/hints";
import type { Failure } from "../api/result";
import type { Automation, Trigger } from "./automation";

export type LaunchAction = "activate" | "publish" | "resume";

/** Each action's words: the button, the dialog's title, its confirm button and what the page says once it's done. */
export const launchWords: Record<LaunchAction, { button: string; title: (name: string) => string; confirm: string; busy: string; done: string }> = {
  activate: {
    button: "Turn on",
    title: (name) => `Turn on ${name}?`,
    confirm: "Turn on",
    busy: "Turning on…",
    done: "Turned on. Contacts start it from the next time the trigger happens.",
  },
  publish: {
    button: "Publish changes",
    title: (name) => `Publish the changes to ${name}?`,
    confirm: "Publish changes",
    busy: "Publishing…",
    done: "Published. Contacts in it carry on in the new version.",
  },
  resume: {
    button: "Resume",
    title: (name) => `Resume ${name}?`,
    confirm: "Resume",
    busy: "Resuming…",
    done: "Resumed. Steps that came due while it was paused run now.",
  },
};

/** True when a send step's email was edited since the automation was published. */
export function emailsChanged(a: Automation): boolean {
  return a.send_steps.some((s) => s.email_changed_since_publish);
}

/**
 * The top bar's one primary action: Turn on for a draft, Resume for a
 * paused automation, Publish changes for an active one with changes
 * waiting (its draft, or an email edited since it was published), and
 * none for an active one with nothing to publish.
 */
export function primaryAction(a: Automation): LaunchAction | null {
  if (a.status === "draft") return "activate";
  if (a.status === "paused") return "resume";
  return a.has_unpublished_changes || emailsChanged(a) ? "publish" : null;
}

type Address = { name: string; email: string };

export type SummaryEmail = {
  step_id: string;
  name: string;
  subject: string;
  from: Address;
  reply_to: Address[];
  tracking: boolean;
  /** Published before with another email or version. */
  changed: boolean;
  shared_domain: boolean;
  sender: string | null;
};

export type SummaryWarning = { step_id: string | null; code: string; message: string; line?: number; url?: string };

export type AutomationSummary = {
  action: LaunchAction;
  trigger: Trigger | null;
  steps: number;
  emails: SummaryEmail[];
  longest: { steps: number; emails: number; wait_minutes: number };
  removed_steps: string[];
  runs_active: number;
  runs_ending: number;
  test_mode: boolean;
  warnings: SummaryWarning[];
};

export type AutomationConfirmation = { summary: AutomationSummary; code: string; expires_at: string };

const isObject = (v: unknown): v is Record<string, unknown> => typeof v === "object" && v !== null;
const isAddress = (v: unknown): v is Address => isObject(v) && typeof v.email === "string" && typeof v.name === "string";
const num = (v: unknown): number => (typeof v === "number" ? v : 0);
const str = (v: unknown): string => (typeof v === "string" ? v : "");

/** The summary and code in a confirmation_required answer; undefined when it isn't one. */
export function automationConfirmationOf(f: Failure): AutomationConfirmation | undefined {
  const d = f.details;
  if (f.code !== "confirmation_required" || !d || !isObject(d.summary)) return undefined;
  if (typeof d.code !== "string" || typeof d.expires_at !== "string") return undefined;
  const s = d.summary;
  const action = s.action === "publish" || s.action === "resume" ? s.action : "activate";
  const lp = isObject(s.longest_path) ? s.longest_path : {};
  return {
    code: d.code,
    expires_at: d.expires_at,
    summary: {
      action,
      trigger: isObject(s.trigger) ? (s.trigger as Trigger) : null,
      steps: num(s.steps),
      emails: (Array.isArray(s.emails) ? s.emails : []).filter(isObject).map((e) => ({
        step_id: str(e.step_id),
        name: str(e.name),
        subject: str(e.subject),
        from: isAddress(e.from) ? e.from : { name: "", email: "" },
        reply_to: Array.isArray(e.reply_to) ? e.reply_to.filter(isAddress) : [],
        tracking: e.tracking !== false,
        changed: e.changed === true,
        shared_domain: e.shared_domain === true,
        sender: typeof e.sender === "string" ? e.sender : null,
      })),
      longest: { steps: num(lp.steps), emails: num(lp.emails), wait_minutes: num(lp.wait_minutes) },
      removed_steps: Array.isArray(s.removed_steps) ? s.removed_steps.filter((x): x is string => typeof x === "string") : [],
      runs_active: num(s.runs_active),
      runs_ending: num(s.runs_ending),
      test_mode: s.test_mode === true,
      warnings: (Array.isArray(s.warnings) ? s.warnings : [])
        .filter((w): w is Record<string, unknown> => isObject(w) && typeof w.message === "string")
        .map((w) => ({
          step_id: typeof w.step_id === "string" ? w.step_id : null,
          code: str(w.code),
          message: str(w.message),
          line: typeof w.line === "number" ? w.line : undefined,
          url: typeof w.url === "string" ? w.url : undefined,
        })),
    },
  };
}

/** One thing that stops it, on its step (null for the trigger, undefined for the account's own). */
export type StepProblem = { step_id: string | null | undefined; code: string; message: string; hint: string };

/**
 * The problems a not_ready answer, or a test's skipped step, lists, each
 * worded for the web app (MG-121) and kept with the step it's on.
 */
export function stepProblemsOf(list: unknown): StepProblem[] {
  if (!Array.isArray(list)) return [];
  return list
    .filter((p): p is Record<string, unknown> => isObject(p) && typeof p.message === "string")
    .map((p) => {
      const code = str(p.code);
      const words = webWords(code, str(p.message), str(p.hint));
      return { step_id: p.step_id === null ? null : typeof p.step_id === "string" ? p.step_id : undefined, code, ...words };
    });
}
