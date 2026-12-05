import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import { fakeApi, renderApp, signedIn } from "../test/render";
import type { Automation } from "./automation";
import { armCount, percent, stepCountText, waitTotal, type Report, type Run, type StepReport } from "./counts";
import type { Definition } from "./flow";
import { primaryAction } from "./lifecycle";

// MG-147: turning an automation on, publishing, pausing, resuming and
// discarding from the builder's top bar, the live counts on its cards from
// the report API, the Runs tab, and the other pages that show automations.

const id = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa";
const base = `/v1/automations/${id}`;
const vip = { id: "22222222-2222-4222-8222-222222222222", name: "VIP", contact_count: 1, created_at: "2026-11-18T10:00:00Z" };
const customers = { id: "33333333-3333-4333-8333-333333333333", name: "Customers", contact_count: 1, created_at: "2026-11-18T10:00:00Z" };
const welcome = {
  id: "55555555-5555-4555-8555-555555555555",
  name: "Welcome",
  kind: "blocks",
  version: 1,
  subject: "Welcome!",
  block_count: 2,
  created_at: "2026-11-18T10:00:00Z",
  updated_at: "2026-11-18T10:00:00Z",
};
const campaignId = "cccccccc-cccc-4ccc-8ccc-cccccccccccc";

const def: Definition = {
  trigger: { type: "tag_added", tag_id: vip.id },
  reentry: false,
  steps: [
    { id: "st_wait01", type: "wait", amount: 2, unit: "days" },
    { id: "st_send01", type: "send_email", email_id: welcome.id, tracking: true },
    {
      id: "st_brch01",
      type: "branch",
      condition: { type: "opened", step_id: "st_send01" },
      yes: [{ id: "st_tag001", type: "add_tag", tag_id: customers.id }],
      no: [],
    },
  ],
};

function automation(over: Partial<Automation> = {}): Automation {
  return {
    id,
    name: "Welcome series",
    status: "active",
    paused_reason: null,
    draft: structuredClone(def),
    draft_version: 7,
    live: structuredClone(def),
    live_version: 2,
    has_unpublished_changes: false,
    send_steps: [{ step_id: "st_send01", campaign_id: campaignId, email_id: welcome.id, email_version: 1, email_changed_since_publish: false }],
    problems: [],
    activated_at: "2026-12-01T10:00:00Z",
    loop_stopped_at: null,
    created_at: "2026-11-30T10:00:00Z",
    updated_at: "2026-12-01T10:00:00Z",
    ...over,
  };
}

const runCounts = (started: number, active: number, completed: number) => ({
  started,
  active,
  completed,
  exited: started - active - completed,
  exited_by_reason: {
    contact_unsubscribed: started - active - completed,
    contact_bounced: 0,
    contact_complained: 0,
    contact_unconfirmed: 0,
    contact_deleted: 0,
    removed: 0,
    automation_deleted: 0,
    step_removed: 0,
    waited_too_long: 0,
  },
});

const stepReport = (step_id: string, type: StepReport["type"], reached: number, here_now: number, over: Partial<StepReport> = {}): StepReport => ({
  step_id,
  type,
  reached,
  here_now,
  yes: null,
  no: null,
  campaign_id: null,
  report: null,
  ...over,
});

/** The report API's answer for the automation above. */
const report: Report = {
  automation_id: id,
  status: "active",
  live_version: 2,
  all_time: runCounts(452, 38, 300),
  last_30_days: runCounts(452, 38, 300),
  as_of: "2026-12-05T10:00:00Z",
  steps: [
    stepReport("st_wait01", "wait", 450, 38),
    stepReport("st_send01", "send_email", 412, 0, {
      campaign_id: campaignId,
      report: {
        campaign_id: campaignId,
        status: "sending",
        launched_at: "2026-12-01T10:00:00Z",
        tracking: true,
        recipients: 412,
        delivered: 400,
        bounced: 12,
        complaints: 0,
        unsubscribes: 3,
        opens: { unique: 244, estimated: false },
        clicks: { unique: 36, total: 50 },
        credits_used: 412,
        links: [{ position: 1, url: "https://example.com/menu", varies: false, unique_clicks: 36, total_clicks: 50 }],
        archived: false,
        as_of: "2026-12-05T10:00:00Z",
      } as unknown as StepReport["report"],
    }),
    stepReport("st_brch01", "branch", 412, 0, { yes: 300, no: 112 }),
    stepReport("st_tag001", "add_tag", 300, 0),
  ],
};

