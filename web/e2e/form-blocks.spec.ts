import AxeBuilder from "@axe-core/playwright";
import { expect, test } from "@playwright/test";

import { axeTags, linkIn, names, signUp, waitForMail } from "./helpers";

// MG-150: a signup form with every block type, made through the API, drawn
// by its embed code in a site's page: axe finds nothing (with real layout,
// so color contrast too), and a signup through it stores each value.

test("a form with every block type passes axe and takes a signup", async ({ page }, testInfo) => {
  // The rules don't depend on the engine, so one browser is enough.
  test.skip(testInfo.project.name !== "chromium", "checked in chromium only");
  const n = names(testInfo.project.name);
  await test.step("sign up with the emailed code", () => signUp(page, n));

  let embed = "";
  await test.step("make the form through the API", async () => {
    for (const name of ["Company", "Team size", "Origin"]) {
      const res = await page.request.post("/v1/contact-fields", { data: { name } });
      expect(res.ok(), `field ${name}: ${await res.text()}`).toBe(true);
    }
    const tags: string[] = [];
    for (const name of [`news-${n.run}`, `deals-${n.run}`]) {
      const res = await page.request.post("/v1/tags", { data: { name } });
      expect(res.ok(), `tag ${name}: ${await res.text()}`).toBe(true);
      tags.push(((await res.json()) as { id: string }).id);
    }
    const created = await page.request.post("/v1/forms", {
      data: {
        name: `Every block ${n.run}`,
        double_opt_in: false,
        width: 520,
        blocks: [
          { type: "heading", text: "Join the flock", level: 1, align: "left" },
          { type: "text", text: "Tips **every** week. See [our site](https://example.com/about).", align: "left" },
          { type: "image", src: "https://example.com/goose.png", alt: "A goose waving", width: 120, align: "center" },
          { type: "email", label: "Email", placeholder: "you@example.com" },
          { type: "first_name", label: "First name" },
          { type: "field", key: "company", label: "Company" },
          { type: "field", key: "team_size", input: "dropdown", label: "Team size", required: true, options: ["Small", "Large"] },
          { type: "divider", color: "#E4E4E7", thickness: 1 },
          { type: "tag_choices", question: "I'm interested in", required: true, choices: tags.map((tag_id) => ({ tag_id })) },
          { type: "spacer", height: 16 },
          { type: "consent", text: "I agree to the [privacy policy](https://example.com/privacy)." },
          { type: "hidden", key: "origin", value: "footer" },
          { type: "button", text: "Count me in", align: "center", background_color: "#1F7A4D", text_color: "#FFFFFF" },
        ],
      },
    });
    expect(created.status(), await created.text()).toBe(201);
    const form = (await created.json()) as { id: string };
    const res = await page.request.get(`/v1/forms/${form.id}/embed`);
    expect(res.ok()).toBe(true);
    embed = ((await res.json()) as { html: string }).html;
  });

  await test.step("axe finds nothing on a page with the form", async () => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await page.setContent(
      `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>A customer's site</title></head>` +
        `<body><main><h1>Our newsletter</h1>${embed}</main></body></html>`,
    );
    await expect(page.getByRole("combobox", { name: "Team size (required)", exact: true })).toBeVisible();
    const result = await new AxeBuilder({ page }).withTags(axeTags).analyze();
    const found = result.violations.map((v) => `${v.id} (${v.impact}) ${v.help}: ${v.nodes.map((node) => node.target.join(" ")).join(", ")}`);
    expect(found, "accessibility violations").toEqual([]);
  });

  await test.step("sign up through it", async () => {
    // The owner's own address signs up even in test mode.
    await page.getByRole("textbox", { name: "Email (required)", exact: true }).fill(n.owner);
    await page.getByRole("textbox", { name: "Company", exact: true }).fill("Acme");
    await page.getByRole("combobox", { name: "Team size (required)", exact: true }).selectOption("Large");
    await page.getByRole("checkbox", { name: `news-${n.run}`, exact: true }).check();
    await page.getByRole("checkbox", { name: /I agree to the privacy policy/ }).check();
    await page.getByRole("button", { name: "Count me in", exact: true }).click();
    await expect(page.getByRole("heading", { name: "Thanks!", exact: true })).toBeVisible();

    const res = await page.request.get(`/v1/contacts?email=${encodeURIComponent(n.owner)}`);
    const contact = ((await res.json()) as { data: { fields: Record<string, string>; tags: { id: string; name: string }[] }[] }).data[0];
    expect(contact.fields).toEqual({ company: "Acme", team_size: "Large", origin: "footer" });
    const tagNames = contact.tags.map((tag) => tag.name);
    expect(tagNames).toContain(`news-${n.run}`);
    expect(tagNames).not.toContain(`deals-${n.run}`);
  });
});

