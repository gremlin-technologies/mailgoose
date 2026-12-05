// What an active or paused automation did, on its flowchart (MG-147): the
// counts under each card from its report (GET …/report), the Yes and No
// counts on an if/else's lines, and the words for a run's state. Kept apart
// from the components so the words can be tested against report fixtures.
import type { components } from "../api/schema";

export type Report = components["schemas"]["AutomationReport"];
export type StepReport = components["schemas"]["AutomationStepReport"];
export type Run = components["schemas"]["AutomationRun"];
export type RunStatus = components["schemas"]["AutomationRunStatus"];
export type EndReason = components["schemas"]["AutomationEndReason"];

/** "61%": n of of, rounded; "0%" when of is 0. */
export function percent(n: number, of: number): string {
  if (of <= 0) return "0%";
  return `${Math.round((100 * n) / of)}%`;
}

/**
 * A step card's counts: "38 here now · 412 passed" (passed is every run that
 * reached the step and moved on, or ended there); a send card adds what its
 * email did, "412 sent · 61% opened · 9% clicked", opens and clicks as
 * shares of the copies delivered, as the campaign report counts them. A
 * send card leaves out "here now" when none is waiting on it.
 */
export function stepCountText(s: StepReport): string {
  const here = `${s.here_now.toLocaleString()} here now`;
  if (s.type === "send_email" && s.report) {
    const r = s.report;
    const parts = [`${r.recipients.toLocaleString()} sent`];
    if (r.opens && r.clicks) {
      parts.push(`${percent(r.opens.unique, r.delivered)} opened`, `${percent(r.clicks.unique, r.delivered)} clicked`);
    } else {
      parts.push("not tracked");
    }
    return (s.here_now > 0 ? [here, ...parts] : parts).join(" · ");
  }
  return `${here} · ${Math.max(0, s.reached - s.here_now).toLocaleString()} passed`;
}

/** An if/else's count on one of its lines: how many runs went down that path. */
export function armCount(s: StepReport | undefined, side: "yes" | "no"): number | null {
  if (!s || s.type !== "branch") return null;
  return s[side];
}

/** The report's steps by id, for the cards to look theirs up. */
export function reportSteps(r: Report): Map<string, StepReport> {
  return new Map(r.steps.map((s) => [s.step_id, s]));
}

export const runStatusBadge: Record<RunStatus, { label: string; tone: "info" | "good" | "neutral" }> = {
  active: { label: "In progress", tone: "info" },
  completed: { label: "Completed", tone: "good" },
  exited: { label: "Ended early", tone: "neutral" },
};

/** Why a run ended early, in words. */
export const endReasonText: Record<EndReason, string> = {
  contact_unsubscribed: "Unsubscribed",
  contact_bounced: "Their email bounced",
  contact_complained: "Marked an email as spam",
  contact_unconfirmed: "Moved back to unconfirmed",
  contact_deleted: "Contact deleted",
  removed: "Taken out",
  automation_deleted: "Automation deleted",
  step_removed: "Their step was removed",
  waited_too_long: "Waited too long",
};

/** "2 days", "3 hours", "45 minutes", from a number of minutes; "no waits" for 0. */
export function waitTotal(minutes: number): string {
  if (minutes <= 0) return "no waits";
  const [n, one, many] =
    minutes % 1440 === 0 ? [minutes / 1440, "day", "days"] : minutes % 60 === 0 ? [minutes / 60, "hour", "hours"] : [minutes, "minute", "minutes"];
  return `${n.toLocaleString()} ${n === 1 ? one : many}`;
}

/** "1 contact", "3 contacts" and the like. */
export function count(n: number, one: string, many = `${one}s`): string {
  return `${n.toLocaleString()} ${n === 1 ? one : many}`;
}
