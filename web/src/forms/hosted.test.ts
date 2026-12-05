import { describe, expect, it } from "vitest";

import { expectAccessible } from "../test/axe";
// The Go golden of a form's hosted page (MG-155,
// internal/api/testdata/hosted): the every-block form on the public pages'
// layout, a free account's, with its report link.
import hosted from "../../../internal/api/testdata/hosted/every_block.html?raw";

/** Makes the document the hosted page, as a browser would show it (its script doesn't run). */
function openPage(html: string) {
  const doc = new DOMParser().parseFromString(html, "text/html");
  document.documentElement.lang = doc.documentElement.lang;
  document.head.innerHTML = doc.head.innerHTML;
  document.body.innerHTML = doc.body.innerHTML;
}

describe("a form's hosted page", () => {
  it("passes axe, and is a page of its own: title, heading, noindex, form and footer", async () => {
    openPage(hosted);
    expect(document.title).toBe("Pat's Bakery");
    expect(document.documentElement.lang).toBe("en");
    expect(document.querySelector('meta[name="robots"]')?.getAttribute("content")).toBe("noindex");
    expect(document.querySelector("main h1")?.textContent).toBe("Pat's Bakery");
    const form = document.querySelector("main form.mg-form");
    expect(form).not.toBeNull();
    expect(form!.querySelector('input[name="_mg_ts"]')).not.toBeNull();
    expect(document.querySelector("main")?.textContent).toContain("Signing up for emails from Pat's Bakery");
    const links = [...document.querySelectorAll("footer a")].map((a) => a.textContent);
    expect(links).toEqual(["Made with mailgoose", "Report this page"]);
    expect(document.querySelectorAll("script")).toHaveLength(1);
    await expectAccessible(document.documentElement);
  });
});
