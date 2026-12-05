// The form builder (MG-152): the palette, the canvas, adding, moving and
// deleting blocks by mouse and by keyboard, and the save with its warning,
// its conflict and the question before leaving. Every test's last state is
// checked with axe too (test/render.tsx).
import { cleanup, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";

import { zoneKey } from "../builder/drag";
import { expectAccessible } from "../test/axe";
import { apiError, fakeApi, renderApp, signedIn } from "../test/render";
import { addsRequired, layoutBody, marksRequired, missingAlt, missingAltOnForm, type FormBlock } from "./blocks";
import { requiredWarning } from "./Builder";
import { optionsOf } from "./details";

const formId = "77777777-7777-4777-8777-777777777777";
const base = `/v1/forms/${formId}`;
const news = { id: "11111111-1111-4111-8111-111111111111", name: "news", contact_count: 40, created_at: "2026-11-18T10:00:00Z" };
const vip = { id: "22222222-2222-4222-8222-222222222222", name: "vip", contact_count: 15, created_at: "2026-11-18T10:00:00Z" };
const fields = [
  { id: "33333333-3333-4333-8333-333333333333", key: "team_size", name: "Team size", created_at: "2026-11-18T10:00:00Z", updated_at: "2026-11-18T10:00:00Z" },
  { id: "44444444-4444-4444-8444-444444444444", key: "company", name: "Company", created_at: "2026-11-18T10:00:00Z", updated_at: "2026-11-18T10:00:00Z" },
  { id: "66666666-6666-4666-8666-666666666666", key: "origin", name: "Origin", created_at: "2026-11-18T10:00:00Z", updated_at: "2026-11-18T10:00:00Z" },
];
// A tag made from the tag choices panel (MG-153).
const events = { id: "55555555-5555-4555-8555-555555555555", name: "events", contact_count: 0, created_at: "2026-11-19T10:00:00Z" };

const email = { id: "b_email00001", type: "email", label: "Email", placeholder: "", required: true };
const button = { id: "b_button0001", type: "button", text: "Subscribe", align: "full", background_color: "#5562A3", text_color: "#ffffff" };

type Form = Record<string, unknown> & { blocks: Record<string, unknown>[]; version: number };

function form(over: Partial<Form> = {}): Form {
  return {
    id: formId,
    name: "Newsletter signup",
    blocks: [email, button],
    width: 420,
    version: 3,
    fields: [{ name: "email", label: "Email", required: true }],
    tags: [],
    button_text: "Subscribe",
    success_message: "Thanks for signing up! Check your inbox for an email to confirm it.",
    redirect_url: null,
    double_opt_in: true,
    confirm_subject: "Please confirm your subscription",
    confirm_text: "Thanks for signing up. Please confirm with the link below.",
    signups: 42,
    confirmations: 30,
    draft: false,
    hosted: true,
    hosted_url: `https://app.mailgoose.app/f/${formId}`,
    page_title: "",
    hosted_signups: 0,
    problems: [],
    created_at: "2026-11-18T10:00:00Z",
    updated_at: "2026-11-18T10:00:00Z",
    ...over,
  };
}

/** A fake API whose PATCH checks the version, as the real one does, and gives new blocks ids. */
function server(start: Form) {
  const state = { form: start };
  let made = 0;
  let madeTag = false;
  const api = fakeApi({
    ...signedIn,
    "GET /v1/tags": () => ({ status: 200, body: { data: madeTag ? [news, vip, events] : [news, vip], next_cursor: null } }),
    "POST /v1/tags": () => {
      madeTag = true;
      return { status: 201, body: events };
    },
    "GET /v1/contact-fields": () => ({ status: 200, body: { data: fields, next_cursor: null } }),
    [`GET ${base}`]: () => ({ status: 200, body: state.form }),
    [`GET ${base}/embed`]: () => ({
      status: 200,
      body: { action_url: "https://api.mailgoose.app/f/abc", html: `<form class="mg-form">v${state.form.version}</form>`, script: "" },
    }),
    [`PATCH ${base}`]: (b) => {
      const body = b as Record<string, unknown> & { version?: number; blocks?: Record<string, unknown>[]; tag_ids: string[]; redirect_url: string };
      if (body.version !== undefined && body.version !== state.form.version) {
        return apiError(409, "form_changed", `The form was saved since version ${body.version}.`, "Get the form again.");
      }
      const { tag_ids, redirect_url, version: _v, blocks, ...rest } = body;
      void _v;
      state.form = {
        ...state.form,
        ...rest,
        blocks: (blocks ?? state.form.blocks).map((x) => (x.id ? x : { ...x, id: `b_saved${String(++made).padStart(5, "0")}` })),
        tags: [news, vip, events].filter((t) => tag_ids.includes(t.id)),
        redirect_url: redirect_url || null,
        draft: false,
        version: state.form.version + 1,
        updated_at: "2026-11-19T10:00:00Z",
      };
      return { status: 200, body: { ...state.form, problems: undefined } };
    },
  });
  return { ...api, state };
}

const patches = (api: ReturnType<typeof server>) => api.calls.filter((c) => c.method === "PATCH");

async function open(start: Form = form()) {
  const api = server(start);
  renderApp(`/forms/${formId}/edit`, api.fetch);
  await screen.findByRole("list", { name: "Form content" });
  return api;
}

/** The blocks on the canvas, top to bottom, by their groups' names. */
const order = () =>
  within(screen.getByRole("list", { name: "Form content" }))
    .getAllByRole("group")
    .map((g) => g.getAttribute("aria-label"));

const palette = () => screen.getByRole("complementary", { name: "Blocks" });
const block = (name: string) => screen.getByRole("group", { name: `${name} block` });
const saveButton = (name = "Save") => screen.getByRole("button", { name }) as HTMLButtonElement;

/** Presses a control from the keyboard: focus it, then Enter. */
async function press(el: HTMLElement) {
  el.focus();
  await userEvent.keyboard("{Enter}");
}

describe("form layout helpers", () => {
  const consent = { id: "c", type: "consent", text: "Yes" } as FormBlock;
  const first = (required: boolean) => ({ id: "f", type: "first_name", label: "", placeholder: "", required }) as FormBlock;
  const saved = [email, button] as FormBlock[];

  it("knows when a layout asks for something the saved form didn't", () => {
    expect(addsRequired(saved, saved)).toBe(false);
    expect(addsRequired(saved, [email, consent, button] as FormBlock[])).toBe(true);
    expect(addsRequired(saved, [email, first(false), button] as FormBlock[])).toBe(false);
    expect(addsRequired([email, first(false), button] as FormBlock[], [email, first(true), button] as FormBlock[])).toBe(true);
    expect(addsRequired([email, consent, button] as FormBlock[], [consent, email, button] as FormBlock[])).toBe(false);
  });

  it("marks required fields only on a form that mixes them, as the embed code does", () => {
    expect(marksRequired([email, first(false), button] as FormBlock[])).toBe(false);
    expect(marksRequired([email, consent, button] as FormBlock[])).toBe(false);
    expect(marksRequired([email, consent, first(false), button] as FormBlock[])).toBe(true);
  });

  it("sends new blocks without an id, and reads a dropdown's options from lines", () => {
    expect(layoutBody([email, { ...consent, id: "new_x" }, button] as FormBlock[], saved)).toEqual([email, { type: "consent", text: "Yes" }, button]);
    expect(optionsOf(" Small \n\nLarge\nSmall\r\n")).toEqual(["Small", "Large"]);
  });
});

describe("form builder", () => {
  it("opens the form in the editor: fields and content to add, the form in order, its settings", async () => {
    await open();
    expect(screen.getByRole("heading", { level: 1, name: "Newsletter signup" })).toBeTruthy();
    expect(screen.getByRole("link", { name: "Back to the form" }).getAttribute("href")).toBe(`/forms/${formId}`);
    const p = palette();
    expect(within(p).getByRole("heading", { name: "Fields" })).toBeTruthy();
    expect(within(p).getByRole("heading", { name: "Content" })).toBeTruthy();
    expect((within(p).getByRole("button", { name: "Add email, already on the form" }) as HTMLButtonElement).disabled).toBe(true);
    for (const name of ["Add first name", "Add last name", "Add team size", "Add company", "Add tag choices", "Add consent", "Add hidden value"]) {
      expect((within(p).getByRole("button", { name }) as HTMLButtonElement).disabled).toBe(false);
    }
    for (const name of ["Add heading", "Add text", "Add image", "Add divider", "Add spacer"]) expect(within(p).getByRole("button", { name })).toBeTruthy();
    expect(within(p).getByRole("link", { name: "Make a new field" }).getAttribute("href")).toBe("/fields");
    expect(order()).toEqual(["Email block", "Button block"]);
    // The email can be moved but not deleted; the button stays last.
    const names = (group: string) =>
      within(block(group))
        .getAllByRole("button")
        .map((b) => b.getAttribute("aria-label"));
    expect(names("Email")).toEqual(["Edit Email", "Move up", "Move down"]);
    expect(names("Button")).toEqual(["Edit Button"]);
    expect(screen.getByRole("group", { name: "Form settings" })).toBeTruthy();
    expect(saveButton().disabled).toBe(true);
    // The saved form's own code, in a frame below.
    expect((await screen.findByTitle("Form preview")).getAttribute("srcdoc")).toContain("v3");
    // No CLI commands in the builder's words (MG-121).
    expect(document.body.textContent).not.toMatch(/mailgoose (form|fields)|--[a-z]/);
  });

  it("adds, moves and deletes blocks without a mouse, and axe passes with a block selected", async () => {
    const api = await open();
    // Add: the palette's buttons add before the button, and select what they add.
    await press(within(palette()).getByRole("button", { name: "Add first name" }));
    expect(order()).toEqual(["Email block", "First name block", "Button block"]);
    expect(within(block("First name")).getByRole("button", { name: /^Edit / }).getAttribute("aria-pressed")).toBe("true");
    expect(screen.getByRole("heading", { level: 2, name: "First name" })).toBeTruthy();
    expect((within(palette()).getByRole("button", { name: "Add first name, already on the form" }) as HTMLButtonElement).disabled).toBe(true);
    expect(screen.getByText("Unsaved changes")).toBeTruthy();
    await expectAccessible();

    await press(within(palette()).getByRole("button", { name: "Add heading" }));
    expect(order()).toEqual(["Email block", "First name block", "Heading block", "Button block"]);

    // Move: up twice puts the heading first; it can't go further up, and nothing goes below the button.
    const up = within(block("Heading")).getByRole("button", { name: "Move up" }) as HTMLButtonElement;
    await press(up);
    await press(up);
    expect(order()).toEqual(["Heading block", "Email block", "First name block", "Button block"]);
    expect(up.disabled).toBe(true);
    expect((within(block("First name")).getByRole("button", { name: "Move down" }) as HTMLButtonElement).disabled).toBe(true);

    // Escape deselects (from inside the canvas: the disabled Move up let go of focus).
    within(block("Heading")).getByRole("button", { name: /^Edit / }).focus();
    await userEvent.keyboard("{Escape}");
    expect(screen.getByRole("group", { name: "Form settings" })).toBeTruthy();

    // Delete asks first, then the block goes and its palette item is back.
    await press(within(block("First name")).getByRole("button", { name: "Delete" }));
    expect(order()).toContain("First name block");
    await press(within(block("First name")).getByRole("button", { name: "Delete block" }));
    expect(order()).toEqual(["Heading block", "Email block", "Button block"]);
    expect((within(palette()).getByRole("button", { name: "Add first name" }) as HTMLButtonElement).disabled).toBe(false);

    // Save, by keyboard too: the whole layout, the new heading without an id, with the version.
    await press(saveButton());
    await waitFor(() => expect(patches(api)).toHaveLength(1));
    const body = patches(api)[0].body as { version: number; blocks: unknown[] };
    expect(body.version).toBe(3);
    expect(body.blocks).toEqual([{ type: "heading", text: "A heading", level: 1, align: "left" }, email, button]);
    expect(await screen.findByText("Saved")).toBeTruthy();
    expect(saveButton().disabled).toBe(true);
    expect(order()).toEqual(["Heading block", "Email block", "Button block"]);
  });

  it("adds a block where a drag from the palette drops it", async () => {
    await open(form({ blocks: [email, { id: "b_first00001", type: "first_name", label: "First name", placeholder: "", required: false }, button] }));
    // Each drop zone on its own line: the top at y = 100, after the email 200, after the first name 300.
    vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
      const zones = Array.from(document.querySelectorAll(".drop-zone"));
      const i = zones.indexOf(this);
      const y = i < 0 ? 0 : (i + 1) * 100;
      const width = i < 0 ? 0 : 400;
      return { left: 0, right: width, width, top: y, bottom: y, height: 0, x: 0, y, toJSON: () => ({}) } as DOMRect;
    });
    const wrap = document.querySelector(".canvas-wrap")!;
    fireEvent.dragStart(within(palette()).getByRole("button", { name: "Add divider" }));
    fireEvent(wrap, new MouseEvent("dragover", { bubbles: true, cancelable: true, clientX: 50, clientY: 190 }));
    expect(screen.getByTestId(zoneKey({ parent: null, column: null, after: "b_email00001" })).className).toContain("over");
    fireEvent(wrap, new MouseEvent("drop", { bubbles: true, cancelable: true, clientX: 50, clientY: 190 }));
    expect(order()).toEqual(["Email block", "Divider block", "First name block", "Button block"]);
    vi.restoreAllMocks();
  });

  it("builds a form with a dropdown, tag choices and consent, and saves what it shows", async () => {
    const api = await open();
    const user = userEvent.setup();

    await user.click(within(palette()).getByRole("button", { name: "Add team size" }));
    const details = screen.getByRole("form", { name: "Add Team size" });
    await user.click(within(details).getByLabelText("A dropdown list"));
    await user.click(within(details).getByRole("button", { name: "Add to form" }));
    expect(within(details).getByRole("alert").textContent).toMatch(/at least one option/);
    await user.type(within(details).getByLabelText(/^Options, one a line/), " Small {Enter}Large{Enter}Small");
    await user.click(within(details).getByRole("button", { name: "Add to form" }));
    expect(screen.queryByRole("form", { name: "Add Team size" })).toBeNull();

    await user.click(within(palette()).getByRole("button", { name: "Add tag choices" }));
    const choices = screen.getByRole("form", { name: "Add tag choices" });
    expect((within(choices).getByRole("button", { name: "Add to form" }) as HTMLButtonElement).disabled).toBe(true);
    await user.click(within(choices).getByLabelText("vip"));
    await user.click(within(choices).getByRole("button", { name: "Add to form" }));

    await user.click(within(palette()).getByRole("button", { name: "Add consent" }));
    expect(order()).toEqual(["Email block", "Team size block", "Tag choices block", "Consent block", "Button block"]);
    expect((within(palette()).getByRole("button", { name: "Add team size, already on the form" }) as HTMLButtonElement).disabled).toBe(true);
    expect((within(palette()).getByRole("button", { name: "Add consent, already on the form" }) as HTMLButtonElement).disabled).toBe(true);

    // Drawn as it will look: the dropdown's options, the tag's tick box, the required marks.
    expect(within(block("Team size")).getByText("Choose…")).toBeTruthy();
    expect(within(block("Team size")).getByText("Options: Small, Large")).toBeTruthy();
    expect(within(block("Tag choices")).getByRole("textbox", { name: "vip choice" }).textContent).toBe("vip");
    expect(within(block("Email")).getByText("(required)")).toBeTruthy();
    expect(within(block("Team size")).queryByText("(required)")).toBeNull();

    // Labels are typed in place.
    const label = within(block("Team size")).getByRole("textbox", { name: "Team size label" });
    label.textContent = "How big is your team?";
    fireEvent.input(label);

    // Consent is required, and the form is live: the first press warns, the second saves.
    await user.click(saveButton());
    expect(screen.getByRole("alert").textContent).toContain(requiredWarning);
    expect(patches(api)).toHaveLength(0);
    await user.click(saveButton("Save anyway"));
    await waitFor(() => expect(patches(api)).toHaveLength(1));
    const body = patches(api)[0].body as { version: number; blocks: unknown[] };
    expect(body.version).toBe(3);
    expect(body.blocks).toEqual([
      email,
      { type: "field", key: "team_size", input: "dropdown", label: "How big is your team?", placeholder: "", required: false, options: ["Small", "Large"] },
      { type: "tag_choices", question: "I'm interested in", choices: [{ tag_id: vip.id, label: "vip" }], required: false },
      { type: "consent", text: "Yes, send me emails. I can unsubscribe at any time." },
      button,
    ]);
    expect(await screen.findByText("Saved")).toBeTruthy();
    expect(screen.queryByText(requiredWarning)).toBeNull();
    // What the server saved is what's shown, with its ids, and the preview shows the saved form.
    expect(order()).toEqual(["Email block", "Team size block", "Tag choices block", "Consent block", "Button block"]);
    expect(api.state.form.blocks.map((b) => b.type)).toEqual(["email", "field", "tag_choices", "consent", "button"]);
    await waitFor(() => expect(screen.getByTitle("Form preview").getAttribute("srcdoc")).toContain("v4"));
  });

  it("warns when adding a required field to a saved form, and not on a draft", async () => {
    const live = await open();
    const user = userEvent.setup();
    await user.click(within(palette()).getByRole("button", { name: "Add consent" }));
    await user.click(saveButton());
    expect(screen.getByText(requiredWarning)).toBeTruthy();
    expect(patches(live)).toHaveLength(0);
    // Taking it off again leaves nothing to warn about.
    await user.click(within(block("Consent")).getByRole("button", { name: "Delete" }));
    await user.click(within(block("Consent")).getByRole("button", { name: "Delete block" }));
    expect(screen.queryByText(requiredWarning)).toBeNull();
  });

  it("saves a draft's new required field without the warning", async () => {
    const api = await open(form({ draft: true }));
    const user = userEvent.setup();
    expect(screen.getByText("Draft")).toBeTruthy();
    // A draft saves as it is, to take signups, even with nothing changed.
    expect(saveButton("Save and take signups").disabled).toBe(false);
    await user.click(within(palette()).getByRole("button", { name: "Add consent" }));
    await user.click(saveButton("Save and take signups"));
    await waitFor(() => expect(patches(api)).toHaveLength(1));
    expect(screen.queryByText(requiredWarning)).toBeNull();
    expect(await screen.findByText("Saved")).toBeTruthy();
    expect(screen.queryByText("Draft")).toBeNull();
  });

  it("says when the form changed elsewhere, and reloads it", async () => {
    const api = await open();
    const user = userEvent.setup();
    // Another tab saves first.
    api.state.form = form({
      name: "Renamed elsewhere",
      version: 4,
      blocks: [email, { id: "b_last000001", type: "last_name", label: "Surname", placeholder: "", required: false }, button],
    });
    await user.click(within(palette()).getByRole("button", { name: "Add heading" }));
    await user.click(saveButton());
    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toMatch(/changed somewhere else/);
    // The page's own changes are still there until it reloads.
    expect(order()).toContain("Heading block");
    await user.click(within(alert).getByRole("button", { name: "Reload the form" }));
    await waitFor(() => expect(order()).toEqual(["Email block", "Last name block", "Button block"]));
    expect(screen.getByRole("heading", { level: 1, name: "Renamed elsewhere" })).toBeTruthy();
    expect(screen.getByText("The form has been reloaded as it is now.")).toBeTruthy();
    expect(screen.queryByText(/changed somewhere else/)).toBeNull();
    expect(saveButton().disabled).toBe(true);
    // The next save goes with the version it reloaded.
    await user.click(within(palette()).getByRole("button", { name: "Add first name" }));
    await user.click(saveButton());
    await waitFor(() => expect(patches(api)).toHaveLength(2));
    expect((patches(api)[1].body as { version: number }).version).toBe(4);
  });

  it("asks before leaving with unsaved changes, and not without", async () => {
    await open();
    const user = userEvent.setup();
    await user.click(within(palette()).getByRole("button", { name: "Add text" }));
    await user.click(screen.getByRole("link", { name: "Back to the form" }));
    const dialog = screen.getByRole("dialog", { name: "Leave without saving?" });
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
    expect(screen.getByTestId("location").textContent).toBe(`/forms/${formId}/edit`);
    expect(order()).toContain("Text block");

    await user.click(within(palette()).getByRole("link", { name: "Make a new field" }));
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Leave without saving" }));
    await waitFor(() => expect(screen.getByTestId("location").textContent).toBe("/fields"));
  });

  it("goes back at once when nothing changed", async () => {
    await open();
    await userEvent.click(screen.getByRole("link", { name: "Back to the form" }));
    await waitFor(() => expect(screen.getByTestId("location").textContent).toBe(`/forms/${formId}`));
  });

  it("saves the form's settings with its layout", async () => {
    const api = await open();
    const user = userEvent.setup();
    const settings = screen.getByRole("group", { name: "Form settings" });
    await user.clear(within(settings).getByLabelText(/^Form name/));
    await user.type(within(settings).getByLabelText(/^Form name/), "Footer form");
    expect(screen.getByRole("heading", { level: 1, name: "Footer form" })).toBeTruthy();
    await user.click(within(settings).getByLabelText("vip"));
    await user.click(within(settings).getByLabelText("Go to a page on my site"));
    await user.type(within(settings).getByLabelText("Page address"), "https://patsbakery.com/thanks");
    await user.click(within(settings).getByLabelText(/Ask people to confirm by email/));
    expect(within(settings).queryByLabelText("Confirmation email subject")).toBeNull();
    await user.click(saveButton());
    await waitFor(() => expect(patches(api)).toHaveLength(1));
    expect(patches(api)[0].body).toEqual({
      version: 3,
      name: "Footer form",
      tag_ids: [vip.id],
      success_message: "Thanks for signing up! Check your inbox for an email to confirm it.",
      redirect_url: "https://patsbakery.com/thanks",
      double_opt_in: false,
      confirm_subject: "Please confirm your subscription",
      confirm_text: "Thanks for signing up. Please confirm with the link below.",
      width: 420,
      page_title: "",
      blocks: [email, button],
    });
    expect(await screen.findByText("Saved")).toBeTruthy();
  });
});

