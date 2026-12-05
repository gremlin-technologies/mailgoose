import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import { fakeApi, renderApp, signedIn } from "../test/render";
import { bodyOf } from "./settings";

const formId = "77777777-7777-4777-8777-777777777777";
const base = `/v1/forms/${formId}`;
const news = { id: "11111111-1111-4111-8111-111111111111", name: "news", contact_count: 40, created_at: "2026-11-18T10:00:00Z" };
const vip = { id: "22222222-2222-4222-8222-222222222222", name: "vip", contact_count: 15, created_at: "2026-11-18T10:00:00Z" };

type Form = Record<string, unknown> & { fields: { name: string; label?: string; required: boolean }[] };

const blocks = [
  { id: "b_email00001", type: "email", label: "Email", placeholder: "", required: true },
  { id: "b_button0001", type: "button", text: "Subscribe", align: "full", background_color: "#5562A3", text_color: "#ffffff" },
];

function form(over: Partial<Form> = {}): Form {
  return {
    id: formId,
    name: "Newsletter signup",
    blocks,
    width: 420,
    version: 3,
    fields: [{ name: "email", label: "", required: true }],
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
    hosted_signups: 5,
    problems: [],
    created_at: "2026-11-18T10:00:00Z",
    updated_at: "2026-11-18T10:00:00Z",
    ...over,
  };
}

function server(start: Form) {
  const state = { form: start, embeds: 0 };
  const api = fakeApi({
    ...signedIn,
    "GET /v1/tags": () => ({ status: 200, body: { data: [news, vip], next_cursor: null } }),
    "GET /v1/forms": () => ({ status: 200, body: { data: [state.form], next_cursor: null } }),
    "POST /v1/forms": () => ({ status: 201, body: state.form }),
    [`GET ${base}`]: () => ({ status: 200, body: state.form }),
    [`GET ${base}/embed`]: () => {
      state.embeds++;
      return {
        status: 200,
        body: {
          action_url: "https://api.mailgoose.app/f/abc",
          html: `<form class="mg-form" action="https://api.mailgoose.app/f/abc"><button>${String(state.form.button_text)}</button></form>`,
          script: "<script src=\"https://api.mailgoose.app/f.js\"></script>",
        },
      };
    },
    [`DELETE ${base}`]: () => ({ status: 204 }),
    // The share panel's switch (MG-155): the link is null while the page is off.
    [`PATCH ${base}`]: (body) => {
      const hosted = (body as { hosted: boolean }).hosted;
      state.form = { ...state.form, hosted, hosted_url: hosted ? `https://app.mailgoose.app/f/${formId}` : null };
      // Like the real API, an update's answer leaves out problems: only GET adds them.
      return { status: 200, body: { ...state.form, problems: undefined } };
    },
  });
  return { ...api, state };
}

describe("form settings", () => {
  it("saves every setting, leaving out an unused redirect", () => {
    const body = bodyOf({
      name: " Signup ",
      tagIds: [news.id],
      after: "message",
      successMessage: "Thanks!",
      redirectUrl: "https://example.com/thanks",
      doubleOptIn: false,
      confirmSubject: "Confirm",
      confirmText: "Please confirm.",
      width: 480,
      pageTitle: " Bakery news ",
    });
    expect(body).toEqual({
      name: "Signup",
      tag_ids: [news.id],
      success_message: "Thanks!",
      redirect_url: "",
      double_opt_in: false,
      confirm_subject: "Confirm",
      confirm_text: "Please confirm.",
      width: 480,
      page_title: "Bakery news",
    });
  });

  it("keeps the saved message when the form goes to a page and the hidden message is empty", () => {
    const values = {
      name: "Signup",
      tagIds: [],
      after: "redirect" as const,
      successMessage: "  ",
      redirectUrl: "https://example.com/thanks",
      doubleOptIn: true,
      confirmSubject: "Confirm",
      confirmText: "Please confirm.",
      width: 420,
      pageTitle: "",
    };
    expect(bodyOf(values, "Thanks!").success_message).toBe("Thanks!");
    expect(bodyOf({ ...values, successMessage: "Welcome!" }, "Thanks!").success_message).toBe("Welcome!");
    expect(bodyOf({ ...values, after: "message" }, "Thanks!").success_message).toBe("");
  });
});

describe("forms list", () => {
  it("shows each form's signup and confirmation counts, and makes a new form with double opt-in on", async () => {
    const api = server(form());
    const user = userEvent.setup();
    renderApp("/forms", api.fetch);
    const row = (await screen.findByRole("link", { name: "Newsletter signup" })).closest("tr")!;
    expect([...row.querySelectorAll("td")].map((td) => td.textContent)).toEqual(["Newsletter signup", "42", "30", "By email"]);

    await user.type(screen.getByLabelText("New form"), "Footer form");
    await user.click(screen.getByRole("button", { name: "Create form" }));
    // A new form opens in the builder (MG-152).
    await waitFor(() => expect(screen.getByTestId("location").textContent).toBe(`/forms/${formId}/edit`));
    expect(api.calls.find((c) => c.method === "POST")?.body).toEqual({ name: "Footer form", double_opt_in: true });
  });
});