// MG-152: the same kinds of block built in the form builder, in the browser
// only (the account's field and tag are made through the API first, as a
// customer would have them already): a dropdown, tag choices and consent,
// added from the palette, saved past the required-field warning, and the
// API's layout matching what the canvas shows. MG-153 adds an option to the
// dropdown in its properties panel before the save. MG-154 takes the path to
// its end: the embed code copied from the form's page into a site's page, a
// signup with a dropdown value and a ticked tag, the confirmation email's
// link, and the contact with its field value and tag.

type Block = { id: string; type: string; key?: string; input?: string; options?: string[]; choices?: { tag_id: string }[]; text?: string };
type Contact = { id: string; status: string; fields: Record<string, string>; tags: { id: string; name: string }[] };

test("a form with a dropdown, tag choices and consent is built in the builder and takes a confirmed signup", async ({ page }, testInfo) => {
  const n = names(testInfo.project.name);
  await test.step("sign up with the emailed code", () => signUp(page, n));

  const tagName = `news-${n.run}`;
  let tagId = "";
  await test.step("the account has a field and a tag", async () => {
    const field = await page.request.post("/v1/contact-fields", { data: { name: "Team size" } });
    expect(field.ok(), await field.text()).toBe(true);
    const tag = await page.request.post("/v1/tags", { data: { name: tagName } });
    expect(tag.ok(), await tag.text()).toBe(true);
    tagId = ((await tag.json()) as { id: string }).id;
  });

  let formId = "";
  await test.step("make a form, which opens in the builder", async () => {
    await page.goto("/forms");
    await page.getByLabel("New form", { exact: true }).fill(`Built ${n.run}`);
    await page.getByRole("button", { name: "Create form", exact: true }).click();
    await expect(page.getByRole("complementary", { name: "Blocks", exact: true })).toBeVisible();
    formId = /\/forms\/([^/]+)\/edit$/.exec(new URL(page.url()).pathname)?.[1] ?? "";
    expect(formId, "the builder's address").not.toBe("");
  });

  const palette = page.getByRole("complementary", { name: "Blocks", exact: true });
  const canvas = page.getByRole("list", { name: "Form content", exact: true });
  const shown = () => canvas.getByRole("group").evaluateAll((els) => els.map((el) => el.getAttribute("aria-label")));

  await test.step("add a dropdown, tag choices and consent from the palette", async () => {
    await palette.getByRole("button", { name: "Add team size", exact: true }).click();
    const field = page.getByRole("form", { name: "Add Team size", exact: true });
    await field.getByRole("radio", { name: "A dropdown list", exact: true }).check();
    await field.getByRole("textbox", { name: /^Options, one a line/ }).fill("Small\nLarge");
    await field.getByRole("button", { name: "Add to form", exact: true }).click();
    await expect(field).toBeHidden();

    await palette.getByRole("button", { name: "Add tag choices", exact: true }).click();
    const choices = page.getByRole("form", { name: "Add tag choices", exact: true });
    await choices.getByRole("checkbox", { name: tagName, exact: true }).check();
    await choices.getByRole("button", { name: "Add to form", exact: true }).click();
    await expect(choices).toBeHidden();

    await palette.getByRole("button", { name: "Add consent", exact: true }).click();
    await expect(palette.getByRole("button", { name: "Add consent, already on the form", exact: true })).toBeDisabled();
    expect(await shown()).toEqual(["Email block", "Team size block", "Tag choices block", "Consent block", "Button block"]);
  });

  if (testInfo.project.name === "chromium") {
    await test.step("axe finds nothing with a block selected", async () => {
      await page.emulateMedia({ reducedMotion: "reduce" });
      const tab = canvas.getByRole("group", { name: "Team size block", exact: true }).getByRole("button", { name: "Edit Team size", exact: true });
      await tab.click();
      await expect(tab).toHaveAttribute("aria-pressed", "true");
      await expect(page.getByRole("heading", { level: 2, name: "Team size", exact: true })).toBeVisible();
      const result = await new AxeBuilder({ page }).withTags(axeTags).exclude("iframe").analyze();
      const found = result.violations.map((v) => `${v.id} (${v.impact}) ${v.help}: ${v.nodes.map((node) => node.target.join(" ")).join(", ")}`);
      expect(found, "accessibility violations").toEqual([]);
    });
  }

  await test.step("give the dropdown a third option in its properties", async () => {
    await canvas.getByRole("group", { name: "Team size block", exact: true }).getByRole("button", { name: "Edit Team size", exact: true }).click();
    const panel = page.getByRole("form", { name: "Team size settings", exact: true });
    await panel.getByRole("button", { name: "Add an option", exact: true }).click();
    await panel.getByRole("textbox", { name: "Option 3", exact: true }).fill("Medium");
    await expect(canvas.getByText("Options: Small, Large, Medium", { exact: true })).toBeVisible();
  });

  await test.step("save past the warning about code already on a site", async () => {
    await page.getByRole("button", { name: "Save", exact: true }).click();
    await expect(page.getByText(/Code already on your site doesn't have this field/)).toBeVisible();
    await page.getByRole("button", { name: "Save anyway", exact: true }).click();
    await expect(page.getByText("Saved", { exact: true })).toBeVisible();
    await expect(page.getByRole("button", { name: "Save", exact: true })).toBeDisabled();
  });

  await test.step("the API's layout is what the builder shows", async () => {
    const res = await page.request.get(`/v1/forms/${formId}`);
    expect(res.ok()).toBe(true);
    const blocks = ((await res.json()) as { blocks: Block[] }).blocks;
    expect(blocks.map((b) => b.type)).toEqual(["email", "field", "tag_choices", "consent", "button"]);
    expect(blocks[1]).toMatchObject({ key: "team_size", input: "dropdown", options: ["Small", "Large", "Medium"] });
    expect(blocks[2].choices?.map((c) => c.tag_id)).toEqual([tagId]);
    // Opened again, the builder draws the saved layout in the same order.
    await page.reload();
    await expect(canvas).toBeVisible();
    expect(await shown()).toEqual(["Email block", "Team size block", "Tag choices block", "Consent block", "Button block"]);
    await expect(page.getByRole("button", { name: "Save", exact: true })).toBeDisabled();
  });

  const subscriber = `success+form-${n.run}@simulator.amazonses.com`;
  await test.step("paste the saved embed code into a site's page and sign up through it", async () => {
    await page.goto(`/forms/${formId}`);
    const code = page.getByRole("textbox", { name: "Form HTML", exact: true });
    await expect(code).toHaveValue(/<select name="field_team_size">/);
    const html = await code.inputValue();
    // A customer's own site, served by the test, with the code pasted in.
    const site = "http://site.example/newsletter";
    await page.route(site, (route) =>
      route.fulfill({
        contentType: "text/html; charset=utf-8",
        body: `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>A customer's site</title></head><body><main><h1>Our newsletter</h1>${html}</main></body></html>`,
      }),
    );
    await page.goto(site);
    await page.getByRole("textbox", { name: "Email (required)", exact: true }).fill(subscriber);
    await page.getByRole("combobox", { name: "Team size", exact: true }).selectOption("Medium");
    await page.getByRole("checkbox", { name: tagName, exact: true }).check();
    await page.getByRole("checkbox", { name: /^Yes, send me emails/ }).check();
    await page.getByRole("button", { name: "Subscribe", exact: true }).click();
    await expect(page.getByRole("heading", { name: "Thanks!", exact: true })).toBeVisible();
    await expect(page.getByText(/Check your inbox for an email to confirm it/)).toBeVisible();
  });

  await test.step("confirm with the link in the confirmation email", async () => {
    const mail = await waitForMail(subscriber, "Please confirm your subscription");
    const link = linkIn(mail, "/confirm/");
    expect(link, "a confirm link in the email").toBeTruthy();
    // Opening the link changes nothing; its page's button confirms.
    await page.goto(link!);
    await page.getByRole("button", { name: "Confirm my subscription", exact: true }).click();
    await expect(page.getByRole("heading", { name: "You're subscribed", exact: true })).toBeVisible();
  });

  await test.step("the contact has the dropdown's value and the ticked tag", async () => {
    const res = await page.request.get(`/v1/contacts?email=${encodeURIComponent(subscriber)}`);
    expect(res.ok(), await res.text()).toBe(true);
    const contact = ((await res.json()) as { data: Contact[] }).data[0];
    expect(contact, "the contact who signed up").toBeTruthy();
    expect(contact.status).toBe("subscribed");
    expect(contact.fields).toEqual({ team_size: "Medium" });
    expect(contact.tags.map((tag) => tag.name)).toEqual([tagName]);

    // And the contact's page in the app shows both.
    await page.goto(`/contacts/${contact.id}`);
    const fields = page.getByRole("group", { name: "Fields", exact: true });
    await expect(fields.getByRole("textbox", { name: "Team size", exact: true })).toHaveValue("Medium");
    await expect(page.getByRole("button", { name: `Remove tag ${tagName}`, exact: true })).toBeVisible();

    const form = await page.request.get(`/v1/forms/${formId}`);
    expect(await form.json()).toMatchObject({ signups: 1, confirmations: 1 });
  });
});