// MG-153: each block's properties panel and the form's settings. Every
// property is set in its panel, saved, and read back from a builder opened
// afresh on what the server saved.

const first = { id: "b_first00001", type: "first_name", label: "First name", placeholder: "", required: false };
const last = { id: "b_last000001", type: "last_name", label: "Last name", placeholder: "", required: false };
const teamSize = { id: "b_field00001", type: "field", key: "team_size", input: "text", label: "Team size", placeholder: "", required: false, options: [] };
const topics = { id: "b_tags000001", type: "tag_choices", question: "I'm interested in", choices: [{ tag_id: news.id, label: "news" }], required: false };
const consent = { id: "b_consent001", type: "consent", text: "Yes, send me emails." };
const hidden = { id: "b_hidden0001", type: "hidden", key: "company", value: "footer" };
const heading = { id: "b_head000001", type: "heading", text: "Join us", level: 1, align: "left" };
const text = { id: "b_text000001", type: "text", text: "Monthly news.", align: "left" };
const image = { id: "b_image00001", type: "image", src: "https://img.example/goose.png", alt: "A goose", width: null, align: "center" };
const divider = { id: "b_divider001", type: "divider", color: "#e4e4e7", thickness: 1 };
const spacer = { id: "b_spacer0001", type: "spacer", height: 24 };
const every = [email, first, last, teamSize, topics, consent, hidden, heading, text, image, divider, spacer, button];

