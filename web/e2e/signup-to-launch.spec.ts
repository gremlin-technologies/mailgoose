import AxeBuilder from "@axe-core/playwright";
import { expect, test } from "@playwright/test";

import { axeTags, names, signUp, waitForMail } from "./helpers";

// MG-58 and MG-59: a new customer signs up in the web app and launches a
// campaign, with nothing done outside the browser, in each browser the
// config names. The local stack's fake sender
// writes mail to MAIL_CAPTURE_DIR, where the test reads the sign-in code and
// checks the campaign went out. Contacts are on SES's mailbox simulator, so
// the run sends nothing to anyone.

test("sign up, set up, design, test and launch a campaign", async ({ page }, testInfo) => {
  const n = names(testInfo.project.name);
  const { run, owner, domain, contacts } = n;
  const started = Date.now();
  let emailPath = "";
  let campaignPath = "";
  let automationPath = "";
  await test.step("sign up with the emailed code", () => signUp(page, n));

  await test.step("add and verify a sending domain", async () => {
    await page.goto("/domains");
    await page.getByLabel("Add a domain", { exact: true }).fill(domain);
    await page.getByRole("button", { name: "Add domain" }).click();
    await expect(page.getByRole("heading", { name: domain, exact: true })).toBeVisible();
    // The local stack's fake SES verifies on the first check.
    await page.getByRole("button", { name: "Check DNS now" }).click();
    await expect(page.getByText(`You can send from any address at ${domain}`)).toBeVisible();
  });

  await test.step("set the From and the postal address", async () => {
    await page.goto("/settings");
    await page.getByLabel("Default From name").fill("E2E Web Bakery");
    await page.getByLabel("Default From address").fill(`news@${domain}`);
    await page.getByLabel("Postal address").fill("E2E Web Bakery\n12 Main St\nSpringfield, IL 62701");
    await page.getByRole("button", { name: "Save settings" }).click();
    await expect(page.getByText("Saved.")).toBeVisible();
  });

  await test.step("add contacts", async () => {
    await page.goto("/contacts");
    for (const email of contacts) {
      await page.getByRole("button", { name: "Add contact" }).click();
      const form = page.getByRole("form", { name: "Add a contact" });
      await form.getByLabel("Email", { exact: true }).fill(email);
      await form.getByLabel("First name", { exact: true }).fill("Sam");
      await form.getByLabel(/I have their permission/).check();
      await form.getByRole("button", { name: "Add contact" }).click();
      await expect(page.getByText(`Added ${email}.`)).toBeVisible();
    }
  });

  await test.step("design an email from blocks", async () => {
    await page.goto("/emails");
    await page.getByLabel("New email").fill(`Spring menu ${run}`);
    await page.getByRole("button", { name: "Create and design" }).click();
    await expect(page.getByRole("group", { name: "Footer block" })).toBeVisible();
    emailPath = new URL(page.url()).pathname;
    await page.getByRole("button", { name: "Add heading" }).click();
    await page.getByRole("button", { name: "Add text" }).click();
    await expect(page.getByRole("group", { name: "Text block" })).toBeVisible();
    await page.getByRole("button", { name: "Email settings" }).click();
    const settings = page.getByRole("form", { name: "Email settings" });
    await settings.getByLabel("Subject", { exact: true }).fill(`Spring is here ${run}`);
    // Save and exit saves the subject without waiting for autosave (MG-83);
    // the test send below needs it.
    await page.getByRole("button", { name: "Save and exit" }).click();
    await expect(page).toHaveURL(/\/emails$/);
    await expect(page.getByRole("link", { name: `Spring menu ${run}` })).toBeVisible();
  });

  await test.step("make a campaign and send a test", async () => {
    await page.goto("/campaigns/new");
    const form = page.getByRole("form", { name: "Campaign" });
    await form.getByLabel("Campaign name").fill(`Spring menu ${run}`);
    // The select's label reads "Email" plus its chosen option, and each
    // option reads "<name> (<subject>)".
    await form.getByLabel(/^Email/).selectOption({ label: `Spring menu ${run} (Spring is here ${run})` });
    await form.getByLabel("All subscribed contacts").check();
    await form.getByRole("button", { name: "Save draft" }).click();
    await expect(page.getByRole("button", { name: "Send test" })).toBeVisible();
    campaignPath = new URL(page.url()).pathname;
    await page.getByRole("button", { name: "Send test" }).click();
    await expect(page.getByText(`Sent to ${owner}`)).toBeVisible();
    await waitForMail(owner, `Spring is here ${run}`);
  });

  await test.step("launch from the summary", async () => {
    await page.getByRole("button", { name: "Review and launch" }).click();
    const summary = page.getByRole("region", { name: "Launch summary" });
    await summary.getByRole("button", { name: "Send to 2 contacts now" }).click();
    await expect(page.getByText("Launched. It's on its way to 2 contacts.")).toBeVisible();
    for (const email of contacts) await waitForMail(email, `Spring is here ${run}`);
  });

  console.log(`${testInfo.project.name}: signup to launched campaign in ${((Date.now() - started) / 1000).toFixed(1)}s`);

  await test.step("start an automation on a new tag (MG-144)", async () => {
    await page.goto("/automations");
    await page.getByRole("button", { name: "New automation" }).click();
    const dialog = page.getByRole("dialog", { name: "New automation" });
    await dialog.getByLabel("Name", { exact: true }).fill(`Welcome ${run}`);
    await dialog.getByLabel(/Tag is added/).check();
    await dialog.getByRole("combobox", { name: "Tag" }).selectOption({ label: "New tag…" });
    await dialog.getByLabel("New tag name", { exact: true }).fill(`vip-${run}`);
    await dialog.getByRole("button", { name: "Add tag" }).click();
    await expect(dialog.getByRole("combobox", { name: "Tag" }).locator("option:checked")).toHaveText(`vip-${run}`);
    await dialog.getByRole("button", { name: "Create automation" }).click();
    await expect(page.getByRole("heading", { level: 1, name: `Welcome ${run}` })).toBeVisible();
    await expect(page.getByRole("button", { name: `Trigger, When a contact gains the tag vip-${run}`, exact: true })).toBeVisible();
    automationPath = new URL(page.url()).pathname;
    await page.getByRole("main").getByRole("link", { name: "Automations" }).click();
    await expect(page.getByRole("link", { name: `Welcome ${run}` })).toBeVisible();
  });

  await test.step("build a welcome series with a branch in the builder (MG-146)", async () => {
    // Everything through the browser: a send, a wait, an if/else on whether
    // the email was opened, a wait on its Yes path and a second send on its No.
    await page.goto(automationPath);
    const chart = page.getByRole("region", { name: "Flowchart" });
    const settings = (title: string) => page.getByRole("region", { name: title, exact: true });
    const add = async (where: string, kind: string) => {
      await chart.getByRole("button", { name: where, exact: true }).click();
      await page.getByRole("menu", { name: "Add a step" }).getByRole("menuitem", { name: kind, exact: true }).click();
      await expect(settings(kind).getByRole("heading", { name: kind, exact: true })).toBeFocused();
    };
    const mail = `Spring menu ${run}`;
    const ifName = `Step 3, If opened ${mail}`;

    await add("Add a step after the trigger", "Send email");
    await settings("Send email").getByRole("combobox", { name: "Email", exact: true }).selectOption({ label: mail });
    await expect(chart.getByRole("button", { name: `Step 1, Send email ${mail}`, exact: true })).toBeVisible();
    await expect(settings("Send email").getByText(`Spring is here ${run}`, { exact: true })).toBeVisible();

    await add(`Add a step after Step 1, Send email ${mail}`, "Wait");
    await settings("Wait").getByLabel("Wait for", { exact: true }).fill("2");
    await expect(chart.getByRole("button", { name: "Step 2, Wait 2 days", exact: true })).toBeVisible();

    await add("Add a step after Step 2, Wait 2 days", "If/else");
    await settings("If/else").getByRole("combobox", { name: "Contacts go down the Yes path when they" }).selectOption({ label: "opened the email of" });
    await expect(chart.getByRole("button", { name: ifName, exact: true })).toBeVisible();

    await add(`Add the first step on the Yes path of ${ifName}`, "Wait");
    await expect(chart.getByRole("button", { name: "Yes path, step 1, Wait 1 day", exact: true })).toBeVisible();
    await add(`Add the first step on the No path of ${ifName}`, "Send email");
    await settings("Send email").getByRole("combobox", { name: "Email", exact: true }).selectOption({ label: mail });
    await expect(chart.getByRole("button", { name: `No path, step 1, Send email ${mail}`, exact: true })).toBeVisible();
    await expect(page.getByRole("button", { name: /things? to fix$/ })).toHaveCount(0);
    await page.keyboard.press("Escape");
    await expect(page.getByRole("region", { name: "Send email", exact: true })).toHaveCount(0);

    // What the API saved is what the chart shows.
    const automationId = automationPath.split("/").pop()!;
    const saved = await page.request.get(`/v1/automations/${automationId}`);
    expect(saved.ok()).toBe(true);
    const { draft, problems } = (await saved.json()) as { draft: { steps: unknown[] }; problems: unknown[] };
    const emails = await page.request.get("/v1/emails?limit=100");
    const email = ((await emails.json()) as { data: { id: string; name: string }[] }).data.find((e) => e.name === mail);
    expect(email, "the email designed above").toBeTruthy();
    const steps = draft.steps as { id: string }[];
    expect(problems).toEqual([]);
    expect(draft.steps).toEqual([
      { id: expect.any(String), type: "send_email", email_id: email!.id, tracking: true },
      { id: expect.any(String), type: "wait", amount: 2, unit: "days" },
      {
        id: expect.any(String),
        type: "branch",
        condition: { type: "opened", step_id: steps[0].id },
        yes: [{ id: expect.any(String), type: "wait", amount: 1, unit: "days" }],
        no: [{ id: expect.any(String), type: "send_email", email_id: email!.id, tracking: true }],
      },
    ]);
  });

  await test.step("turn it on, start it from Contacts, pause, resume, discard and publish (MG-147)", async () => {
    await page.goto(automationPath);
    const chart = page.getByRole("region", { name: "Flowchart" });
    const mail = `Spring menu ${run}`;
    const notice = (start: string) => page.getByRole("status").filter({ hasText: new RegExp(`^${start}`) });
    const actions = async (label: string) => {
      await page.getByRole("button", { name: "More actions", exact: true }).click();
      await page.getByRole("menu", { name: "Automation actions" }).getByRole("menuitem", { name: label, exact: true }).click();
    };
    await expect(chart.getByRole("button", { name: `Step 1, Send email ${mail}`, exact: true })).toBeVisible();

    // Turning on goes through a summary and a confirm, as a campaign launch does.
    await page.getByRole("button", { name: "Turn on", exact: true }).click();
    const on = page.getByRole("dialog", { name: `Turn on Welcome ${run}?`, exact: true });
    await expect(on.getByText("Starts when", { exact: true })).toBeVisible();
    // The summary lists each send step's email, and both send the same one.
    await expect(on.getByText(mail, { exact: true })).toHaveCount(2);
    await on.getByRole("button", { name: "Turn on", exact: true }).click();
    await expect(notice("Turned on.")).toBeVisible();
    await expect(page.getByText("Active", { exact: true })).toBeVisible();
    await expect(page.getByRole("button", { name: "Turn on", exact: true })).toHaveCount(0);

    // Tagging contacts names the automation the tag starts, before it's applied.
    await page.goto("/contacts");
    await page.getByRole("checkbox", { name: "Select every contact on this page", exact: true }).check();
    const bar = page.getByRole("region", { name: "Selected contacts" });
    await bar.getByRole("combobox", { name: "Tag", exact: true }).selectOption({ label: `vip-${run}` });
    await bar.getByRole("button", { name: "Add tag", exact: true }).click();
    const starts = page.getByRole("dialog", { name: `Add vip-${run} and start automations?`, exact: true });
    await expect(starts.getByRole("link", { name: `Welcome ${run}`, exact: true })).toBeVisible();
    // The bounce contact may have bounced from the campaign already.
    await expect(starts.getByRole("listitem")).toHaveText(new RegExp(`^Welcome ${run} for [12] contacts?$`));
    await starts.getByRole("button", { name: "Add tag and start", exact: true }).click();
    await expect(page.getByText(/^Tagged [12] contacts? vip-/)).toBeVisible();

    // The runner starts the runs within a few seconds; the Runs tab lists them.
    await page.goto(automationPath);
    await page.getByRole("link", { name: "Runs", exact: true }).click();
    await expect(async () => {
      await page.getByRole("button", { name: "Refresh", exact: true }).click();
      await expect(page.getByRole("link", { name: contacts[0], exact: true })).toBeVisible({ timeout: 1000 });
    }).toPass({ timeout: 30_000 });
    await page.getByRole("link", { name: "Flowchart", exact: true }).click();
    await expect(async () => {
      await page.getByRole("button", { name: "Count again", exact: true }).click();
      await expect(chart.getByRole("button", { name: new RegExp(`^Report for Step 1, Send email ${mail}: \\d+ sent`) })).toBeVisible({ timeout: 1000 });
    }).toPass({ timeout: 30_000 });

    // Pausing is at once; resuming with nothing changed needs no summary.
    await actions("Pause");
    await expect(notice("Paused.")).toBeVisible();
    await page.getByRole("button", { name: "Resume", exact: true }).click();
    await expect(notice("Resumed.")).toBeVisible();
    await expect(page.getByText("Active", { exact: true })).toBeVisible();

    // An edit is unpublished until it's published; discarding goes back to what's live.
    await chart.getByRole("button", { name: "Step 2, Wait 2 days", exact: true }).click();
    await page.getByRole("region", { name: "Wait", exact: true }).getByLabel("Wait for", { exact: true }).fill("3");
    await expect(chart.getByRole("button", { name: "Step 2, Wait 3 days", exact: true })).toBeVisible();
    await expect(page.getByText("Unpublished changes", { exact: true })).toBeVisible();
    await page.keyboard.press("Escape");
    await actions("Discard changes");
    const discard = page.getByRole("dialog", { name: "Discard the unpublished changes?", exact: true });
    await discard.getByRole("button", { name: "Discard changes", exact: true }).click();
    await expect(notice("Discarded.")).toBeVisible();
    await expect(chart.getByRole("button", { name: "Step 2, Wait 2 days", exact: true })).toBeVisible();
    await expect(page.getByText("Unpublished changes", { exact: true })).toHaveCount(0);

    // A change to the repeat setting, published from its summary.
    await actions("Settings");
    const settings = page.getByRole("dialog", { name: "Settings", exact: true });
    await settings.getByRole("checkbox", { name: "Contacts can go through this more than once", exact: true }).check();
    await settings.getByRole("button", { name: "Save", exact: true }).click();
    await expect(page.getByText("Unpublished changes", { exact: true })).toBeVisible();
    await page.getByRole("button", { name: "Publish changes", exact: true }).click();
    const publish = page.getByRole("dialog", { name: `Publish the changes to Welcome ${run}?`, exact: true });
    await expect(publish.getByText("In progress", { exact: true })).toBeVisible();
    await publish.getByRole("button", { name: "Publish changes", exact: true }).click();
    await expect(notice("Published.")).toBeVisible();
    await expect(page.getByText("Unpublished changes", { exact: true })).toHaveCount(0);
    await expect(page.getByRole("button", { name: "Publish changes", exact: true })).toHaveCount(0);

    // The email's page names the automation that sends it.
    await page.goto(emailPath);
    const used = page.getByRole("region", { name: "Where it's used" });
    await expect(used.getByRole("link", { name: `Welcome ${run}`, exact: true })).toBeVisible();
    await expect(used.getByRole("button", { name: "Delete email", exact: true })).toHaveCount(0);
  });

  await test.step("walk the automation's flowchart (MG-145)", async () => {
    await page.goto(automationPath);
    const chart = page.getByRole("region", { name: "Flowchart" });
    const trigger = chart.getByRole("button", { name: `Trigger, When a contact gains the tag vip-${run}`, exact: true });
    await expect(trigger).toBeVisible();
    await expect(chart.getByRole("group", { name: "Yes path" })).toBeVisible();
    await expect(chart.getByRole("group", { name: "No path" })).toBeVisible();
    await expect(chart.getByText("End", { exact: true })).toHaveCount(2);

    // The keyboard path through the branch.
    await trigger.focus();
    const path: [string, string][] = [
      ["ArrowDown", `Step 1, Send email Spring menu ${run}`],
      ["ArrowDown", "Step 2, Wait 2 days"],
      ["ArrowDown", `Step 3, If opened Spring menu ${run}`],
      ["ArrowDown", "Yes path, step 1, Wait 1 day"],
      ["ArrowRight", `No path, step 1, Send email Spring menu ${run}`],
      ["ArrowLeft", "Yes path, step 1, Wait 1 day"],
      ["ArrowUp", `Step 3, If opened Spring menu ${run}`],
    ];
    for (const [key, name] of path) {
      await page.keyboard.press(key);
      await expect(chart.getByRole("button", { name, exact: true })).toBeFocused();
    }
    await chart.getByRole("button", { name: "Step 2, Wait 2 days", exact: true }).click();
    await expect(chart.getByRole("button", { name: "Step 2, Wait 2 days", exact: true })).toHaveAttribute("aria-pressed", "true");

    if (testInfo.project.name !== "chromium") return;
    // Screenshots for the PR, at desktop and phone width, with axe on each.
    // They're saved under the test's output folder (web/test-results).
    for (const [label, size] of [
      ["desktop", { width: 1280, height: 900 }],
      ["phone", { width: 390, height: 844 }],
    ] as const) {
      await page.setViewportSize(size);
      await page.goto(automationPath);
      await expect(chart.getByRole("group", { name: "No path" })).toBeVisible();
      // With the if/else's settings open: a panel on the right, a bottom sheet on a phone.
      await chart.getByRole("button", { name: `Step 3, If opened Spring menu ${run}`, exact: true }).click();
      await expect(page.getByRole("region", { name: "If/else", exact: true })).toBeVisible();
      const result = await new AxeBuilder({ page }).withTags(axeTags).analyze();
      const found = result.violations.map((v) => `${label}: ${v.id} (${v.impact}) ${v.help}: ${v.nodes.map((node) => node.target.join(" ")).join(", ")}`);
      expect(found, "accessibility violations").toEqual([]);
      // The page never scrolls sideways; a wide chart scrolls inside its frame.
      const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
      expect(overflow, `no sideways page scroll (${label})`).toBeLessThanOrEqual(0);
      const path = testInfo.outputPath(`automation-flowchart-${label}.png`);
      await page.screenshot({ path, fullPage: true });
      await testInfo.attach(`automation flowchart (${label})`, { path, contentType: "image/png" });
    }
    await page.setViewportSize({ width: 1280, height: 720 });
  });

  // MG-59: axe on every main page, filled in by the flow above, in one
  // browser (the rules don't depend on the engine). Unlike the unit tests'
  // axe check, this one sees real layout, so it checks color contrast too.
  if (testInfo.project.name !== "chromium") return;
  await test.step("axe finds nothing on the main pages", async () => {
    // With motion reduced the dialog's fade (and every transition) is off,
    // so axe never measures contrast halfway through one.
    await page.emulateMedia({ reducedMotion: "reduce" });
    const signedIn = [
      "/",
      "/emails",
      emailPath,
      "/campaigns",
      campaignPath,
      `${campaignPath}/report`,
      "/campaigns/new",
      "/automations",
      // Active since MG-147's step, so with its counts, and its Runs tab.
      automationPath,
      `${automationPath}?tab=runs`,
      "/contacts",
      "/contacts/import",
      "/tags",
      "/forms",
      "/domains",
      "/api-keys",
      "/credits",
      "/settings",
    ];
    const signedOut = ["/sign-in", "/signup", "/terms", "/privacy", "/anti-spam", "/dpa"];
    const found: string[] = [];
    const check = async (path: string) => {
      await page.goto(path);
      await expect(page.getByRole("heading", { level: 1 }).first()).toBeVisible();
      const result = await new AxeBuilder({ page }).withTags(axeTags).exclude("iframe").analyze();
      for (const v of result.violations) {
        found.push(`${path}: ${v.id} (${v.impact}) ${v.help}: ${v.nodes.map((node) => node.target.join(" ")).join(", ")}`);
      }
    };
    for (const path of signedIn) await check(path);
    // The automation builder with a step's settings open (MG-146).
    await page.goto(automationPath);
    await page.getByRole("button", { name: `Step 1, Send email Spring menu ${run}`, exact: true }).click();
    await expect(page.getByRole("region", { name: "Send email", exact: true })).toBeVisible();
    const builder = await new AxeBuilder({ page }).withTags(axeTags).exclude("iframe").analyze();
    for (const v of builder.violations) {
      found.push(`${automationPath} (settings open): ${v.id} (${v.impact}) ${v.help}: ${v.nodes.map((node) => node.target.join(" ")).join(", ")}`);
    }
    // The active builder's actions menu, open (MG-147).
    await page.goto(automationPath);
    await page.getByRole("button", { name: "More actions", exact: true }).click();
    await expect(page.getByRole("menu", { name: "Automation actions" })).toBeVisible();
    const menu = await new AxeBuilder({ page }).withTags(axeTags).exclude("iframe").analyze();
    for (const v of menu.violations) {
      found.push(`${automationPath} (actions menu): ${v.id} (${v.impact}) ${v.help}: ${v.nodes.map((node) => node.target.join(" ")).join(", ")}`);
    }
    await page.keyboard.press("Escape");
    // The new automation dialog, open over its page.
    await page.goto("/automations");
    await page.getByRole("button", { name: "New automation" }).click();
    await expect(page.getByRole("dialog", { name: "New automation" })).toBeVisible();
    const dialog = await new AxeBuilder({ page }).withTags(axeTags).analyze();
    for (const v of dialog.violations) {
      found.push(`/automations (New automation): ${v.id} (${v.impact}) ${v.help}: ${v.nodes.map((node) => node.target.join(" ")).join(", ")}`);
    }
    await page.context().clearCookies();
    for (const path of signedOut) await check(path);
    expect(found, "accessibility violations").toEqual([]);
  });
});
