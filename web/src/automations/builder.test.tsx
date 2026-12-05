import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import { expectAccessible } from "../test/axe";
import { apiError, fakeApi, renderApp, signedIn } from "../test/render";
import type { Automation } from "./automation";
import { earlierSends, insertName, locate, moveDownPlace, moveUpPlace, problemText, stepsInside } from "./edit";
import type { Condition, Definition, Problem, Step } from "./flow";
import { conditionFor } from "./Panel";
import { conflictText } from "./AutomationPage";

/** The text of the element's aria-describedby, as a screen reader reads its description. */
function description(el: Element | null | undefined) {
  const ids = el?.getAttribute("aria-describedby")?.split(" ") ?? [];
  return ids.map((id) => document.getElementById(id)?.textContent ?? "").join(" ");
}

// MG-146: editing in the automation builder. A fake API keeps the draft and
// applies the step operations as the real one does, so what the page shows
// after each change is what the API saved.

const vip = { id: "22222222-2222-4222-8222-222222222222", name: "VIP", contact_count: 1, created_at: "2026-11-18T10:00:00Z" };
const customers = { id: "33333333-3333-4333-8333-333333333333", name: "Customers", contact_count: 1, created_at: "2026-11-18T10:00:00Z" };
const company = { id: "44444444-4444-4444-8444-444444444444", key: "company", name: "Company", created_at: "2026-11-18T10:00:00Z" };
const newsletter = {
  id: "88888888-8888-4888-8888-888888888888",
  name: "Newsletter",
};
const email = (eid: string, name: string) => ({
  id: eid,
  name,
  kind: "blocks",
  version: 1,
  subject: `${name}!`,
  block_count: 2,
  created_at: "2026-11-18T10:00:00Z",
  updated_at: "2026-11-18T10:00:00Z",
});
const welcome = email("55555555-5555-4555-8555-555555555555", "Welcome");
const followUp = email("66666666-6666-4666-8666-666666666666", "Follow-up");
const id = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa";

const send = (sid: string, emailId: string | null, tracking = true): Step => ({ id: sid, type: "send_email", email_id: emailId, tracking });
const wait = (sid: string, amount: number | null, unit: "minutes" | "hours" | "days" = "days"): Step => ({ id: sid, type: "wait", amount, unit });
const tag = (sid: string, type: "add_tag" | "remove_tag", tagId: string | null): Step => ({ id: sid, type, tag_id: tagId });
const branch = (sid: string, condition: Condition | null, yes: Step[] = [], no: Step[] = []): Step => ({
  id: sid,
  type: "branch",
  condition,
  yes,
  no,
});

/** The draft's gaps, as the API lists them (the codes the panel shows). */
function problemsOf(def: Definition): Problem[] {
  const out: Problem[] = [];
  const add = (step_id: string | null, code: Problem["code"], message: string) => out.push({ step_id, code, message });
  if (!def.trigger) add(null, "no_trigger", "Choose a trigger: signs up through a form, tag is added or tag is removed.");
  else if (def.trigger.type !== "signed_up" && !def.trigger.tag_id) add(null, "missing_tag", "Choose the tag the trigger watches.");
  const walk = (steps: Step[]) => {
    for (const s of steps) {
      if (s.type === "send_email" && !s.email_id) add(s.id, "missing_email", "Choose the email this step sends.");
      if (s.type === "wait" && s.amount === null) add(s.id, "missing_wait", "Choose how long to wait, from 1 minute to 365 days.");
      if ((s.type === "add_tag" || s.type === "remove_tag") && !s.tag_id) add(s.id, "missing_tag", "Choose the tag this step adds.");
      if (s.type === "branch") {
        const c = s.condition;
        if (!c) add(s.id, "missing_condition", "Choose what this if/else checks.");
        else if (c.type === "has_tag" && !c.tag_id) add(s.id, "missing_tag", "Choose the tag this if/else checks for.");
        else if ((c.type === "opened" || c.type === "clicked") && !c.step_id) add(s.id, "missing_step", "Choose the earlier send step.");
        walk(s.yes);
        walk(s.no);
      }
    }
  };
  walk(def.steps);
  return out;
}

/** Finds the list a step is on, or a path's list ("trigger", "st_x:yes"). */
function listOf(def: Definition, stepId: string): Step[] | null {
  const walk = (steps: Step[]): Step[] | null => {
    for (const s of steps) {
      if (s.id === stepId) return steps;
      if (s.type === "branch") {
        const found = walk(s.yes) ?? walk(s.no);
        if (found) return found;
      }
    }
    return null;
  };
  return walk(def.steps);
}
function pathList(def: Definition, path: string): Step[] {
  if (path === "trigger") return def.steps;
  const [bid, side] = path.split(":");
  const b = locate(def, bid)!.step as Extract<Step, { type: "branch" }>;
  return side === "yes" ? b.yes : b.no;
}

/**
 * A fake API holding one automation's draft, applying step operations to
 * it with draft_version checks, as MG-136's endpoints do.
 */
