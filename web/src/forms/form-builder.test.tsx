// The form builder (MG-152): the palette, the canvas, adding, moving and
// deleting blocks by mouse and by keyboard, and the save with its warning,
// its conflict and the question before leaving. Every test's last state is
// checked with axe too (test/render.tsx).
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";

import { zoneKey } from "../builder/drag";
import { expectAccessible } from "../test/axe";
import { apiError, fakeApi, renderApp, signedIn } from "../test/render";
import { addsRequired, layoutBody, marksRequired, type FormBlock } from "./blocks";
import { requiredWarning } from "./Builder";
import { optionsOf } from "./details";

const formId = "77777777-7777-4777-8777-777777777777";
const base = `/v1/forms/${formId}`;
const news = { id: "11111111-1111-4111-8111-111111111111", name: "news", contact_count: 40, created_at: "2026-11-18T10:00:00Z" };
const vip = { id: "22222222-2222-4222-8222-222222222222", name: "vip", contact_count: 15, created_at: "2026-11-18T10:00:00Z" };
const fields = [
  { id: "33333333-3333-4333-8333-333333333333", key: "team_size", name: "Team size", created_at: "2026-11-18T10:00:00Z", updated_at: "2026-11-18T10:00:00Z" },
  { id: "44444444-4444-4444-8444-444444444444", key: "company", name: "Company", created_at: "2026-11-18T10:00:00Z", updated_at: "2026-11-18T10:00:00Z" },
];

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
  const api = fakeApi({
    ...signedIn,
    "GET /v1/tags": () => ({ status: 200, body: { data: [news, vip], next_cursor: null } }),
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
        tags: [news, vip].filter((t) => tag_ids.includes(t.id)),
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
      blocks: [email, button],
    });
    expect(await screen.findByText("Saved")).toBeTruthy();
  });
});
