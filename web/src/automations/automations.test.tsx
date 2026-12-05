import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import { triggerBody } from "../pages/Automations";
import { freePlan } from "../test/plans";
import { apiError, fakeApi, renderApp, signedIn } from "../test/render";
import { limitText, triggerText, type AutomationListItem, type Trigger } from "./automation";

const vip = { id: "22222222-2222-4222-8222-222222222222", name: "VIP", contact_count: 15, created_at: "2026-11-18T10:00:00Z" };
const trial = { id: "33333333-3333-4333-8333-333333333333", name: "Trial", contact_count: 3, created_at: "2026-11-18T10:00:00Z" };
const newsletter = { id: "44444444-4444-4444-8444-444444444444", name: "Newsletter" };
const newId = "99999999-9999-4999-8999-999999999999";
const plan = { ...freePlan, contact_field_limit: 20, automation_limit: 20 };

let n = 0;
function automation(name: string, trigger: Trigger | null, over: Partial<AutomationListItem> = {}): AutomationListItem {
  n++;
  return {
    id: `aaaaaaaa-aaaa-4aaa-8aaa-${String(n).padStart(12, "0")}`,
    name,
    status: "draft",
    paused_reason: null,
    draft: { trigger, reentry: false, steps: [] },
    draft_version: 1,
    live: null,
    live_version: null,
    has_unpublished_changes: false,
    send_steps: [],
    problems: [],
    activated_at: null,
    loop_stopped_at: null,
    created_at: "2026-12-04T10:00:00Z",
    updated_at: "2026-12-04T10:00:00Z",
    summary: { started_last_30_days: 0, completed: 0 },
    ...over,
  };
}

/** A fake API with the account's automations, tags and forms. */
function server(list: AutomationListItem[], limit = 20) {
  const tags = [vip, trial];
  const api = fakeApi({
    ...signedIn,
    "GET /v1/plan": () => ({ status: 200, body: { ...plan, automation_limit: limit } }),
    "GET /v1/automations": () => ({ status: 200, body: { data: list, next_cursor: null } }),
    "GET /v1/tags": () => ({ status: 200, body: { data: tags, next_cursor: null } }),
    "GET /v1/forms": () => ({ status: 200, body: { data: [newsletter], next_cursor: null } }),
    "GET /v1/contact-fields": () => ({ status: 200, body: { data: [], next_cursor: null } }),
    "GET /v1/emails": () => ({ status: 200, body: { data: [], next_cursor: null } }),
    "POST /v1/tags": (b) => {
      const tag = { id: "55555555-5555-4555-8555-555555555555", name: (b as { name: string }).name, contact_count: 0, created_at: "2026-12-05T10:00:00Z" };
      tags.push(tag);
      return { status: 201, body: tag };
    },
    "POST /v1/automations": (b) => {
      const body = b as { name: string; trigger: Trigger };
      return { status: 201, body: { ...automation(body.name, body.trigger), id: newId } };
    },
    [`GET /v1/automations/${newId}`]: () => ({ status: 200, body: automation("Welcome series", { type: "tag_added", tag_id: vip.id }) }),
  });
  return api;
}

const location = () => screen.getByTestId("location").textContent;