function server(start: Definition, over: Partial<Automation> = {}) {
  let next = 0;
  const tags = [vip, customers];
  const emails = [welcome, followUp];
  let a: Automation = {
    id,
    name: "Welcome series",
    status: "draft",
    paused_reason: null,
    draft: structuredClone(start),
    draft_version: 3,
    live: null,
    live_version: null,
    has_unpublished_changes: false,
    send_steps: [],
    problems: problemsOf(start),
    activated_at: null,
    loop_stopped_at: null,
    created_at: "2026-12-04T10:00:00Z",
    updated_at: "2026-12-04T10:00:00Z",
    ...over,
  };
  const state = { conflictNext: false };
  const saved = () => {
    a = { ...a, draft_version: a.draft_version + 1, problems: problemsOf(a.draft) };
    return a;
  };
  /** A stale version, or one changed elsewhere just now (conflictNext), is a 409 version_conflict. */
  const stale = (v: number) => {
    if (state.conflictNext) {
      state.conflictNext = false;
      a = { ...a, draft_version: a.draft_version + 1 };
    } else if (v === a.draft_version) return null;
    return {
      status: 409,
      body: { error: { code: "version_conflict", message: "The draft changed.", hint: "", details: { current_draft_version: a.draft_version } } },
    };
  };
  const stepId = (url: URL) => url.pathname.split("/")[5];
  const base = `/v1/automations/${id}`;
  const api = fakeApi({
    ...signedIn,
    [`GET ${base}`]: () => ({ status: 200, body: a }),
    [`PATCH ${base}`]: (b) => {
      const body = b as { name?: string; trigger?: Definition["trigger"] };
      if (body.name !== undefined) {
        if (body.name === "Taken") return apiError(409, "automation_exists", "There's already an automation called Taken.");
        a = { ...a, name: body.name };
      }
      if (body.trigger !== undefined) {
        a.draft = { ...a.draft, trigger: body.trigger };
        saved();
      }
      return { status: 200, body: a };
    },
    [`POST ${base}/steps`]: (b) => {
      const body = b as { draft_version: number; step: Step; after?: string; path?: string };
      const conflict = stale(body.draft_version);
      if (conflict) return conflict;
      next++;
      const step = { ...body.step, id: `st_new${String(next).padStart(3, "0")}` } as Step;
      const list = body.after ? listOf(a.draft, body.after)! : pathList(a.draft, body.path ?? "trigger");
      const index = body.after ? list.findIndex((s) => s.id === body.after) + 1 : body.path ? 0 : list.length;
      list.splice(index, 0, step);
      saved();
      return { status: 201, body: { step, path: body.path ?? "trigger", index, automation: a } };
    },
    "GET /v1/tags": () => ({ status: 200, body: { data: tags, next_cursor: null } }),
    "POST /v1/tags": (b) => {
      const t = { id: "99999999-9999-4999-8999-999999999999", name: (b as { name: string }).name, contact_count: 0, created_at: "2026-12-05T10:00:00Z" };
      tags.push(t);
      return { status: 201, body: t };
    },
    "GET /v1/forms": () => ({ status: 200, body: { data: [newsletter], next_cursor: null } }),
    "GET /v1/contact-fields": () => ({ status: 200, body: { data: [company], next_cursor: null } }),
    "GET /v1/emails": () => ({ status: 200, body: { data: emails, next_cursor: null } }),
    "POST /v1/emails": (b) => {
      const made = { ...email("77777777-7777-4777-8777-777777777777", (b as { name: string }).name), subject: "" };
      emails.unshift(made);
      return { status: 201, body: { ...made, document: { settings: { subject: "" } }, automations: [] } };
    },
  });
  // Routes with a step id in the path.
  const fetch = async (req: Request) => {
    const url = new URL(req.url);
    const m = url.pathname.match(/^\/v1\/automations\/[^/]+\/steps\/(st_[a-z0-9]+)(\/move)?$/);
    if (m) {
      const text = await req.clone().text();
      const body = text ? JSON.parse(text) : undefined;
      api.calls.push({ method: req.method, path: url.pathname, body: body ?? Object.fromEntries(url.searchParams) });
      const sid = stepId(url);
      const loc = locate(a.draft, sid);
      if (!loc) return json(apiError(404, "step_not_found", "No such step."));
      const version = body?.draft_version ?? Number(url.searchParams.get("draft_version"));
      const conflict = stale(version);
      if (conflict) return json(conflict);
      const list = listOf(a.draft, sid)!;
      if (req.method === "PATCH") {
        const changed = { ...loc.step, ...body.fields } as Step;
        list[loc.index] = changed;
        saved();
        return json({ status: 200, body: { step: changed, path: loc.path, index: loc.index, automation: a } });
      }
      if (req.method === "DELETE") {
        list.splice(loc.index, 1);
        const removed = [sid, ...(loc.step.type === "branch" ? [...loc.step.yes, ...loc.step.no].map((s) => s.id) : [])];
        saved();
        return json({ status: 200, body: { removed_step_ids: removed, automation: a } });
      }
      // Move along its own path.
      list.splice(loc.index, 1);
      const index = body.after ? list.findIndex((s: Step) => s.id === body.after) + 1 : 0;
      list.splice(index, 0, loc.step);
      saved();
      return json({ status: 200, body: { step: loc.step, path: loc.path, index, automation: a } });
    }
    if (url.pathname.match(/^\/v1\/emails\/[^/]+\/preview$/)) {
      return new Response("<p>Hello</p>", { status: 200, headers: { "Content-Type": "text/html" } });
    }
    return api.fetch(req);
  };
  return {
    fetch,
    calls: api.calls,
    get automation() {
      return a;
    },
    conflictNext() {
      state.conflictNext = true;
    },
  };
}