const runs: Run[] = [
  {
    id: 7,
    automation_id: id,
    contact_id: "00000000-0000-4000-8000-000000000001",
    email: "ana@example.com",
    status: "active",
    step_id: "st_wait01",
    started_at: "2026-12-04T10:00:00Z",
    ended_at: null,
    end_reason: null,
  },
  {
    id: 6,
    automation_id: id,
    contact_id: "00000000-0000-4000-8000-000000000002",
    email: "bo@example.com",
    status: "completed",
    step_id: null,
    started_at: "2026-12-02T10:00:00Z",
    ended_at: "2026-12-04T10:00:00Z",
    end_reason: null,
  },
  {
    id: 5,
    automation_id: id,
    contact_id: null,
    email: null,
    status: "exited",
    step_id: "st_send01",
    started_at: "2026-12-01T10:00:00Z",
    ended_at: "2026-12-01T11:00:00Z",
    end_reason: "contact_deleted",
  },
];

const failure = (status: number, code: string, message: string, details?: unknown) => ({
  status,
  body: { error: { code, message, hint: "", details } },
});

const summary = (action: "activate" | "publish" | "resume", over: Record<string, unknown> = {}) =>
  failure(409, "confirmation_required", "Confirm to go ahead.", {
    code: "482913",
    expires_at: "2026-12-05T10:10:00Z",
    summary: {
      action,
      trigger: def.trigger,
      steps: 4,
      emails: [
        {
          step_id: "st_send01",
          name: "Welcome",
          subject: "Welcome!",
          from: { name: "Pat's Bakery", email: "hello@bakery.example" },
          reply_to: [],
          tracking: true,
          changed: action === "publish",
          shared_domain: false,
          sender: null,
        },
      ],
      longest_path: { steps: 4, emails: 1, wait_minutes: 2880 },
      removed_steps: [],
      runs_active: 38,
      runs_ending: 0,
      test_mode: false,
      warnings: [{ step_id: "st_send01", code: "image_missing_alt", message: "An image has no alt text." }],
      ...over,
    },
  });

