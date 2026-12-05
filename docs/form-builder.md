# Form builder

Gremlin Technologies, Dec 4, 2026. Status: **built** (MG-149 to MG-155,
Dec 5, 2026), the hosted page included.
The owner asked for the signup form editor to reuse the drag-and-drop email
builder, with field types dragged onto the form instead of the switches the
form page had (Dec 4), and then for a hosted page for each form (Dec 4).
This page was the spec the MG-149 to MG-155 tickets are built from; the
**As built** notes in each section say where the build settled a choice or
differs from the first draft, and `docs/decisions.md` (Dec 5) has every such
choice in full: "Form layouts as blocks, as built" (MG-149), "Embed code and
signups for form blocks, as built" (MG-150), "The email designer's
drag-and-drop parts, shared" (MG-151), "The form builder, as built"
(MG-152), "Form block properties and form settings, as built" (MG-153) and
"Signup forms in the agent guide, and an end-to-end check, as built"
(MG-154) and "A hosted page for each signup form, as built" (MG-155).

**Where it lives:** the layout, its checks and the embed code in
`internal/forms` (`blocks.go`, `embed_blocks.go`); signups in
`internal/signups`; the endpoints in `internal/api` (spec in
`api/openapi.yaml`); `mailgoose form` in `internal/cli/forms.go`; the
builder in `web/src/forms/` on the shared parts in `web/src/builder/`. The
agent guide's worked example (below, "API and CLI") is checked in Go
(`internal/forms/guide_test.go`) and against the local stack
(`scripts/e2e-cli.sh`); the builder, from a new form to a confirmed signup
through its embed code, in `web/e2e/form-blocks.spec.ts`. The hosted page
is `internal/api/hosted.go` (on the public pages' template in
`unsubscribe.go`), `internal/signups/hosted.go` and the "Share a link"
panel in `web/src/forms/FormPage.tsx`; its golden page,
`internal/api/testdata/hosted`, is checked with axe in
`web/src/forms/hosted.test.ts`.

Lines marked **Default** are product choices made so the tickets can be built;
each is reversible and listed again at the end for the owner to confirm or
change. Everything else follows from rules the app already has.

## What changes, and what doesn't

Today a form asks for email, and optionally first and last name, each with a
label and a required switch, then a button (MG-35, MG-49). Its options are
switches on one page, beside a preview of the saved embed code.

After this work a form is a short list of **blocks**, edited the way an email
is: drag a field or a content block from a palette onto the form, click it to
edit it, type its label where it sits. The form keeps everything else it has
now: its tags for everyone, the message or redirect after signing up, double
opt-in and the confirmation email, bot protection, counts and the daily
signup cap. The embed code still works without JavaScript and still takes the
site's fonts. Each form also gets a **hosted page**, a link that can be
shared where there's no site to embed the form in (MG-155).