describe("form page", () => {
  it("shows the counts, a sandboxed preview, the embed code to copy, and a way into the builder", async () => {
    const api = server(form());
    const user = userEvent.setup();
    renderApp(`/forms/${formId}`, api.fetch);
    const counts = await screen.findByLabelText("Counts");
    expect(counts.textContent).toBe("Signups42Confirmed30Through its page5");
    const preview = await screen.findByTitle("Form preview");
    expect(preview.getAttribute("sandbox")).toBe("");
    expect(preview.getAttribute("srcdoc")).toContain('<form class="mg-form"');
    expect((screen.getByLabelText("Form HTML") as HTMLTextAreaElement).value).toContain("api.mailgoose.app/f/abc");
    expect((screen.getByLabelText("Script") as HTMLTextAreaElement).value).toContain("f.js");
    expect(screen.getByRole("button", { name: "Copy form HTML" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "Copy script" })).toBeTruthy();
    // The switches the page had are the builder's now.
    expect(screen.queryByRole("form", { name: "Form options" })).toBeNull();
    await user.click(screen.getByRole("link", { name: "Edit form" }));
    await waitFor(() => expect(screen.getByTestId("location").textContent).toBe(`/forms/${formId}/edit`));
  });

  it("shares the form's own page: its link to copy and open, and a switch that turns it off and on", async () => {
    const api = server(form());
    const user = userEvent.setup();
    renderApp(`/forms/${formId}`, api.fetch);
    const share = await screen.findByRole("region", { name: "Share a link" });
    const link = within(share).getByLabelText("Page link") as HTMLInputElement;
    expect(link.value).toBe(`https://app.mailgoose.app/f/${formId}`);
    expect(within(share).getByRole("button", { name: "Copy page link" })).toBeTruthy();
    const open = within(share).getByRole("link", { name: "Open the page" });
    expect(open.getAttribute("href")).toBe(`https://app.mailgoose.app/f/${formId}`);
    expect(open.getAttribute("target")).toBe("_blank");

    const toggle = within(share).getByRole("switch", { name: /Page on/ });
    expect((toggle as HTMLInputElement).checked).toBe(true);
    await user.click(toggle);
    await waitFor(() => expect(within(share).getByText("The page is off.")).toBeTruthy());
    const patch = api.calls.find((c) => c.method === "PATCH");
    expect(patch?.body).toEqual({ hosted: false });
    expect(within(share).queryByLabelText("Page link")).toBeNull();
    expect((within(share).getByRole("switch", { name: /Page on/ }) as HTMLInputElement).checked).toBe(false);

    await user.click(within(share).getByRole("switch", { name: /Page on/ }));
    expect(((await within(share).findByLabelText("Page link")) as HTMLInputElement).value).toBe(`https://app.mailgoose.app/f/${formId}`);
    // The page's words name no CLI commands (MG-121).
    expect(share.textContent).not.toMatch(/mailgoose (form|--)/);
  });

  it("shows the page's count while the page is on, and follows the switch without a reload (MG-158)", async () => {
    const api = server(form({ hosted_signups: 0 }));
    const user = userEvent.setup();
    renderApp(`/forms/${formId}`, api.fetch);
    const share = await screen.findByRole("region", { name: "Share a link" });
    const counts = screen.getByLabelText("Counts");
    const tile = () => within(counts).queryByText("Through its page");
    expect(tile()).toBeTruthy();

    await user.click(within(share).getByRole("switch", { name: /Page on/ }));
    await waitFor(() => expect(tile()).toBeNull());
    await user.click(within(share).getByRole("switch", { name: /Page on/ }));
    await waitFor(() => expect(tile()).toBeTruthy());
    // The switch changed the page without loading the form again.
    expect(api.calls.filter((c) => c.method === "GET" && c.path === base)).toHaveLength(1);
  });

  it("keeps what stops signups on show after the page's switch is flipped", async () => {
    const api = server(form({ problems: [{ code: "no_verified_from", message: "Signups can't be confirmed yet.", hint: "Verify a sending domain." }] }));
    const user = userEvent.setup();
    renderApp(`/forms/${formId}`, api.fetch);
    const share = await screen.findByRole("region", { name: "Share a link" });
    expect(screen.getByText(/Signups can't be confirmed yet/)).toBeTruthy();
    await user.click(within(share).getByRole("switch", { name: /Page on/ }));
    await waitFor(() => expect(within(share).getByText("The page is off.")).toBeTruthy());
    expect(screen.getByText(/Signups can't be confirmed yet/)).toBeTruthy();
  });

  it("says what stops signups, in the web app's words", async () => {
    const api = server(
      form({
        name: "Bakery news",
        draft: true,
        problems: [
          { code: "draft", message: "Signups are refused: your Mailchimp import made this form as a draft.", hint: "Run `mailgoose form update`." },
          { code: "no_verified_from", message: "Signups can't be confirmed yet.", hint: "Verify a sending domain." },
        ],
      }),
    );
    renderApp(`/forms/${formId}`, api.fetch);
    expect(await screen.findByText(/made this form as a draft/)).toBeTruthy();
    expect(screen.getByText("Draft")).toBeTruthy();
    expect(screen.getByText("Signups can't be confirmed yet.")).toBeTruthy();
    expect(screen.getByText(/Press Edit form, check its fields/)).toBeTruthy();
    expect(screen.queryByText(/mailgoose form/)).toBeNull();
  });

  it("deletes a form only after a second press", async () => {
    const api = server(form());
    const user = userEvent.setup();
    renderApp(`/forms/${formId}`, api.fetch);
    await user.click(await screen.findByRole("button", { name: "Delete form" }));
    expect(api.calls.some((c) => c.method === "DELETE")).toBe(false);
    await user.click(screen.getByRole("button", { name: "Delete Newsletter signup" }));
    await waitFor(() => expect(screen.getByTestId("location").textContent).toBe("/forms"));
  });
});
