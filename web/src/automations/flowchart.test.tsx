import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import { fakeApi, renderApp, signedIn } from "../test/render";
import type { Automation } from "./automation";
import { fitZoom, flowMoves, stepWords, waitLength, zoomStep, type Definition, type Problem, type Step } from "./flow";

// MG-145: the automation's draft drawn as a flowchart, read-only.

const vip = { id: "22222222-2222-4222-8222-222222222222", name: "VIP", contact_count: 1, created_at: "2026-11-18T10:00:00Z" };
const customers = { id: "33333333-3333-4333-8333-333333333333", name: "Customers", contact_count: 1, created_at: "2026-11-18T10:00:00Z" };
const company = { id: "44444444-4444-4444-8444-444444444444", key: "company", name: "Company", created_at: "2026-11-18T10:00:00Z" };
const email = (id: string, name: string) => ({
  id,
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
const gone = "77777777-7777-4777-8777-777777777777";
const id = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa";

function automation(draft: Definition, problems: Problem[] = []): Automation {
  return {
    id,
    name: "Welcome series",
    status: "draft",
    paused_reason: null,
    draft,
    draft_version: 3,
    live: null,
    live_version: null,
    has_unpublished_changes: false,
    send_steps: [],
    problems,
    activated_at: null,
    loop_stopped_at: null,
    created_at: "2026-12-04T10:00:00Z",
    updated_at: "2026-12-04T10:00:00Z",
  };
}

function server(a: Automation) {
  return fakeApi({
    ...signedIn,
    [`GET /v1/automations/${id}`]: () => ({ status: 200, body: a }),
    "GET /v1/tags": () => ({ status: 200, body: { data: [vip, customers], next_cursor: null } }),
    "GET /v1/forms": () => ({ status: 200, body: { data: [], next_cursor: null } }),
    "GET /v1/contact-fields": () => ({ status: 200, body: { data: [company], next_cursor: null } }),
    "GET /v1/emails": () => ({ status: 200, body: { data: [welcome, followUp], next_cursor: null } }),
  });
}

const send = (sid: string, emailId: string | null, tracking = true): Step => ({ id: sid, type: "send_email", email_id: emailId, tracking });
const wait = (sid: string, amount: number | null, unit: "minutes" | "hours" | "days" = "days"): Step => ({
  id: sid,
  type: "wait",
  amount,
  unit,
});
const tag = (sid: string, type: "add_tag" | "remove_tag", tagId: string | null): Step => ({ id: sid, type, tag_id: tagId });

const linear: Definition = {
  trigger: { type: "tag_added", tag_id: vip.id },
  reentry: false,
  steps: [send("st_send01", welcome.id), wait("st_wait01", 2), tag("st_tag001", "add_tag", customers.id), send("st_send02", followUp.id)],
};

// An if/else in an if/else in an if/else, each on the one before's Yes path.
const nested: Definition = {
  trigger: { type: "signed_up", form_id: null },
  reentry: false,
  steps: [
    send("st_aaaaa1", welcome.id),
    {
      id: "st_bbbbb1",
      type: "branch",
      condition: { type: "opened", step_id: "st_aaaaa1" },
      yes: [
        tag("st_ccccc1", "add_tag", vip.id),
        {
          id: "st_ddddd1",
          type: "branch",
          condition: { type: "has_tag", tag_id: vip.id },
          yes: [
            {
              id: "st_eeeee1",
              type: "branch",
              condition: { type: "field_equals", field_id: company.id, value: "Acme" },
              yes: [send("st_fffff1", followUp.id)],
              no: [],
            },
          ],
          no: [wait("st_ggggg1", 1)],
        },
      ],
      no: [tag("st_hhhhh1", "remove_tag", customers.id)],
    },
  ],
};

const empty: Definition = { trigger: null, reentry: false, steps: [] };

async function chart() {
  const region = await screen.findByRole("region", { name: "Flowchart" });
  await within(region).findAllByRole("button", { name: /^Trigger, / });
  return region;
}

/**
 * The chart's cards in reading (and Tab) order, by name. A card's name is
 * its own text (its place is visually hidden), so each is checked against
 * the name a role query computes too.
 */
function cardNames(region: HTMLElement): string[] {
  const cards = within(region)
    .getAllByRole("button")
    .filter((b) => b.hasAttribute("data-item"));
  return cards.map((b) => {
    const name = nameFor(b);
    expect(within(region).getByRole("button", { name })).toBe(b);
    return name;
  });
}

describe("the flowchart's words and moves", () => {
  it("names waits and steps that point at nothing, or at something deleted", () => {
    const refs = { tags: [vip], forms: [], fields: [], emails: [welcome] };
    expect(waitLength(1, "days")).toBe("1 day");
    expect(waitLength(30, "minutes")).toBe("30 minutes");
    expect(stepWords(send("st_x00001", null), refs, [], [])).toEqual({ kind: "Send email", sentence: ["No email chosen yet"], note: true });
    const deleted: Problem = { step_id: "st_x00001", code: "email_deleted", message: "" };
    expect(stepWords(send("st_x00001", gone), refs, [deleted], []).sentence).toEqual(["The email was deleted"]);
    expect(stepWords(send("st_x00001", gone), refs, [], []).sentence).toEqual(["An email"]);
    expect(stepWords(wait("st_x00002", null), refs, [], []).sentence).toEqual(["Length not set yet"]);
    const branch: Step = { id: "st_x00003", type: "branch", condition: null, yes: [], no: [] };
    expect(stepWords(branch, refs, [], []).sentence).toEqual(["No condition chosen yet"]);
    const clicked: Step = { ...branch, condition: { type: "clicked", step_id: "st_x00004" } };
    expect(stepWords(clicked, refs, [], [send("st_x00004", welcome.id), clicked]).sentence).toEqual([
      "clicked a link in ",
      { strong: "Welcome" },
    ]);
    expect(stepWords(clicked, refs, [], [clicked]).sentence).toEqual(["clicked a link in an email from an earlier step"]);
  });

  it("moves along paths, into and out of an if/else, and across its Yes and No paths", () => {
    const m = flowMoves(nested);
    expect(m.get("trigger")).toEqual({ down: "st_aaaaa1" });
    expect(m.get("st_aaaaa1")).toMatchObject({ up: "trigger", down: "st_bbbbb1" });
    expect(m.get("st_bbbbb1")).toMatchObject({ up: "st_aaaaa1", down: "st_ccccc1" });
    expect(m.get("st_ccccc1")).toMatchObject({ up: "st_bbbbb1", down: "st_ddddd1", right: "st_hhhhh1", left: undefined });
    // The card at the same place on the other path, or the other path's last.
    expect(m.get("st_ddddd1")).toMatchObject({ right: "st_hhhhh1" });
    expect(m.get("st_hhhhh1")).toMatchObject({ up: "st_bbbbb1", left: "st_ccccc1", right: undefined });
    expect(m.get("st_eeeee1")).toMatchObject({ up: "st_ddddd1", down: "st_fffff1", right: "st_ggggg1" });
    // An empty No path sends Right to the next if/else out.
    expect(m.get("st_fffff1")).toMatchObject({ up: "st_eeeee1", down: undefined, right: "st_ggggg1" });
    expect(m.get("st_ggggg1")).toMatchObject({ up: "st_ddddd1", left: "st_eeeee1", right: "st_hhhhh1" });
  });

  it("zooms in steps, and fits a chart without blowing a small one up", () => {
    expect(zoomStep(1, 1)).toBe(1.1);
    expect(zoomStep(1, -1)).toBe(0.9);
    expect(zoomStep(1.5, 1)).toBe(1.5);
    expect(zoomStep(0.25, -1)).toBe(0.25);
    expect(zoomStep(1.22, -1)).toBe(1.1);
    expect(fitZoom({ w: 2000, h: 500 }, { w: 1000, h: 800 })).toBe(0.5);
    expect(fitZoom({ w: 400, h: 300 }, { w: 1000, h: 800 })).toBe(1);
    expect(fitZoom({ w: 0, h: 0 }, { w: 1000, h: 800 })).toBe(1);
    expect(fitZoom({ w: 100000, h: 300 }, { w: 1000, h: 800 })).toBe(0.25);
  });
});

describe("automation flowchart", () => {
  it("draws a linear automation as one ordered list under its trigger, ending in End", async () => {
    renderApp(`/automations/${id}`, server(automation(linear)).fetch);
    const region = await chart();
    expect(screen.getByRole("heading", { level: 1, name: "Welcome series" })).toBeTruthy();
    expect(screen.getByText("Draft")).toBeTruthy();
    expect(within(screen.getByRole("main")).getByRole("link", { name: "Automations" }).getAttribute("href")).toBe("/automations");

    expect(cardNames(region)).toEqual([
      "Trigger, When a contact gains the tag VIP",
      "Step 1, Send email Welcome",
      "Step 2, Wait 2 days",
      "Step 3, Add tag Customers",
      "Step 4, Send email Follow-up",
    ]);
    const lists = within(region).getAllByRole("list");
    expect(lists).toHaveLength(1);
    expect(within(lists[0]).getAllByRole("listitem")).toHaveLength(4);
    expect(within(region).queryAllByRole("group", { name: /path/ })).toHaveLength(0);
    expect(within(region).getAllByText("End")).toHaveLength(1);
    // The wait is a pill on the line; the connectors are hidden from screen readers.
    expect(within(region).getByRole("button", { name: "Step 2, Wait 2 days" }).className).toContain("flow-pill");
    const lines = region.querySelectorAll("svg.flow-line");
    expect(lines.length).toBe(5);
    lines.forEach((svg) => expect(svg.getAttribute("aria-hidden")).toBe("true"));
  });

  it("draws if/else steps nested 3 deep as labelled Yes and No groups, each with its own list", async () => {
    renderApp(`/automations/${id}`, server(automation(nested)).fetch);
    const region = await chart();
    // Reading order is Tab order: each path, Yes before No.
    expect(cardNames(region)).toEqual([
      "Trigger, When a contact signs up through any form",
      "Step 1, Send email Welcome",
      "Step 2, If opened Welcome",
      "Yes path, step 1, Add tag VIP",
      "Yes path, step 2, If has tag VIP",
      "Yes path, step 1, If Company is “Acme”",
      "Yes path, step 1, Send email Follow-up",
      "No path, step 1, Wait 1 day",
      "No path, step 1, Remove tag Customers",
    ]);
    expect(within(region).getAllByRole("group", { name: "Yes path" })).toHaveLength(3);
    expect(within(region).getAllByRole("group", { name: "No path" })).toHaveLength(3);
    // The outer if/else's Yes path holds the second, which holds the third.
    const [outerYes, middleYes, innerYes] = within(region).getAllByRole("group", { name: "Yes path" });
    expect(within(outerYes).getAllByRole("group")).toHaveLength(4);
    expect(within(middleYes).getAllByRole("group")).toHaveLength(2);
    expect(within(innerYes).queryAllByRole("group")).toHaveLength(0);
    expect(within(innerYes).getByRole("list").parentElement?.closest("[role=group]")).toBe(innerYes);
    // A list for each path with steps; the inner if/else's empty No path has just its End.
    expect(within(region).getAllByRole("list")).toHaveLength(6);
    // Groups come in document order, so the innermost if/else's No path is first.
    const [innerNo] = within(region).getAllByRole("group", { name: "No path" });
    expect(within(innerNo).queryByRole("list")).toBeNull();
    expect(within(innerNo).getByText("End")).toBeTruthy();
    expect(within(region).getAllByText("End")).toHaveLength(4);
    region.querySelectorAll("svg").forEach((svg) => expect(svg.getAttribute("aria-hidden")).toBe("true"));
  });

  it("draws an empty automation as the trigger to choose, with what to do first", async () => {
    const noTrigger: Problem = { step_id: null, code: "no_trigger", message: "Choose a trigger." };
    renderApp(`/automations/${id}`, server(automation(empty, [noTrigger])).fetch);
    const region = await chart();
    const trigger = within(region).getByRole("button", { name: "Trigger, Choose a trigger, needs a fix" });
    expect(trigger.className).toContain("empty");
    expect(within(region).queryByRole("list")).toBeNull();
    expect(within(region).getAllByText("End")).toHaveLength(1);
    expect(within(region).getByText("Start with a trigger, then add an email.")).toBeTruthy();
    // No CLI commands or flags in what the page says.
    expect(screen.getByRole("main").textContent).not.toMatch(/mailgoose |--/);
  });

  it("says what's missing or deleted, and marks the cards that need a fix", async () => {
    const draft: Definition = {
      trigger: { type: "tag_removed", tag_id: gone },
      reentry: false,
      steps: [send("st_send01", gone), tag("st_tag001", "add_tag", gone), send("st_send02", null), wait("st_wait01", null)],
    };
    const problems: Problem[] = [
      { step_id: null, code: "tag_deleted", message: "" },
      { step_id: "st_send01", code: "email_deleted", message: "" },
      { step_id: "st_tag001", code: "tag_deleted", message: "" },
      { step_id: "st_send02", code: "missing_email", message: "" },
      { step_id: "st_wait01", code: "missing_wait", message: "" },
    ];
    renderApp(`/automations/${id}`, server(automation(draft, problems)).fetch);
    const region = await chart();
    expect(cardNames(region)).toEqual([
      "Trigger, When a contact loses a tag that was deleted, needs a fix",
      "Step 1, Send email, The email was deleted, needs a fix",
      "Step 2, Add tag, The tag was deleted, needs a fix",
      "Step 3, Send email, No email chosen yet, needs a fix",
      "Step 4, Wait, Length not set yet, needs a fix",
    ]);
    expect(region.querySelectorAll(".flow-dot")).toHaveLength(5);
  });

  it("selects a card on click, one at a time, and clears it with Escape", async () => {
    const user = userEvent.setup();
    renderApp(`/automations/${id}`, server(automation(linear)).fetch);
    const region = await chart();
    const send1 = within(region).getByRole("button", { name: "Step 1, Send email Welcome" });
    const wait1 = within(region).getByRole("button", { name: "Step 2, Wait 2 days" });
    expect(send1.getAttribute("aria-pressed")).toBe("false");
    await user.click(send1);
    expect(send1.getAttribute("aria-pressed")).toBe("true");
    await user.click(wait1);
    expect(send1.getAttribute("aria-pressed")).toBe("false");
    expect(wait1.getAttribute("aria-pressed")).toBe("true");
    await user.keyboard("{Escape}");
    expect(within(region).queryAllByRole("button", { pressed: true })).toHaveLength(0);
    expect(document.activeElement).toBe(wait1);
  });

  it("moves focus with the arrow keys: Up and Down along a path, Left and Right between Yes and No", async () => {
    const user = userEvent.setup();
    renderApp(`/automations/${id}`, server(automation(nested)).fetch);
    const region = await chart();
    const card = (name: string) => within(region).getByRole("button", { name });
    card("Trigger, When a contact signs up through any form").focus();
    const steps: [string, string][] = [
      ["{ArrowDown}", "Step 1, Send email Welcome"],
      ["{ArrowDown}", "Step 2, If opened Welcome"],
      ["{ArrowDown}", "Yes path, step 1, Add tag VIP"],
      ["{ArrowRight}", "No path, step 1, Remove tag Customers"],
      ["{ArrowRight}", "No path, step 1, Remove tag Customers"],
      ["{ArrowLeft}", "Yes path, step 1, Add tag VIP"],
      ["{ArrowDown}", "Yes path, step 2, If has tag VIP"],
      ["{ArrowDown}", "Yes path, step 1, If Company is “Acme”"],
      ["{ArrowDown}", "Yes path, step 1, Send email Follow-up"],
      ["{ArrowDown}", "Yes path, step 1, Send email Follow-up"],
      ["{ArrowRight}", "No path, step 1, Wait 1 day"],
      ["{ArrowUp}", "Yes path, step 2, If has tag VIP"],
      ["{ArrowUp}", "Yes path, step 1, Add tag VIP"],
      ["{ArrowUp}", "Step 2, If opened Welcome"],
      ["{ArrowUp}", "Step 1, Send email Welcome"],
      ["{ArrowUp}", "Trigger, When a contact signs up through any form"],
    ];
    for (const [key, name] of steps) {
      await user.keyboard(key);
      expect(nameFor(document.activeElement as HTMLElement), `after ${key}`).toBe(name);
    }
    // Moving doesn't select; Tab goes on in reading order.
    expect(within(region).queryAllByRole("button", { pressed: true })).toHaveLength(0);
    // Each + and each step's menu sit between the cards (MG-146).
    const order = [
      "Add a step after the trigger",
      "Step 1, Send email Welcome",
      "More for Step 1, Send email Welcome",
      "Add a step after Step 1, Send email Welcome",
      "Step 2, If opened Welcome",
      "More for Step 2, If opened Welcome",
      "Add the first step on the Yes path of Step 2, If opened Welcome",
      "Yes path, step 1, Add tag VIP",
    ];
    for (const name of order) {
      await user.tab();
      const at = document.activeElement as HTMLElement;
      expect(at.getAttribute("aria-label") ?? nameFor(at)).toBe(name);
    }
  });

  it("zooms with −, +, Fit and Ctrl or ⌘ with the wheel", async () => {
    const user = userEvent.setup();
    renderApp(`/automations/${id}`, server(automation(linear)).fetch);
    const region = await chart();
    const zoom = within(region).getByRole("group", { name: "Zoom" });
    const drawn = screen.getByTestId("flow-chart");
    expect(within(zoom).getByText(/100%/).textContent).toBe("Zoom 100%");
    await user.click(within(zoom).getByRole("button", { name: "Zoom in" }));
    expect(drawn.style.transform).toBe("scale(1.1)");
    await user.click(within(zoom).getByRole("button", { name: "Zoom out" }));
    await user.click(within(zoom).getByRole("button", { name: "Zoom out" }));
    expect(drawn.style.transform).toBe("scale(0.9)");
    expect(within(zoom).getByText(/%/).textContent).toBe("Zoom 90%");
    await user.click(within(zoom).getByRole("button", { name: "Fit" }));
    expect(drawn.style.transform).toBe("scale(1)");
    const frame = screen.getByTestId("flow-frame");
    fireEvent.wheel(frame, { deltaY: 100 });
    expect(drawn.style.transform).toBe("scale(1)");
    fireEvent.wheel(frame, { deltaY: -100, ctrlKey: true });
    expect(drawn.style.transform).toBe("scale(1.22)");
    fireEvent.wheel(frame, { deltaY: 10000, metaKey: true });
    expect(drawn.style.transform).toBe("scale(0.25)");
    await waitFor(() => expect(within(zoom).getByText(/%/).textContent).toBe("Zoom 25%"));
  });
});

/** A card's text, which is its accessible name. */
function nameFor(el: HTMLElement): string {
  return (el.textContent ?? "").replace(/\s+/g, " ").trim();
}