/** Selects a block by its tab, and gives its properties panel. */
async function selectBlock(name: string) {
  await userEvent.click(within(block(name)).getByRole("button", { name: `Edit ${name}` }));
  return screen.getByRole("form", { name: `${name} settings` });
}

/** Opens the builder afresh on the form as the server has it now. */
async function reopen(api: ReturnType<typeof server>) {
  cleanup();
  renderApp(`/forms/${formId}/edit`, api.fetch);
  await screen.findByRole("list", { name: "Form content" });
}

const value = (panel: HTMLElement, label: string | RegExp) => (within(panel).getByLabelText(label) as HTMLInputElement).value;
const checked = (panel: HTMLElement, label: string | RegExp) => (within(panel).getByLabelText(label) as HTMLInputElement).checked;

/** Saves, past the required-field warning when it comes, and gives the body sent. */
async function saveAll(api: ReturnType<typeof server>) {
  const before = patches(api).length;
  await userEvent.click(saveButton());
  if (screen.queryByRole("button", { name: "Save anyway" })) await userEvent.click(saveButton("Save anyway"));
  await waitFor(() => expect(patches(api)).toHaveLength(before + 1));
  expect(await screen.findByText("Saved")).toBeTruthy();
  return patches(api)[before].body as { blocks: Record<string, unknown>[] } & Record<string, unknown>;
}