describe("automation helpers", () => {
  it("puts each trigger in words, naming its tag or form", () => {
    expect(triggerText({ type: "signed_up", form_id: newsletter.id }, [vip], [newsletter])).toBe("Signs up through Newsletter form");
    expect(triggerText({ type: "signed_up", form_id: newsletter.id }, [], [{ ...newsletter, name: "Footer form" }])).toBe(
      "Signs up through Footer form",
    );
    expect(triggerText({ type: "signed_up", form_id: null }, [], [])).toBe("Signs up through any form");
    expect(triggerText({ type: "signed_up", form_id: vip.id }, [], [newsletter])).toBe("Signs up through a deleted form");
    expect(triggerText({ type: "tag_added", tag_id: vip.id }, [vip], [])).toBe("Tag VIP added");
    expect(triggerText({ type: "tag_removed", tag_id: vip.id }, [vip], [])).toBe("Tag VIP removed");
    expect(triggerText({ type: "tag_removed", tag_id: null }, [vip], [])).toBe("Tag removed, no tag chosen yet");
    expect(triggerText({ type: "tag_added", tag_id: trial.id }, [vip], [])).toBe("Tag added, but the tag was deleted");
    expect(triggerText(null, [], [])).toBe("No trigger yet");
  });

  it("builds the trigger to send, and asks for a tag a tag trigger needs", () => {
    expect(triggerBody("signed_up", vip.id, "")).toEqual({ type: "signed_up", form_id: null });
    expect(triggerBody("signed_up", "", newsletter.id)).toEqual({ type: "signed_up", form_id: newsletter.id });
    expect(triggerBody("tag_added", vip.id, newsletter.id)).toEqual({ type: "tag_added", tag_id: vip.id });
    expect(triggerBody("tag_removed", "", "")).toBe("missing_tag");
  });

  it("counts automations against the limit, and says what to do at it", () => {
    expect(limitText(3, 20)).toBe("3 of 20 automations");
    expect(limitText(20, 20)).toMatch(/^You have 20 automations, the most an account can have\. Delete one/);
  });
});

describe("automations list", () => {
  it("says there are none yet, with New automation", async () => {
    renderApp("/automations", server([]).fetch);
    expect(await screen.findByText(/No automations yet/)).toBeTruthy();
    expect(screen.getByRole("button", { name: "New automation" })).toBeTruthy();
    expect(screen.queryByRole("table")).toBeNull();
  });

  it("lists each automation's trigger, status and runs, linking to it", async () => {
    const welcome = automation("Welcome", { type: "signed_up", form_id: newsletter.id }, {
      status: "active",
      summary: { started_last_30_days: 1234, completed: 56 },
    });
    const vipList = [
      welcome,
      automation("VIP follow-up", { type: "tag_added", tag_id: vip.id }, { status: "paused" }),
      automation("Win back", { type: "tag_removed", tag_id: trial.id }),
    ];
    renderApp("/automations", server(vipList).fetch);
    const table = await screen.findByRole("table");
    await waitFor(() => expect(within(table).getByText("Signs up through Newsletter form")).toBeTruthy());
    const rows = within(table).getAllByRole("row").slice(1);
    expect(rows.map((r) => Array.from(r.querySelectorAll("td")).map((c) => c.textContent))).toEqual([
      ["Welcome", "Signs up through Newsletter form", "Active", (1234).toLocaleString(), "56"],
      ["VIP follow-up", "Tag VIP added", "Paused", "0", "0"],
      ["Win back", "Tag Trial removed", "Draft", "0", "0"],
    ]);
    expect(within(rows[0]).getByRole("link", { name: "Welcome" }).getAttribute("href")).toBe(`/automations/${welcome.id}`);
    expect(screen.getByRole("button", { name: "New automation" })).toBeTruthy();
    expect(await screen.findByText("3 of 20 automations")).toBeTruthy();
  });

  it("replaces New automation with the limit's message at the limit", async () => {
    const list = [automation("One", null), automation("Two", null)];
    renderApp("/automations", server(list, 2).fetch);
    expect(await screen.findByText(/You have 2 automations, the most an account can have/)).toBeTruthy();
    expect(screen.queryByRole("button", { name: "New automation" })).toBeNull();
  });
});