/** A fake API for one automation, its report and runs, and the lifecycle endpoints. */
function server(start: Automation, opts: { notReady?: boolean } = {}) {
  let a = start;
  let rs = structuredClone(runs);
  const confirmed = (action: "activate" | "publish" | "resume") => (b: unknown) => {
    if (opts.notReady) {
      return failure(422, "not_ready", "Fix the automation first.", {
        problems: [
          { step_id: "st_send01", code: "missing_email", message: "Choose the email this step sends.", hint: "" },
          { step_id: null, code: "no_trigger", message: "Choose a trigger.", hint: "" },
        ],
      });
    }
    if (action === "resume" && !a.has_unpublished_changes) {
      a = { ...a, status: "active", paused_reason: null };
      return { status: 200, body: { automation: a, published: false, version: null, runs_ended: 0 } };
    }
    if ((b as { confirm?: string } | undefined)?.confirm !== "482913") return summary(action);
    a = { ...a, status: "active", live: structuredClone(a.draft), live_version: (a.live_version ?? 0) + 1, has_unpublished_changes: false, loop_stopped_at: null };
    return { status: 200, body: { automation: a, published: true, version: a.live_version, runs_ended: 0 } };
  };
  const api = fakeApi({
    ...signedIn,
    [`GET ${base}`]: () => ({ status: 200, body: a }),
    [`PATCH ${base}`]: (b) => {
      const { reentry } = b as { reentry?: boolean };
      if (reentry !== undefined) a = { ...a, draft: { ...a.draft, reentry }, draft_version: a.draft_version + 1, has_unpublished_changes: a.status !== "draft" };
      return { status: 200, body: a };
    },
    [`DELETE ${base}`]: () => ({ status: 204 }),
    [`GET ${base}/report`]: () => ({ status: 200, body: report }),
    [`GET ${base}/runs`]: () => ({ status: 200, body: { data: rs, next_cursor: null } }),
    [`DELETE ${base}/runs/7`]: () => {
      rs = rs.map((r) => (r.id === 7 ? { ...r, status: "exited", ended_at: "2026-12-05T10:00:00Z", end_reason: "removed" } : r));
      return { status: 200, body: rs[0] };
    },
    [`POST ${base}/activate`]: confirmed("activate"),
    [`POST ${base}/publish`]: confirmed("publish"),
    [`POST ${base}/resume`]: confirmed("resume"),
    [`POST ${base}/pause`]: () => {
      a = { ...a, status: "paused" };
      return { status: 200, body: a };
    },
    [`POST ${base}/discard-changes`]: () => {
      a = { ...a, draft: structuredClone(a.live ?? a.draft), draft_version: a.draft_version + 1, has_unpublished_changes: false };
      return { status: 200, body: a };
    },
    [`POST ${base}/test`]: (b) => ({
      status: 200,
      body: {
        automation_id: id,
        to: (b as { to?: string }).to ?? "pat@example.com",
        sent: 1,
        skipped: 0,
        steps: [{ step_id: "st_send01", email_id: welcome.id, name: "Welcome", subject: "Welcome!", status: "sent", reason: null, from: null, problems: [] }],
        sent_today: 3,
        daily_limit: 50,
      },
    }),
    "GET /v1/tags": () => ({ status: 200, body: { data: [vip, customers], next_cursor: null } }),
    "GET /v1/forms": () => ({ status: 200, body: { data: [], next_cursor: null } }),
    "GET /v1/contact-fields": () => ({ status: 200, body: { data: [], next_cursor: null } }),
    "GET /v1/emails": () => ({ status: 200, body: { data: [welcome], next_cursor: null } }),
  });
  return {
    fetch: api.fetch,
    calls: api.calls,
    get automation() {
      return a;
    },
  };
}

const sent = (s: ReturnType<typeof server>, method: string, end: string) =>
  s.calls.filter((c) => c.method === method && c.path === base + end).map((c) => c.body);

async function chart() {
  const region = await screen.findByRole("region", { name: "Flowchart" });
  await within(region).findAllByRole("button", { name: /^Trigger, / });
  return region;
}

async function pick(label: string) {
  await userEvent.setup().click(screen.getByRole("button", { name: "More actions" }));
  await userEvent.setup().click(within(screen.getByRole("menu", { name: "Automation actions" })).getByRole("menuitem", { name: label }));
}

describe("count words, from report fixtures", () => {
  const byId = new Map(report.steps.map((s) => [s.step_id, s]));

  it("says here now and passed on ordinary cards", () => {
    expect(stepCountText(byId.get("st_wait01")!)).toBe("38 here now · 412 passed");
    expect(stepCountText(byId.get("st_tag001")!)).toBe("0 here now · 300 passed");
  });

  it("says sent, opened and clicked on send cards, as shares of delivered", () => {
    // 244 of 400 delivered opened, 36 of 400 clicked.
    expect(stepCountText(byId.get("st_send01")!)).toBe("412 sent · 61% opened · 9% clicked");
    expect(stepCountText({ ...byId.get("st_send01")!, here_now: 4 })).toBe("4 here now · 412 sent · 61% opened · 9% clicked");
    const untracked = { ...byId.get("st_send01")!.report!, opens: null, clicks: null };
    expect(stepCountText({ ...byId.get("st_send01")!, report: untracked })).toBe("412 sent · not tracked");
  });

  it("gives an if/else's Yes and No counts", () => {
    expect(armCount(byId.get("st_brch01"), "yes")).toBe(300);
    expect(armCount(byId.get("st_brch01"), "no")).toBe(112);
    expect(armCount(byId.get("st_wait01"), "yes")).toBeNull();
    expect(percent(1, 0)).toBe("0%");
    expect(waitTotal(2880)).toBe("2 days");
    expect(waitTotal(90)).toBe("90 minutes");
  });

  it("picks the top bar's primary action", () => {
    expect(primaryAction(automation({ status: "draft", live: null }))).toBe("activate");
    expect(primaryAction(automation({ status: "paused" }))).toBe("resume");
    expect(primaryAction(automation())).toBeNull();
    expect(primaryAction(automation({ has_unpublished_changes: true }))).toBe("publish");
    const changed = automation().send_steps.map((s) => ({ ...s, email_changed_since_publish: true }));
    expect(primaryAction(automation({ send_steps: changed }))).toBe("publish");
  });
});