function json(reply: { status: number; body?: unknown }) {
  return new Response(JSON.stringify(reply.body), { status: reply.status, headers: { "Content-Type": "application/json" } });
}

const linear: Definition = {
  trigger: { type: "tag_added", tag_id: vip.id },
  reentry: false,
  steps: [send("st_send01", welcome.id), wait("st_wait01", 2)],
};

async function chart() {
  const region = await screen.findByRole("region", { name: "Flowchart" });
  await within(region).findAllByRole("button", { name: /^Trigger, / });
  return region;
}

const panel = () => screen.getByRole("region", { name: /^(Trigger|Send email|Wait|Add tag|Remove tag|If\/else)$/ });
const sent = (s: ReturnType<typeof server>, method: string, end: string) =>
  s.calls.filter((c) => c.method === method && c.path.endsWith(end)).map((c) => c.body);

describe("the builder's editing helpers", () => {
  const def: Definition = {
    trigger: null,
    reentry: false,
    steps: [
      send("st_a00001", welcome.id),
      wait("st_a00002", 1),
      branch("st_a00003", { type: "opened", step_id: "st_a00001" }, [send("st_a00004", followUp.id), branch("st_a00005", null, [tag("st_a00006", "add_tag", vip.id)])], []),
    ],
  };

  it("moves a step along its path, never past an if/else, and counts what an if/else holds", () => {
    const at = (sid: string) => locate(def, sid)!;
    expect(at("st_a00001")).toMatchObject({ path: "trigger", index: 0 });
    expect(at("st_a00006")).toMatchObject({ path: "st_a00005:yes", side: "yes", index: 0 });
    expect(moveUpPlace(at("st_a00001"))).toBeNull();
    expect(moveDownPlace(at("st_a00001"))).toEqual({ after: "st_a00002" });
    expect(moveUpPlace(at("st_a00002"))).toEqual({ path: "trigger" });
    // Just above an if/else, a step can't go down; an if/else moves neither way.
    expect(moveDownPlace(at("st_a00002"))).toBeNull();
    expect(moveUpPlace(at("st_a00003"))).toBeNull();
    expect(moveDownPlace(at("st_a00004"))).toBeNull();
    expect(stepsInside(at("st_a00003").step)).toBe(3);
    expect(stepsInside(at("st_a00001").step)).toBe(0);
  });

  it("lists the send steps an if/else can check and names each + by where it inserts", () => {
    expect(earlierSends(def, "st_a00003").map((s) => s.id)).toEqual(["st_a00001"]);
    expect(earlierSends(def, "st_a00005").map((s) => s.id)).toEqual(["st_a00001", "st_a00004"]);
    const refs = { tags: [vip], forms: [], fields: [], emails: [welcome, followUp] };
    expect(insertName(def, { path: "trigger" }, refs, [])).toBe("Add a step after the trigger");
    expect(insertName(def, { after: "st_a00002" }, refs, [])).toBe("Add a step after Step 2, Wait 1 day");
    expect(insertName(def, { path: "st_a00003:no" }, refs, [])).toBe("Add the first step on the No path of Step 3, If opened Welcome");
    // A new opened condition starts on the nearest earlier send; a change of kind keeps what fits.
    expect(conditionFor("clicked", null, earlierSends(def, "st_a00005"))).toEqual({ type: "clicked", step_id: "st_a00004" });
    expect(conditionFor("field_equals", { type: "field_set", field_id: company.id }, [])).toEqual({
      type: "field_equals",
      field_id: company.id,
      value: null,
    });
    // The two codes whose API messages name a step by its id read in the panel's words.
    expect(problemText({ step_id: "st_a00003", code: "step_not_before", message: "Step st_x isn't…" })).not.toContain("st_");
  });
});

