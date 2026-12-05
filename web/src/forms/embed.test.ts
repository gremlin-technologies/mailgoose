import { describe, expect, it } from "vitest";

import { expectAccessible } from "../test/axe";
// The Go renderer's golden files (internal/forms/testdata/embed): a form
// with every block type (MG-150), and a form as every form was before
// blocks.
import everyBlock from "../../../internal/forms/testdata/embed/every_block.html?raw";
import plain from "../../../internal/forms/testdata/embed/plain_all_names.html?raw";

/** Puts a form's embed code (without its optional script) in a site's page. */
function placeOnPage(golden: string) {
  const html = golden.split("<!-- script -->")[0];
  document.documentElement.lang = "en";
  document.title = "A customer's site";
  document.body.innerHTML = `<main><h1>Our newsletter</h1>${html}</main>`;
}

describe("a signup form's embed code in a page", () => {
  it("passes axe with every block type", async () => {
    placeOnPage(everyBlock);
    const form = document.querySelector("form.mg-form");
    expect(form).not.toBeNull();
    // Each block drew what it should, and a hidden value drew nothing.
    expect(form!.querySelector('select[name="field_size"]')).not.toBeNull();
    expect(form!.querySelectorAll('fieldset input[type="checkbox"][name="tags"]')).toHaveLength(2);
    expect(form!.querySelector('input[name="consent"][required]')).not.toBeNull();
    expect(form!.querySelector('[name="field_origin"], [value="footer"]')).toBeNull();
    await expectAccessible(document.body);
  });

  it("passes axe as forms were before blocks", async () => {
    placeOnPage(plain);
    await expectAccessible(document.body);
  });
});