It stays small on purpose (the PRD's "non-platform" bar). Out of scope:
multi-step forms, conditional fields, popups and slide-ins, file uploads, date and number fields, field validation rules beyond
required and one-of-a-list, styling beyond width and button colors, columns,
and A/B tests. Each can be a later ticket if customers ask.

## Reuse plan

The email designer's interaction parts move out of `web/src/designer/` into
`web/src/builder/`, generic over a flat or nested block list, and both
editors use them (MG-151, no change to how the email designer behaves):

| Shared part | From | What it does |
| --- | --- | --- |
| `Palette` | `Designer.tsx` | Sections of draggable items with icons; click adds at the end. |
| `DropZone`, `nearestZone`, `startDrag`, `Drag`/`Zone` types | `Designer.tsx`, `blocks.ts` | Drops snap to the nearest gap and draw one "Drop here" line. |
| `BlockFrame` | `Designer.tsx` | Selection outline, the tab that names the block and drags it, Move up / Move down / Duplicate / Delete. |
| `InlineText`, `RichText` | `inline.tsx` | Typing labels, headings and text on the canvas; the floating toolbar. |
| `ColorField`, `AlignField`, `NumberField`, `ImagePicker` | `fields.tsx`, `properties.tsx` | Properties panel inputs. |
| Editor shell | `Designer.tsx` | Full-window layout: top bar, palette left, canvas middle, properties right, Escape deselects. |

Merge-tag insertion and the columns section stay email-only.

On the server, form content blocks reuse the email block types' structs and
checks from `internal/emails` (heading, text, image, divider, spacer) and the
Markdown subset renderer in `internal/render`, so a text block means the
same thing in an email and on a form. The form renderer itself is new: forms
are `<div>`s and inputs, not email tables.

## Blocks

A form is an ordered list of blocks, one column. Each block has a server-made
`id`, short and stable, as email blocks do.

### Field blocks

| Block | Posts as | Options |
| --- | --- | --- |
| **Email** (`email`) | `email` | Label, placeholder. Always one; always required; can be moved but not removed. |
| **First name** (`first_name`), **Last name** (`last_name`) | `first_name`, `last_name` | Label, placeholder, required. At most one each. |
| **Contact field** (`field`) | `field_<key>` | One of the account's contact fields (MG-130), by key. Input: **text** or **dropdown** (1 to 50 options, each up to 100 characters). Label (defaults to the field's name), placeholder (text only), required. Each field at most once. |
| **Tag choices** (`tag_choices`) | `tags` (repeated, tag ids) | A question ("I'm interested in…") and 1 to 20 of the account's tags shown as tick boxes, each with its own label (defaults to the tag's name). Required means at least one ticked. |
| **Consent** (`consent`) | `consent=yes` | A tick box with its text (the Markdown subset, so it can link to a privacy policy, up to 500 characters). Always required when present. At most one. |
| **Hidden value** (`hidden`) | nothing | Sets one contact field to a fixed value (up to 500 characters) on every signup, such as `source` = `footer`. Not shown on the form. |

**Default: dropdowns store the picked option's text** in the contact field,
since contact fields are text. Renaming an option later doesn't change
values already stored.

**Default: tag choices add tags, they never remove them.** A ticked choice
adds its tag along with the form's own tags; an unticked one does nothing,
so a subscriber signing up again can't lose a tag by unticking.

**Default: hidden values are applied by the server, not posted.** The embed
code carries no hidden input, so nobody can change the value by editing the
page.