describe("new automation", () => {
  it("asks for a name and a form trigger, makes it, and opens it", async () => {
    const api = server([automation("Other", null)]);
    const user = userEvent.setup();
    renderApp("/automations", api.fetch);
    await user.click(await screen.findByRole("button", { name: "New automation" }));
    const dialog = screen.getByRole("dialog", { name: "New automation" });
    expect(document.activeElement).toBe(within(dialog).getByLabelText("Name"));
    await user.type(within(dialog).getByLabelText("Name"), "Welcome series");
    await waitFor(() => expect(within(dialog).getByRole("option", { name: "Newsletter" })).toBeTruthy());
    await user.selectOptions(within(dialog).getByRole("combobox", { name: "Form" }), "Newsletter");
    await user.click(within(dialog).getByRole("button", { name: "Create automation" }));
    await waitFor(() => expect(location()).toBe(`/automations/${newId}`));
    const post = api.calls.find((c) => c.method === "POST" && c.path === "/v1/automations");
    expect(post?.body).toEqual({ name: "Welcome series", trigger: { type: "signed_up", form_id: newsletter.id }, reentry: false });
    // The automation's page: its name, the way back and its flowchart (MG-145).
    expect(await screen.findByRole("heading", { level: 1, name: "Welcome series" })).toBeTruthy();
    const main = screen.getByRole("main");
    expect(within(main).getByRole("link", { name: "Automations" }).getAttribute("href")).toBe("/automations");
    expect(await within(main).findByRole("button", { name: "Trigger, When a contact gains the tag VIP" })).toBeTruthy();
  });

  it("makes a new tag for a tag trigger, and asks for a tag when none is chosen", async () => {
    const api = server([]);
    const user = userEvent.setup();
    renderApp("/automations", api.fetch);
    await user.click(await screen.findByRole("button", { name: "New automation" }));
    const dialog = screen.getByRole("dialog", { name: "New automation" });
    await user.type(within(dialog).getByLabelText("Name"), "Customers");
    await user.click(within(dialog).getByLabelText(/Tag is added/));
    await user.click(within(dialog).getByRole("button", { name: "Create automation" }));
    expect(within(dialog).getByRole("alert").textContent).toBe("Choose a tag, or add a new one.");
    expect(api.calls.some((c) => c.method === "POST" && c.path === "/v1/automations")).toBe(false);

    await user.selectOptions(within(dialog).getByRole("combobox", { name: "Tag" }), "New tag…");
    // Enter adds the tag rather than sending the dialog's form.
    await user.type(within(dialog).getByLabelText("New tag name"), "Customers{Enter}");
    await waitFor(() => expect((within(dialog).getByRole("combobox", { name: "Tag" }) as HTMLSelectElement).selectedOptions[0].textContent).toBe("Customers"));
    expect(api.calls.filter((c) => c.method === "POST").map((c) => c.path)).toEqual(["/v1/tags"]);
    await user.click(within(dialog).getByRole("button", { name: "Create automation" }));
    await waitFor(() => expect(location()).toBe(`/automations/${newId}`));
    const post = api.calls.find((c) => c.method === "POST" && c.path === "/v1/automations");
    expect(post?.body).toEqual({ name: "Customers", trigger: { type: "tag_added", tag_id: "55555555-5555-4555-8555-555555555555" }, reentry: false });
  });

  it("shows why the API refused it, in the web app's words, and closes on Escape", async () => {
    const api = fakeApi({
      ...signedIn,
      "GET /v1/plan": () => ({ status: 200, body: plan }),
      "GET /v1/automations": () => ({ status: 200, body: { data: [], next_cursor: null } }),
      "GET /v1/tags": () => ({ status: 200, body: { data: [], next_cursor: null } }),
      "GET /v1/forms": () => ({ status: 200, body: { data: [], next_cursor: null } }),
      "POST /v1/automations": () =>
        apiError(409, "automation_exists", "This account already has an automation with that name.", "Automation names are unique ignoring case. `mailgoose automation list` shows them."),
    });
    const user = userEvent.setup();
    renderApp("/automations", api.fetch);
    const open = await screen.findByRole("button", { name: "New automation" });
    await user.click(open);
    const dialog = screen.getByRole("dialog", { name: "New automation" });
    await user.type(within(dialog).getByLabelText("Name"), "Welcome");
    await user.click(within(dialog).getByRole("button", { name: "Create automation" }));
    const alert = await within(dialog).findByRole("alert");
    expect(alert.textContent).toContain("This account already has an automation with that name.");
    expect(alert.textContent).toContain("Automation names are unique. Pick another name.");
    expect(alert.textContent).not.toContain("mailgoose automation");
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(document.activeElement).toBe(open);
  });
});