describe("editing the automation builder", () => {
  it("inserts a step from a +, offering an if/else only at the end of a path, and opens its settings", async () => {
    const user = userEvent.setup();
    const s = server(linear);
    renderApp(`/automations/${id}`, s.fetch);
    const region = await chart();

    // Between two steps, an if/else can't go.
    await user.click(within(region).getByRole("button", { name: "Add a step after Step 1, Send email Welcome" }));
    let menu = screen.getByRole("menu", { name: "Add a step" });
    const ifElse = within(menu).getByRole("menuitem", { name: "If/else" });
    expect(ifElse.getAttribute("aria-disabled")).toBe("true");
    expect(document.getElementById(ifElse.getAttribute("aria-describedby") ?? "")?.textContent).toBe("Goes at the end of a path");
    expect(within(menu).getAllByRole("menuitem").map((m) => m.textContent)).toEqual([
      "Send email",
      "Wait",
      "Add tag",
      "Remove tag",
      "If/else",
    ]);
    await user.click(ifElse);
    expect(screen.getByRole("menu")).toBeTruthy();
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("menu")).toBeNull();

    // At the end of the path it can, and picking it inserts it and opens its settings.
    await user.click(within(region).getByRole("button", { name: "Add a step after Step 2, Wait 2 days" }));
    menu = screen.getByRole("menu", { name: "Add a step" });
    expect(within(menu).getByRole("menuitem", { name: "If/else" }).getAttribute("aria-disabled")).toBeNull();
    await user.click(within(menu).getByRole("menuitem", { name: "If/else" }));
    await waitFor(() => expect(panel()).toBeTruthy());
    expect(sent(s, "POST", "/steps")).toEqual([
      { draft_version: 3, step: { type: "branch", condition: null, yes: [], no: [] }, after: "st_wait01" },
    ]);
    expect(within(panel()).getByRole("heading", { name: "If/else" })).toBe(document.activeElement);
    expect(within(region).getByRole("button", { name: "Step 3, If, No condition chosen yet, needs a fix" }).getAttribute("aria-pressed")).toBe(
      "true",
    );
    // Its two paths each get their own +.
    expect(within(region).getByRole("button", { name: "Add the first step on the Yes path of Step 3, If, No condition chosen yet" })).toBeTruthy();
    expect(within(region).getByRole("button", { name: "Add the first step on the No path of Step 3, If, No condition chosen yet" })).toBeTruthy();

    // A step first on the trigger's path goes in with path, and the next change sends the new version.
    await user.click(within(region).getByRole("button", { name: "Add a step after the trigger" }));
    await user.click(within(screen.getByRole("menu")).getByRole("menuitem", { name: "Wait" }));
    await waitFor(() => expect(within(panel()).getByRole("heading", { name: "Wait" })).toBeTruthy());
    expect(sent(s, "POST", "/steps")[1]).toEqual({ draft_version: 4, step: { type: "wait", amount: 1, unit: "days" }, path: "trigger" });
    expect(within(region).getByRole("button", { name: "Step 1, Wait 1 day" })).toBeTruthy();
    // No CLI commands or flags in what the page says.
    expect(screen.getByRole("main").textContent).not.toMatch(/mailgoose [a-z]|--[a-z]/);
  });

  it("saves a send step's email and tracking, shows its subject and preview, and keeps them after a reload", async () => {
    const user = userEvent.setup();
    const s = server({ ...linear, steps: [send("st_send01", null)] });
    const first = renderApp(`/automations/${id}`, s.fetch);
    let region = await chart();
    await user.click(within(region).getByRole("button", { name: "Step 1, Send email, No email chosen yet, needs a fix" }));
    expect(within(panel()).getByText("Choose the email this step sends.")).toBeTruthy();
    await user.selectOptions(within(panel()).getByLabelText("Email"), "Follow-up");
    await waitFor(() => expect(within(region).getByRole("button", { name: "Step 1, Send email Follow-up" })).toBeTruthy());
    expect(within(panel()).getByText("Follow-up!")).toBeTruthy();
    expect(await within(panel()).findByTitle("Preview of Follow-up")).toBeTruthy();
    expect(within(panel()).queryByText("Choose the email this step sends.")).toBeNull();
    await user.click(within(panel()).getByRole("switch", { name: /Count opens and clicks/ }));
    await waitFor(() => expect(sent(s, "PATCH", "/steps/st_send01")).toHaveLength(2));
    expect(sent(s, "PATCH", "/steps/st_send01")).toEqual([
      { draft_version: 3, fields: { email_id: followUp.id } },
      { draft_version: 4, fields: { tracking: false } },
    ]);
    expect(within(panel()).getByRole("link", { name: "Edit email" }).getAttribute("href")).toBe(`/emails/${followUp.id}`);

    first.unmount();
    renderApp(`/automations/${id}`, s.fetch);
    region = await chart();
    await user.click(within(region).getByRole("button", { name: "Step 1, Send email Follow-up" }));
    expect((within(panel()).getByLabelText("Email") as HTMLSelectElement).value).toBe(followUp.id);
    expect((within(panel()).getByRole("switch", { name: /Count opens and clicks/ }) as HTMLInputElement).checked).toBe(false);
  });

  it("makes a new email from a send step and opens the designer, which comes back to the step", async () => {
    const user = userEvent.setup();
    const s = server({ ...linear, steps: [send("st_send01", null)] });
    renderApp(`/automations/${id}`, s.fetch);
    const region = await chart();
    await user.click(within(region).getByRole("button", { name: /^Step 1, Send email/ }));
    await user.click(within(panel()).getByRole("button", { name: "New email" }));
    await user.type(within(panel()).getByLabelText("New email name"), "Day 1");
    await user.click(within(panel()).getByRole("button", { name: "Create and design" }));
    await waitFor(() => expect(screen.getByTestId("location").textContent).toBe("/emails/77777777-7777-4777-8777-777777777777"));
    expect(sent(s, "POST", "/v1/emails")).toEqual([{ name: "Day 1", kind: "blocks" }]);
    expect(sent(s, "PATCH", "/steps/st_send01")).toEqual([{ draft_version: 3, fields: { email_id: "77777777-7777-4777-8777-777777777777" } }]);
  });

  it("opens a step's settings from ?step=, as the designer comes back", async () => {
    const s = server(linear);
    renderApp(`/automations/${id}?step=st_send01`, s.fetch);
    await chart();
    await waitFor(() => expect(within(panel()).getByRole("heading", { name: "Send email" })).toBeTruthy());
    await waitFor(() => expect(screen.getByTestId("location").textContent).toBe(`/automations/${id}`));
  });

  it("saves a wait's amount and unit, refusing one over 365 days, and keeps them after a reload", async () => {
    const user = userEvent.setup();
    const s = server(linear);
    const first = renderApp(`/automations/${id}`, s.fetch);
    let region = await chart();
    await user.click(within(region).getByRole("button", { name: "Step 2, Wait 2 days" }));
    const amount = within(panel()).getByLabelText("Wait for");
    await user.clear(amount);
    await user.type(amount, "400");
    expect(within(panel()).getByText(/A wait is at most 365 days/)).toBeTruthy();
    expect(amount.getAttribute("aria-invalid")).toBe("true");
    await user.selectOptions(within(panel()).getByLabelText("Unit"), "Hours");
    await waitFor(() => expect(within(region).getByRole("button", { name: "Step 2, Wait 400 hours" })).toBeTruthy());
    expect(sent(s, "PATCH", "/steps/st_wait01")).toEqual([{ draft_version: 3, fields: { amount: 400, unit: "hours" } }]);
    await user.clear(amount);
    await user.type(amount, "36");
    await waitFor(() => expect(within(region).getByRole("button", { name: "Step 2, Wait 36 hours" })).toBeTruthy());
    expect(sent(s, "PATCH", "/steps/st_wait01").at(-1)).toEqual({ draft_version: 4, fields: { amount: 36, unit: "hours" } });

    first.unmount();
    renderApp(`/automations/${id}`, s.fetch);
    region = await chart();
    await user.click(within(region).getByRole("button", { name: "Step 2, Wait 36 hours" }));
    expect((within(panel()).getByLabelText("Wait for") as HTMLInputElement).value).toBe("36");
    expect((within(panel()).getByLabelText("Unit") as HTMLSelectElement).value).toBe("hours");
  });

  it("saves add and remove tag steps, making a new tag from the picker, and keeps them after a reload", async () => {
    const user = userEvent.setup();
    const s = server({ ...linear, steps: [tag("st_tag001", "add_tag", null), tag("st_tag002", "remove_tag", vip.id)] });
    const first = renderApp(`/automations/${id}`, s.fetch);
    let region = await chart();
    await user.click(within(region).getByRole("button", { name: "Step 1, Add tag, No tag chosen yet, needs a fix" }));
    await user.selectOptions(within(panel()).getByLabelText("Tag to add"), "New tag…");
    await user.type(within(panel()).getByLabelText("New tag name"), "Engaged");
    await user.click(within(panel()).getByRole("button", { name: "Add tag" }));
    await waitFor(() => expect(within(region).getByRole("button", { name: "Step 1, Add tag Engaged" })).toBeTruthy());
    await user.click(within(region).getByRole("button", { name: "Step 2, Remove tag VIP" }));
    await user.selectOptions(within(panel()).getByLabelText("Tag to remove"), "Customers");
    await waitFor(() => expect(within(region).getByRole("button", { name: "Step 2, Remove tag Customers" })).toBeTruthy());
    expect(sent(s, "PATCH", "/steps/st_tag001")).toEqual([{ draft_version: 3, fields: { tag_id: "99999999-9999-4999-8999-999999999999" } }]);
    expect(sent(s, "PATCH", "/steps/st_tag002")).toEqual([{ draft_version: 4, fields: { tag_id: customers.id } }]);

    first.unmount();
    renderApp(`/automations/${id}`, s.fetch);
    region = await chart();
    await user.click(within(region).getByRole("button", { name: "Step 1, Add tag Engaged" }));
    expect((within(panel()).getByLabelText("Tag to add") as HTMLSelectElement).selectedOptions[0].textContent).toBe("Engaged");
  });

  it("saves an if/else's condition as a sentence of pickers, and keeps it after a reload", async () => {
    const user = userEvent.setup();
    const s = server({ ...linear, steps: [send("st_send01", welcome.id), branch("st_if0001", null)] });
    const first = renderApp(`/automations/${id}`, s.fetch);
    let region = await chart();
    await user.click(within(region).getByRole("button", { name: "Step 2, If, No condition chosen yet, needs a fix" }));
    const what = () => within(panel()).getByLabelText("Contacts go down the Yes path when they");

    // Opened starts on the nearest earlier send step.
    await user.selectOptions(what(), "opened the email of");
    await waitFor(() => expect(within(region).getByRole("button", { name: "Step 2, If opened Welcome" })).toBeTruthy());
    expect((within(panel()).getByLabelText("Send step") as HTMLSelectElement).selectedOptions[0].textContent).toBe("Step 1, Send email Welcome");

    await user.selectOptions(what(), "have the tag");
    await waitFor(() => expect(within(region).getByRole("button", { name: /^Step 2, If has a tag, not chosen yet/ })).toBeTruthy());
    await user.selectOptions(within(panel()).getByLabelText("Tag"), "VIP");
    await waitFor(() => expect(within(region).getByRole("button", { name: "Step 2, If has tag VIP" })).toBeTruthy());

    await user.selectOptions(what(), "have the field set to");
    await user.selectOptions(within(panel()).getByLabelText("Field"), "Company");
    await user.type(within(panel()).getByLabelText(/^Value/), "  Acme ");
    await waitFor(() => expect(within(region).getByRole("button", { name: "Step 2, If Company is “Acme”" })).toBeTruthy());
    expect(sent(s, "PATCH", "/steps/st_if0001").map((b) => (b as { fields: unknown }).fields)).toEqual([
      { condition: { type: "opened", step_id: "st_send01" } },
      { condition: { type: "has_tag", tag_id: null } },
      { condition: { type: "has_tag", tag_id: vip.id } },
      { condition: { type: "field_equals", field_id: null, value: null } },
      { condition: { type: "field_equals", field_id: company.id, value: null } },
      { condition: { type: "field_equals", field_id: company.id, value: "Acme" } },
    ]);

    first.unmount();
    renderApp(`/automations/${id}`, s.fetch);
    region = await chart();
    await user.click(within(region).getByRole("button", { name: "Step 2, If Company is “Acme”" }));
    expect((what() as HTMLSelectElement).value).toBe("field_equals");
    expect((within(panel()).getByLabelText("Field") as HTMLSelectElement).value).toBe(company.id);
    expect((within(panel()).getByLabelText(/^Value/) as HTMLInputElement).value).toBe("Acme");
  });

  it("saves the trigger, its form or its tag, and keeps it after a reload", async () => {
    const user = userEvent.setup();
    const s = server(linear);
    const first = renderApp(`/automations/${id}`, s.fetch);
    let region = await chart();
    await user.click(within(region).getByRole("button", { name: "Trigger, When a contact gains the tag VIP" }));
    expect(within(panel()).getByRole("heading", { name: "Trigger" })).toBe(document.activeElement);
    await user.click(within(panel()).getByLabelText(/Tag is removed/));
    await waitFor(() => expect(within(region).getByRole("button", { name: "Trigger, When a contact loses the tag VIP" })).toBeTruthy());
    await user.click(within(panel()).getByLabelText(/Signs up through a form/));
    await waitFor(() => expect(within(region).getByRole("button", { name: "Trigger, When a contact signs up through any form" })).toBeTruthy());
    await user.selectOptions(within(panel()).getByLabelText("Form"), "Newsletter");
    await waitFor(() =>
      expect(within(region).getByRole("button", { name: "Trigger, When a contact signs up through Newsletter form" })).toBeTruthy(),
    );
    expect(sent(s, "PATCH", `/v1/automations/${id}`)).toEqual([
      { trigger: { type: "tag_removed", tag_id: vip.id } },
      { trigger: { type: "signed_up", form_id: null } },
      { trigger: { type: "signed_up", form_id: newsletter.id } },
    ]);

    first.unmount();
    renderApp(`/automations/${id}`, s.fetch);
    region = await chart();
    await user.click(within(region).getByRole("button", { name: /^Trigger, / }));
    expect((within(panel()).getByLabelText("Form") as HTMLSelectElement).value).toBe(newsletter.id);
  });

  it("reloads with a message when the draft changed somewhere else", async () => {
    const user = userEvent.setup();
    const s = server(linear);
    renderApp(`/automations/${id}`, s.fetch);
    const region = await chart();
    await user.click(within(region).getByRole("button", { name: "Step 1, Send email Welcome" }));
    s.conflictNext();
    await user.selectOptions(within(panel()).getByLabelText("Email"), "Follow-up");
    expect(await screen.findByText(conflictText)).toBeTruthy();
    expect(s.calls.filter((c) => c.method === "GET" && c.path === `/v1/automations/${id}`)).toHaveLength(2);
    // What's shown is the draft as the API has it; the next change goes with its version.
    expect((within(panel()).getByLabelText("Email") as HTMLSelectElement).value).toBe(welcome.id);
    await user.selectOptions(within(panel()).getByLabelText("Email"), "Follow-up");
    await waitFor(() => expect(within(region).getByRole("button", { name: "Step 1, Send email Follow-up" })).toBeTruthy());
    expect(sent(s, "PATCH", "/steps/st_send01").at(-1)).toEqual({ draft_version: 4, fields: { email_id: followUp.id } });
    expect(screen.queryByText(conflictText)).toBeNull();
  });

  it("shows problems on the right cards, lists them in the top bar, and clears them when fixed", async () => {
    const user = userEvent.setup();
    const draft: Definition = {
      trigger: { type: "tag_added", tag_id: null },
      reentry: false,
      steps: [send("st_send01", welcome.id), wait("st_wait01", null), send("st_send02", null)],
    };
    const s = server(draft);
    renderApp(`/automations/${id}`, s.fetch);
    const region = await chart();
    expect(region.querySelectorAll(".flow-dot")).toHaveLength(3);
    const dotted = Array.from(region.querySelectorAll(".flow-dot")).map((d) => d.closest("button")?.getAttribute("data-item"));
    expect(dotted).toEqual(["trigger", "st_wait01", "st_send02"]);
    expect(within(region).getByRole("button", { name: "Step 1, Send email Welcome" }).querySelector(".flow-dot")).toBeNull();

    await user.click(screen.getByRole("button", { name: "3 things to fix" }));
    expect(within(panel()).getByRole("heading", { name: "Trigger" })).toBeTruthy();
    expect(within(panel()).getByText("Choose the tag the trigger watches.")).toBeTruthy();
    await user.selectOptions(within(panel()).getByLabelText("Tag"), "Customers");
    await waitFor(() => expect(screen.getByRole("button", { name: "2 things to fix" })).toBeTruthy());

    await user.click(screen.getByRole("button", { name: "2 things to fix" }));
    expect(within(panel()).getByRole("heading", { name: "Wait" })).toBeTruthy();
    expect(within(panel()).getByText("Choose how long to wait, from 1 minute to 365 days.")).toBeTruthy();
    await user.type(within(panel()).getByLabelText("Wait for"), "3");
    await waitFor(() => expect(screen.getByRole("button", { name: "1 thing to fix" })).toBeTruthy());
    expect(within(panel()).queryByText(/Choose how long to wait/)).toBeNull();

    await user.click(screen.getByRole("button", { name: "1 thing to fix" }));
    await user.selectOptions(within(panel()).getByLabelText("Email"), "Welcome");
    await waitFor(() => expect(screen.queryByRole("button", { name: /to fix$/ })).toBeNull());
    expect(region.querySelectorAll(".flow-dot")).toHaveLength(0);
  });

  it("moves steps up and down from the panel and the card's menu, and deletes an if/else after saying what goes with it", async () => {
    const user = userEvent.setup();
    const s = server({
      ...linear,
      steps: [send("st_send01", welcome.id), wait("st_wait01", 2), branch("st_if0001", { type: "opened", step_id: "st_send01" }, [wait("st_wait02", 1)], [tag("st_tag001", "add_tag", vip.id)])],
    });
    renderApp(`/automations/${id}`, s.fetch);
    const region = await chart();
    await user.click(within(region).getByRole("button", { name: "Step 2, Wait 2 days" }));
    const up = within(panel()).getByRole("button", { name: "Move up" });
    // Just above the if/else, it can't go down.
    expect(within(panel()).getByRole("button", { name: "Move down" }).getAttribute("aria-disabled")).toBe("true");
    await user.click(up);
    await waitFor(() => expect(within(region).getByRole("button", { name: "Step 1, Wait 2 days" })).toBeTruthy());
    expect(sent(s, "POST", "/move")).toEqual([{ draft_version: 3, path: "trigger" }]);
    expect(within(panel()).getByText("Step 1")).toBeTruthy();
    expect(up.getAttribute("aria-disabled")).toBe("true");

    // The card's menu moves it back down.
    await user.click(within(region).getByRole("button", { name: "More for Step 1, Wait 2 days" }));
    const menu = screen.getByRole("menu", { name: "Step actions" });
    expect(within(menu).getByRole("menuitem", { name: "Move up" }).getAttribute("aria-disabled")).toBe("true");
    await user.click(within(menu).getByRole("menuitem", { name: "Move down" }));
    await waitFor(() => expect(within(region).getByRole("button", { name: "Step 2, Wait 2 days" })).toBeTruthy());
    expect(sent(s, "POST", "/move")[1]).toEqual({ draft_version: 4, after: "st_send01" });

    // Deleting the if/else asks first, naming the steps on its paths.
    await user.click(within(region).getByRole("button", { name: "More for Step 3, If opened Welcome" }));
    const branchMenu = screen.getByRole("menu", { name: "Step actions" });
    expect(description(within(branchMenu).getByRole("menuitem", { name: "Delete" }))).toBe("Takes the 2 steps on its paths with it");
    await user.click(within(branchMenu).getByRole("menuitem", { name: "Delete" }));
    const dialog = screen.getByRole("dialog", { name: "Delete this if/else?" });
    expect(dialog.textContent).toContain("The 2 steps on its Yes and No paths go with it.");
    await user.click(within(dialog).getByRole("button", { name: "Delete 3 steps" }));
    await waitFor(() => expect(within(region).queryByRole("group", { name: "Yes path" })).toBeNull());
    expect(sent(s, "DELETE", "/steps/st_if0001")).toEqual([{ draft_version: "5" }]);
    expect(document.activeElement).toBe(within(region).getByRole("button", { name: "Step 2, Wait 2 days" }));

    // A plain step goes at once from the panel.
    await user.click(within(region).getByRole("button", { name: "Step 2, Wait 2 days" }));
    await user.click(within(panel()).getByRole("button", { name: "Delete" }));
    await waitFor(() => expect(within(region).queryByRole("button", { name: "Step 2, Wait 2 days" })).toBeNull());
    expect(screen.queryByRole("region", { name: "Wait" })).toBeNull();
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("inserts, edits and deletes with the keyboard alone, and Escape closes the panel back to the card", async () => {
    const user = userEvent.setup();
    const s = server(linear);
    renderApp(`/automations/${id}`, s.fetch);
    const region = await chart();
    within(region).getByRole("button", { name: "Step 2, Wait 2 days" }).focus();
    // Tab past the card's menu to the + under the last step.
    await user.tab();
    await user.tab();
    expect(document.activeElement?.getAttribute("aria-label")).toBe("Add a step after Step 2, Wait 2 days");
    await user.keyboard("{Enter}");
    expect(document.activeElement?.textContent).toBe("Send email");
    expect(description(document.activeElement)).toBe("Send one of your emails.");
    await user.keyboard("{ArrowDown}{ArrowDown}");
    expect(document.activeElement?.textContent).toMatch(/^Add tag/);
    await user.keyboard("{Enter}");
    await waitFor(() => expect(within(panel()).getByRole("heading", { name: "Add tag" })).toBe(document.activeElement));

    // Into the panel, past its close button: pick the tag by keyboard.
    await user.tab();
    expect(document.activeElement).toBe(within(panel()).getByRole("button", { name: "Close settings" }));
    await user.tab();
    expect(document.activeElement).toBe(within(panel()).getByLabelText("Tag to add"));
    await user.selectOptions(document.activeElement as HTMLSelectElement, "VIP");
    await waitFor(() => expect(within(region).getByRole("button", { name: "Step 3, Add tag VIP" })).toBeTruthy());

    // Escape closes the panel and puts focus back on the card.
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("region", { name: "Add tag" })).toBeNull();
    await waitFor(() => expect(document.activeElement).toBe(within(region).getByRole("button", { name: "Step 3, Add tag VIP" })));

    // Enter opens it again; Escape on the card closes it too.
    await user.keyboard("{Enter}");
    await waitFor(() => expect(within(panel()).getByRole("heading", { name: "Add tag" })).toBe(document.activeElement));
    await user.keyboard("{Escape}");
    await waitFor(() => expect(document.activeElement).toBe(within(region).getByRole("button", { name: "Step 3, Add tag VIP" })));

    // Delete asks, and the dialog's Delete deletes it; focus goes to the card above.
    await user.keyboard("{Delete}");
    const dialog = screen.getByRole("dialog", { name: "Delete this step?" });
    expect(dialog.textContent).toContain("Step 3, Add tag VIP");
    // It opens on Cancel, the safe choice; Delete step is next.
    expect(document.activeElement).toBe(within(dialog).getByRole("button", { name: "Cancel" }));
    await user.tab();
    expect(document.activeElement).toBe(within(dialog).getByRole("button", { name: "Delete step" }));
    await user.keyboard("{Enter}");
    await waitFor(() => expect(within(region).queryByRole("button", { name: "Step 3, Add tag VIP" })).toBeNull());
    expect(sent(s, "DELETE", "/steps/st_new001")).toHaveLength(1);
    await waitFor(() => expect(document.activeElement).toBe(within(region).getByRole("button", { name: "Step 2, Wait 2 days" })));
  });

  it("renames the automation by clicking its name", async () => {
    const user = userEvent.setup();
    const s = server(linear);
    renderApp(`/automations/${id}`, s.fetch);
    await chart();
    await user.click(screen.getByRole("button", { name: "Welcome series" }));
    const box = screen.getByLabelText("Automation name");
    await user.clear(box);
    await user.type(box, "Taken{Enter}");
    expect(await screen.findByText("Automation names are unique. Pick another name.")).toBeTruthy();
    await user.clear(box);
    await user.type(box, "Day one{Enter}");
    expect(await screen.findByRole("heading", { level: 1, name: "Day one" })).toBeTruthy();
    expect(sent(s, "PATCH", `/v1/automations/${id}`)).toEqual([{ name: "Taken" }, { name: "Day one" }]);
    // Escape leaves the name as it was.
    await user.click(screen.getByRole("button", { name: "Day one" }));
    await user.type(screen.getByLabelText("Automation name"), " more{Escape}");
    expect(screen.getByRole("heading", { level: 1, name: "Day one" })).toBeTruthy();
    expect(sent(s, "PATCH", `/v1/automations/${id}`)).toHaveLength(2);
  });

  it("passes axe with the panel open, the + menu open, and on a phone-width bottom sheet's markup", async () => {
    const user = userEvent.setup();
    const s = server({ ...linear, steps: [...linear.steps, branch("st_if0001", null, [], [send("st_send02", null)])] });
    renderApp(`/automations/${id}`, s.fetch);
    const region = await chart();
    for (const name of ["Step 1, Send email Welcome", "Step 2, Wait 2 days", "Step 3, If, No condition chosen yet, needs a fix"]) {
      await user.click(within(region).getByRole("button", { name }));
      await act(() => expectAccessible());
    }
    await user.click(within(region).getByRole("button", { name: /^Trigger, / }));
    await act(() => expectAccessible());
    await user.click(within(region).getByRole("button", { name: "Add a step after Step 1, Send email Welcome" }));
    expect(screen.getByRole("menu")).toBeTruthy();
    await act(() => expectAccessible());
  });
});