/**
 * Puts words in an empty box in one input event. Typing them key by key
 * re-renders the whole builder per letter, which made the long tests below
 * run past vitest's 5 seconds on a busy CI runner.
 */
async function fill(user: ReturnType<typeof userEvent.setup>, box: HTMLElement, words: string) {
  await user.click(box);
  await user.paste(words);
}

describe("block properties", () => {
  it("sets the field blocks' properties, saves them and reads them back", async () => {
    const api = await open(form({ blocks: every }));
    const user = userEvent.setup();

    let panel = await selectBlock("Email");
    expect(within(panel).queryByLabelText("Required")).toBeNull();
    await fill(user, within(panel).getByLabelText(/^Placeholder/), "you@example.com");

    panel = await selectBlock("First name");
    await user.clear(within(panel).getByLabelText("Label"));
    await fill(user, within(panel).getByLabelText("Label"), "Your first name");
    // The label typed in the panel is the one on the canvas.
    expect(within(block("First name")).getByRole("textbox", { name: "First name label" }).textContent).toBe("Your first name");
    await user.type(within(panel).getByLabelText(/^Placeholder/), "Pat");
    await user.click(within(panel).getByLabelText("Required"));

    // A contact field becomes a dropdown: its options are added, reordered and removed.
    panel = await selectBlock("Team size");
    await fill(user, within(panel).getByLabelText(/^Placeholder/), "How many?");
    await user.click(within(panel).getByLabelText("A dropdown list"));
    expect(within(panel).queryByLabelText(/^Placeholder/)).toBeNull();
    expect(within(panel).getByText("Option 1 is empty. Type it, or remove it.")).toBeTruthy();
    await fill(user, within(panel).getByLabelText("Option 1"), "Small");
    for (const o of ["Large", "Medium", "Huge"]) {
      await user.click(within(panel).getByRole("button", { name: "Add an option" }));
      // The new option's box has the focus, ready to type in.
      await user.keyboard(o);
    }
    expect(["Option 1", "Option 2", "Option 3", "Option 4"].map((l) => value(panel, l))).toEqual(["Small", "Large", "Medium", "Huge"]);
    await user.click(within(panel).getByRole("button", { name: "Move option 3 up" }));
    await user.click(within(panel).getByRole("button", { name: "Remove option 4" }));
    expect((within(panel).getByRole("button", { name: "Move option 1 up" }) as HTMLButtonElement).disabled).toBe(true);
    expect(within(block("Team size")).getByText("Options: Small, Medium, Large")).toBeTruthy();
    await user.click(within(panel).getByLabelText("Required"));

    // Tag choices: the question, each choice's label, another tag, and a tag made here.
    panel = await selectBlock("Tag choices");
    await user.clear(within(panel).getByLabelText("Question"));
    await fill(user, within(panel).getByLabelText("Question"), "Pick your topics");
    await user.clear(within(panel).getByLabelText("Label for news"));
    await fill(user, within(panel).getByLabelText("Label for news"), "Monthly news");
    const offer = within(panel).getByLabelText("Offer another tag");
    // news is offered already, so only vip is left to pick.
    expect([...(offer as HTMLSelectElement).options].map((o) => o.textContent)).toEqual(["Choose a tag", "vip", "New tag…"]);
    await user.selectOptions(offer, vip.id);
    await user.selectOptions(within(panel).getByLabelText("Offer another tag"), "new");
    await fill(user, within(panel).getByLabelText("New tag name"), "events");
    await user.click(within(panel).getByRole("button", { name: "Add tag" }));
    await waitFor(() => expect(within(panel).getByLabelText("Label for events")).toBeTruthy());
    await user.click(within(panel).getByRole("button", { name: "Move events up" }));
    await user.click(within(panel).getByLabelText(/^Required/));
    expect(within(block("Tag choices")).getByRole("textbox", { name: "events choice" })).toBeTruthy();

    // A hidden value: another field, another value.
    panel = await selectBlock("Hidden value");
    const fieldPicker = within(panel).getByLabelText("Contact field") as HTMLSelectElement;
    // Team size is on the form already, so it isn't offered.
    expect([...fieldPicker.options].map((o) => o.textContent)).toEqual(["Company", "Origin"]);
    await user.selectOptions(fieldPicker, "origin");
    await user.clear(within(panel).getByLabelText("Value"));
    await fill(user, within(panel).getByLabelText("Value"), "pricing page");

    const body = await saveAll(api);
    expect(body.blocks).toEqual([
      { ...email, placeholder: "you@example.com" },
      { ...first, label: "Your first name", placeholder: "Pat", required: true },
      last,
      { ...teamSize, input: "dropdown", placeholder: "", options: ["Small", "Medium", "Large"], required: true },
      {
        ...topics,
        question: "Pick your topics",
        choices: [
          { tag_id: news.id, label: "Monthly news" },
          { tag_id: events.id, label: "events" },
          { tag_id: vip.id, label: "vip" },
        ],
        required: true,
      },
      consent,
      { ...hidden, key: "origin", value: "pricing page" },
      heading,
      text,
      image,
      divider,
      spacer,
      button,
    ]);

    // Opened again, each panel shows what was saved.
    await reopen(api);
    panel = await selectBlock("Email");
    expect(value(panel, /^Placeholder/)).toBe("you@example.com");
    panel = await selectBlock("First name");
    expect([value(panel, "Label"), value(panel, /^Placeholder/), checked(panel, "Required")]).toEqual(["Your first name", "Pat", true]);
    panel = await selectBlock("Team size");
    expect(checked(panel, "A dropdown list")).toBe(true);
    expect(["Option 1", "Option 2", "Option 3"].map((l) => value(panel, l))).toEqual(["Small", "Medium", "Large"]);
    expect(checked(panel, "Required")).toBe(true);
    panel = await selectBlock("Tag choices");
    expect([value(panel, "Question"), value(panel, "Label for news"), value(panel, "Label for events"), value(panel, "Label for vip")]).toEqual([
      "Pick your topics",
      "Monthly news",
      "events",
      "vip",
    ]);
    expect(checked(panel, /^Required/)).toBe(true);
    panel = await selectBlock("Hidden value");
    expect([value(panel, "Contact field"), value(panel, "Value")]).toEqual(["origin", "pricing page"]);
  });

  it("sets the content blocks', consent's and the button's properties, saves them and reads them back", async () => {
    const api = await open(form({ blocks: every }));
    const user = userEvent.setup();

    let panel = await selectBlock("Heading");
    await user.clear(within(panel).getByLabelText("Heading"));
    await fill(user, within(panel).getByLabelText("Heading"), "Join the flock");
    await user.selectOptions(within(panel).getByLabelText("Size"), "2");
    await user.click(within(panel).getByLabelText("Center"));
    expect(within(block("Heading")).getByRole("heading", { level: 2, name: "Join the flock" })).toBeTruthy();

    panel = await selectBlock("Text");
    await user.click(within(panel).getByLabelText("Right"));

    // An image's alt text taken away shows the email designer's warning.
    panel = await selectBlock("Image");
    expect(within(panel).queryByText(missingAlt)).toBeNull();
    expect(within(panel).queryByRole("textbox", { name: /link/i })).toBeNull();
    await user.clear(within(panel).getByLabelText("Image address"));
    await fill(user, within(panel).getByLabelText("Image address"), "https://img.example/flock.png");
    await user.clear(within(panel).getByLabelText(/^Alt text/));
    expect(within(panel).getByText(missingAlt)).toBeTruthy();
    await user.type(within(panel).getByLabelText(/^Width \(pixels\)/), "200");
    await user.click(within(panel).getByLabelText("Left"));

    panel = await selectBlock("Divider");
    fireEvent.change(within(panel).getByLabelText("Line color"), { target: { value: "#ff0000" } });
    await user.clear(within(panel).getByLabelText(/^Thickness/));
    await user.type(within(panel).getByLabelText(/^Thickness/), "3");

    panel = await selectBlock("Spacer");
    await user.clear(within(panel).getByLabelText(/^Height/));
    await user.type(within(panel).getByLabelText(/^Height/), "40");

    // Consent's words are typed on the form, with bold, italic and link (no lists: it's one line by its box).
    panel = await selectBlock("Consent");
    expect(within(panel).getByText(/Type its words on the form/)).toBeTruthy();
    const tools = within(block("Consent")).getByRole("toolbar", { name: "Formatting" });
    expect(within(tools).getAllByRole("button").map((b) => b.getAttribute("aria-label"))).toEqual(["Bold", "Italic", "Link"]);
    const words = within(block("Consent")).getByRole("textbox", { name: "Text" });
    words.innerHTML = "<p>I agree to the <a href=\"https://patsbakery.com/privacy\">privacy policy</a>.</p>";
    fireEvent.input(words);

    panel = await selectBlock("Button");
    await user.clear(within(panel).getByLabelText("Button text"));
    await user.type(within(panel).getByLabelText("Button text"), "Join");
    expect(checked(panel, "Full width")).toBe(true);
    await user.click(within(panel).getByLabelText("Center"));
    fireEvent.change(within(panel).getByLabelText("Button color"), { target: { value: "#226644" } });
    fireEvent.change(within(panel).getByLabelText("Text color"), { target: { value: "#fefefe" } });
    expect(within(block("Button")).getByRole("textbox", { name: "Button text" }).textContent).toBe("Join");

    const body = await saveAll(api);
    expect(body.blocks).toEqual([
      email,
      first,
      last,
      teamSize,
      topics,
      { ...consent, text: "I agree to the [privacy policy](https://patsbakery.com/privacy)." },
      hidden,
      { ...heading, text: "Join the flock", level: 2, align: "center" },
      { ...text, align: "right" },
      { ...image, src: "https://img.example/flock.png", alt: "", width: 200, align: "left" },
      { ...divider, color: "#ff0000", thickness: 3 },
      { ...spacer, height: 40 },
      { ...button, text: "Join", align: "center", background_color: "#226644", text_color: "#fefefe" },
    ]);

    await reopen(api);
    panel = await selectBlock("Heading");
    expect([value(panel, "Heading"), value(panel, "Size"), checked(panel, "Center")]).toEqual(["Join the flock", "2", true]);
    panel = await selectBlock("Text");
    expect(checked(panel, "Right")).toBe(true);
    panel = await selectBlock("Image");
    expect([value(panel, "Image address"), value(panel, /^Alt text/), value(panel, /^Width \(pixels\)/), checked(panel, "Left")]).toEqual([
      "https://img.example/flock.png",
      "",
      "200",
      true,
    ]);
    expect(within(panel).getByText(missingAlt)).toBeTruthy();
    panel = await selectBlock("Divider");
    expect([value(panel, "Line color"), value(panel, /^Thickness/)]).toEqual(["#ff0000", "3"]);
    panel = await selectBlock("Spacer");
    expect(value(panel, /^Height/)).toBe("40");
    await selectBlock("Consent");
    expect(within(block("Consent")).getByRole("link", { name: "privacy policy" }).getAttribute("href")).toBe("https://patsbakery.com/privacy");
    panel = await selectBlock("Button");
    expect([value(panel, "Button text"), checked(panel, "Center"), value(panel, "Button color"), value(panel, "Text color")]).toEqual([
      "Join",
      true,
      "#226644",
      "#fefefe",
    ]);
  });

  it("warns on the form's page about an image without alt text", async () => {
    const api = server(form({ blocks: [email, { ...image, alt: " " }, button] }));
    renderApp(`/forms/${formId}`, api.fetch);
    expect(await screen.findByText(missingAltOnForm)).toBeTruthy();
    cleanup();
    api.state.form = form({ blocks: [email, image, button] });
    renderApp(`/forms/${formId}`, api.fetch);
    await screen.findByRole("heading", { level: 1, name: "Newsletter signup" });
    expect(screen.queryByText(missingAltOnForm)).toBeNull();
  });

  it("says what a block needs before it saves, and selects it", async () => {
    const api = await open(form({ blocks: every }));
    const user = userEvent.setup();
    let panel = await selectBlock("Team size");
    await user.click(within(panel).getByLabelText("A dropdown list"));
    await user.type(within(panel).getByLabelText("Option 1"), "Small");
    await user.click(within(panel).getByRole("button", { name: "Add an option" }));
    await user.keyboard(" Small ");
    expect(within(panel).getByText("“Small” is in the options twice.")).toBeTruthy();
    // Switched back to a text box and to a dropdown again, the options are kept.
    await user.click(within(panel).getByLabelText("A text box"));
    await user.click(within(panel).getByLabelText("A dropdown list"));
    expect(value(panel, "Option 2")).toBe(" Small ");

    panel = await selectBlock("Tag choices");
    await user.click(within(panel).getByRole("button", { name: "Remove news" }));
    expect(within(panel).getByText("Pick at least one tag to offer.")).toBeTruthy();

    // Save names the first block that needs something, and selects it; nothing is sent.
    await user.click(screen.getByRole("button", { name: "Form settings" }));
    await user.click(saveButton());
    expect(screen.getByText("Team size: “Small” is in the options twice.")).toBeTruthy();
    expect(screen.getByRole("form", { name: "Team size settings" })).toBeTruthy();
    expect(patches(api)).toHaveLength(0);

    panel = screen.getByRole("form", { name: "Team size settings" });
    await user.click(within(panel).getByRole("button", { name: "Remove option 2" }));
    await user.click(saveButton());
    expect(screen.getByText("Tag choices: Pick at least one tag to offer.")).toBeTruthy();
    expect(patches(api)).toHaveLength(0);
  });

  it("has every setting the old options page had, and saves them in the same body, with the width and page title", async () => {
    // The options page before the builder (MG-49) sent name, tag_ids,
    // success_message, redirect_url, double_opt_in, confirm_subject and
    // confirm_text with fields and button_text; those two are blocks now.
    const oldKeys = ["name", "tag_ids", "success_message", "redirect_url", "double_opt_in", "confirm_subject", "confirm_text"];
    const api = await open(form({ double_opt_in: false, tags: [news] }));
    const user = userEvent.setup();
    const settings = screen.getByRole("group", { name: "Form settings" });
    await user.clear(within(settings).getByLabelText(/^Form name/));
    await user.type(within(settings).getByLabelText(/^Form name/), " Footer form ");
    await user.click(within(settings).getByLabelText("news"));
    await user.click(within(settings).getByLabelText("vip"));
    await user.clear(within(settings).getByLabelText("Message"));
    await user.type(within(settings).getByLabelText("Message"), "Thanks! ");
    await user.click(within(settings).getByLabelText(/Ask people to confirm by email/));
    await user.clear(within(settings).getByLabelText("Confirmation email subject"));
    await user.type(within(settings).getByLabelText("Confirmation email subject"), "Confirm, please");
    await user.clear(within(settings).getByLabelText(/^Confirmation email text/));
    await user.type(within(settings).getByLabelText(/^Confirmation email text/), "One more step.");
    await user.clear(within(settings).getByLabelText(/^Form width/));
    await user.type(within(settings).getByLabelText(/^Form width/), "520");
    // The hosted page's title (MG-155), empty for the account's name.
    expect(within(settings).getByLabelText(/^Page title/).getAttribute("placeholder")).toBe("Your account's name");
    await user.click(within(settings).getByLabelText(/^Page title/));
    await user.paste(" Bakery news ");
    // The canvas draws the form at its new width at once.
    expect((screen.getByRole("list", { name: "Form content" }) as HTMLElement).style.maxWidth).toBe("calc(520px + 2.5rem)");
    // The old page's button text and fields are the blocks' properties now.
    let panel = await selectBlock("Button");
    await user.clear(within(panel).getByLabelText("Button text"));
    await user.type(within(panel).getByLabelText("Button text"), "Join");

    let body = await saveAll(api);
    expect(Object.keys(body).filter((k) => !["version", "blocks", "width", "page_title"].includes(k)).sort()).toEqual([...oldKeys].sort());
    expect(body).toEqual({
      version: 3,
      name: "Footer form",
      tag_ids: [vip.id],
      success_message: "Thanks!",
      redirect_url: "",
      double_opt_in: true,
      confirm_subject: "Confirm, please",
      confirm_text: "One more step.",
      width: 520,
      page_title: "Bakery news",
      blocks: [email, { ...button, text: "Join" }],
    });

    // A page after signing up keeps the saved message, as the old page did.
    await user.click(screen.getByRole("button", { name: "Form settings" }));
    const again = screen.getByRole("group", { name: "Form settings" });
    await user.click(within(again).getByLabelText("Go to a page on my site"));
    await user.type(within(again).getByLabelText("Page address"), "https://patsbakery.com/thanks ");
    body = await saveAll(api);
    expect(body).toMatchObject({ success_message: "Thanks!", redirect_url: "https://patsbakery.com/thanks", width: 520 });

    // Opened again, the settings are as saved.
    await reopen(api);
    const read = screen.getByRole("group", { name: "Form settings" });
    expect(value(read, /^Form name/)).toBe("Footer form");
    expect([checked(read, "news"), checked(read, "vip")]).toEqual([false, true]);
    expect(checked(read, "Go to a page on my site")).toBe(true);
    expect(value(read, "Page address")).toBe("https://patsbakery.com/thanks");
    expect(checked(read, /Ask people to confirm by email/)).toBe(true);
    expect(value(read, "Confirmation email subject")).toBe("Confirm, please");
    expect(value(read, /^Form width/)).toBe("520");
    expect(value(read, /^Page title/)).toBe("Bakery news");
    panel = await selectBlock("Button");
    expect(value(panel, "Button text")).toBe("Join");
  });
});

describe("axe with each properties panel open", () => {
  const panels: [string, string, Record<string, unknown>[]][] = [
    ["Email", "Email", every],
    ["First name", "First name", every],
    ["Last name", "Last name", every],
    ["Contact field as a text box", "Team size", every],
    ["Contact field as a dropdown", "Team size", [email, { ...teamSize, input: "dropdown", placeholder: "", options: ["Small", "Large"] }, button]],
    ["Tag choices", "Tag choices", every],
    ["Consent", "Consent", every],
    ["Hidden value", "Hidden value", every],
    ["Heading", "Heading", every],
    ["Text", "Text", every],
    ["Image without alt text", "Image", [email, { ...image, alt: "" }, button]],
    ["Divider", "Divider", every],
    ["Spacer", "Spacer", every],
    ["Button", "Button", every],
  ];
  it.each(panels)("%s", async (_title, name, blocks) => {
    await open(form({ blocks }));
    const panel = await selectBlock(name);
    expect(panel).toBeTruthy();
    await expectAccessible();
  });

  it("Form settings", async () => {
    await open(form({ blocks: every, tags: [news] }));
    expect(screen.getByRole("group", { name: "Form settings" })).toBeTruthy();
    await expectAccessible();
  });
});