describe("the builder when active", () => {
  it("shows each card's counts as the report API gives them, and a send step's report", async () => {
    const s = server(automation());
    const user = userEvent.setup();
    renderApp(`/automations/${id}`, s.fetch);
    const region = await chart();
    await within(region).findByText("38 here now · 412 passed");

    // Every counted step on the chart shows the report's own numbers.
    for (const step of report.steps) {
      if (step.report) continue;
      expect(within(region).getAllByText(stepCountText(step)).length).toBeGreaterThan(0);
    }
    expect(within(region).getByText("300 went down the Yes path.")).toBeTruthy();
    expect(within(region).getByText("112 went down the No path.")).toBeTruthy();
    expect(screen.getByText(/^Counts as of /)).toBeTruthy();

    // The send card's numbers open its email's report.
    const numbers = within(region).getByRole("button", { name: /^Report for Step 2, Send email Welcome: / });
    expect(numbers.textContent).toContain("412 sent · 61% opened · 9% clicked");
    await user.click(numbers);
    const dialog = screen.getByRole("dialog", { name: /^Report: Step 2, Send email Welcome/ });
    const tile = (label: string) => within(dialog).getByText(label, { selector: "dt" }).nextElementSibling?.textContent;
    expect(tile("Sent")).toBe("412");
    expect(tile("Opens")).toBe("244 (61.0%)");
    expect(tile("Clicks")).toBe("36 (9.0%) unique, 50 total");
    expect(within(dialog).getByText("https://example.com/menu", { exact: false })).toBeTruthy();
    // Nothing to publish: no primary button, and no backing campaign page was asked for.
    await user.click(within(dialog).getByRole("button", { name: "Close" }));
    expect(screen.queryByRole("button", { name: "Publish changes" })).toBeNull();
    expect(s.calls.some((c) => c.path.startsWith("/v1/campaigns/"))).toBe(false);
  });

  it("marks a send step whose email changed, and offers to publish it", async () => {
    const s = server(
      automation({ send_steps: automation().send_steps.map((x) => ({ ...x, email_changed_since_publish: true })), loop_stopped_at: "2026-12-04T10:00:00Z" }),
    );
    renderApp(`/automations/${id}`, s.fetch);
    const region = await chart();
    expect(await within(region).findByText("Email changed since it was published")).toBeTruthy();
    expect(screen.getByText("Stopped a loop between automations")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Publish changes" })).toBeTruthy();
  });

  it("publishes the unpublished changes from a summary, with the warnings linked to their steps", async () => {
    const s = server(automation({ has_unpublished_changes: true }));
    const user = userEvent.setup();
    renderApp(`/automations/${id}`, s.fetch);
    await chart();
    expect(screen.getByText("Unpublished changes")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "Publish changes" }));

    const dialog = await screen.findByRole("dialog", { name: "Publish the changes to Welcome series?" });
    await within(dialog).findByText("Starts when");
    expect(within(dialog).getByText("4 steps, 1 email, 2 days")).toBeTruthy();
    expect(within(dialog).getByText("38 contacts")).toBeTruthy();
    expect(within(dialog).getByText("(changed since it was published)")).toBeTruthy();
    const warnings = within(dialog).getByRole("list", { name: "Warnings" });
    expect(within(warnings).getByRole("button", { name: "Step 2, Send email Welcome" })).toBeTruthy();
    expect(sent(s, "POST", "/publish")).toEqual([{}]);

    await user.click(within(dialog).getByRole("button", { name: "Publish changes" }));
    expect(await screen.findByText(/^Published\. Contacts in it carry on/)).toBeTruthy();
    expect(sent(s, "POST", "/publish")).toEqual([{}, { confirm: "482913" }]);
    expect(screen.queryByText("Unpublished changes")).toBeNull();
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("pauses at once, then resumes with nothing to publish", async () => {
    const s = server(automation());
    const user = userEvent.setup();
    renderApp(`/automations/${id}`, s.fetch);
    await chart();
    await pick("Pause");
    expect(await screen.findByText(/^Paused\. No one new starts it/)).toBeTruthy();
    expect(screen.getByText("Paused", { exact: true })).toBeTruthy();

    await user.click(screen.getByRole("button", { name: "Resume" }));
    expect(await screen.findByText(/^Resumed\. Steps that came due/)).toBeTruthy();
    expect(sent(s, "POST", "/resume")).toEqual([{}]);
    expect(s.automation.status).toBe("active");
  });

  it("discards the unpublished changes after asking", async () => {
    const s = server(automation({ has_unpublished_changes: true }));
    const user = userEvent.setup();
    renderApp(`/automations/${id}`, s.fetch);
    await chart();
    await pick("Discard changes");
    const dialog = await screen.findByRole("dialog", { name: "Discard the unpublished changes?" });
    await user.click(within(dialog).getByRole("button", { name: "Discard changes" }));
    expect(await screen.findByText("Discarded. The draft is what's live again.")).toBeTruthy();
    expect(sent(s, "POST", "/discard-changes")).toHaveLength(1);
    expect(screen.queryByText("Unpublished changes")).toBeNull();
  });

  it("sends a test to the owner by default, or to an address", async () => {
    const s = server(automation());
    const user = userEvent.setup();
    renderApp(`/automations/${id}`, s.fetch);
    await chart();
    await pick("Test");
    const dialog = await screen.findByRole("dialog", { name: "Send a test" });
    const field = within(dialog).getByRole("textbox", { name: "Send it to" }) as HTMLInputElement;
    expect(field.placeholder).toBe("pat@example.com (you), if left empty");
    await user.click(within(dialog).getByRole("button", { name: "Send test" }));
    expect(await within(dialog).findByText(/^Sent 1 email to pat@example.com\./)).toBeTruthy();
    await user.type(field, "chef@example.com");
    await user.click(within(dialog).getByRole("button", { name: "Send test" }));
    await waitFor(() => expect(sent(s, "POST", "/test")).toEqual([{}, { to: "chef@example.com" }]));
  });

  it("saves the repeat setting", async () => {
    const s = server(automation());
    const user = userEvent.setup();
    renderApp(`/automations/${id}`, s.fetch);
    await chart();
    await pick("Settings");
    const dialog = await screen.findByRole("dialog", { name: "Settings" });
    await user.click(within(dialog).getByRole("checkbox", { name: "Contacts can go through this more than once" }));
    await user.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(sent(s, "PATCH", "")).toEqual([expect.objectContaining({ reentry: true })]);
    expect(await screen.findByText("Unpublished changes")).toBeTruthy();
  });

  it("keeps Delete for a paused automation, after asking", async () => {
    const active = server(automation());
    renderApp(`/automations/${id}`, active.fetch);
    await chart();
    await userEvent.setup().click(screen.getByRole("button", { name: "More actions" }));
    expect(screen.getByRole("menuitem", { name: "Delete" }).getAttribute("aria-disabled")).toBe("true");
    expect(screen.getByRole("menuitem", { name: "Pause" }).getAttribute("aria-disabled")).toBeNull();
  });

  it("deletes a paused automation and goes back to the list", async () => {
    const s = server(automation({ status: "paused" }));
    const user = userEvent.setup();
    renderApp(`/automations/${id}`, s.fetch);
    await chart();
    await pick("Delete");
    const dialog = await screen.findByRole("dialog", { name: "Delete Welcome series?" });
    expect(within(dialog).getByText(/The 38 contacts in it stop where they are/)).toBeTruthy();
    await user.click(within(dialog).getByRole("button", { name: "Delete automation" }));
    await waitFor(() => expect(screen.getByTestId("location").textContent).toBe("/automations"));
    expect(sent(s, "DELETE", "")).toHaveLength(1);
  });
});

describe("turning a draft on", () => {
  const draft = () => automation({ status: "draft", live: null, live_version: null, send_steps: [], activated_at: null });

  it("asks for the summary, then turns it on with the code", async () => {
    const s = server(draft());
    const user = userEvent.setup();
    renderApp(`/automations/${id}`, s.fetch);
    await chart();
    expect(s.calls.some((c) => c.path.endsWith("/report"))).toBe(false);
    await user.click(screen.getByRole("button", { name: "Turn on" }));
    const dialog = await screen.findByRole("dialog", { name: "Turn on Welcome series?" });
    expect(await within(dialog).findByText("Tag VIP added")).toBeTruthy();
    expect(within(dialog).queryByText("In progress")).toBeNull();
    await user.click(within(dialog).getByRole("button", { name: "Turn on" }));
    expect(await screen.findByText(/^Turned on\./)).toBeTruthy();
    expect(sent(s, "POST", "/activate")).toEqual([{}, { confirm: "482913" }]);
    // Now active, the counts come in.
    await waitFor(() => expect(s.calls.some((c) => c.path.endsWith("/report"))).toBe(true));
    expect(await screen.findByText("38 here now · 412 passed")).toBeTruthy();
  });

  it("lists what stops it, each linked to its step, and goes no further", async () => {
    const s = server(draft(), { notReady: true });
    const user = userEvent.setup();
    renderApp(`/automations/${id}`, s.fetch);
    await chart();
    await user.click(screen.getByRole("button", { name: "Turn on" }));
    const dialog = await screen.findByRole("dialog", { name: "Turn on Welcome series?" });
    const alert = await within(dialog).findByRole("alert");
    expect(within(alert).getByText("Fix these before you turn it on:")).toBeTruthy();
    expect(within(alert).getByRole("button", { name: /^Trigger, / })).toBeTruthy();
    await user.click(within(alert).getByRole("button", { name: "Step 2, Send email Welcome" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(await screen.findByRole("region", { name: "Send email" })).toBeTruthy();
    expect(sent(s, "POST", "/activate")).toEqual([{}]);
  });
});

describe("the Runs tab", () => {
  it("lists runs and takes one out after asking", async () => {
    const s = server(automation());
    const user = userEvent.setup();
    renderApp(`/automations/${id}?tab=runs`, s.fetch);
    const table = await screen.findByRole("table");
    const rows = within(table).getAllByRole("row").slice(1);
    expect(rows.map((r) => within(r).getAllByRole("cell")[1].textContent)).toEqual(["In progress", "Completed", "Ended early"]);
    expect(within(rows[0]).getByText("Step 1, Wait 2 days")).toBeTruthy();
    expect(within(rows[1]).getByText("Reached the end")).toBeTruthy();
    expect(within(rows[2]).getByText("Deleted contact")).toBeTruthy();
    expect(within(rows[2]).getByText("Contact deleted")).toBeTruthy();
    expect(screen.getByRole("link", { name: "Runs" }).getAttribute("aria-current")).toBe("page");

    await user.click(within(rows[0]).getByRole("button", { name: "Take ana@example.com out" }));
    const dialog = screen.getByRole("dialog", { name: "Take ana@example.com out?" });
    await user.click(within(dialog).getByRole("button", { name: "Take out" }));
    expect(await screen.findByText("Took ana@example.com out. They take no more steps.")).toBeTruthy();
    expect(within(table).getByText("Taken out")).toBeTruthy();
    expect(sent(s, "DELETE", "/runs/7")).toHaveLength(1);
  });
});

describe("an email's Used in", () => {
  const emailId = welcome.id;
  const doc = {
    schema_version: 1,
    settings: { subject: "Welcome!", preview_text: "", from_name: "", from_email: null, reply_to: null, background_color: "#f4f4f5", content_width: 600 },
    blocks: [{ id: "b_footer001", type: "footer", text: "" }],
  };
  const email = (automations: { id: string; name: string }[]) => ({
    id: emailId,
    name: "Welcome",
    kind: "blocks",
    version: 1,
    document: doc,
    automations,
    created_at: "2026-11-18T10:00:00Z",
    updated_at: "2026-11-18T10:00:00Z",
  });
  const routes = (automations: { id: string; name: string }[]) => ({
    ...signedIn,
    [`GET /v1/emails/${emailId}`]: () => ({ status: 200, body: email(automations) }),
    [`DELETE /v1/emails/${emailId}`]: () => ({ status: 204 }),
    "GET /v1/contact-fields": () => ({ status: 200, body: { data: [], next_cursor: null } }),
    "GET /v1/emails": () => ({ status: 200, body: { data: [], next_cursor: null } }),
    "POST /v1/emails/render": () => ({ status: 200, html: "<p>Hi</p>" }),
    [`POST /v1/emails/${emailId}/render`]: () => ({ status: 200, html: "<p>Hi</p>" }),
  });

  it("names the automations that send it, which keep it from being deleted", async () => {
    const api = fakeApi(routes([{ id, name: "Welcome series" }]));
    renderApp(`/emails/${emailId}`, api.fetch);
    const section = await screen.findByRole("region", { name: "Where it's used" });
    expect(within(section).getByRole("link", { name: "Welcome series" }).getAttribute("href")).toBe(`/automations/${id}`);
    expect(within(section).getByText(/so it can't be deleted/)).toBeTruthy();
    expect(within(section).queryByRole("button", { name: "Delete email" })).toBeNull();
  });

  it("deletes an email no automation sends, after asking", async () => {
    const api = fakeApi(routes([]));
    const user = userEvent.setup();
    renderApp(`/emails/${emailId}`, api.fetch);
    const section = await screen.findByRole("region", { name: "Where it's used" });
    await user.click(within(section).getByRole("button", { name: "Delete email" }));
    await user.click(within(screen.getByRole("dialog", { name: "Delete Welcome?" })).getByRole("button", { name: "Delete email" }));
    await waitFor(() => expect(screen.getByTestId("location").textContent).toBe("/emails"));
    expect(api.calls.filter((c) => c.method === "DELETE")).toHaveLength(1);
  });

  it("words the in-use refusal for the web app", async () => {
    const api = fakeApi({
      ...routes([]),
      [`DELETE /v1/emails/${emailId}`]: () =>
        failure(409, "email_in_use", "An automation sends this email.", { automations: [{ id, name: "Welcome series" }] }),
    });
    const user = userEvent.setup();
    renderApp(`/emails/${emailId}`, api.fetch);
    const section = await screen.findByRole("region", { name: "Where it's used" });
    await user.click(within(section).getByRole("button", { name: "Delete email" }));
    const dialog = screen.getByRole("dialog", { name: "Delete Welcome?" });
    await user.click(within(dialog).getByRole("button", { name: "Delete email" }));
    const alert = await within(dialog).findByRole("alert");
    expect(alert.textContent).not.toMatch(/mailgoose [a-z]|--[a-z]/);
    expect(alert.textContent).toContain("An automation sends this email.");
    expect(alert.textContent).toContain("Give those automations' send steps another email, then delete this one.");
  });
});