**As built (MG-149):** `source` is reserved as a contact field key (it's a
contact's own column), so the examples use `origin` = `footer` for a hidden
value. Labels left empty are filled in when saved (the field's or tag's
name; "I'm interested in" for a question). A form may have several tag
choices blocks, each tag offered once. A key or tag that isn't the
account's is 422 `unknown_field` or `unknown_tag`.

### Content blocks

**Heading**, **Text**, **Image**, **Divider** and **Spacer**, with the same
options as in an email (an image's link is left out: a click on a form image
shouldn't leave the page). A text block uses the same Markdown subset.

**Default: no columns, social links or extra buttons on forms.** Forms are
narrow, and one column reads well on phones.

### The button

Exactly one **Button** block, always last: its words (up to 50 characters,
typed on the canvas), alignment, background and text colors. It can't be
moved, duplicated or removed. **Default: always last**, so every form ends in
its submit button and the order can't confuse anyone.

**As built (MG-149):** the button's alignment also takes `full`, the form's
whole width, which is how every form's button looked before blocks; it's
the default (in `#5562A3` with white text).

### Limits

At most 30 blocks a form (hidden values count). Labels are one line of up to
100 characters, as now.

## Form settings

What isn't a block stays a setting, shown in the properties panel when no
block is selected (as the email designer shows email settings): name, the
form's tags, the message or redirect after signing up, double opt-in and the
confirmation email's subject and text, and **width**.

**Default: width is the only layout setting**, the form's maximum width,
280 to 720 pixels, 420 by default (today's width).

## Saving

**Default: the builder saves with a button, not as you go,** keeping the
MG-49 rule: a saved form is live at once, its tags, messages and checks
included. The top bar shows "Unsaved changes" and **Save** (**Save and take
signups** on a draft). Leaving with unsaved changes asks first.

The whole layout is saved in one call with the form's `version`; if the form
changed elsewhere (another tab, the CLI, an agent) the save answers 409
`form_changed` and the builder says so and offers to reload, as the email
designer does.

**Default: adding a required field or a consent block warns before saving**:
"Code already on your site doesn't have this field, so it will stop taking
signups until you replace it." The server enforces what the saved form
says; it can't know which version a site has. The save still goes ahead on
the second press.

**As built (MG-152):** the builder is its own page, `/forms/{id}/edit`; the
form's page (`/forms/{id}`) keeps the counts, problems, preview, embed code
and delete, with "Edit form". The warning also comes when a saved field is
made required, the button then reads "Save anyway", and a draft isn't
warned about. The browser's own Back button isn't asked about (the router
has no blocker); the builder's back arrow and links out are. **As built
(MG-154):** the agent guide gives agents the same rule in words: before
saving a change that makes old code fail (a new required field, consent or
required tag choices, a dropdown option or tag choice taken away, a field
made required), tell the person, and give them the new code after any
change.

## Embed code

The embed code is made from the saved blocks, in order:

- Each field is a `<label>` with its visible text around its input, or a
  `<fieldset>` with a `<legend>` for tag choices. Inputs get `required` and
  `autocomplete` where it applies (`email`, `given-name`, `family-name`).
- A dropdown is a `<select>` with a first, empty "Choose…" option, so
  nothing is picked by default.
- The consent tick box is a `<label>` holding the box and its text.
- Content blocks render as plain HTML (`<h2>`/`<h3>`, `<p>`, `<img>` with
  its alt text and width, `<hr>`, an empty `<div>` with a height).
- The honeypot, stamp, button and status note stay as now; the style block
  grows only rules for the new elements and takes the button's colors and the
  form's width.

**Default: a form that has only email, first and last name and a button (every
form today) renders exactly as it does now**, checked by a golden test, so
code already on sites keeps working and looks the same.

**As built (MG-150):** headings of levels 1, 2 and 3 are `<h2>`, `<h3>` and
`<h4>`, since the site's page has its own `<h1>`. "(required)" is never
added to a plain form, even one that mixes required and optional names
(default 9 wins over default 14 there). A form's own width and button look
are rules scoped to it, so two forms on one page keep their own. Merge tags
in a form's text show their fallback.

The preview beside the builder stays the saved form's own embed code in a
sandboxed frame. **Default: Desktop and Mobile switches** on the preview, as
the email designer has, at 600 and 360 pixels wide.

## Hosted page

The owner asked for it (Dec 4): every form can also be opened as its own
page, a link to put in a social bio, a QR code or an email, for people who
have no site or don't want to paste code.

- **Address:** `GET /f/{form_id}` on the app's public URL, the same path the
  form already posts to. **Default: the form's id is the address**, so
  there's nothing new to choose or keep unique; a custom slug or domain can
  come later.
- **What it shows:** the saved form, drawn by the same renderer as the
  embed code, centred on a plain light page (the public pages' layout, as
  the confirm and unsubscribe pages use), with the page title as its
  `<title>`. The stamp is made when the page loads, not when code was
  copied. It works without JavaScript: a post that doesn't ask for JSON shows
  the success message on the same page (with a link back to the form) or
  follows the redirect, as now; with the embed script it shows the message
  in place.
- **Default: on for every form**, with a switch to turn it off; a form with
  it off answers 404 there. A draft form's page says it isn't taking
  signups yet, and a form whose account can't take signups says so, as the
  post does now (`form_draft`, `form_closed`).
- **Default: the page title is the account's name**, editable per form
  (`page_title`, up to 100 characters). The form's own name stays private,
  as now.
- **Default: the account's name is always shown under the form** ("Signing
  up for emails from {account}"), and free accounts' pages also show a small
  "Made with mailgoose" link to the site, like the free footer on emails.
- **Default: not indexed by search engines** (`noindex` meta and
  `X-Robots-Tag`), as the confirm and unsubscribe pages aren't. A switch to
  allow indexing can come later.
- **Abuse:** a page on our domain is easier to misuse than code on someone
  else's site, so it gets the public pages' strict security headers (no
  scripts but the form's own, no frames), a "Report this page" link to the
  abuse address (MG-65), the account-name rules (MG-98), and the same link
  checks as emails on text and consent links (and Web Risk, MG-64, when it's
  in). The block types can't ask for passwords, card numbers or files, so a
  page can't be built to collect them.
- **Counts:** hosted signups count as the form's signups, with the consent
  record noting `source: hosted`. The form page shows how many came from the
  hosted page.
- **Where it's offered:** a "Share a link" panel beside "Put it on your
  site" on the form page, with the link, a copy button, an Open button and
  the on/off switch; the page title is in Form settings. The API's `Form`
  gains `hosted`, `hosted_url` and `page_title`; the CLI gets
  `form update --hosted on|off --page-title`, and `form get` and `form embed`
  print the link.

**As built (MG-155):** as above, with these choices (all in
`docs/decisions.md`, Dec 5). A post from the page is told apart by its
stamp, which also signs a hosted mark; it counts in the form's signups and
in `hosted_signups`. A page that was open when the page was switched off
still posts. A draft's or a closed account's page is a 403 page that names
no account. The page is light only, its title also its heading, and its
box sized to the form's width. "Made with mailgoose" shows for free and
tester accounts (the emails' footer rule); "Report this page" is a
`mailto:` to the abuse address with the page's address in it, left out
where none is set. The CSP runs only the embed script, by its hash, and
lets the form post only to the app (and go on to the form's redirect);
`Referrer-Policy: same-origin` lets a plain post's answer link "Back to the
form". The link checks run on every form's save: the email check's address
and merge-tag rules (`invalid_form`) and Web Risk (`unsafe_link`), with
nothing fetched. `hosted_url` is null while the page is off. In the web
app the switch saves at once; the CLI prints the link in `form get` and in
an HTML comment after `form embed`'s code.

## Submissions

`internal/signups` checks a post against the saved blocks:

- Required fields, the consent box and required tag choices must be filled
  in; the error names the field by its label, as now.
- A dropdown's value must be one of its options; a tag id must be one of the
  block's choices; a text value is one line of up to 500 characters (the
  contact field limit). Anything else is refused with the field's label, and
  posted names the form doesn't have are ignored.
- **New contact:** its fields get the posted values and the hidden values;
  it gets the form's tags and the ticked choices.
- **Default: an existing contact keeps the values it has,** as it keeps its
  names today (FRM-5). Posted and hidden values fill only fields that are
  blank, so someone who knows a subscriber's address can't overwrite their
  data. Tags and ticked choices are added as now.
- The consent record's `wording` adds what the form showed: each field's
  label, the tag choices, and the consent text, so the record says what the
  person agreed to.
- Automations (MG-137) see ticked tag choices as `tag_added` with source
  `form`, like the form's own tags.

## Fields that forms use

**Default: a contact field a form uses can't be deleted** (`field_in_use`,
naming the form), as for a field a draft email uses (MG-133). Renaming a
field keeps its key, so forms keep working. A tag a form offers can be
deleted; it drops off the form's choices, and a tag choices block left with
none is a form problem (`tag_choices_empty`) until it's fixed, and isn't
drawn.

## Existing forms

A migration turns every form's `fields` into field blocks in their order,
then a button block with its `button_text` and today's button color
(`#5562A3` on white). Mailchimp import drafts (MG-76) are made as blocks
from then on.

## API and CLI

- `Form` gains `blocks` (the layout), `width` and `version`. `PATCH
  /v1/forms/{id}` and `POST /v1/forms` take `blocks` as the whole layout,
  checked as one (422 `invalid_form` with the path, such as
  `blocks[3].options`), and an optional `version` (409 `form_changed` when it
  doesn't match). Block ids sent back are kept; new blocks get new ids.
- **Default: no per-block endpoints for forms.** Forms are small, so the
  whole layout is one document: get it, change it, send it back. Fewer
  endpoints for agents to learn than the email block operations.
- `fields` and `button_text` stay on reads and writes for code that uses
  them: writing `fields` adds, relabels or removes the email, first and last
  name blocks (new ones go before the button) and leaves the rest; writing
  `button_text` sets the button's words. So `--first-name` and `--button`
  keep working.
- The CLI: `mailgoose form create|update --file form.json` take the layout,
  `--width` sets the width, `form get` prints the layout as a numbered list
  ("3. Company (dropdown, required): Small, Medium, Large"), and `--json`
  gives it whole. The agent guide gets a worked example of a form with a
  dropdown, tag choices and consent.
- The web app never names CLI commands (MG-121).

**As built (MG-149):** `fields` and `button_text` are no longer stored;
they're worked out from the blocks when a form is read. With `blocks` in
the same request, a `fields` or `button_text` equal to what the form has
changes nothing, so a form as `GET` gives it can be sent back with only its
blocks changed. `version` is on `PATCH` only, and `form update --file`
sends the file's, so a file read before another save is refused.

**As built (MG-154):** the agent guide's "Contacts and signup forms" has "A
worked example: a signup form": the fields and tags it needs, a `form.json`
with a heading, email, first name, a required dropdown (`team_size`), tag
choices of two tags, consent with a privacy link, a hidden `origin` and the
button, made with `form create --file`, checked with `form get`, and its
embed code; then how to change a form already on a site. The JSON is read
from the guide's source by `internal/forms/guide_test.go` (layout checks
and embed code) and by `scripts/e2e-cli.sh` (made through the CLI, then a
signup through its embed code and the emailed confirm link, ending with
the contact's field values and tag).

## Accessibility

- Every field has a visible label; a placeholder never replaces one, and the
  label can't be emptied (it falls back to the default).
- Required fields carry `required`, and their label says "(required)" when
  the form also has optional fields. **Default: mark required, not optional.**
- Tag choices are a `fieldset` and `legend`; the status note is
  `role="status"`; images need alt text (an image with none is a warning on
  the form page, as in emails, and renders `alt=""`).
- In the builder: everything the mouse does has a keyboard way (the shared
  palette's click to add, Move up and Move down, Delete), Escape deselects,
  and axe passes with a block selected.

## Tickets

| Ticket | What | Build after |
| --- | --- | --- |
| MG-149 | Form layouts as blocks: model, migration, checks, API and CLI | MG-148 |
| MG-150 | Embed code and signups for the new blocks | MG-149 |
| MG-151 | Share the email designer's drag-and-drop parts (web, no behavior change) | MG-148 |
| MG-152 | Web: the form builder (palette, canvas, drag and drop, save) | MG-149, MG-151 |
| MG-153 | Web: form block properties and form settings | MG-150, MG-152 |
| MG-154 | Agent guide, docs and an end-to-end check | MG-153 |
| MG-155 | A hosted page for each form | MG-154 |

## Defaults to confirm

These are the spec's; the build's own reversible choices are in
`docs/decisions.md` (Dec 5, MG-149 to MG-155).

1. Dropdowns store the option's text.
2. Tag choices only add tags.
3. Hidden values are applied by the server.
4. No columns, social links or extra buttons on forms.
5. The button is always last.
6. Width is the only layout setting (280 to 720, default 420).
7. The builder saves with a button, not as you go.
8. Adding a required field or consent warns that code on sites must be replaced.
9. Today's forms render exactly as now.
10. Desktop and Mobile preview switches.
11. Existing contacts keep their values; signups fill only blanks.
12. A contact field a form uses can't be deleted.
13. No per-block endpoints for forms; the layout is saved whole.
14. Required fields are marked "(required)" when a form mixes both (as
    built, never on a plain form of email, names and a button: default 9 wins).
15. The hosted page's address is the form's id, at `/f/{form_id}`.
16. Every form has a hosted page, on unless switched off.
17. The page title is the account's name, editable per form.
18. The account's name shows under the form; free pages show "Made with mailgoose".
19. Hosted pages aren't indexed by search engines.

Open: whether forms should get columns (first and last name side by side);
the owner left it out for now (Dec 4). A custom slug or domain for hosted
pages.
