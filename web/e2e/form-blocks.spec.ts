import AxeBuilder from "@axe-core/playwright";
import { expect, test } from "@playwright/test";

import { axeTags, names, signUp } from "./helpers";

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
