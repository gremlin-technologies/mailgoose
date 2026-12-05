# Decisions log

Newest first. Each entry says who decided and whether it's confirmed. Anything
marked **recommended** is a proposal the owner hasn't confirmed yet; treat it as
the default until the owner does, but don't build anything hard to undo on it.

## 2026-12-05: Faster `internal/api` tests (MG-156, part 2)

`internal/api`'s tests took 1032 seconds (17m48s with the build) under
`go test -race -count=1 -timeout 40m -json ./internal/api` on a 4-CPU
machine against a local Postgres 16; they now take 198 seconds (3m21s),
an 81% cut, with the same 1,750 tests passing and none skipped. Before,
`TestContract` was 868 of the 1032 seconds: 1,190 cases run one after
another, each about 0.75 seconds, almost all of it migrating a fresh
schema (67 migrations) and dropping it. Changes, in test code only:

- **One migrated template database, copied per test.** `dbtest.New` now
  runs the migrations once into `mailgoose_template_<hash of the
  migrations>` and gives each test its own database copied from it
  (`CREATE DATABASE … TEMPLATE`), dropped when the test ends. Test
  processes share the template; an advisory lock lets one build it while
  the rest wait, a half-built one is rebuilt, and a changed migration gets
  a new template. A role that can't create databases gets the old fresh
  schema instead. Tests' commits use `synchronous_commit = off` (the
  database is thrown away, nothing a test reads changes). A copy and drop
  costs about 0.1 seconds against 0.8 for a migrated schema. Old templates
  stay on a local Postgres until dropped by hand (about 10 MB each).
- **Contract cases run in parallel.** Each operation and each of its
  cases calls `t.Parallel()`; every case already makes its own server,
  database and account, and keeps its state in maps keyed by its
  `*testing.T`. The check that every documented status has a passing case
  moved to the operation's `t.Cleanup`, which runs after its cases. CI's
  `-parallel` (the CPU count) bounds how many run at once.
- **The spec is parsed once.** `loadContract` builds the validator once
  per process (`sync.OnceValue`) for `TestContract` and
  `TestContractValidatorCatchesMismatch`, which spent 11.7 seconds
  building its own; spec problems still fail each test that loads it.

After: `TestContract` 141 seconds of wall time (cases 0.48 seconds each,
four at once), the other 174 tests 56 seconds in all; none over 2.2
seconds (`TestImportTakesLargeFiles`). The whole repository's
`go test -race -count=1 -timeout 40m ./...` took 4m56s locally.

Rules for tests from now on:

- **A contract case calls nothing that changes package state** another
  case could read (package variables, semaphores such as
  `mailchimpReceiving`): cases run at once. A test that has to change
  package state stays a top-level test without `t.Parallel()`, as
  `TestMailchimpUploadsOneAtATime` does; top-level tests that aren't
  parallel never overlap the contract cases.
- **Each case makes its own server, database and account** (`authServer`
  and the helpers on it) and keeps per-test state keyed by its
  `*testing.T`.

Not done, as proposals: the other 174 top-level tests still run one at a
time (56 seconds); making them parallel needs each checked for package
state and timing (`TestClickLatency` measures latency). CI's `-timeout
40m` could come down once hosted runs show the new times; that's an
owner-merge change to `.github/workflows/ci.yml`.

## 2026-12-05: A hosted page for each signup form, as built (MG-155; reversible defaults)

MG-155 finishes the form builder tickets: every form has its own page at
`GET /f/{form_id}`, on by default, as `docs/form-builder.md` ("Hosted
page") proposed. `Form` gains `hosted`, `page_title`, `hosted_url` and
`hosted_signups`; `FormEmbed` gains `hosted_url`; a consent's `source` can
be `hosted`; `form update` takes `--hosted on|off` and `--page-title`.
Migration 00067 adds the columns (`hosted` true on every existing form).
Where the ticket left a choice:

- **The page is at the address the form posts to.** A `GET` draws the
  page, a `POST` is a signup as before; other methods answer 405 with
  `Allow: GET, HEAD, POST, OPTIONS`, and an unknown or switched-off form's
  page is a 404 page that doesn't say which.
- **A hosted signup is told apart by its stamp.** The page's stamp, made
  as it loads, also signs a hosted mark, so embed code can't pass its
  posts off as the page's. Those signups count in `signup_count` as well
  as `hosted_signups`, and their consent records say `source: hosted`
  (the contacts export reads both sources as signups). Other option: a
  hidden field, which anyone could copy.
- **Switching the page off doesn't stop a page that's already open:** its
  post is a signup like any other, since the form still takes signups.
- **A draft's page and a closed account's page are 403 pages** ("This form
  isn't taking signups yet" / "right now") that name no account, so a
  suspended account's name isn't shown on our domain.
- **The page:** light only (the form's own colors were made for a light
  page), the page title as its `<title>` and heading, the box sized to the
  form's width plus its padding (at least the public pages' 440 pixels),
  "Signing up for emails from {account}" under the form. A plain post from
  the page shows the success or error page with "Back to the form" linking
  to it; the page sends `Referrer-Policy: same-origin` so its posts carry
  their address.
- **"Made with mailgoose"** shows on free and tester accounts' pages (the
  same rule as the emails' footer) and links to
  `https://mailgoose.app/?ref=hosted-form`.
- **"Report this page" is a `mailto:` to `ABUSE_EMAIL`** with a subject
  and the page's address in the body; it's left out where no abuse address
  is set. Other option: a report form of our own.
- **Security headers:** `noindex` meta and `X-Robots-Tag: noindex`, and a
  CSP of `default-src 'none'`, inline styles, images from `https:` and the
  app, the embed script alone by its hash, `connect-src` and `form-action`
  only to the app (plus the form's redirect's origin, which browsers check
  on a plain post's redirect), `frame-ancestors 'none'` and
  `base-uri 'none'`.
- **Link checks on save, for every form:** text and consent links must be
  web or `mailto:` addresses, not relative, not `javascript:` and not made
  from a merge tag (the email check's rules and words, 422
  `invalid_form`), and with Web Risk on, a listed link is 422
  `unsafe_link` naming the field and link. Nothing is fetched on save.
  Forms already saved aren't checked again until they're changed.
- **`hosted_url` is null when the page is off**, on `Form` and on
  `FormEmbed`; `page_title` is one line of up to 100 characters, trimmed,
  and empty means the account's name.
- **The CLI** prints the link in `form get` (with the page title, or how
  to switch the page on) and as an HTML comment after `form embed`'s code,
  so the printed code still pastes as is.
- **The web app's switch saves at once** in the "Share a link" panel on
  the form page (link, Copy, Open), outside the builder's Save; the page
  title is in Form settings, and the form page shows a "Through its page"
  count.

## 2026-12-05: Signup forms in the agent guide, and an end-to-end check, as built (MG-154; reversible defaults)

MG-154 finishes the form builder tickets MG-149 to MG-154:
`docs/form-builder.md` is now marked built for them, with as-built notes;
the hosted page (MG-155) is still to build. No endpoint or command is new
or changed. Where the ticket left a choice:

- **The worked example is a footer form** in the guide's "Contacts and
  signup forms" section: a heading, email, first name, a required dropdown
  (`team_size`: "Just me", "2 to 10", "11 or more"), tag choices of two
  tags with their own labels, consent with a privacy link, a hidden
  `origin` = `footer` (MG-149's note: `source` is reserved) and the button,
  in a `form.json` made with `form create --file`. The tags are made first
  and their ids put in the file, since tag choices take ids. Other option:
  build the form with flags and `form update --file` from `form get`.
- **The guide's rule for forms already on sites:** before saving a change
  that makes old code fail (a new required field, consent or required tag
  choices, a dropdown option or tag choice taken away, a field made
  required), tell the person; after any change, give them the new embed
  code. It's guidance, as the builder's warning is; nothing refuses the
  save.
- **"Runs as written" is checked from the guide's own text:** the JSON
  block after "A worked example: a signup form" is read from
  `internal/cli/agentguide.md` by `TestAgentGuideFormExample`
  (`internal/forms`: the layout passes the API's checks and its embed code
  has the dropdown, the tag choices and the consent box, but no hidden
  input) and by `scripts/e2e-cli.sh` (made with the CLI against the local
  stack, a signup posted as the embed code posts it, confirmed from the
  emailed link, and the contact checked for `team_size`, `origin` and its
  tag). There's no `internal/api` Go test for it: the CLI run covers the
  API, signups and the confirmation end to end, and `TestGuideFlagsExist`
  covers the guide's flags as before.
- **The browser check extends MG-152's builder test** in
  `web/e2e/form-blocks.spec.ts` rather than adding a spec: after the form
  is built and saved, the embed code is copied from the form's page ("Form
  HTML"), served in a site's page by the test (`http://site.example/`,
  through Playwright's routing), signed up through with a dropdown value
  and a ticked tag, confirmed with the link from the captured confirmation
  email (`linkIn` in `web/e2e/helpers.ts`), and the contact is checked
  through the API and on its page in the app (field value and tag). It
  runs in all four browsers, as that test does.
- **Alpha guide notes are kept in `docs/public-site.md`** ("Alpha guide
  notes to publish"), since the guide lives in mailgoose-public; this
  ticket adds the one for drag-and-drop forms.

## 2026-12-05: Form block properties and form settings, as built (MG-153; reversible defaults)

MG-153 gives each form block its properties in the builder's panel
(`web/src/forms/properties.tsx`) and adds the width to Form settings
(`settings.tsx`), shown when nothing is selected. No endpoint or command is
new or changed: everything is saved with the layout by Save, as before. The
old options page's `Options` form had already gone in MG-152; every setting
it sent (name, tags, the message or page after signing up, double opt-in
and the confirmation email) is in Form settings and goes in the same body,
its fields and button text now being blocks; a test checks the body's keys.
Where the ticket and `docs/form-builder.md` left a choice:

- **The panel names the block and holds its properties**: label,
  placeholder and Required for the email and names (the email has no
  Required: it always is); for a contact field its label, "A text box" or
  "A dropdown list" and Required; the heading's words, size and alignment;
  the image's picture, address, alt text, width and alignment (no link);
  the divider's color and thickness; the spacer's height; the button's
  words, alignment and colors. Words typed on the canvas (labels, headings,
  the button) can be typed in the panel too, and both show the same value.
  A text block's and consent's words stay on the canvas only, with the
  toolbar. Other option: the panel only for what the canvas can't do.
- **Consent's toolbar has bold, italic and link, no lists**: the embed code
  draws consent inline beside its box (MG-150), so a list would be
  flattened. `RichText` gained an optional `lists` prop (on by default, so
  the email designer is unchanged).
- **A dropdown's options are a list of boxes**, each with Move up, Move
  down and Remove (the last one can't be removed), and "Add an option" up
  to 50, whose new box takes the focus. Switching to a text box drops the
  options from the block (the API refuses options on a text box) but the
  panel keeps them while the block stays selected, so switching back finds
  them; switching to a dropdown drops the placeholder (it has none) and
  starts with one empty option. The new-block panel from MG-152 (options
  one a line) stays as it is.
- **Tag choices add tags one at a time** with the shared tag picker (the
  automation builder's, MG-144): it lists the tags no tag choices block on
  the form offers yet, and "New tag…" makes a tag and adds it at once. Each
  choice has its label box ("Label for news", empty takes the tag's name),
  Move up, Move down and Remove, up to 20.
- **A hidden value's field** is picked from the fields the form doesn't
  show or set yet, plus its own; a link makes a new field on the Fields
  page (asking first when there are unsaved changes).
- **What the server would refuse is said first**: an empty or repeated
  dropdown option, a dropdown with no options, tag choices with no tags
  (also a form whose offered tags were all deleted), and empty consent
  words, hidden value, button words or image address. The block's panel
  says so at its top, and Save stops with "<block>: <what's wrong>",
  selecting that block, and sends nothing.
- **An image without alt text is warned about twice, in the email check's
  words**: in its panel ("The image has no alt text, so people who don't
  load images, or use a screen reader, get nothing.", the block wording)
  and on the form's page ("An image has no alt text, …", with "Press Edit
  form, select the image and give it alt text."). It's worked out in the
  page from the saved blocks, not a new API problem code. Other option: a
  `missing_alt` form problem from the API.
- **Width** is "Form width (pixels)", 280 to 720, last in Form settings;
  the canvas follows it before it's saved. An image's width is 1 to 800,
  the email's limit the server checks, empty for the form's full width.
- **The button's alignment** is Full width (the default), Left, Center or
  Right, in the form's own radio group, since the shared alignment field
  has three.
- **A heading's words are a plain box** in the panel, with no merge-tag
  picker: a form shows only a merge tag's fallback (MG-150).

## 2026-12-05: The form builder, as built (MG-152; reversible defaults)

MG-152 replaces the form page's switches with a full-window builder made
from the shared parts (`web/src/forms/Builder.tsx`, `blocks.ts`,
`canvas.tsx`, `details.tsx`, `settings.tsx`). No endpoint or command is
new or changed: the builder reads the form, its tags and the contact
fields, and saves with `PATCH /v1/forms/{id}` (the whole layout and
`version`). Block properties and the width are MG-153's. Where the ticket
and `docs/form-builder.md` left a choice:

- **Two pages.** `/forms/{id}` is the form's page (counts, what stops
  signups, the saved preview, the embed code, delete, and an "Edit form"
  button); `/forms/{id}/edit` is the builder, whose back arrow goes to the
  form's page. A new form opens in the builder; the list opens the form's
  page. Other option: the builder at `/forms/{id}` with the rest in a
  panel.
- **Form settings moved as they were.** The name, tags for everyone, what
  happens after signing up and the confirmation email are the properties
  panel when no block is selected, saved with the layout by Save, so
  nothing the old page edited is lost before MG-153. A selected block's
  panel names it and says how to change it until MG-153 gives it
  properties.
- **Blocks that need something ask first**, in a panel on top of the
  canvas, as the email designer does for an image: a contact field asks
  "A text box" or "A dropdown list" and, for a dropdown, its options one a
  line (trimmed, blank lines and repeats dropped, 1 to 50); tag choices
  ask the question ("I'm interested in") and which tags, leaving out those
  the form offers already; a hidden value asks which field (one the form
  doesn't show or set) and the value; an image asks for the picture (the
  shared `ImagePicker`) and its alt text. This is how a dropdown is made
  before MG-153's properties exist. Other option: add a text box at once
  and choose the input in the properties.
- **What new blocks start as:** a field's label is its name (the field's,
  for a contact field; a tag choice's is the tag's), optional; consent
  "Yes, send me emails. I can unsubscribe at any time."; the content
  blocks start as in the email designer ("A heading" at level 1, "Write
  something here.", a 1px `#e4e4e7` divider, a 24px spacer).
- **The palette greys what a form can have once:** the email always
  ("already on the form", in its name and tooltip), first and last name,
  consent and each contact field (shown or hidden) once used. Tag choices
  and hidden values stay on, and their panel says when nothing is left to
  offer, with a link to the Tags or Fields page. A link under the fields
  makes a new field on the Fields page.
- **Block buttons:** Duplicate only on content blocks; Delete on all but
  the email and the button (asked once, by the shared frame); the email
  can be moved; the button is locked last. A form holds 30 blocks; adding
  a 31st says so without asking the server.
- **New blocks have an id made in the page** (`new_…`), left out of the
  save so the server makes its own; a selected new block stays selected
  through the save by its place.
- **The warning** comes with the first press of Save when the layout adds
  a required field or consent, or makes a saved field required, on a form
  that isn't a draft; the button then reads "Save anyway", and the second
  press saves. Taking the field off again drops the warning.
- **A stale save** (409 `form_changed`) keeps the page's changes and shows
  an error with "Reload the form", which drops them and shows the form as
  it is now, with its version.
- **Leaving with unsaved changes** asks in a dialog from the back arrow and
  the builder's links out (Fields, Tags); closing or reloading the tab gets
  the browser's own question. The browser's own Back button isn't asked
  about: the app's router (`BrowserRouter`) has no navigation blocker, and
  the full-window editor hides the side menu, so the back arrow is the
  usual way out.
- **The preview sits below the canvas**: the saved form's own embed code in
  a sandboxed frame, with Desktop (600) and Mobile (360) switches, fetched
  again after each save; it says changes show once saved. The form's page
  keeps its preview too.
- **The canvas marks required fields** "(required)" as the embed code does
  (MG-150): only on a form that isn't plain and mixes required and
  optional fields.
- **The draft problem's web wording** now points to the builder: "Press
  Edit form, check its fields, tags and messages, then press Save and take
  signups."
- **Shared parts gained optional props only**, so the email designer is
  unchanged: a palette item's `disabled` and `note`, a palette section's
  `footer`, and the shell's `className`, `onBack` and `notice`.

## 2026-12-05: The email designer's drag-and-drop parts, shared (MG-151; reversible defaults)

MG-151 moves the email designer's interaction parts into `web/src/builder/`
for the form builder (MG-152 onward), with no change to how the designer
behaves: its rendered markup (class names, roles, names) is the same before
and after, and its tests pass with one import path changed. No API change.
Where the ticket and `docs/form-builder.md` left a choice:

- **The files:** `tree.ts` (the `Zone`, `Drag` and `Shape` types,
  `locate`, `isNoop`, `zoneUp`, `zoneDown`, `placeOf`), `drag.tsx`
  (`DropZone`, `nearestZone`, `startDrag`, `zoneKey`), `frame.tsx`
  (`BlockFrame`), `palette.tsx` (`Palette`), `shell.tsx` (`EditorShell`,
  and `ViewSwitch` for Design and preview buttons), `inline.tsx`
  (`InlineText`, `RichText`), `richtext.ts` (the Markdown subset, since a
  form's text block uses it too), `fields.tsx` (`NumberField`,
  `ColorField`, `AlignField`) and `image.tsx` (`ImagePicker`). The
  designer's `blocks.ts` keeps its own functions (same names and
  arguments) on top of `tree.ts`; no old paths are kept as re-exports.
- **Nesting is one level, given by the editor:** a `Shape` says which
  lists a block holds (an email's columns) and which block stays last (the
  footer; a form's button). A flat list passes no `nest`.
- **A block's buttons:** each of Move up, Move down, Duplicate and Delete
  can be left off a block (`hide`), which removes the button rather than
  disabling it; Move up and Move down are disabled, as before, where the
  block can't go. A locked block shows only its tab, as the footer does.
- **The text toolbar's merge tags stay email-only:** `RichText` takes an
  optional `Inserter` control for the toolbar's end; the email designer
  passes its merge-tag menu, and with none there's no such control.
- **Styles stay in `web/src/styles.css`, in place:** the app has one
  stylesheet, and a separate file for the builder would load in a different
  order and change the cascade. The designer section's heading now lists the
  classes the shared parts use; none was renamed.

## 2026-12-05: Embed code and signups for form blocks, as built (MG-150; reversible defaults)

MG-150 draws every form block in the embed code
(`internal/forms/embed_blocks.go`) and takes the new fields from posts
(`internal/signups`, `contacts.SignUp`). No endpoint or command is new;
the embed's description in `api/openapi.yaml` lists the names a post
carries, and the consent record's `wording` description its new keys. A
form of email, names and a button with the default width and button
renders byte for byte as before (golden files captured from the renderer
before this change, in `internal/forms/testdata/embed`), and the golden
form with every block passes axe in a page (`web/src/forms/embed.test.ts`,
and `web/e2e/form-blocks.spec.ts` in a real browser). Where the ticket and
`docs/form-builder.md` left a choice:

- **"(required)" is never added to a plain form** (email, names and a
  button only), even one that mixes required and optional names, so code
  already on sites keeps its exact markup (default 9 wins over default 14
  there). Any other form marks its required fields when it also has
  optional ones; consent counts as required, and tag choices that lost
  every tag (not drawn) don't count. The mark is " (required)" after the
  label, the legend or the consent text. Other option: mark plain forms too
  and accept a changed embed for those that mix.
- **Merge tags on a form show their fallback**, or nothing (the open point
  MG-149 left): a form has no contact to fill them from. A text or consent
  link whose address holds a merge tag is drawn as its words. Other
  option: refuse merge tags in a form's content blocks.
- **Heading levels 1, 2 and 3 are `h2`, `h3` and `h4`**, since the site's
  page has its own `h1`. Each has a size in the style block; the font is
  the site's.
- **The form's own look is scoped to it**: a width other than 420 and a
  button color, text color or alignment other than the default go in rules
  under `.mg-form[data-mg-form="<id>"]` after the shared rules, so two
  forms on one page keep their own. Colors are written lower case and
  short where they can be (`#ffffff` is `#fff`). Rules for the newer
  elements (select, tick boxes, fieldset, headings, text, images, divider)
  are added only to a form that has them. A content block's alignment, a
  divider's color and thickness and a spacer's height are `style`
  attributes on the block.
- **Inputs:** a contact field's text input has `maxlength="500"` and no
  `autocomplete` (only email and names have one); a dropdown's options
  carry their text as `value`. Tick boxes sit before their words, inside
  the label.
- **Posted values:** a dropdown's value must match an option exactly,
  after trimming. A ticked tag that no block on the form offers is refused
  (`tags`, naming the first tag choices block's question); on a form with
  no tag choices, posted tags are ignored like any other unknown name.
  Required tag choices need one of that block's own tags ticked. The
  consent box posts `yes`; JSON may send `true` too (and `"on"` or
  `"true"`). In JSON, `tags` is a list of ids or one id.
- **Error wording** names the field by its label, as the name fields do:
  "Please fill in company.", "Please choose team size.", "Please choose
  one of the options for team size.", "Company can be at most 500
  characters, on one line.", "Please tick at least one choice for I'm
  interested in.", "Please pick from the choices for …", "Please tick the
  box to agree before signing up." `details.field` is the input's name
  (`field_<key>`, `tags`, `consent`).
- **A post's body may be 64 KB** (was 8 KB), so a form with its 20
  contact fields at 500 characters each fits.
- **Existing contacts:** posted and hidden values fill only keys the
  contact has no value for (jsonb `new || fields`, so its own win); its
  `updated_at` moves only when a name or value was filled. Values for a key
  that's no longer one of the account's fields are dropped (forms keep
  their fields from being deleted, so this is a guard).
- **Consent `wording`:** `fields` lists the labels of the email, name and
  contact field blocks in order; `tag_choices` (each block's `question`,
  its choices' labels and `required`) and `consent` (the text as typed)
  are added only when the form has them, so a plain form's record is as
  before. Which choices were ticked isn't in the wording: the ticked tags
  are on the contact.
- **The axe checks:** the vitest check loads the Go golden file (the
  Vite config now allows `../internal/forms/testdata/embed`), and the
  Playwright check makes the form through the API and runs in Chromium
  only, as the main flow's axe step does.

## 2026-12-05: Form layouts as blocks, as built (MG-149; reversible defaults)

MG-149 stores each signup form as an ordered list of blocks
(`internal/forms/blocks.go`, migration 00066), checks it, and gives it to
the API and CLI: `Form` gains `blocks`, `width` and `version`;
`POST /v1/forms` and `PATCH /v1/forms/{id}` take `blocks` and `width`, and
the `PATCH` an optional `version` (409 `form_changed`). No endpoint or
command is new. The embed code and signups still read the email, name and
button blocks only, as before; the new blocks are drawn and taken from
posts in MG-150. Where the ticket and `docs/form-builder.md` left a choice:

- **`fields` and `button_text` are dropped as columns** and worked out from
  the blocks when a form is read, so there's one source of truth; the API,
  the embed code and signups read the worked-out values. The migration's
  down step puts them back from the blocks.
- **The button's alignment adds `full`**, the form's whole width, which is
  how every form's button looked before blocks; it's the default, and
  migrated and new forms get it, in `#5562A3` with `#ffffff` text. Other
  option: left, center and right only, with migrated buttons drawn
  stretched some other way.
- **`version` is on `PATCH` only**: a new form has nothing to compare it
  with. Every save adds one, a save with no changes (making a Mailchimp
  draft live) too.
- **Writing `fields`:** a form of email and name blocks and its button
  alone is laid out in the list's order, as before blocks (so `fields`
  still reorders a plain form). On any other form the kept blocks fill the
  places those blocks held, in the list's order, a new one goes just before
  the button, and every other block stays put.
- **With `blocks` in the same request, a `fields` or `button_text` that's
  what the form has now changes nothing**, so a form as `GET` gives it
  (both included) can be sent back with only its blocks changed; one that
  differs is applied on top of the blocks.
- **Labels left empty are filled in when saved**: a contact field block's
  with the field's name, a tag choice's with the tag's name (cut to 100
  characters), a tag choices question with "I'm interested in". They're
  stored, so renaming the field or tag later doesn't change the form.
- **A deleted tag drops off when a form is read** (nothing is written at
  the delete); the form's next save stores it without. A tag choices block
  left with none stays, is listed as `tag_choices_empty` in the form's
  problems (signups still work; the CLI says the form "takes signups, but
  needs a look"), and sending such a block back in `blocks` is refused, as
  any tag choices block needs 1 to 20 tags.
- **A form may have several tag choices blocks**, but each tag is offered
  once on a form.
- **Dropdown options** are trimmed, non-empty and different from each
  other; a dropdown has no placeholder and a text input no options.
  Placeholders are one line of up to 100 characters; a hidden value is one
  line of 1 to 500, trimmed; consent text is 1 to 500 characters.
- **A block's key or tag that isn't the account's** is 422 `unknown_field`
  or `unknown_tag`, with the block's path in `details.field`, like
  `invalid_form`, whose message now leads with the path for a block.
- **`field_in_use` also names forms** (`details.forms`), for a field a form
  shows (`field`) or sets (`hidden`). The save and the delete lock the field
  row, so neither slips past the other.
- **Content blocks are the email's, checked the same way** (through the
  new `emails.ParseBlock`); an image with a link is refused. Merge tags in
  a form's heading or text aren't refused, though nothing fills them in on
  a form; MG-150 can decide whether to.
- **The CLI:** `form get` prints the layout as a numbered list after the
  settings ("3. Company (dropdown, required): Small, Medium, Large") and a
  Width line, replacing its Fields and Button lines; `--width` sets the
  width; `form update --file` sends the file's `version`, so a file read
  before another save is refused; `form create --file` drops it.
- **The spec's `source` example can't be made:** `source` is reserved as a
  contact field key (it's a contact's own column), so the tests use
  `origin` for a hidden value; MG-154's worked example should too.

## 2026-12-05: Automations in the agent guide, and an end-to-end check, as built (MG-148; reversible defaults)

MG-148 finishes the automation tickets (MG-135 to MG-148):
`docs/automations.md` is now marked built, with its as-built notes. No
endpoint or command is new. Where the ticket left a choice:

- **The worked example is a three-email series.** The ticket's "send, wait
  2 days, if opened, send" and the spec's "three-email welcome series" are
  read together: send the welcome, wait 2 days, an if/else on opened, a
  tips email on Yes and a reminder on No. The end-to-end checks follow the
  No path (nothing is opened in a test). Other option: one email on one
  path and the other path empty.
- **The guide's Automations section opens with the rule**, "never turn an
  automation on, or publish changes to one, on your own", and the same
  line is added to the guide's ground rules, beside the campaign launch's.
  Tagging a contact is described as a send: an agent tags only when the
  person asks, and runs `tags add … --dry-run` before a bulk change.
- **The Go end-to-end test lives in `internal/api`**
  (`TestAutomationWelcomeSeriesEndToEnd`), since that's where the
  endpoints the CLI calls are; it drives the worker's runner
  (`automations.Service.RunPass` with `sending.AutomationCopies`) and the
  send pipeline (`Dispatch`, `HandleBatch`) with the fake sender on a
  test clock, and checks the activation summary, the test send, both
  copies' merge fields, the report and the runs list.
- **The CLI smoke test stops at the first copy**: it builds the example
  with the guide's commands, tests it, turns it on with the code from the
  summary (as the campaign launch does), tags a contact and checks the
  welcome arrives with the first name and `company` filled in and the run
  moves on to its wait. The 2-day wait can't be sped up against the
  running stack.
- **The guide's flags are checked too:** `TestGuideFlagsExist` fails when
  a code block in the guide passes a command a flag it doesn't take, next
  to the existing check that each command exists.

## 2026-12-05: Turning on, publishing, pausing and live counts, as built (MG-147; reversible defaults)

MG-147 puts an automation's lifecycle in the web app: the top bar's
primary button and menu, the launch-style dialogs, counts on the cards, the
Runs tab, and automations on the Contacts, contact and email pages. One
endpoint is new, `POST /v1/tags/{tag_id}/contacts/preview` (`previewTagChange`,
CLI `mailgoose tags add|remove … --dry-run`): it takes the bulk tag
change's selection and `change` (`add` or `remove`) and answers how many
contacts match and would change, and each active automation whose live
trigger is that change with how many contacts it would start (subscribed,
not in it now, and not through it before unless it lets contacts through
again), changing nothing. Where the ticket left a choice:

- **The primary button:** Turn on (draft), Resume (paused), Publish
  changes (active with draft changes or a send step's email edited since
  publishing); an active automation with nothing to publish has none.
- **The menu** always lists Test, Pause, Discard changes, Settings and
  Delete; one that can't be used now is greyed with why (Delete while
  active: "Pause it first", as the API refuses it). Other option: hide
  them.
- **Pause is at once**, with a notice, since nothing is lost and Resume
  undoes it. Discard changes and Delete ask first. Resume with nothing to
  publish is done on the first call, with no summary (the API needs no
  code then).
- **The launch dialog** follows the campaign launch's: it asks for the
  summary when it opens, shows it with warnings linked to their steps,
  and confirms with the summary's code (the agent's one-time code is the
  CLI's). Problems (`not_ready`) are links that close the dialog and open
  the step. An expired code offers "Get a new summary".
- **Counts:** "38 here now · 412 passed" (passed = reached − here now);
  a send card shows "N sent · X% opened · Y% clicked", opens and clicks
  as shares of delivered like the campaign report, and "here now" only
  when some wait there; "not tracked" with tracking off. Counts load with
  the page and after each lifecycle change, with "Count again"; they
  don't poll. A send step's report opens in a dialog (backing campaigns
  have no page or endpoints).
- **Runs** is a second view of the page, `?tab=runs`, 50 a page, filtered
  by status; Take out asks first.
- **The bulk tag dialog** shows only when some active automation would
  start for at least one selected contact; otherwise the tag applies at
  once as before. It lists each with its count, with Cancel focused.
- **Emails:** the designer's email settings (and the HTML editor's) end
  with "Used in", the automations that send it, linked; with none, a
  Delete email button (asks first). The web app had no way to delete an
  email before; the API's `email_in_use` refusal shows with its web
  wording.
- **Contacts:** a contact's page lists its automations (in progress, or
  ended in the last 30 days, as the API gives them) after its tags.

## 2026-12-05: Editing in the automation builder, as built (MG-146; reversible defaults)

MG-146 makes the flowchart at `/automations/{id}` editable: a **+** on the
connectors inserts a step, a click opens the card's settings in a panel
beside the chart, and steps move and delete from the panel or the card's
menu. It uses MG-136's step endpoints and the automation's `PATCH` (for the
trigger and the name); no endpoint or command is new. The parts are
`web/src/automations/edit.ts` (places, moves, names), `menu.tsx` (the popup
menus), `Panel.tsx` (the settings) and `AutomationPage.tsx` (the top bar and
the save queue). Where the ticket and `docs/automations.md` left a choice,
this is what was built:

- **Where a + goes:** on the line above each step (the first on a path
  inserts first on it, the rest after the step before) and on the line
  above each End, which is the only place an if/else can go. There's no +
  under an if/else's own card, since nothing goes after one; each of its
  paths has its own. The menu lists Send email, Wait, Add tag, Remove tag
  and If/else, each with a line ("Send one of your emails."); elsewhere
  If/else is greyed out with "Goes at the end of a path". A + is named for
  where it inserts: "Add a step after Step 2, Wait 2 days", "Add a step
  after the trigger", "Add the first step on the Yes path of Step 3, If
  opened Welcome".
- **New steps start** with nothing chosen (a send step's email, a tag, an
  if/else's condition; tracking on), except a **wait, which starts at 1
  day**, so a new wait isn't a problem until it's changed. Other option:
  start it empty, as the API allows. The new step is selected and its
  settings open, with focus on the panel's title.
- **The panel** is a 20rem column on the right (18rem under 1100px),
  sticky as the page scrolls, and under 720px a sheet over the bottom 60%
  of the screen. It opens on a click, Enter or Space on a card, takes
  focus (its title), and closes with Escape or its close button, giving
  focus back to the card. It lists what to fix first, then the settings,
  then Move up, Move down and Delete. On an active or paused automation it
  says changes go to a draft.
- **Saving:** a choice (a select, a switch, a radio) saves at once; typed
  values (a wait's amount, a field's value) save 0.4 seconds after the last
  key and when the box is left. Every change, from the panel, the chart or
  the name, goes through one queue in order, each sent with the
  `draft_version` the one before it left, so only a change made somewhere
  else trips the version check. A `version_conflict` reloads the
  automation, resets the panel and says "This automation was changed
  somewhere else, so it's been reloaded. Check it, then make your change
  again." Nothing is retried on its own. Other failures show in the panel.
- **Send email:** the email is a select of the account's emails by name;
  the chosen one shows a small preview (the server's desktop render,
  scaled, in a frame that runs no scripts), its subject and an **Edit
  email** link. **New email** asks for a name, makes a blocks email, puts
  it on the step and opens the designer; Save and exit (and the editor's
  back link, "Back to the automation") come back to
  `/automations/{id}?step=…` with that step's settings open (the page drops
  the `?step=` once it's read). Tracking is a switch, "Count opens and
  clicks". Other option for the picker: a grid of email thumbnails.
- **Wait:** an amount and a unit (minutes, hours, days); an amount that
  isn't a whole number from 1 to 365 days in that unit (525,600 minutes,
  8,760 hours) says so and isn't saved.
- **Tags:** `TagPicker`, labelled "Tag to add" or "Tag to remove"; "New
  tag…" makes the tag and picks it.
- **If/else:** one sentence, "Contacts go down the Yes path when they
  [have the tag / have a value in the field / have no value in the field /
  have the field set to / opened the email of / clicked a link in the email
  of] [tag / field (and value) / send step]", then "Everyone else goes down
  the No path." Changing the kind keeps what still fits (the tag, the
  field, the send step); opened and clicked start on the nearest send step
  before the if/else on its path, and only those steps are offered. With no
  contact fields, it points to the Fields page.
- **Trigger:** the three kinds as in New automation; switching between tag
  added and tag removed keeps the tag, switching to a form signup starts on
  any form. The form is a select with Any form; the tag is `TagPicker`.
- **Moving:** Move up and Move down move a step along its own path. An
  if/else never moves (it stays last), and the step right above one can't
  move down. A move that can't happen leaves its button focusable but
  greyed out (`aria-disabled`), and in the card's menu says why.
- **Deleting:** Delete in the panel or the card's menu deletes a step at
  once; an if/else whose paths hold steps asks first ("The 2 steps on its
  Yes and No paths go with it.", button "Delete 3 steps"). The **Delete
  (or Backspace) key on a card always asks**, since a key is easy to hit;
  that dialog opens on Cancel. Focus then goes to the card above. There's
  no undo (the API keeps no history).
- **The card's menu** is a small ⋯ button inside each step card's right
  edge (beside a wait's pill), named "More for Step 2, Wait 2 days". The
  trigger has none. Menus follow the ARIA menu button pattern (arrows,
  Home, End, Escape and Tab close) and are drawn over the page, so the
  chart's frame and zoom never clip or scale them.
- **Problems:** the red dot stays; the panel's "To fix" uses the API's
  messages, except `step_not_before` and `tracking_off`, which name a step
  by its id and are worded in the web app instead. The top bar's button
  counts the draft's problems ("3 things to fix", "1 thing to fix") and
  opens the first (the trigger's, then each step's in path order); it's
  gone when there are none.
- **Top bar:** the name is the page's title as a button; clicking it
  edits it in place (Enter or leaving the box saves, Escape cancels), and
  a taken name shows the error under the box. Then the status badge,
  "Unpublished changes" when the draft differs from the live version, and
  the fix count. Turn on, Publish changes, Resume and the menu (Test,
  Pause, Discard changes, Settings, Delete) are left for the tickets after
  this one.
- **End-to-end:** the web flow now builds the welcome series in the
  browser (a send, a 2-day wait, an if/else on opened, a wait on Yes and a
  second send on No), checks the API's draft matches, and runs axe with a
  panel open at desktop and phone width and in the main pages' check.

## 2026-12-05: The automation flowchart, as built (MG-145; reversible defaults)

MG-145 replaces the placeholder at `/automations/{id}` with the draft drawn
as a flowchart, read-only (editing is MG-146): `Flowchart` in
`web/src/automations/Flowchart.tsx`, its words and keyboard map in
`flow.ts`. React DOM cards in nested flex columns, small inline SVG
connectors, no canvas and no graph library. No endpoint or command is new.
Where the ticket and `docs/automations.md` left a choice, this is what was
built:

- **The chart draws the draft**, whatever the status, since that's what
  the builder edits; the live version isn't drawn. Counts on cards ("38
  here now · 412 passed"), "Unpublished changes" and the top bar's "2
  things to fix" come later.
- **The header keeps the name, status and link back**, and drops MG-144's
  "Trigger: …" line, since the trigger card says it.
- **Card words:** each step card has its kind in small muted type ("Send
  email", "Add tag", "Remove tag", "If") over its sentence, with names in
  bold ("**Welcome**", "**VIP**", "opened **Welcome**", "has tag **VIP**",
  "**Company** is set", "**Company** is “Acme”", "clicked a link in
  **Welcome**"). A wait is a pill on the line ("⏱ 2 days"). The trigger is
  one sentence: "When a contact gains the tag **VIP**", "loses the tag",
  "signs up through **any form**" or "through **Newsletter form**" (MG-144's
  form naming, shared through `triggerTarget`).
- **Gaps and deleted names read as notes** in muted type: "No email chosen
  yet", "No tag chosen yet", "Length not set yet", "No condition chosen
  yet", "The email was deleted", "The tag was deleted", "When a contact
  gains a tag that was deleted", "signs up through a form that was
  deleted". A step's name counts as deleted only when the draft's problems
  say so (`*_deleted`); one that's simply not in the lists reads "An email"
  or "A tag". The trigger keeps MG-144's rule (not among the account's is
  deleted).
- **A card with a problem gets a red dot** (top right) and ", needs a fix"
  in its name; what to fix is MG-146's panel.
- **Names come from the card's own text**, the place visually hidden in
  front: "Trigger, When a contact gains the tag VIP", "Step 3, Send email
  Welcome", "Step 2, Wait 2 days", and on an if/else's path "Yes path,
  step 1, Add tag VIP" (numbered within that path; the labelled groups say
  which if/else). A note gets a comma: "Step 1, Send email, No email
  chosen yet".
- **Paths:** each path with steps is an ordered list; an empty path has
  no list, just its End. Every path ends in an End pill unless it ends in
  an if/else. An if/else's two paths sit in two equal columns (a grid of
  `1fr 1fr`), so the line from its card splits at its middle; "Yes" and
  "No" sit on the lines as small pills, hidden from screen readers (the
  groups are labelled "Yes path" and "No path").
- **Empty automation:** the trigger card says "Choose a trigger", outlined
  in the blue, and under the End pill "Start with a trigger, then add an
  email."; with a trigger and no steps, "Next, add an email." The **+**
  buttons come with MG-146.
- **Keyboard:** Tab follows reading order (each path, Yes before No). Up
  and Down move along a path; Up from a path's first card goes to its
  if/else (or the trigger), Down from an if/else to its Yes path's first
  card (No's when Yes is empty). Left and Right go to the card at the same
  place on the other path of the nearest if/else (or that path's last
  card), or, when that path is empty, of the next if/else out. Arrows move
  focus only; Enter, Space or a click selects; Escape clears the selection
  (MG-146 makes Enter open the panel and Escape close it).
- **Selection** is one item, `"trigger"` or a step id, held by the page
  (`AutomationPage`) and passed to `Flowchart` as `selected`/`onSelect`,
  shown with the blue border and ring and `aria-pressed`. It isn't kept in
  the address.
- **Zoom** starts at 100% every visit, in steps of 25, 33, 50, 67, 75,
  90, 100, 110, 125 and 150% with − and +; Ctrl/⌘ with the wheel (and a
  trackpad pinch) zooms smoothly within 25% to 150%; **Fit** fits the
  chart's width in the frame and its height in what's left of the window,
  never above 100%. A box around the chart takes the scaled size, so the
  frame scrolls over exactly what's drawn.
- **Panning:** the page scrolls up and down; a chart wider than the frame
  scrolls sideways inside it (the page never does, at any width).
  Dragging empty space with the mouse pans both ways; touch scrolls as
  ever.
- **Look:** the frame is `--surface-subtle` with `--line-strong` dots
  every 16px, a hairline and the large radius; cards are 16rem (14rem
  under 720px) white cards with a hairline and `--shadow-card`; connectors
  are `--line-strong`, a step darker than `--border` so they show on the
  dots. Icons: Lucide `zap`, `mail`, `timer`, `tag`, `tag-x`, `split`.
- **The chart waits for the account's tags, forms, contact fields and
  emails** to name what steps point at, and shows the load error with Try
  again if one fails. Emails load all pages (`loadAllEmails`, up to 2,000).
- **End-to-end:** the web flow sets the new automation's draft through the
  API (a send, a wait and an if/else on opened, until MG-146 can add
  steps), walks the keyboard path through the branch, and in Chromium
  runs axe and saves desktop (1280px) and phone (390px) screenshots under
  the test's output folder (`web/test-results/…/automation-flowchart-*.png`).
  CI doesn't upload `web/test-results` yet; that needs a workflow change,
  left for the owner.

## 2026-12-05: The Automations page, as built (MG-144; reversible defaults)

MG-144 adds the web app's Automations page, its New automation dialog and
a placeholder page for one automation, and a `summary` on each item of
`GET /v1/automations` (`AutomationListItem`, `AutomationSummary`), which
`mailgoose automation list` shows as two more columns and in `--json`.
No endpoint or command is new. Where the ticket and `docs/automations.md`
left a choice, this is what was built:

- **The list's counts come with the list** (`summary`:
  `started_last_30_days`, and `completed` all time), counted for the page
  in one query (`automations.Summaries`), the same numbers as the report's
  `last_30_days.started` and `all_time.completed`, as the campaigns list
  carries each report's summary (MG-111). Every item has one, zeros for an
  automation with no runs. Other option: a report call per row.
- **"Completed" is all time**, "started" the last 30 days, as the spec's
  column names read; the report has both windows if that changes.
- **The limit comes from `automation_limit` in `GET /v1/plan`** (MG-135
  already had it). At it, New automation is replaced by "You have 20
  automations, the most an account can have. Delete one you no longer use
  to add another."; under it, the list says "3 of 20 automations". A 409
  `automation_limit` from a race still shows in the dialog.
- **One page of 100, no pager**, since an account has at most 20.
- **Side menu: Automations right after Campaigns**, before Contacts, with
  Lucide's `workflow` icon (the ticket's "between Campaigns and Forms";
  Signup forms stays where it was, after Segments).
- **Trigger words:** "Signs up through Newsletter form" (no second "form"
  when the name ends in one), "Signs up through any form", "Tag VIP
  added", "Tag VIP removed"; "No trigger yet", "Tag added, no tag chosen
  yet", and "Tag added, but the tag was deleted" or "Signs up through a
  deleted form" for one the account no longer has.
- **Statuses:** Draft (neutral), Active (green), Paused (amber) badges.
- **New automation** asks for a name and the trigger (Signs up through a
  form, the default, with Any form; Tag is added; Tag is removed). A tag
  trigger must have its tag before it's made, so a new automation never
  starts with a `missing_tag` problem. Reentry is sent off, the API's
  default. The dialog makes the automation and opens `/automations/{id}`.
- **`TagPicker`** (`web/src/pages/Tags.tsx`), a select of the account's
  tags plus "New tag…", which shows a name box and Add tag; the tag is
  made at once (Enter adds it without sending the dialog) and picked.
  It's built for MG-145's tag settings too. A tag made in a dialog that's
  then cancelled stays.
- **`/automations/{id}` is a placeholder** until MG-145: the name, its
  status badge, "Trigger: …", a link back to Automations and a line that
  the builder is on its way. Deleting an automation in the web app comes
  with MG-145's menu.
- **One dialog shell:** the upgrade dialog's focus, Tab, Escape and
  backdrop handling moved to `Dialog` (`web/src/dialog.tsx`), which both
  dialogs use; it now also gives focus back to what opened it, and can
  focus a first field. The upgrade dialog looks and behaves as before.
- **Web wording:** `automation_exists` gets its own hint ("Automation
  names are unique. Pick another name."), since the API's names the CLI.
- **End-to-end:** the web flow starts an automation on a new tag after
  the campaign launch, and axe checks `/automations`, the new
  automation's page and the open dialog.

## 2026-12-05: Testing an automation, as built (MG-143; reversible defaults)

MG-143 adds `POST /v1/automations/{id}/test` and `mailgoose automation
test <automation> [--to <address>]`: each send step's email of the draft
goes to one address now, in path order (each step, then an if/else's Yes
path, then its No path), with no waits and no tags changed. The campaign
test send's sending loop is now shared (`sending.sendTests`): it reserves
the copies' places among the day's tests, renders each copy with `[Test] `,
`mail.KindTest` and the `/u/test` unsubscribe page, and gives back the
places of copies that didn't go (MG-101). `sending.TestAutomation` builds
on it. Where the ticket and `docs/automations.md` left a choice, this is
what was built:

- **Who it goes to is a campaign test's rule** (`testRecipients`): the
  owner's sign-in address by default, an address on a verified sending
  domain of the account, or, in test mode, a confirmed test address; a
  tester may also use the SES mailbox simulator. Suppressed addresses are
  refused as for a campaign test. Other option: only the owner and
  confirmed test addresses, as the spec's first wording had it.
- **`to` is one address**, not a list as for a campaign test, since every
  copy of the test goes to it and each counts toward the day's tests.
- **The day's 50 tests count each copy**, as campaign tests count each
  message, not each call; a test that would go over sends nothing (429
  `test_limit`). No credits are used; a tester's credits count per copy
  (simulator addresses aside), as for campaign tests.
- **A draft-scope key may test**, as it may test a campaign: the copies go
  only where tests may go, and nothing changes.
- **Any automation can be tested**, draft, active or paused; the draft is
  what's sent, and nothing about the automation, its runs or any contact
  changes. No `last_test` is kept: turning an automation on doesn't need
  a test (MG-139).
- **A send step with problems is skipped and listed**, the rest still go:
  the draft's problems on the step (`missing_email`, `email_deleted`), the
  email's launch problems (Prepare's), `check_failed` (an email check
  error) and `unsafe_link`, the checks turning it on runs, with the link
  fetch left out. An unsafe link here skips the step but doesn't pause
  the account, as a campaign test's doesn't. The answer lists every send
  step with `step_id`, `email_id`, `name`, `subject`, `status` (`sent` or
  `skipped`), `reason` (the first problem's code, or null), `from` (for a
  sent copy) and `problems`, beside `to`, `sent`, `skipped`, `sent_today`
  and `daily_limit`. Two steps with the same email send two copies.
- **No send steps is 422 `no_send_steps`**, since there's nothing to test;
  send steps that are all skipped answer 200 with nothing sent (and
  nothing counted), so the problems come back per step.
- **The copies name no campaign:** `test_sends.campaign_id` is null and
  the message carries no campaign tag, so a test never counts in a backing
  campaign's numbers. A copy the provider refuses is 502
  `test_send_failed` as for a campaign test, with `details.step_id`; the
  copies before it went.

## 2026-12-05: Automation reports and runs, as built (MG-142; reversible defaults)

MG-142 adds `GET /v1/automations/{id}/report`, `GET
/v1/automations/{id}/runs` and `DELETE /v1/automations/{id}/runs/{run}`,
with `mailgoose automation report`, `automation runs [--status]` and
`automation runs remove`, and lists a contact's automations on its `GET`
(`automations`, shown by `contacts get`). Migration 00065 adds indexes on
`automation_runs` (automation_id, id) and (automation_id, status, id); the
step counts read `automation_run_steps` by its primary key from the
automation's runs. Where the ticket and `docs/automations.md` left a
choice, this is what was built:

- **"Last 30 days" counts the runs that started in them** (a cohort):
  `started`, and of those, how many are `active`, `completed` and
  `exited`, so the numbers add up as all time's do. Other option: runs
  that ended in the window for completed and exited.
- **`exited_by_reason` lists every reason, zeros included**, so its shape
  never changes; `waited_too_long` stays unused (MG-141).
- **Steps are the live version's**, in path order, counted over every run
  whichever version it was on (step ids are never reused). A step a
  published version removed isn't listed; a draft never turned on has no
  steps.
- **`reached`** counts the runs with a row for the step in
  `automation_run_steps` (carried out, or waiting on it) plus the active
  runs on it not yet started on it, so `here_now` never exceeds it.
  `yes` and `no` are if/else outcomes, null for other steps.
- **A send step's numbers are its backing campaign's whole report**
  (`report`, the CampaignReport getCampaignReport answers, links and
  credits included) beside its `campaign_id`; null for a send step with no
  backing campaign.
- **Runs are listed newest first by id**, the cursor being the last id;
  `status` filters (anything else is 400 `invalid_parameter`). A deleted
  contact's run shows `contact_id` and `email` null.
- **Taking a contact out** ends the run at once (`removed`). A copy it waits
  for that's still queued is skipped (error "skipped: the contact was
  taken out of the automation") with its credit back, as publishing
  skips a removed step's copies, and the send step is recorded `skipped`
  (`cancelled`); a copy already being sent goes, and its outcome is
  recorded only if it's done; an unfinished wait stays unfinished. Doing
  it again answers the run as it is (200); a run that completed or exited
  otherwise is 409 `run_ended` with `details.status` and
  `details.end_reason`; an unknown run is 404 `run_not_found`. The CLI
  asks for `--yes`, as deletes do.
- **Key scope:** a draft-scope key reads the report and runs; removing a
  run changes what a live automation does, so it needs a full key, as
  turning one on does.
- **"Recent" on a contact's page is 30 days** (`automations.RecentRuns`):
  for each automation, its newest run, when active or ended in the last 30
  days, in the automations' name order. Runs of deleted automations are
  left out (they have no name).
- **The timing test** seeds 10,000 runs (30,000 run steps, beside another
  automation's 2,000 runs) and takes the best of 3 reports: under 300ms,
  or 3 seconds under the race detector (a build tag), so it doesn't flake
  on CI; the counts are checked either way. Locally it took about 15ms.
- **Backing campaigns' events (open since MG-138):** left as they are. The
  pruner keeps every event of a backing campaign while it's `sending` or
  `paused`, so a send step's all-time numbers stay whole and the if/else
  opened and clicked conditions keep working; once one ends (its step
  removed, or the automation deleted) it's archived 12 months after its
  launch like any campaign. Revisit if a long-lived automation's events
  grow too large.
- **`run_id` is the API's first integer path parameter**, matching
  `automation_runs.id`. A value that isn't a number is 400
  `invalid_parameter` before the key's scope is checked, so
  `TestDraftScope` now puts a number there instead of a uuid.

## 2026-12-05: Send steps in automation runs, as built (MG-141; reversible defaults)

MG-141 connects runs to the backing campaigns: a send step queues the
run's copy with `sending.QueueCopy` (MG-138), stores its row on the run
(`automation_runs.copy_id`) and holds the run at the step until the copy is
sent, skipped or failed; the step then records `sent`, `skipped` or
`failed` and the run moves on. The runner reaches the send pipeline through
an interface, `automations.Copies`, which the worker fills with
`sending.AutomationCopies`, since the sending package imports automations.
Migration 00064 adds `automation_run_steps.reason`,
`automations.credits_noticed_at` and an index on the active runs waiting on
a copy. No endpoint, CLI command or web text changed. Where the ticket and
`docs/automations.md` left a choice, this is what was built:

- **Each pass wakes the runs whose copies are done** (one statement, after
  the events and before the due runs), so the next step follows in the
  same pass and two sends in a row go out in order. A run waiting on its
  copy is also looked at every hour (`CopyCheckEvery`) as a backstop.
- **A send step's reason is a code in `automation_run_steps.reason`**
  beside the person's `detail`: `no_credits`, `tester_limit`,
  `waited_too_long`, `test_mode`, `suppressed` (the pipeline skipped the
  copy because its contact couldn't get email), `send_failed`,
  `cancelled` (any other skip, such as an ended backing campaign) and
  `no_campaign` (the step has no backing campaign in use). A sent copy has
  none. Other option: the code as the start of `detail`, as the copies'
  own `error` does.
- **No credits:** nothing is queued; the step stays unfinished with reason
  `no_credits`, and the run tries again every hour (`CreditsRetryEvery`).
  Seven days after the run reached the step (`CreditsMaxWait`) the step is
  recorded `skipped` (`no_credits`) without trying again, even if credits
  came back that hour, and the run moves on. Paused time counts toward the
  seven days, as it does for a held copy.
- **The credits notice** goes from notices@ to the account's first user,
  at most once in 24 hours per automation while any of its runs finds no
  credits (stamped on `automations.credits_noticed_at` after the run's
  transaction commits, so two workers never both send). It names the
  automation and points to the Billing page, not to a CLI command. No ops
  alert.
- **A tester out of tester credits skips the step at once**
  (`tester_limit`) rather than waiting, since tester credits don't come
  back by buying. Other option: wait as for credits.
- **A held copy skipped after 7 days moves the run on** with `skipped`
  (`waited_too_long`), as "When a copy can't go out" says. The run doesn't
  end, so the `waited_too_long` end reason MG-139 allowed stays unused.
- **A run that leaves a send step because its contact can't get mail
  records the copy first**: a copy skipped because the contact bounced
  shows `skipped` (`suppressed`) on the step, then the run exits with
  `contact_bounced` as before.
- **`copy_id` is cleared when the run leaves the step** (moving on,
  exiting or completing), so it always means "waiting on this copy"; the
  copy is still found through `campaign_recipients.run_id`.
- **Retries never queue twice.** The step is recorded before it queues and
  both share the run's transaction; a run that comes back to an unfinished
  send step without a `copy_id` asks `QueueCopy` again, which answers the
  copy it queued before. A run reaching a send step with no
  `Service.Copies` set fails and is retried, rather than skipping.
- **The pass log** gains `copies_queued` and `copies_done`.

## 2026-12-05: The automation runner, as built (MG-140; reversible defaults)

MG-140 adds the runner: `automations.Service.Run`, a worker loop every 2
seconds (`cmd/mailgoosed`, beside the import loop) that turns automation
events into runs and moves runs through their steps, and the
`automation_run_steps` table (primary key run, step) that keeps every step
to at most once per run. Each pass takes up to 500 unprocessed events, then
up to 500 due runs of active automations, with `FOR UPDATE SKIP LOCKED`,
and logs its counts at INFO when any is non-zero. Send steps are a stub
until MG-141. Where the ticket and `docs/automations.md` left a choice,
this is what was built:

- **Events share one transaction, each in a savepoint.** A failing event
  is rolled back alone, logged and left for the next pass; the others go
  ahead. A run starts at its version's first step, due at once, so the
  same pass carries out its first steps.
- **Each due run is its own transaction, and moves as far as it can**
  (tags, if/else, send) until a wait or the end of its path. A run whose
  step fails is rolled back whole, logged, and tried again a minute later
  (`RunRetryAfter`), so it never holds up the others. A pass that took 500
  events or runs runs again straight away.
- **A run waits on its wait step.** The wait is recorded in
  `automation_run_steps` (unfinished) when it starts and finished when its
  time is up, so publishing keeps the wait's due time, as the spec says,
  and a run waiting on a removed wait ends. The wait counts from when the
  run reached the step.
- **"Never ran there" counts any earlier run**, completed or exited, of
  that contact in that automation; with reentry on, a contact starts again
  only once its active run has ended.
- **A contact moved back to unconfirmed ends its runs** with a new reason,
  `contact_unconfirmed`. A deleted contact's runs end (`contact_deleted`)
  when they next come due, not at the deletion. A run on a step its
  version lacks ends `step_removed`.
- **A completed run's `step_id` is null; an exited run keeps the step it
  stopped at.**
- **Loops: an event deeper than 3 starts nothing and sets
  `automations.loop_stopped_at`** on the active automations its trigger
  matched and on the automation whose step made it, which events now record
  (`automation_events.automation_id`, from `contacts.Origin.AutomationID`).
  Other option: every automation up the chain. `loop_stopped_at` is in the
  API's Automation and `automation get` shows it; publishing (or resuming
  with changes) clears it.
- **If/else conditions:** `has_tag` reads the contact's tags now; a field
  condition compares the value trimmed (`field_set` is a non-blank value,
  `field_equals` ignores case); a deleted tag or field doesn't hold, except
  that a deleted field counts as empty. `opened` and `clicked` look for a
  tracked open or click on the run's own copy of that step's email (its
  backing campaign's `campaign_recipients` row for the run); no copy is No.
- **A tag step that changes nothing** (the contact already had the tag, or
  didn't, or the tag was deleted) records `done` with a note, and fires no
  event.
- **Until MG-141, a send step records `skipped`** ("automations don't send
  email yet") and the run moves on.
- **A run already claimed when its automation is paused finishes that
  move**; from then on its runs hold, and on resume those whose time has
  come run in the next pass.

## 2026-12-04: Turning automations on, publishing, pausing, as built (MG-139; reversible defaults)

MG-139 adds `POST /v1/automations/{id}/activate`, `/publish`, `/pause`,
`/resume` and `/discard-changes`, with `mailgoose automation activate`,
`publish`, `pause`, `resume` and `discard-changes`. Turning on, publishing
and resuming with changes work like a campaign launch: without `confirm`
they check everything and answer 409 `confirmation_required` with a summary
and a code; with the code they copy the draft into a new
`automation_versions` row and snapshot each send step's email into its
backing campaign (MG-138). It also adds `automation_runs`, the table the
runner (MG-140) builds on, and the foreign key from
`campaign_recipients.run_id` to it. Where the ticket left a choice, this is
what was built:

- **The checks are a launch's, per send step**: each email's launch
  problems, its email check errors and unsafe links (which pause the account
  as at launch, MG-64, naming the automation), plus the draft's own
  `problems` and the account's (terms, suspended, sending paused or past
  due, sign-up review unless in test mode, over the contact limit). Every
  problem on a step carries `step_id` and starts "Step st_...". An
  automation needs no test send and no credits to go live; each copy is
  paid for when it's queued (MG-138).
- **Codes are kept in their own table** (`automation_confirm_codes`), one
  per automation, with the same 15 minutes and 5 tries as a launch's. A
  code is for one action (`activate`, `publish`, `resume`), the draft at its
  `draft_version` and each email at its version; any change asks for a new
  summary (`invalid_confirmation`, reason `changed`).
- **The summary's longest path is the one with the most waiting**, then the
  most steps, then the most emails. `runs_ending` counts the active runs on
  steps the publish removes; `runs_active` counts all of them.
- **Publishing with nothing changed answers 409 `no_changes`.** A publish
  where only a send step's email changed is allowed, and makes a new version
  with the same definition, so the emails are fixed again.
- **`has_unpublished_changes` is about the definition only** (false for a
  draft that was never on); each send step's `email_changed_since_publish`
  says its email has a newer version than the one snapshotted. Resume counts
  either as changes to publish.
- **A removed send step's backing campaign ends** at publish: its queued
  copies are skipped and their credits come back.
- **Publishing a paused automation keeps it paused**, and its backing
  campaigns too.
- **Resume with nothing to publish needs no code**, but still checks the
  draft and the account. Resuming an active automation, or pausing a paused
  one, answers 200 and changes nothing.
- **Pause and discard-changes are allowed to API keys limited to drafts**
  (neither sends anything); activate, publish and resume need a full key.
  Discard-changes on a draft, and pause, publish or resume of a draft,
  answer 409 `automation_status` with `details.status`.
- **An owner's pause leaves `paused_reason` null; a suspension sets
  `suspended`.** Suspending pauses only active automations (an owner-paused
  one keeps its null reason), and lifting it resumes nothing.
- **Deleting an automation ends its runs** (`automation_deleted`, the rows
  kept, so `automation_runs.automation_id` has no foreign key) and its
  backing campaigns, whose queued copies are skipped with credits back.
- **`automation_runs` follows the spec's data model**, with `end_reason`
  one of `contact_unsubscribed`, `contact_bounced`, `contact_complained`,
  `contact_deleted`, `removed`, `automation_deleted`, `step_removed`,
  `waited_too_long`; a deleted contact sets `contact_id` null. MG-140 builds
  the runner on it and may add to the reasons.

## 2026-12-04: CI test limit raised to 40 minutes (MG-156, part 1; owner approved)

The Build and test job's `go test` ran into its 20-minute limit on main
(fa2474a, 19d55fa) and on PR #336: the `internal/api` package alone takes
about 9.5 to 14 minutes under `-race` on a hosted runner, and more than 20 on
slow ones. Nothing hung. The limit is now `-timeout 40m`, with
`timeout-minutes: 45` on the job, shipped inside the MG-138 PR on the owner's
word ("Add it to MG-138"; the reviewer merges it, owner approved). Speeding up
`internal/api`'s tests is MG-156's second part, still queued.

Also fixed in the same PR: `TestTagEventsOnlyForAMatchingActiveAutomation`
(MG-137) compared a bulk change's events in a fixed order, but they're
recorded in contact uuid order, so it failed at random; the test now compares
them by email.

## 2026-12-04: Backing campaigns, as built (MG-138; reversible defaults)

MG-138 sends automation copies through the campaign send pipeline: each send
step gets a backing campaign (`campaigns.kind = 'automation'`), a copy for a
run is a `campaign_recipients` row with its `run_id`, and
`automation_send_steps` links a step to its campaign.
`sending.BackingCampaign` makes or refreshes one from the step's email, and
`sending.QueueCopy` queues a copy for a run, debiting one credit and waking
the campaign's queue row. Where the ticket and `docs/automations.md` left a
choice, this is what was built:

- **`run_id` is a plain `bigint` with no foreign key yet.** The runner
  (MG-140) adds `automation_runs` (its id a `bigserial`) and the foreign
  key. The run's unique index on `(campaign_id, run_id)` isn't partial:
  run_id is null on every campaign row and nulls never clash, so it binds
  only automation rows and keeps an index leading with `campaign_id`.
- **A backing campaign is invisible to the campaign endpoints.** `GET`,
  `PATCH`, `DELETE`, launch, test send, schedule, cancel and stop on its id
  answer 404 `not_found`, as for a campaign that doesn't exist, and lists
  and counts leave it out. The reports endpoints still read it by id, as
  MG-142 will. `admin campaigns` (live campaigns) leaves it out too. Other
  option: a 404 with its own code naming the automation.
- **A suspension holds backing campaigns' copies, it doesn't cancel them**
  (`accountHalted` holds them as for a pause); what a suspension does to
  the automations themselves is MG-139/140's.
- **`waited_too_long` applies whatever held the copy**, including a paused
  backing campaign or a held account: a copy queued over 7 days ago is
  skipped with its credit back.
- **A backing campaign with nothing queued parks its `send_queue` row an
  hour ahead**; queuing a copy brings it back to now.
- **A new backing campaign is `sending`**, launched when made; pausing and
  resuming it are the caller's (MG-139).
- **Tester accounts' copies use tester credits.** With none left, the copy
  isn't queued and the answer is `tester_limit`; an ended tester's copies
  are queued and held, as campaign copies are.
- **A backing campaign throttles or pauses again only on new copies.**
  Its check looks at the last 30 days of copies (500 minimum), and after it
  has throttled or paused the account it counts only copies sent since, so
  the same copies never act twice. Other option: once per backing campaign
  for ever, as a campaign's "throttles once".
- **Backing campaigns don't count toward slicing's 3 launched campaigns.**
  Throughput and deliverability are account and platform totals, not by
  campaign, so automation copies count there.
- **`sending.EndBackingCampaigns`** skips an automation's queued copies,
  with credits back, and cancels its backing campaigns, for MG-139 to call
  before deleting an automation.
- **Open:** the hourly pruner (`reports.Prune`) never archives the events
  of a campaign still `sending` or `paused`, so a backing campaign's events
  are kept until it ends. MG-142 (automation reports) decides how long.
## 2026-12-04: A hosted page for each signup form (owner decision; details are reversible defaults)

The owner, on the form builder's open questions: "Add the hosted page".
Side-by-side fields stay out for now. Spec: `docs/form-builder.md`, "Hosted
page"; ticket MG-155, queued after MG-154.

- **Every form gets a page** at `GET /f/{form_id}` on the app's public URL,
  drawn by the embed renderer on the public pages' layout, working without
  JavaScript. On by default, with a switch to turn it off (404).
- **Defaults:** the form's id is the address (no slugs or custom domains
  yet); the page title is the account's name, editable per form; the
  account's name is always shown, and free accounts' pages show "Made with
  mailgoose"; pages aren't indexed by search engines.
- **Abuse:** strict security headers, a report link, the account-name rules
  and the email link checks apply; the block types can't collect passwords,
  card numbers or files.
- **API and CLI:** `hosted`, `hosted_url` and `page_title` on forms;
  `form update --hosted on|off --page-title`.

## 2026-12-04: A drag-and-drop form builder sharing the email designer's parts (owner ask; spec proposed, defaults open)

The owner asked for the signup form editor to reuse the drag-and-drop email
builder, with field types dragged onto the form instead of today's switches.
The spec is `docs/form-builder.md`; tickets MG-149 to MG-154, queued after
the automation tickets.

- **Reuse:** the designer's palette, drop zones, block frame, inline text
  editing, properties inputs and full-window shell move to
  `web/src/builder/` and both editors use them. On the server, form content
  blocks reuse the email block checks and the Markdown subset renderer.
- **Blocks:** email (always), first and last name, a contact field as text
  or a dropdown, tag choices, consent, hidden values, then heading, text,
  image, divider and spacer, and one button, always last. Up to 30.
- **Existing forms** become blocks in a migration and render exactly as
  before, so code on sites keeps working.
- **API and CLI:** `blocks`, `width` and `version` on forms, saved whole
  (no per-block endpoints); `fields` and `button_text` keep working.
- **Defaults** (reversible, listed at the end of `docs/form-builder.md`):
  dropdown values, tag choices only adding, server-side hidden values, no
  columns, the button last, width only, saving with a button, the warning
  about code on sites, existing contacts' values kept, fields in use kept,
  and how required fields are marked. **Open:** columns on forms. A hosted
  page was open here and was added the same day (entry above).

## 2026-12-04: Automation trigger events, as built (MG-137; reversible defaults)

MG-137 adds the `automation_events` table (the outbox the runner, MG-140,
reads) and records an event wherever a contact gains or loses a tag or
signs up through a form, in the same transaction as the change. Every write
to `contact_tags` goes through one helper, `contacts.writeTags`, which
changes the tags and records their events in one statement (a bulk change
of 10,000 contacts is one statement); `contacts.SetTag` wraps it for
MG-140's add and remove tag steps, taking the source `automation` and a
depth. A test scans the Go source for SQL that writes `contact_tags` and
fails on any write outside the helper, except deleting a tag (allowlisted:
a deleted tag fires nothing). Where the ticket and `docs/automations.md`
left a choice, this is what was built:

- **Events are written for subscribed contacts only.** The spec says an
  unconfirmed contact never starts a run, a tag removed while unconfirmed
  fires nothing, and tags gained while unconfirmed count at confirmation;
  so a tag change on an unconfirmed, unsubscribed, bounced or complained
  contact records nothing at the time, and confirming records `tag_added`
  (source `confirm`) for every tag the contact then has, after its
  `signed_up`. Other option: record every change and let the runner skip
  them, which would fire a confirmed contact's tags twice.
- **Moving an unconfirmed contact to subscribed in the web app or API
  counts its tags too** (`tag_added`, source `app` or `api`), as a
  confirmation does, but isn't a `signed_up`: only forms fire that.
- **The matching check is on the live trigger's type and its tag** (for
  `signed_up`, any form or the same form), not the type alone, so a bulk
  change of an unrelated tag writes no events. Only `active` automations
  with a live version count; a draft's trigger and paused automations
  don't. Other option: the type alone, as the ticket's minimum.
- **`signed_up` at confirmation is source `confirm`**, with the form the
  consent record names (none when the form was deleted since). An
  unsubscribed contact that signs up again through any form confirms, and
  that is a `signed_up`. Tag events a form makes carry its `form_id` too.
- **`app` is a web session; `api` is an API key or a CLI token.**
- **Import events are recorded with source `import`**, as the spec says
  ("stored for the record"), under the same matching check; the runner
  starts nothing for them.
- **A deleted contact or tag takes its events with it** (foreign keys with
  `ON DELETE CASCADE`), so it fires nothing even before the runner gets to
  it. `form_id` isn't a foreign key. Account deletion empties the table
  with the others.
- **Processed events are deleted 7 days after `processed_at`** by the
  hourly pruner (`reports.Prune`); unprocessed ones are kept however old.

## 2026-12-04: Automation steps, as built (MG-136; reversible defaults)

MG-136 adds the step operations (`POST /v1/automations/{id}/steps`,
`PATCH` and `DELETE …/steps/{step}`, `POST …/steps/{step}/move`), the whole
definition (`GET`/`PUT /v1/automations/{id}/definition`), `mailgoose
automation step add|update|move|remove`, `automation export` and
`automation import --file`, and the in-use rules. Where the ticket left a
choice, this is what was built:

- **Paths are named `trigger` or `<if/else id>:yes|no`.** Add and move
  take `after` (a step on the path) or `path` (first on it), not both. An
  add with neither goes last on the trigger's path, and is refused when
  that path ends with an if/else. A move also takes `path`, so a step can
  move to the top of its own path.
- **Placement errors are 422 `invalid_position`** (after an if/else, an
  if/else not at the end of a path, a move to another path, a move after
  itself) and are checked before the step itself. An unknown step, or a
  step id that isn't one, is 404 `step_not_found`.
- **A stale `draft_version` is 409 `version_conflict` with
  `details.current_draft_version`**, as email block operations do with
  `version`. `DELETE` takes it as a query parameter.
- **Clients can't give a new step's id on add** (422 `invalid_definition`).
  On `PUT` and import, steps keep the ids they bring and steps without one
  get new ids; an id the automation once had for a step that is in neither
  its draft nor its live version is refused, since ids are never reused.
  Every id given out by add, `PUT` or import goes into
  `automations.step_ids`.
- **A change that leaves the draft as it was saves nothing** (a `PUT` of
  the same document, a move to the same place) and keeps `draft_version`,
  so export then import round-trips without a new version.
- **`PUT` checks the trigger's tag or form only when the trigger
  changed**, so a draft whose trigger tag was deleted since still
  round-trips; its problem shows instead.
- **A step update merges the fields given** into the step and validates
  the result; `id` and `type`, and an if/else's paths, can't be changed
  that way (422 `invalid_definition`).
- **Deleted references are problems, worked out on every read:**
  `tag_deleted` (a trigger's tag, an add or remove tag step, a has_tag
  condition), `field_deleted` (a field condition), `email_deleted` (a send
  step) and `form_deleted` (a signup trigger's form). Deleting a tag or
  field an automation uses isn't refused; `field_in_use` still covers
  campaigns' emails only, not automation emails' merge tags.
- **Deleting an email that a draft or live automation sends is 409
  `email_in_use`**, naming the automations (`details.automations`), and
  every Email answer, not only `GET`, lists its `automations`.
- **`automation import --file` takes a bare definition, `automation
  export --json`, or `automation get --json`** (its draft). The CLI's step
  commands use the current `draft_version` unless `--draft-version` is
  given.

## 2026-12-04: Automations' model, definition and CRUD, as built (MG-135; reversible defaults)

MG-135 adds the `automations` and `automation_versions` tables, the
definition document and its checks (`internal/automations`), the
`/v1/automations` endpoints and `mailgoose automation`. Steps are added and
changed in MG-136; nothing runs yet. Where the ticket and
`docs/automations.md` left a choice, this is what was built:

- **Names are 1 to 100 characters on one line, unique ignoring case**
  (`automation_exists`, 409), like tags and fields.
- **A trigger is optional in the API.** An automation can be made with no
  trigger, or have it cleared with `"trigger": null`; the draft then has a
  `no_trigger` problem. The CLI's `create` asks for `--trigger`, since a
  person nearly always has one in mind.
- **A problem on the trigger has `step_id: null`.** Every other problem
  names its step.
- **Field conditions name the field by `field_id`**, not by key, so a
  rename touches nothing; the key is still what the runner reads.
- **What is refused and what is a problem.** A document that can't be
  right however it's finished is refused as malformed (422
  `invalid_definition`, with the path): an unknown field or type, a wait
  outside 1 minute to 365 days, more than 50 steps, if/else more than 5
  deep, a branch that isn't last in its path, a repeated or ill-formed step
  id. A document that is only unfinished saves, with each gap in `problems`:
  no trigger, a step missing its tag, email, wait, condition, field or
  value, an opened or clicked condition naming a step that isn't an earlier
  send on its path (`missing_step`, `step_not_before`), or one naming a send
  with tracking off (`tracking_off`).
- **Defaults in a step:** a wait's unit is days when left out; a send
  step's `tracking` is on when left out (and can't be null); a
  `field_equals` value is trimmed, at most 500 characters on one line, and
  an empty value counts as missing.
- **A trigger's tag or form must be the account's when it is set**
  (`unknown_tag`, `unknown_form`, 422). Tags, emails, fields and steps named
  inside steps are checked when the automation is turned on (MG-137), so a
  draft can name something not made yet.
- **A rename doesn't count as a draft change.** `draft_version` goes up for
  a new trigger or re-entry setting, not for a new name, since the name
  isn't part of what's published.
- **Deleting an automation that's on is 409 `automation_active`**; it has
  to be paused first, so no run is left part-way. Deleting removes its
  published versions too. An id that isn't a uuid is a 404, like an unknown
  one.
- **The list is ordered by name**, with a `?name=` filter (exact, ignoring
  case) that the CLI uses to find an automation by name.
- **`POST /v1/automations` takes only a name, a trigger and the re-entry
  setting**; steps come in through MG-136's step endpoints.
- **Step ids are never reused.** Each automation keeps every step id it has
  ever had (`automations.step_ids`), so a removed step's id is never given
  to a new one and runs can be moved by id at publish. The column is added
  here and filled from MG-136 (add, `PUT` and import), when steps are
  first made.
- **20 automations per account, any status**, as `automations.Limit(plan)`
  (`FreeLimit`, `PaidLimit`), returned as `automation_limit` in
  `GET /v1/plan`; the 21st is a 409 `automation_limit` naming the limit and
  the count.

## 2026-12-04: Simple automations, with a vertical flowchart builder (owner ask; spec proposed, defaults open)

The owner, Dec 4: basic automation is needed to be competitive, with very
simple triggers to start (sign-up, tag added, tag removed), and a modern
builder that shows each automation as a vertical flowchart, trigger at the
top and actions and branches flowing down. Automations were out of the MVP,
with very simple ones named as the first candidate after it (PRD, MVP
requirements); this brings them in. The spec is `docs/automations.md`;
tickets MG-135 to MG-148.

- **Scope:** one trigger per automation (signs up through a form, tag added,
  tag removed) and five steps (send email, wait, add tag, remove tag,
  if/else on one condition). Paths never join, so the chart is a tree.
- **Sending:** each send step has a backing campaign (`campaigns.kind =
  'automation'`), and each copy is a `campaign_recipients` row on it, so
  automation copies get every limit, hold, suppression rule, footer,
  tracking and report campaign copies have, and cost one credit each.
- **Turning on and publishing** check like a launch and need a confirm;
  agents confirm with a one-time code, as for `campaign launch`.
- **Builder tech:** React DOM cards laid out with nested flexbox and SVG
  connectors, not a canvas and not a node-graph library, for accessibility,
  the existing axe and Playwright checks, and because a top-down tree needs
  no layout engine.
- **Defaults** (reversible, listed at the end of `docs/automations.md` and
  under Open questions): the naming, which sources fire triggers, re-entry,
  loops between automations, editing live automations, pausing, copies that
  wait too long, priority and limits.

## 2026-11-25: Mailchimp merge tags in imported emails become field tags (MG-134; reversible defaults)

Since MG-132 a Mailchimp import's merge fields come over as contact fields,
and since MG-133 each field is a merge tag, `{{key}}`. So a Mailchimp merge
tag in an imported template or campaign (`*|COMPANY|*`, `*|MMERGE3|*`) now
becomes the tag of the contact field it stands for, in the HTML, the subject
and the preview text, instead of being taken out. The ticket left the order
and the fallbacks to the builder. What changed:

- **The order a tag is matched in.** First, the import's own merge field
  with that Mailchimp tag; where the import doesn't know a merge field's tag
  (an upload), the one whose name matches the tag loosely (case, spaces,
  underscores, dashes and dots ignored, as MG-131 matches headers), with
  Mailchimp's default names for its default tags (`PHONE` is "Phone
  Number", `ADDRESS`, `BIRTHDAY`, `COMPANY`). It becomes the field the
  import puts that merge field into, made or matched. Second, a field an
  earlier Mailchimp import put a merge field with that tag into. Third, a
  field whose key, then whose name, matches the tag loosely, the import's
  new fields included. The import's own merge field comes first because
  only it says what the tag means in that account; the loose match is a
  guess. A merge field the import leaves out still lets the second and
  third steps match. Mailchimp's own tags (any with a colon, `ARCHIVE`,
  `UPDATE_PROFILE`, `FORWARD`, `CURRENT_YEAR`, `REWARDS` and a few more)
  are never a field's and are taken out as before.
- **Connected accounts know tags; uploads don't.** A fetch (MG-74) now
  writes `merge_field_tags.csv` (Tag, Name) beside each audience's member
  files, and the reader keeps each merge field's tag. The preview's
  `merge_fields` gains `tags`, empty for an upload. When the same merge field
  name has different tags in two audiences, both tags point at the one
  field. If two merge fields of one import share a tag (possible across
  audiences), the first in Mailchimp's order wins.
- **Fields remember tags.** When a Mailchimp import puts a merge field with
  known tags into a field, made or matched, the field keeps those tags
  (`contact_fields.mailchimp_tags`, at most the latest 20, not shown in the
  API), so a later import of templates alone finds `*|MMERGE3|*` by tag. A
  tag names one field: the latest import moves it. Beyond the ticket's
  "made from that merge field": matched fields keep tags too, since the
  import said that's where the merge field goes.
- **The same import.** The preview's emails are worked out against the
  merge fields' default choices, new fields included, so a tag whose merge
  field becomes a new field shows that field. Confirm converts against what
  the person chose: the job that makes the emails reads the contacts
  import's `field_columns` (merge field to field, new ones marked) and the
  account's fields as they are then. A field deleted before the job gets to
  an email isn't used, and its tags are taken out.
- **The preview follows field changes.** The emails are still worked out
  once on upload and stored. Each read of an unconfirmed upload matches the
  stored emails' tags against the account's fields as they are now; only
  when one would become something else is the export read again for its
  emails, and the new emails stored. So adding the field a note names, then
  reading the preview, shows the tag converted. A preview stored before
  this change lists no merge tags and is read again once if it took a tag
  out. The web app's confirm form doesn't redo the email table as the
  person changes merge field choices; a line under the table says the
  emails follow what they choose, and the report shows what was done.
- **No fallback.** A converted tag is `{{key}}`, so MG-133's
  `merge_tag_no_fallback` warning shows on the email's check. Mailchimp's
  `*|IF:COMPANY|*...*|ELSE:|*...*|END:IF|*` isn't turned into a fallback:
  conditional blocks are still left as written with MG-71's
  `mailchimp_conditional` error, since only the customer knows which part
  to keep. Turning the simple form into `{{company|...}}` is the obvious
  next step if imports often have it.
- **Links.** A merge tag can't decide where a link goes (MG-19), so a tag
  that is a link's whole address (`href="*|WEBSITE|*"`) is still taken out
  there, leaving the link empty, even when it becomes a field's tag
  elsewhere; a `mailchimp_tag_removed` warning says so. In the path or query
  of a full address it's converted like anywhere else; in a host the email
  check's `merge_tag_link` error catches it.
- **Notes.** An unmatched tag is still taken out with
  `mailchimp_tag_removed`, once per tag. Its message now says to add a
  contact field named after the tag (Mailchimp's default name, or the tag
  in words: `FAV_CAKE` is "Fav cake") and use its tag, or, when the tag is a
  merge field this import leaves out, names that merge field and says to
  bring it into a field.
- **API, CLI and web.** Each imported email (`MailchimpEmail`, in the
  preview and in the report's `emails.made`) has `merge_tags`: the tags it
  used beyond the built-in ones, each once, with `merge_field`, the `field`
  (`key`, `name`) it became or `null` when taken out, and `new_field`. An
  email made before this lists none. `mailgoose import mailchimp` prints a
  table of the tags and what each becomes under the email table, in the
  preview and once the emails are made. The web app lists each converted
  tag in the email's notes, beside the removed ones, and links the Fields
  page from a line under the preview's table.

## 2026-11-25: Contact fields as merge tags (MG-133; reversible defaults)

Each of MG-130's contact fields is a merge tag in emails by its key, beside
the built-in ones (DES-7). The ticket left the delete rule open; refusing is
the default here. What changed:

- **`{{key}}` and `{{key|fallback}}`.** A field's tag fills in from each
  recipient's value, with the same fallback syntax and limits as the
  built-in tags; an empty or missing value takes the fallback, or nothing.
  Values are HTML-escaped in the HTML part, as names are. Built-in tags come
  first, and `unsubscribe_url` is now a reserved field key too
  (`reserved_field_name`), so no new field can shadow a built-in tag; a
  field made before this with that key is never filled in as a tag.
- **The check.** A field's tag with no fallback is a warning,
  `merge_tag_no_fallback`, once per tag per place (block field, setting, or
  an html email's markup), since some contacts may have no value; it doesn't
  stop a test or a launch. A built-in tag with no fallback still isn't
  warned about. A tag that is neither built in nor a field's key stays the
  `merge_tag` error, and its message now lists the account's keys (or says
  it has none). The preview's `invalid_merge_tags`, Prepare's `merge_tag`
  problem and the check all compile against the same keys, so the API, the
  CLI and launches agree.
- **Deleting a field in use is refused**: 409 `field_in_use` when the email
  of a draft or scheduled campaign uses its tag, with or without a fallback.
  The message names the emails, and `details` has `key` and `emails` (`id`,
  `name`). The web app's Fields page shows it with its own hint, and the
  CLI's `fields delete` prints it. Emails no draft or scheduled campaign uses
  don't stop the delete; their check then reports the tag as unknown. A
  launched campaign (sending, paused) kept its compiled copy, in which the
  tag stays and fills in as empty, so its fallback shows. The check isn't
  locked against an email saved at the same moment; the check and the launch
  catch that case. Allowing the delete and flagging the emails is the other
  option the ticket named, and an easy switch.
- **A rename keeps the key**, so emails keep working; nothing is rewritten.
- **Previews.** The sample person (Alex Rivera) has no field values, so each
  field's tag shows its fallback or nothing, in the API's preview, the CLI's
  and the HTML editor's live preview. Beyond the ticket, the preview takes
  `contact_id` (the CLI's `email preview --contact <id-or-address>`) to fill
  the tags from one contact instead; the web app doesn't offer that yet.
- **Sends.** A test send takes the values of the contact with the test's
  address, the owner's included when it's a contact, and fallbacks
  otherwise. Campaign copies read `fields` with the contact row the worker
  already reads for each copy, so there is no extra query. A stored
  (launched) template keeps a field's tag by its key.
- **Editors.** The block designer's merge tag menu lists the account's
  fields under "Your fields", after the built-in tags, by name, with the
  same fallback prompt. The HTML editor has no merge tag menu, checks or
  autocomplete of its own; its live preview fills field tags from the sample
  (fallbacks), and a line under the code lists the tags it can use.

## 2026-11-25: Mailchimp merge fields as contact fields (MG-132; reversible defaults)

Follows the owner's ask for MG-130 ("folks should be able to import their
own arbitrary fields") into Mailchimp imports: merge fields beyond first and
last name now come over as MG-130's contact fields, chosen the way MG-131
chooses a CSV's columns, for uploads and connected accounts alike. This
answers the open question "merge fields beyond name" below. What changed:

- **Merge fields are read, not dropped.** The reader keeps every column of
  a members file it doesn't otherwise use (email, names, status, tags,
  groups, opt-in details) as a merge field, in Mailchimp's order, with each
  member's values. An address merge field comes over as one line of text,
  as the connected account's fetch already writes it. Mailchimp's own columns (MEMBER_RATING, LATITUDE, LONGITUDE,
  GMTOFF, DSTOFF, TIMEZONE, CC, REGION, LAST_CHANGED, LEID, EUID, NOTES and
  the UNSUB_ and CLEAN_ columns) are still dropped and listed, now as
  "Mailchimp's own details". They are told apart from merge fields only
  when written in capitals as Mailchimp writes them, so a merge field named
  "Region" is kept; one named exactly "REGION" in an upload is dropped, and
  a connected account's fetch names such a merge field by its name and tag
  so it isn't. An unnamed group column in an upload is now a merge field
  rather than dropped. An audience keeps at most 100 merge fields; the rest
  are dropped and listed.
- **One list for the whole import.** Merge fields of several audiences
  whose names match loosely (case, spaces, underscores, dashes and dots
  ignored, as MG-131 matches headers) are one merge field and fill one
  contact field, named as the first audience names it. A member in two
  audiences takes the first non-blank value, in the audiences' order.
- **Defaults.** A merge field whose name matches a field's name or key
  loosely fills that field. Each other one gets a new field named after it,
  in Mailchimp's order, while the plan's field limit (`contacts.FieldLimit`,
  20) has room; past it, the rest are left out and the preview says how
  many and why (`skip_reason: field_limit`, and `fields.left_out`). One
  whose name can't be a field's (a contact's own column such as Status, or
  an invalid name) is left out with that code instead, and can still be
  made under another name. The person can change any of it: map a merge
  field into an existing field, which works past the limit, make different
  new fields, or leave one out.
- **Values.** Values are cut as MG-131 cuts them (one line, 500
  characters). A contact already in mailgoose takes the chosen merge
  fields' non-blank values too, overwriting what it had, as in a CSV import,
  and is counted in `existing_updated`; a blank never clears a value.
- **Made at confirm, all or nothing.** New fields are made when the import
  is confirmed, in the transaction that queues it, under the account lock,
  exactly as MG-131 makes them; past the limit, a taken name or a refused
  name the confirm is refused (422, same codes) and nothing is made. The
  import keeps its field columns by field id, with the merge field's name
  as the column.
- **The preview is worked out when it's read.** The merge fields, their
  members and up to 3 sample values are stored with the upload; what each
  becomes is worked out again on each read of an unconfirmed upload,
  against the account's fields as they are then. A preview stored before
  this change lists no merge fields, and confirming it keeps none.
- **API and CLI.** The contacts preview carries `merge_fields` (name,
  audiences, members, samples, `custom_field`, `new_field`, `skip_reason`)
  and `fields` (`limit`, `existing`, `new`, `left_out`). Confirm takes
  MG-131's `field_columns` (field key or id to merge field name, `""` to
  leave the field out) and `new_fields` (`[{column, name}]`, column being
  the merge field's name). Without `new_fields` the defaults are made; an
  empty list makes none. There is no separate preview call for a changed
  choice: the web app counts the limit as the person chooses, and confirm
  checks it. `mailgoose import mailchimp` shows the merge fields and what
  each becomes; `confirm` takes `--field key=MERGE` (`key=` leaves it out),
  `--new-field MERGE[=name]` (with any, only those are made) and
  `--no-new-fields`.
- **Web app.** The confirm form has a "Contact fields" section with a menu
  per merge field (Don't import, your fields, New field), the limit and how
  much of it is used, a note when some are left out for the limit, and the
  new-field choice disabled once no room is left. It sends every field it
  knows and exactly the new fields shown, so it imports what was shown.

## 2026-11-24: Import columns to custom fields (MG-131; reversible defaults)

The owner: "And we need to be able to support mapping to those columns in
the import. So if there is that we don't have, a field for, we'd give them
the option to create a new field. with that CSV header." Built on MG-130's
fields and the MG-124 matching step, for uploads and pastes (MG-125) alike.
What changed:

- **Matching by name or key.** A column whose header matches a field's name
  or key, compared the loose way first name is found (case, spaces,
  underscores, dashes and dots ignored), fills that field by default.
  Built-in fields are matched first, so a field named "First" doesn't take a
  first-name column. The API does the same guess when `field_columns` leaves
  a field out, as it does for the built-in columns; the web app sends every
  field it knows, `""` for the unmatched ones, so it imports exactly what was
  shown.
- **Unmatched columns default to Skip** ("Don't import"), with a "Create
  field" button beside each one and a "New field" choice in its menu. A new
  field is named after the header; a column with no header (pasted
  contacts) asks for a name.
- **New fields are made when the import is created, all or nothing**, inside
  the transaction that queues it and under the account lock MG-130's create
  uses, before the worker reads any row. Past the plan's limit
  (`field_limit`, saying how many more can be made), a name or key that's
  taken (`field_exists`, by an existing field or another new one) or a name
  the MG-130 rules refuse (`invalid_field_name`, `reserved_field_name`), the
  import is refused and nothing is made or queued. Unlike the fields API,
  these are 422s, like every other import refusal; the codes are the same.
  The preview reports the same problems in `problem`, and the web app
  disables "Create field" once the limit, counting the new fields already
  chosen, is reached, with a line saying the limit and that a column can
  still go into an existing field.
- **A non-blank cell overwrites an existing value.** An existing contact is
  still not added again (a skipped `exists` row) and keeps its name, status
  and tags, but its custom fields take the row's non-blank values. A blank
  cell sets nothing, so it never clears a value. `existing_updated` counts
  the contacts whose values changed; a contact whose values were already the
  same isn't touched. Beyond the ticket: this only applies to custom fields,
  not to first and last name, which stay as they were.
- **Values are cut, not refused**, the way names are: line breaks become
  spaces and a value is cut to 500 characters, so a long cell never costs a
  contact.
- **A deleted field's column is skipped by the worker.** The import keeps
  its columns by field id (`imports.field_columns`), and each batch looks the
  fields up again, locked, so a field deleted between creating the import and
  the worker reaching a row isn't written and doesn't stop the import. The
  import's `field_columns` leaves it out.
- **API and CLI.** `createImport` and `previewImport` take `field_columns`
  (field key or id to column, `""` to leave out) and `new_fields`
  (`[{column, name}]`, name defaulting to the header); preview columns carry
  `custom_field` and `new_field`; an import carries `field_columns` and
  `existing_updated`. `mailgoose import` and `import preview` take
  `--field key=column` (`key=` leaves it out) and `--new-field
  column[=name]`, both repeatable, and show the mappings.

## 2026-11-24: Custom contact fields (MG-130; reversible defaults)

The owner: "We need to be able to store more headers than just first name,
last name, tags. Like, folks should be able to import their own arbitrary
fields that we store and display on the contacts table." And: "we should
probably limit these to some sensible number, maybe 20? this is a good
upgrade option if we decide to support more." This ticket is the fields
themselves; mapping import columns to them (MG-131) and Mailchimp merge
fields (MG-132) come next. What changed:

- **Text only for now.** A value is one line of text, at most 500
  characters, trimmed; an empty value is no value. No number, date or
  choice types yet.
- **20 fields per account on every plan, held in one per-plan setting.**
  `contacts.FieldLimit(plan)` answers `FreeFieldLimit` or `PaidFieldLimit`,
  both 20, so a higher paid limit can become an upgrade by changing one
  constant. `GET /v1/plan` returns the account's own limit as
  `contact_field_limit`. Field 21 is a 409 `field_limit` naming the limit,
  in the API, the CLI and the web app.
- **Names are 1 to 50 characters on one line**, unique ignoring case. A
  name is the field's label and its export column's header.
- **Keys are worked out from the name**: lower case, each run of anything
  but a to z and 0 to 9 becomes `_`, no `_` at either end, `f_` in front
  when it doesn't start with a letter. Keys are unique per account, so
  "Company size" and "Company-size!" can't both exist. A key can't be a
  contact's own column (`id`, `contact_id`, `email`, `first_name`,
  `last_name`, `status`, `tags`, `source`, `created_at`, `updated_at`,
  `status_changed_at`, `permission_confirmed`) or, beyond the ticket, an
  export column (`signup_form_id`, `signup_at`, `signup_ip`,
  `signup_confirmed_at`), so an export's header reads one way
  (`reserved_field_name`). A name with no a to z letter or digit, such as
  one written only in another script, is refused rather than given a made-up
  key; that's the first default to revisit if it bites.
- **A rename keeps the key and every value**, and a new name follows the
  same rules, reserved keys included. **A delete deletes every value**, in
  the same transaction; a later field with the same key starts empty.
- **Values are stored on the contact, keyed by field key**
  (`contacts.fields`, jsonb), not by field id as the ticket suggested.
  Keys never change, so a rename still rewrites nothing, reads need no
  lookup of the account's fields, and later segment conditions and merge
  tags can name `fields->>'key'` directly. Setting a value locks the field
  row so a delete can't slip between the check and the write.
- **Fields show in the order made**: the Fields page, the contacts table
  (one column each after the built-in ones, in a box that scrolls sideways)
  and the export (one column each after the existing ones).
- **Where fields are managed**: the Fields page, beside Tags in the side
  menu, which says how many of the limit are used and disables adding at the
  limit; values are edited on each contact's page. The API has
  `/v1/contact-fields` and the CLI `mailgoose fields list|create|rename|delete`
  (a field named by id, key or name), plus `--field key=value` on
  `contacts add` and `contacts update` (`key=` clears on update).
- **Out of scope**: segment conditions on fields, merge tags for fields,
  fields on signup forms, and import column mapping (MG-131).

## 2026-11-24: Yearly is chosen at upgrade, with no switch on a running plan (MG-128)

The owner: "shouldn't annual be an offer we just make at the start of the
plan, or whenever a plan change is made? not sure i've ever seen an option to
switch to yearly when on a monthly plan", then "Queue the fix".

- **Monthly or yearly is picked when upgrading** (in the upgrade dialog, or
  with `mailgoose plan upgrade --yearly`), or at a later plan change. A
  running plan has no monthly/yearly switch, in the app or in Stripe's
  customer portal. This confirms the Nov 18 note that switching is cancel
  and start again.
- **The billing page stops saying the portal can switch.** It can't: each
  checkout carries its own price, so Stripe holds no prices to switch
  between. The line now names what the portal does: change the card, see
  invoices, cancel.

## 2026-11-23: Selling the paid plan with one upgrade dialog (MG-126; reversible defaults)

The owner asked for the billing page to "sell the paid plan in the copy",
with an "Upgrade to Pay as you go" button that opens "a clean, well-designed
modal presenting the options and their benefits over the free plan", made
portable "so we can drop upgrade CTAs throughout the app and the upgrade
moment is consistent." What changed:

- **The web app calls the paid plan "Pay as you go".** The ticket's button
  names it, and no earlier entry gave the plan a name. The free plan stays
  "Free plan"; the API, CLI and docs keep "paid". Whether the button reads
  "Upgrade to Pay as you go" or "Upgrade to Paid" is still the owner's
  question; the name is one constant (`planName` in
  `web/src/billing/upgrade.tsx`).
- **One dialog, mounted once in the signed-in layout.** Any page opens it with
  `useUpgrade().open(reason)` or an `<UpgradeButton reason=...>`, which shows
  nothing on the paid plan. It's on the billing page and beside a launch's
  `over_contact_limit` problem, where the reason line says why it opened.
  It's labelled by its heading, keeps focus inside, closes on Escape, Close
  or "Not now", gives focus back to the button that opened it, scrolls on a
  phone, and stacks Monthly and Yearly there.
- **Yearly says "two months free"**, worked out from the two prices (12
  months at the monthly price less the yearly price), and says nothing when
  they save no whole months.
- **No goose in the dialog.** The brand guide keeps the goose for where the
  product introduces itself, "not on every screen", and the dialog is a
  purchase step.
- **The words come from `GET /v1/plan`.** The plan now also answers
  `included_contacts`, `contacts_per_unit`, `free_plan` (contacts, monthly
  credits, daily sends), `paid_sending` (the daily limit a paid account
  starts at and can reach, and `needs_domain` on the shared domain, MG-98)
  and `credit_packs` (the cheapest pack and how many months credits last).
  The web app's plan copy and `mailgoose plan` use them, so a change to a
  limit or price changes the words with it. Neither panel talks of "units"
  any more: the paid panel says what the account is billed and for how many
  contacts.

## 2026-11-23: Pasting contacts into an import (MG-125; reversible defaults)

The owner asked for "a copy/paste flow in import where folks can copy their
contact data in, either comma or tab-delimited format." What changed:

- **The import page offers "Upload a CSV file" or "Paste contacts".** A paste
  goes through the same preview and column matching as a file. An empty or
  blank paste can't continue, and one over 10 MB is refused in the browser.
- **`has_header` on `createImport` and the preview (`--no-header` in the
  CLI)**, default `true`. With `false` the first row is a contact, the columns
  have no headers, and they're named by position: "Column 1", "Column 2" ... in
  the web app, `#1`, `#2` ... in `columns`, as MG-124 already names a blank
  header's column. The email column is then the first one holding an address
  in the first row. An import remembers `has_header`, so the worker reads the
  file the same way.
- **The header guess (`has_header_guess` in the preview).** The first row
  isn't a header when it holds an email address where the email column would
  come from were it the header, or, when no header would name an email
  column, anywhere in the row. The ticket asked for the first half; the
  second covers pasted rows whose address column a header guess can't find.
  The web app ticks "The first row is a header" by the guess, and changing it
  reads the contacts again. The CLI's preview says when the guess and
  `--no-header` disagree.
- **A pasted import keeps no stand-in file name.** `file_name` stays null,
  and the web app shows a CSV import without one as "Pasted contacts"; the
  CLI lists it as "pasted". Contacts piped into the CLI with `-` have no file
  name either, so they show the same way.
- **`#3` always means the third column when there is one**, even when
  another column's header is literally `#3`; such a column is named by its
  own position instead. This replaces MG-124's "when no header is exactly
  `#3`", which could send a blank column's stored name to the wrong column.
  A `#9` beyond the last column still matches a header `#9`.

Each of these is a reversible default for the owner to change.

## 2026-11-23: Checking an import's columns before it runs (MG-124; reversible defaults)

The owner asked for "a matching step to the import where they can confirm
which columns from their CSV data map to which columns in mailgoose". What
changed:

- **`POST /v1/imports/preview` (`mailgoose import preview`)** reads a file the
  way an import would and changes nothing. It returns the separator, the row
  count, each column with its first 3 values and the field it becomes, and the
  problem the import would refuse the file for. A mapping problem, such as no
  email column, is a `problem`, not an error, so the columns can still be
  shown.
- **An empty string in `columns` leaves a field out** (`--map status=` in the
  CLI). Before, the web app's "Not mapped" left the field out of the request,
  and the import then guessed it from common headers anyway. A field that
  isn't sent is still guessed, as before. The ticket said `null`; the
  generated API types can't tell `null` from a missing field, so an empty
  string it is. Email can't be left out.
- **Columns can be named by position, as `#3`** (counting from 1), when no
  header is exactly `#3`. An import stores a column whose header is blank, or
  repeated, by position, so the worker reads the same column the person
  picked. Before, a repeated header always meant its first column.
- **The worker no longer guesses columns.** It reads exactly the columns
  stored when the import was created. That's the same result as before for
  every import, but a skipped field can't come back.
- **The web app's matching step comes from the preview.** It shows one row
  per column of the file, with its first values and a choice of Email, First
  name, Last name, Status, Tags or "Don't import". A field can be on only one
  column, and each change checks the file again. It sends every field, empty
  when not imported, so the import does exactly what was shown. It reads
  semicolon and tab files the way the import does, which the old
  comma-only header reader didn't. Its own header reader (`web/src/csv.ts`) is
  gone.

## 2026-11-23: Tickets are built in Claude Duet again (owner decision, confirmed)

The owner, Nov 23: "ok, i'm kinda missing the autonomy of this old workflow.
let's get the builder queue going back here on duet". The Claude Code builder
on the owner's machine was stopped the same morning.

- A builder thread in Claude Duet works the same queue as before: open issues
  labelled `queued`, in MG order, after any "Build after" issue, skipping
  `owner` and `blocked`. It fixes `changes-requested` PRs before new work and
  checks for an existing PR or branch before starting a ticket.
- Everything else in the Nov 22 entry below stands: one PR per ticket,
  `ready-for-review` once CI is green, the reviewer thread merges, owner-merge
  paths are left for the owner, and the builder never merges its own PR.
- Claude Code on the owner's machine still does the AWS work, and its build
  prompt stays as a fallback.

## 2026-11-23: Sign-in code errors and emails, as built (MG-123; reversible defaults)

An alpha tester read a bad-code answer as a generic login error. A sign-up
waiting for review was not the cause: it signs in normally and sees the review
banner. What changed:

- **`invalid_code` stays one answer** for a wrong, expired, used, replaced or
  locked code, so it still reveals nothing about the address, but now names the
  likely trap: "That code didn't work. Each code works once, for 10 minutes,
  and only the newest one we sent works." (Each code request replaces the
  address's earlier unused code.)
- **Too many wrong codes is `too_many_wrong_codes`** (429 with `Retry-After`),
  apart from `rate_limited`, which stays the code-request and API limit.
- **The web app says how long to wait in whole minutes, rounded up**, from
  `Retry-After` ("Try again in 57 minutes."), for both 429s, and "in an hour"
  when the header is missing. The API's hints keep their seconds for the CLI.
- **A requested sign-in code's email reads "Here's your code to sign in to
  mailgoose."** The "someone tried to sign up with this address" wording is
  only for a sign-up made with an address that already has an active account.
  A pending account still gets its sign-up email. The subject is unchanged.
- **The web code field takes a code with spaces or a dash**; only the digits
  are sent.

## 2026-11-22: Tickets are built in Claude Code on the owner's machine; the reviewer stays in Claude Duet (owner decision, confirmed)

The owner, Nov 22: "Sonnet is perfectly good for all these development tasks,
so it feels a bit overkill and expensive running them all in Duet with opus. I
like the autonomous nature of this, and want to keep a similar flow. Maybe we
remove the "builder" piece, but keep the automated reviewer/merger in duet."
Then, to labelling the queue in GitHub and having the reviewer watch for a
label: "Make both changes".

- The queue lives in GitHub: open issues labelled `queued`, built in MG order,
  each after any issue named in its "Build after" line. `owner` and `blocked`
  issues are skipped.
- A Claude Code session on the owner's machine, on Sonnet, builds them, one PR
  per ticket, and labels each `ready-for-review` once CI is green. It never
  merges.
- The reviewer in Claude Duet checks `ready-for-review` PRs on a schedule and
  merges them, or labels them `changes-requested`, which the builder fixes
  before new work. PRs touching the owner-merge paths are labelled
  `owner-merge` and left for the owner, as before.
- The merge rules in this repository are unchanged.

## 2026-11-22: The free tier is 1,000 contacts and 2,500 credits a month, with a required footer (owner decision, confirmed)

From the free tier research (the "mailgoose free tier" Claude Doc). The owner,
Nov 22, to the four picks it put to him: "Go with all four picks".

- **Free tier:** 1,000 contacts (was 500) and 2,500 credits a month (was
  1,000), at most 1,000 sends a day, and every feature included. Free emails
  carry the required "Sent by mailgoose" footer (MG-119, #275); removing it
  is a paid benefit. No domain is needed, as decided earlier today. This
  replaces the free tier in the Nov 18 pricing decision and in the entry
  below. The limits are ticketed as MG-120 (#277), and the pricing page
  (MG-117, #272) uses them.
- **Paid keeps the free allowance:** paid accounts get the same 2,500 credits a
  month, so upgrading never cuts sends (MG-118, #273, grants whatever the
  free grant is).
- **Forms past the cap:** a free account's forms keep taking signups up to
  1,100 contacts instead of refusing them (409) at the cap, and the account's
  sends are held until it upgrades or is back at 1,000. This replaces "Over
  the free contact limit a signup or a confirmation is refused" (MG-36) for
  forms (MG-120).
- **Footer link:** the footer links to the signup page with `?ref=footer`, so
  signups it brings in can be counted (MG-119).
- **Why these numbers:** Mailchimp and MailerLite both cut free to 250
  contacts this year; 1,000 holds a Mailchimp free user's whole list and stays
  under the $5 plan's 2,500. Modelled at about $0.35 a month per free account,
  and 56% to 48% margin at 1,000 paying customers (5,000 a month would have
  been 36%). The estimates (30% of the allowance used, 4% converting) should
  be checked against beta numbers; raising the allowance later is easy.

## 2026-11-22: The "Sent by mailgoose" footer, as built (MG-119; reversible defaults)

Free accounts' copies end with the wordmark, alt text "Sent by mailgoose",
linked to `PUBLIC_BASE_URL/signup?ref=footer`, and a plain-text line `Sent by
mailgoose: <url>`. Defaults, each easy to change:

- **A slot in every compiled template, filled per copy.** The renderer always
  leaves the footer's place (under the compliance footer, or before `</body>`
  in html emails, after the postal address), and a copy fills it when the
  account is free or a tester at the moment that copy is rendered. So an
  upgrade ends it from the next copy and a plan that ends brings it back, and
  nothing in the email document, the API or the CLI can edit or remove it.
- **Testers carry it** (the ticket's default), on any plan.
- **Test sends and the preview show it**, for the same accounts.
- **The wordmark is `docs/brand/wordmark.png` as is** (1843 by 445, shown at
  96 pixels wide), served at `/assets/brand/v1/` and cached for a year, like
  the social icons; a redrawn one gets `v2`.
- **No base URL, no footer.** Without `PUBLIC_BASE_URL` (local runs) there's
  nothing to link or load, so no footer is rendered.
- **The link is left out of click tracking**, so it isn't a click.
- **Campaigns launched before this change keep the template they were
  launched with** and carry no footer; only campaigns launched afterwards do.
- **The email check doesn't see the footer**: it checks the customer's email.

## 2026-11-22: The free tier's limits, as built (MG-120; reversible defaults)

`FreeContactLimit` 1,000, `FreeMonthlyGrant` 2,500, `FREE_DAILY_SEND_LIMIT`
1,000, and the form overflow, as decided above. Defaults, each easy to change:

- **The overflow is a flat 100** (`contacts.FreeFormOverflow`), for signups
  and double opt-in confirms alike. Imports, the Mailchimp import and the
  API stop at 1,000.
- **The hold is computed, not stored.** A free, non-tester account with more
  than 1,000 counted contacts is "halted" for the dispatcher, a batch and each
  copy's claim (the pause path), so a campaign already sending or scheduled
  waits and goes on by itself once the account is at 1,000 or paid. It isn't
  `sending_paused_at`, so no admin has anything to lift, and test sends still
  work. Launch and confirm refuse with `over_contact_limit`.
- **Not built: the once-only email to the owner when a form takes the account
  over 1,000, and the digest line.** The launch refusal and the account page
  already say it; both need a stored flag and mail, so they're left to a
  follow-up if the owner wants them.
- **The daily cap is applied last in `Limits.ForAccount`** and takes the plan
  from the account row; zero (unset in tests) means no cap.
- **Accounts already holding a grant keep it** to the end of its period; the
  next one is 2,500. No top-up.
- **Tester accounts are untouched**: 500 contacts, 100 copies a day.

## 2026-11-22: The web app's own words, as built (MG-121; reversible defaults)

Every API error the web app shows goes through `webWords` (`web/src/api/hints.ts`),
in `failureFrom` and for each launch problem and form problem. Defaults:

- **One map from code to wording**, as the ticket suggested; where the
  API's message alone says enough the wording is empty (no hint shown).
- **Unmapped hints are dropped when they name the CLI** (a `mailgoose` command,
  a flag or an API route), and kept otherwise. A message naming one has the
  sentence dropped; the few API messages that did are reworded for both.
- **`untested` reads "Send a test and check it looks right before you
  launch."** for both of its messages, with a Send test button beside it that
  sends a test to the account owner, the same as the Send a test step with its
  address left empty.
- **The public signup errors** no longer name commands (`test_mode`,
  `form_code_incomplete`, `form_not_ready`), since anyone filling in a form
  can see them.
- **The test of the API's code list** reads the server's Go sources for the
  codes it builds errors with, since the spec has no list of codes.

## 2026-11-22: The web app speaks in its own words, never CLI commands (owner decision, confirmed)

Asked about the untested-campaign error in the web app, which tells people to
run `mailgoose campaign test <id>`. The owner, Nov 22: "Let's just push them to
send a test, without specifying the CLI. this makes it seem the CLI is the only
way to do it, and i think CLI-specific errors in general are bad practice for
the UI, because the customer profile who uses the UI may get confused by it or
even see it as a bug".

The rule: no text the web app shows, errors and help included, names a CLI
command or flag; it points to the page or control that does the job. The same
goes for public pages (signup forms, confirm and unsubscribe pages). The CLI and
agents keep their command hints. Where the API returns one shared hint, each
surface words it for itself: the API's hints stay as the CLI's, and the web app
maps error codes to its own wording, dropping any CLI hint it has no wording
for. Built in MG-121 (#278), queued.

## 2026-11-22: Free accounts need no domain, and paid accounts keep the free 1,000 credits a month (owner decisions, confirmed)

Asked while ticketing the pricing page (MG-117, #272). The owner, Nov 22:
"Free accounts should not need to verify a domain. We can leave that out",
and "Yes, agreed" to keeping the monthly free credits on paid accounts.

- **No domain needed on the free tier.** The free tier is 500 contacts and
  1,000 credits a month, with no domain requirement. This replaces "sending
  only from a verified domain" (`docs/pricing.md`, and the Nov 18 pricing
  decision below). Where `SHARED_SENDING_DOMAIN` is set, an account without
  a domain sends from the shared domain (MG-85, MG-98, MG-108); it's off in
  prod for now, so the pricing page leaves the domain out rather than promise
  either way.
- **Paid accounts keep the 1,000 free credits a month.** Starting the plan no
  longer ends the monthly free grant, so upgrading never leaves an account
  with nothing to send. This replaces "a live subscription makes the account
  paid (no free grant ...)" (MG-40), "Paid accounts get no free grant"
  (MG-12) and BIL-5's "it then stops getting the monthly free grant". The
  code stopped the grant on a paid plan until MG-118 (built Nov 22: the
  grant no longer looks at the plan; see the MG-118 entry below). Bought credits still last 24 months, and
  the grant still expires at the next grant.

## 2026-11-22: Paid accounts keep the free monthly grant, as built (MG-118)

`getsGrant` now asks only that the account is active, so the grant follows
the anniversary of activation whatever the plan. Defaults, each reversible:

- **Existing paid accounts get the current period's grant** the next time
  their credits are read or changed, since no grant exists for it yet. No
  migration or backfill of earlier periods.
- **Upgrade mid-period changes nothing; cancelling mid-period keeps the
  grant.** One grant a period is still enforced by the existing check.
- **Help text names no number** ("the free monthly credits"), so MG-120's
  change to the amount doesn't touch these wordings. Dashboard and Credits
  page lines read "More free credits arrive <date>" on both plans.
- **Tester accounts** are untouched: they have their own credits (MG-86).

## 2026-11-22: Moving from Mailchimp in the agent guide (MG-78; reversible defaults)

The agent guide (`mailgoose docs`, `docs/api/agent-guide.md`) gains a
"Moving from Mailchimp" section, and `llms.txt` lists it under Guides. These
defaults are each easy to change:

- **One section of the existing guide**, not a guide of its own, so
  `mailgoose docs` stays the one thing an agent reads.
- **The person gets the export and connects the account.** The guide tells
  agents to ask for the export's path and to hand the connect link to the
  person, never to sign in to Mailchimp themselves.
- **The checklist after confirming** is the web app's What's next list:
  verify a domain, check and save the draft forms and swap the embed code,
  fix emails with errors or warnings, send a test.
- **`import mailchimp` itself has examples too**, though command groups
  otherwise need none, so every `import mailchimp` command's `--help` has one.

## 2026-11-22: Judging Mailchimp imports in the admin tools and the digest (MG-77; reversible defaults)

Builder's picks for MG-77, open for the owner to change:

- **No new hold rules.** A Mailchimp import is held, or not, by the same
  rules as any import (CON-6, MG-63); its signals only help a person judge
  it.
- **What's kept.** On confirm, the preview's source, audiences with their
  members by Mailchimp status, opt-in count and newest opt-in are kept on the
  upload's row (`mailchimp_bundles.signals`), since the preview itself is
  cleared. An import confirmed before this shows no signals.
- **`mailgoose admin account`** shows them under each held Mailchimp import:
  file or connected account, audiences, members by status, the cleaned and
  unsubscribed shares (of all members), and the share of subscribed members
  with a Mailchimp opt-in time (of subscribed members), with the newest date.
- **The digest lists every Mailchimp import** confirmed in its 24 hours,
  held or not, so a day with one is never quiet during the beta. An upload
  with no contacts (only emails) isn't listed. A held one is listed under
  held imports too.
- **The ceiling** stays `MAILCHIMP_IMPORT_MAX_CONTACTS` (250,000), refused
  at upload or fetch with `too_many_members`; the message now says to
  contact support to have it raised.

## 2026-11-22: Draft signup forms from a Mailchimp import (MG-76; reversible defaults)

Mailchimp's embedded form code posts to Mailchimp, so confirming an import now
gives each audience with members a mailgoose signup form in its name: email,
first name and last name, double opt-in on, and the `audience: <name>` tag
when the export has more than one audience. The bundle lists them in `forms`;
the web app's import page links them, and the CLI prints their ids (and
`--json` gives the bundle as the API does). These defaults are each easy to
change:

- **Drafts until saved.** A new form is a draft (`draft: true` on the form):
  it takes no signups (its public endpoint answers 403 `form_draft`) and its
  problems list says so, until the customer saves it. Any save does it: the
  web editor's button reads "Save and take signups" and works with nothing
  changed, `PATCH /v1/forms/{id}` with `{}` works, and the CLI has
  `mailgoose form update <id> --live`.
- **Group tags, picked once.** The preview lists each audience's groups as
  the tags they become (`audiences[].groups`); confirming with `form_tags`
  (web: tick boxes; CLI: `--form-tag`) puts each picked group on the form of
  every audience that has it. None are picked by default. A tag that isn't
  one of the audiences' groups is refused (422 `unknown_form_tag`).
- **Mailchimp's double opt-in is shown, not copied.** A bundle fetched over
  OAuth shows each audience's own Mailchimp setting (`double_optin`) beside
  its form; mailgoose's form has double opt-in on either way. An uploaded
  export doesn't carry the setting, so nothing is shown.
- **One form per audience, by name.** A form remembers the audience it was
  made for, matched ignoring case, so importing again finds that form and
  leaves it as it is (`new: false`), saved or renamed or not. A deleted form
  is made again on the next import. An audience with no members gets no form.
- **Success message and button** are the usual defaults; nothing from the
  Mailchimp form's own wording comes over, since neither export nor API
  gives it.

## 2026-11-22: The web app's Mailchimp import page (MG-75; reversible defaults)

`/contacts/import/mailchimp`, linked from the contacts import page and the
getting-started checklist, takes a customer from a Mailchimp export or a
connected account to an import: upload or fetch, the preview in plain words,
confirm, progress, and a list of what to do next. These defaults are each easy
to change:

- **Connecting shows only where it's set up.** `getMailchimpConnection` now
  says `can_connect`, so the page leaves the connect option out where
  `connectMailchimp` would answer `mailchimp_not_configured`, without trying
  it. The CLI says the same and points to the upload.
- **Back from Mailchimp.** The page Mailchimp's sign-in returns to now links
  back to the import page and names the CLI command, so the customer carries
  on where they started.
- **Segments by id.** A fetch's saved segments are typed as Mailchimp's
  segment ids, as in the CLI; mailgoose has no endpoint that lists an
  audience's segments yet.
- **Campaigns.** Confirming defaults to the number of campaigns the upload
  was read with (10), at most the export's campaigns, and can be 1 to 100
  (the API takes no fewer than 1).
- **Permission.** The box reads as the CSV import's first sentence ("Everyone
  in this file has given me permission to email them."); a Mailchimp import
  can't go ahead without it, so there's no unconfirmed fallback to explain.
- **Skipped rows as CSV.** `GET /v1/imports/{id}/skipped-rows/export` (and
  `mailgoose import skipped <id>`) gives every skipped row in one file, with
  the reason in a sentence; the import report links to it, for CSV imports
  too.
- **What's next.** Verify the sending domain, set up signup forms and swap
  the embed code (MG-76's draft forms are listed above it),
  fix each email with errors, and send a test. The steps aren't ticked off.
- **Hold wording.** The CLI's and the page's reasons for a held import now use
  the hold codes the server records (`large_first_import`,
  `invalid_addresses`, `risky_addresses`, `shared_list`,
  `over_contact_limit`); the CLI had older names for three of them.

## 2026-11-22: Fetching from a connected Mailchimp account (MG-74; reversible defaults)

With a connected account, `GET /v1/imports/mailchimp/audiences` lists its
audiences with Mailchimp's member counts and double opt-in setting, and
`POST /v1/imports/mailchimp/fetch` reads the chosen audiences, saved segments
and recent campaigns into a bundle like an uploaded export's, so preview,
confirm and the import are the same. `GET .../fetch/{id}` shows its progress
and, when done, the bundle and its preview. The CLI has
`mailgoose import mailchimp audiences|fetch|fetch-status`; `fetch` waits and
shows the preview unless `--no-wait`. These defaults are each easy to change:

- **Where it runs.** The fetch runs in the API task, not the worker, because
  only the API task holds the Mailchimp app's secret that unseals the token.
  It's a leased job like the email job: a fetch whose task stopped starts
  again from the beginning, up to 3 times.
- **One at a time.** An account has one fetch queued or running at a time
  (409 `fetch_in_progress`), and a fetched bundle counts toward the 3
  unconfirmed bundles an account may keep. Up to 20 audiences and 20 saved
  segments per fetch; campaigns 0 to 100, default 10. A finished fetch is
  kept 7 days.
- **Same as the export.** The fetch writes the files Mailchimp's own export
  has (each status's members CSV per audience, campaign HTML and text,
  `campaigns.csv`) and reads them with the upload's reader, so the upload's
  limits (the import's member cap, 25 MB zipped) and rules apply. Members of
  every status are read 1,000 at a time. Merge fields other than first and
  last name are dropped and listed, as for an upload (since MG-132, Nov 25,
  they come over as contact fields); interest categories
  become group columns; opt-in and confirm times and IPs and GDPR
  permissions come over as the export has them.
- **Tags.** A member's tags are the ones the members endpoint returns, which
  is at most 50 per member. Each chosen saved segment adds a tag
  `segment: <name>` to the members it has at the time of the fetch; it
  doesn't follow later changes, and the preview says so.
- **Templates aren't fetched.** Mailchimp's API gives a user template's name
  but not its HTML, so a fetch counts the account's user templates
  (`templates_not_fetched` in the preview) and points to the account export
  for them. Campaign content is fetched.
- **Mailchimp's limits.** The client keeps to Mailchimp's 10 simultaneous
  connections per account, retries 429 and 5xx up to 5 times with backoff
  (honouring `Retry-After`, at most a minute), and stops on a 401: the
  fetch fails with `mailchimp_access_revoked` and the connection is
  forgotten.
- **The token.** Confirming a fetched bundle forgets the connection at once,
  so the token goes before the import finishes; otherwise it goes after 24
  hours, as MG-73 set, now deleted as soon as anything looks for it and by a
  sweep each minute rather than by the hourly prune. The token exchange with
  Mailchimp's login server follows no redirects, so the client secret can't
  be carried on to another address.

## 2026-11-21: Connecting a Mailchimp account with OAuth (MG-73; reversible defaults)

Customers can connect their Mailchimp account instead of uploading the
export. `POST /v1/imports/mailchimp/connect` answers with a link to
Mailchimp's sign-in page; after they allow access, Mailchimp sends the browser
back to `/oauth/mailchimp/callback`, which stores the connection.
`GET /v1/imports/mailchimp/connection` and `POST .../disconnect` show and
forget it. The CLI has `mailgoose import mailchimp connect|connection|disconnect`.
MG-74 reads the account with it. These defaults are each easy to change:

- **Set up by app secrets.** Connecting needs Gremlin Technologies' Mailchimp
  app: `MAILCHIMP_CLIENT_ID` and `MAILCHIMP_CLIENT_SECRET` in the
  environment's app secret, with the callback above registered with
  Mailchimp. Without them the app runs as before, and `connect` answers 503
  `mailchimp_not_configured`, pointing to the upload.
- **The link.** A connect link works once, for 10 minutes. A new link
  replaces the account's earlier one.
- **Who can finish it.** The callback needs the browser's web session for
  the account that made the link, so a link sent to someone else can't tie
  their Mailchimp to the sender's account. A CLI user signs in to the web app
  in the browser that opens the link.
- **The token.** Mailchimp's tokens don't expire and have no scopes, so
  mailgoose keeps one for at most 24 hours, deletes it on disconnect and once
  the import that read it is done (MG-74), and never shows it in the API,
  logs or errors. It's sealed in Postgres with AES-256-GCM under a key derived
  from the client secret; changing the secret only means connecting again.
- **Read only.** The Mailchimp client makes GET requests only; anything else
  is refused before it leaves the process.
- **Web app.** The web app's Mailchimp page, with a Connect button, comes in
  MG-75. Until then the callback's own page says what happened.

## 2026-11-21: Uploading and confirming a Mailchimp export (MG-72; reversible defaults)

`POST /v1/imports/mailchimp/bundles` takes Mailchimp's export as a
multipart upload (part `file`, with `audience_name` and repeated
`group_columns`), reads it (MG-69) and answers with an upload id and its
preview: audiences by status, the contacts and tags it would make (MG-70),
the emails it would make (MG-71) and the plan it needs. Nothing is imported
until `POST .../{id}/confirm` with `permission_confirmed: true`, which queues
the contacts import (kind `mailchimp`) and the emails. The CLI has
`mailgoose import mailchimp upload|preview|confirm|delete`. These defaults
are each easy to change:

- **Size and memory.** An upload is at most 25 MB; a larger account exports
  each audience on its own. An API task takes in at most two uploads at
  once (a third waits 20 seconds, then gets 503 `uploads_busy`), and reads,
  previews or stores one export at a time, a slot the email job and confirm
  take too; the job keeps only the emails once it has read the file. An
  upload may take 5 minutes to arrive, past the API's usual 30-second read
  timeout. Measured: a 24 MB audience CSV of 222,000 contacts (near the
  250,000 cap) holds about 235 MB live while it's read and previewed, and
  the heap peaked at about 310 MB. The server now sets Go's soft memory
  limit to 80% of the container's (unless `GOMEMLIMIT` is set), so the heap
  stays near what's live; on a 512 MB API task that's about 410 MB.
- **Per account.** An account sends one upload at a time on a task (409
  `upload_in_progress`) and keeps at most 3 unconfirmed uploads (409
  `too_many_uploads`); `DELETE /v1/imports/mailchimp/bundles/{id}`
  (`mailgoose import mailchimp delete`) frees one, and so does confirming.
  So an account holds at most 75 MB of unconfirmed files.
- **Storage.** The file is kept in Postgres (`mailchimp_bundles`), like a CSV
  import's file, with the preview worked out once on upload; `GET` returns
  that stored preview, against the account as it was then. An unconfirmed
  upload is deleted after 7 days; a confirmed one keeps its file until its
  emails are made.
- **Where the emails are made.** A job in the API, not the worker, since only
  the API's task may store images. It carries on where it stopped after a
  restart, and gives up after three tries with an error on the upload.
  Without image storage the emails are still made, keeping their Mailchimp
  image links with a warning each. The job renews its claim every minute
  while it works, and stops if another task has taken it. `MaxImportImages`
  counts per run, so an import that's retried fetches at most three times
  that.
- **An export with no contacts** (only templates or campaigns) can be
  confirmed; it makes emails and no contacts import.
- **Confirming again** answers with the same upload and import. The import's
  idempotency key is the export's own hash unless the request gives one.
- **Import status.** `GET /v1/imports/{id}` gives a Mailchimp import's
  `kind`, its existing-contact counts and `mailchimp` (the upload id and the
  emails made). The status `waiting` and the skip reasons `not_subscribed` and
  `archived` are new in the API, CLI and web app.
- **Stored rows.** A confirm whose contacts would take over 256 MB to store
  is refused (`export_too_large`), well under Postgres's 1 GB for one value;
  a 25 MB zip can unpack to much more. The customer exports the audiences
  one at a time.
- **Templates past the first 100** (MG-71's cap) are listed in the preview's
  `ignored_files` with the reason `too_many_templates`.
- **Waits that won't end.** A waiting import goes on only once the account is
  on the paid plan and isn't a tester, so a tester's never does, and deleting
  contacts on the free plan doesn't restart one. `waiting_note` on the
  import says so, and `POST /v1/imports/{id}/cancel` (`mailgoose import
  cancel`, and a button on the import's page) cancels a waiting import, to
  the new status `cancelled`. Only a waiting import can be cancelled (409
  `import_not_waiting`). What it already imported (its unsubscribed and
  bounced contacts) stays. A cancelled import, like a failed one, doesn't
  count toward the large-first-import check, and its idempotency key can be
  used again.
- **Closing an account** deletes its uploads with the rest of its data.

## 2026-11-21: Reports and segments (M12, MG-111 to MG-116): opens are a normal number (owner, confirmed); three defaults (recommended)

The owner asked for per-campaign reports of opens, clicks and bounces, and
for segments on engagement (did open or click a given email, never opened,
never clicked), built through the usual ticket queue after the Mailchimp
import. The tickets are issues #250 to #255.

- **Opens are shown as a normal number** (the owner, confirmed). Opens come
  from a tracking pixel, and some mail apps load it without anyone reading
  the email (Apple Mail Privacy Protection, some security scanners), so open
  rates run high. The owner's words: "let's de-emphasize the estimate part
  of it." So opens show as a plain count and share, with no "estimated"
  label, everywhere: the campaign list, the report page, `mailgoose campaign
  report`, filters and segments. The reason they run high goes in a quiet
  help line or tooltip at most. Machine opens aren't detected or left out:
  "opened" filters count every recorded open. Clicks remain the reliable
  signal. This replaces the "(estimated)" label from MG-38 and MG-48 (the
  report page entry of 2026-11-19) and REP-1's "labeled as estimated"; MG-111
  makes the change on the report page and in the CLI.
- **How far back "never" looks** (recommended): as far as raw events are kept
  (12 months), over campaigns sent with tracking on that the contact got. A
  contact who got none of those isn't "never opened".
- **Combining conditions** (recommended): every condition must match (AND);
  no OR or nesting at first.
- **When a segment is worked out** (recommended): at launch, or at the send
  time of a scheduled campaign, then fixed, as tag audiences are today.
- **What each rate is a share of** (MG-111, reversible default): open and
  click rates are of the copies delivered; delivered and bounce rates are of
  the copies sent, the usual base for a bounce rate. The report page and
  `mailgoose campaign report` now show opens and clicks as shares of
  delivered too, so they match the campaign list. A campaign that wasn't
  tracked shows dashes for opens and clicks.
- **`opens.estimated` stays in the API** (MG-111, reversible default):
  always true, so older CLIs keep working; nothing shows it any more.
- **Who is behind each number** (MG-112, reversible defaults): the lists
  are opened, not_opened, clicked (optionally one link, by its position),
  not_clicked, bounced, complained and unsubscribed, from
  `GET /v1/campaigns/{id}/report/recipients` and, as CSV,
  `.../report/recipients/export`, `mailgoose campaign report <id> --who`
  and links on the report page. Each row is the contact's email, first and
  last name and id, and when it first happened (none for the not_ lists);
  the CSV's time column is named for the list (`first_opened_at`,
  `bounced_at` and so on). Lists are in the order the copies were queued.
  "Didn't open" and "didn't click" count only copies SES reported
  delivered; "bounced" is hard bounces only, as in the report; a contact
  deleted since the send isn't listed, so a list can be shorter than its
  number. `link` is only for clicked. Open and click lists of an untracked
  campaign answer 422 `tracking_off`; once a campaign's raw events are
  archived (12 months), every list answers 410 `report_archived`. The CLI's
  `--who` prints the whole list; `--csv` writes it as the export does.
- **Engagement filters on the contact list** (MG-113, reversible defaults):
  `opened`, `not_opened`, `clicked` and `not_clicked` take campaign ids
  and repeat, at most 20 campaigns in all; the within-days filters take 1
  to 365. "Got" a campaign means SES reported the copy delivered, so a
  bounced copy is neither opened nor not opened. A contact deleted and
  added again is a new contact with no history, since the old copies lost
  their link to it. A filter naming a campaign that isn't the account's
  answers 422 `unknown_campaign`, one sent with tracking off 422
  `tracking_off`, and one whose events are archived 410 `report_archived`.
  The count is its own endpoint, `GET /v1/contacts/count` (and
  `mailgoose contacts count`), so listing a page doesn't pay for counting
  every match. No new indexes: over 50,000 contacts and 200,000 events each
  filter counts in under 150ms locally.
- **Saved segments** (MG-114, reversible defaults): a segment's conditions
  are tags (the contact needs every one), statuses (the contact's status is
  one of them) and the engagement filters of MG-113; every condition must
  match. At least one condition is needed (422 `no_conditions`), and an
  account keeps up to 100 segments (409 `segment_limit`). Names are 1 to
  100 characters on one line, unique ignoring case. Conditions are stored as
  given, ids lowercased and repeats dropped. Creating or updating checks each
  tag and campaign now (422 `unknown_tag`, `unknown_campaign`,
  `tracking_off`, `report_archived`). Later, a deleted tag or campaign, a
  campaign switched to send without tracking, or one archived after 12
  months shows on the segment as a problem (`valid: false`, `problems` with
  the condition and id), and `GET /v1/segments/{id}/contacts` answers 422
  `segment_invalid` instead of listing; the segment itself stays until it's
  updated or deleted. The contact list of a segment is the contact list's
  order (newest first) and carries `count` on every page. A PATCH with
  `conditions` replaces them whole. `mailgoose segment delete` needs
  `--yes`, as every CLI delete does.
- **Sending to a segment** (MG-115, reversible defaults): a campaign's
  recipients are all contacts, tags, or one segment (`segment_id`), never
  more than one; only subscribed contacts get it, whatever statuses the
  segment names. The segment is worked out when the launch is confirmed and
  fixed in `campaign_recipients`, the segment's row locked meanwhile so its
  conditions can't change under the snapshot. That covers scheduled
  campaigns too: this build keeps "recipients are fixed at launch,
  scheduled campaigns included" (the MG-30 entry), as tag audiences are
  today, and reads "at the send time of a scheduled campaign" in the choice
  above as the confirm that schedules it. Working a scheduled segment out
  at its send time instead would also move its credit reservation and its
  test-mode and tester checks, so it's left for the owner to choose. A
  segment with a problem stops the summary and the confirm with
  `segment_invalid` (the segment's id and its problems). Deleting a segment
  that a draft or scheduled campaign goes to answers 409 `segment_in_use`
  naming the first such campaign; once a campaign is sending or done, the
  segment can be deleted and the campaign shows no segment
  (`recipients.segment` null). A draft may be saved with an invalid segment;
  only launching refuses it. A campaign whose segment is invalid shows no
  `recipient_count`. The web app shows a segment campaign's recipients, and
  its recipient picker waits for MG-116.
- **Web segment builder** (MG-116, reversible defaults): the contacts page
  has a Filters panel with every segment condition (statuses ticked as
  "any of", tags as "all of", and a list of engagement conditions, each
  with its campaign or number of days). The count of matching contacts
  updates a moment after each change; the list itself changes on Search, so
  it doesn't jump while the filters are set. The filters live in the page
  address (`status`, `tag`, `opened` ... repeated), so a filtered list can
  be linked to, and "Save as segment" keeps them; the search box isn't part
  of a segment and the page says so. A condition on one campaign offers
  the account's newest 100 campaigns that launched with tracking on. The
  "in the last N days" and "never" conditions can each be used once, the
  campaign ones many times. A deleted tag or campaign a segment still names
  stays listed so it can be taken off. The Segments page (Marketing, after
  Tags) lists each segment with its count now, read from its contacts with
  `limit=1`, and marks one with a problem "Needs fixing"; a segment's own
  page edits it with the same builder. The campaign form's recipients gain
  "Contacts in a saved segment", with the count and the API's
  `segment_invalid` message. To carry several tags and statuses, the
  contact list, count and export now take `tag_id` and `status` more than
  once (the contact needs every tag and any one of the statuses, as a
  segment's do), and `mailgoose contacts list|count|export` take `--tag` and
  `--status` more than once. One value works as before.

## 2026-11-21: Social icons (MG-109; reversible defaults)

Asked for by the owner: social links that look like the big builders',
with the networks' logos instead of plain text links. This replaces MG-21's
"social links render as text".

- **The icons are ours to serve.** PNGs drawn from Font Awesome Free's
  brand glyphs (CC BY 4.0, attribution in `internal/socialicons/README.md`),
  96 pixels so they're sharp at twice their size, committed and served by
  the API at `PUBLIC_BASE_URL/assets/social/v1/<color>/<network>.png`,
  cached for a year. A redraw goes in a new version folder, so sent emails
  keep their icons. No third-party CDN. Without `PUBLIC_BASE_URL` the
  renderer falls back to text links.
- **Fields.** `display` (`icons`, `icons_and_text`, `text`; default
  icons), `color` (`brand`, `dark`, `light`; default brand), `size` (32, 40
  or 48 pixels; default 32), `spacing` (0 to 48; default 12), `layout`
  (`horizontal`, wrapping on phones, or `vertical`) and an optional
  `label` per link (shown with names and used as alt text; default the
  network's name). Blocks saved before read with these defaults.
- **Narrower than the issue first proposed, for the networks' brand
  rules.** Read on each network's own brand page (Nov 21): LinkedIn forbids
  putting its logo in a circle, Bluesky forbids combining its logo with other
  design elements, Facebook's logo is already a circle and allows only its
  blue or white, X only black or white, and only Instagram allows gray. So
  there's no `icon_style` (no circles or outlines drawn around logos), no
  gray, `dark` keeps Facebook blue, and the smallest size is 32 pixels
  (Instagram asks for at least 29). Sizes are pixel numbers rather than
  small/medium/large.
- **Open question for the owner: TikTok, YouTube and Threads.** Their
  brand pages didn't load or don't say whether a logo may link to a profile
  in an email; TikTok's developer pages restrict logo use. The icons ship
  for all three (it's how every email builder shows them), but if the owner
  wants to be strict, they can fall back to text for those three.
- **Open question for the owner: circles, outlines and gray.** The owner
  asked for something like Mailchimp's, which offers circles, outlines and
  gray icons. Offer those for the networks whose brand rules allow them?
  (Default: no; logos only, in brand, dark or white, at 32 to 48 pixels.
  MG-109.)
- **Outlook on Windows** gets a table around the icons (it ignores inline
  blocks), so it doesn't wrap; everywhere else they wrap on narrow screens.

## 2026-11-21: Column layouts (MG-110; reversible defaults)

Asked for by the owner: drop in column layouts the way other builders do,
not only a two-column row. This widens DES-2's "two-column row" to these
layouts, and DES-2 in `docs/mvp-requirements.md` now says so.

- **Layouts.** A columns block has a `layout`: `1`, `1:1`, `1:1:1`,
  `1:1:1:1`, `1:2`, `2:1`, `1:3` or `3:1`, each number a column's share
  of the width. A block without one reads as `1:1`, so every saved email
  keeps working. Columns still can't hold columns.
- **Adding one.** Given a layout and no columns, the API makes that many
  empty columns. The designer's palette has a Columns section with a tile
  per layout; the CLI takes `--type columns --layout 1:2`.
- **Changing the layout** (`fields.layout` on update, a picker in the
  designer's properties, `--layout` in the CLI) adds empty columns on the
  right when going to more, and drops right-hand columns only when they are
  empty. If one still holds blocks the change is refused with a message
  saying which column; nothing is ever dropped silently.
- **Rendering.** Columns are table cells with pixel widths split by the
  layout's ratio (the last column takes any rounding remainder), so Outlook
  gets fixed widths, and they still stack full width on phones.
- **Numbering.** `column` positions count from 0, the leftmost, up to 3.

## 2026-11-21: Turning Mailchimp templates and campaigns into HTML emails (MG-71; reversible defaults)

`mailchimp.PlanEmails` lists the emails an export would make, with each
one's errors and warnings, and fetches and writes nothing.
`mailchimp.EmailImporter.Import` makes them, copying Mailchimp-hosted images
into the account's image storage. The API and CLI come in MG-72. Each email
is made even when its checks fail; only a failure to store one stops the
import. These defaults are each easy to change:

- **Which emails.** The first 100 templates in file order, and the newest 10
  campaigns (the customer can choose up to 100), newest first by send date,
  then those with no date in reverse file order. `TemplatesLeftOut` lists
  the templates past 100, so the preview can name them; the cap keeps one
  export from making an unbounded number of emails. A campaign is named by its title, else
  its subject, else its file name; a template by its file name.
- **Merge tags.** `*|FNAME|*`, `*|LNAME|*`, `*|EMAIL|*` and `*|UNSUB|*`
  become `{{first_name}}`, `{{last_name}}`, `{{email}}` and
  `{{unsubscribe_url}}`. `*|MC:SUBJECT|*` and `*|MC_PREVIEW_TEXT|*` become
  the subject and preview text. The postal address tags are taken out
  quietly, since mailgoose adds the account's address. Any other tag is
  taken out with a warning (`mailchimp_tag_removed`), once per tag. (Since
  MG-134, Nov 25, a tag that matches a contact field becomes its tag.)
- **Conditional blocks** (`*|IF:...|*`, `*|INTERESTED:...|*`) are left as
  written with one error (`mailchimp_conditional`) at the first, since
  mailgoose has none and only the customer knows which part to keep.
- **The email checks now refuse Mailchimp merge tags.** Any `*|...|*` left in
  an HTML email is a new error, `mailchimp_merge_tag`, so a converted email
  can't go out with tags readers would see as written. This applies to all
  HTML emails, saved by any route.
- **Mailchimp editor attributes** (`mc:edit`, `mc:repeatable`,
  `mc:hideable`) are removed.
- **Images.** Images on `mcusercontent.com` (and its subdomains) and
  `gallery.mailchimp.com`, in `src`, `background` and CSS `url()`, are
  fetched over https only, from public addresses, at most 5 MB, and relinked.
  Each is fetched once per import, and one import fetches at most 1,000
  (the account limit). None is fetched for an email too large to keep,
  once the account reaches its 1,000-image limit, or where image storage
  isn't set up. One that isn't copied keeps its Mailchimp link with a
  warning (`image_not_copied`) that says why; an email gets at most 10 of
  these for single images, then one for each reason that counts the rest.
  Images on other hosts are left alone.
- **Empty links.** A removed merge tag that was a link's whole address
  (`*|ARCHIVE|*`, `*|UPDATE_PROFILE|*`, `*|FORWARD|*`) leaves `href=""`; its
  warning says the link was left empty.
- **Tracking links** through `list-manage.com` are kept, with one warning
  that counts them (`mailchimp_tracking_link`), since their target can't be
  read without following them.
- **Too large.** HTML over the 500 KB an email holds makes an empty email
  with a `too_large` error. Invalid UTF-8 is replaced, and subjects and
  preview text are cut to 200 characters on one line.

## 2026-11-21: Staging sends at 94% of the configured rate, so the send pool isn't built (MG-91 part 2; decided by the ticket's threshold)

The owner measured send throughput on staging with part 1's runbook (see
"Send throughput is measured per batch" below), with the SES mailbox
simulator only, on 2026-11-21 from 20:44:49 to 20:46:16 UTC, at commit
c5f66ca. `SEND_RATE_PER_SECOND` was 10; SES's `MaxSendRate` was 14 with
production access on, so SES didn't cap the run. Two campaigns of 200 copies
each went to the tag `throughput-test`: 400 copies in four batches of 100.

- **Overall:** 400 copies over 42.5 seconds of sending, 9.41 a second, which
  is 94% of the rate. No batches overlapped.
- **Per batch:** 8.41, 9.59, 9.87 and 9.96 a second. The slowest was 84%;
  none was under 80%. The first campaign's first batch was the slowest,
  perhaps warm-up; one run can't show.
- **Per campaign, end to end:** 8.95 a second (22.3 seconds) and 9.90 a
  second (20.2 seconds). A campaign's two batches were about 0.03 seconds
  apart; launch to the first batch took about 2.2 seconds (the dispatcher's
  tick and the queue receive).
- **Outcome:** both campaigns reached `sent` with 200 delivered each, and no
  skipped or failed copies, bounces, complaints, SES throttles or
  `retry_later`.

**Decision:** the pool (step 2) was to be built only if the measured rate
was well under `SEND_RATE_PER_SECOND`, which the runbook put at under 80%.
It's at 94%, so the pool isn't built and MG-91 is closed: one copy at a
time keeps up with the pace limit. Measure again (the tag and its 200
simulator contacts are kept on staging) if `SEND_RATE_PER_SECOND` goes up,
the send path gains round trips, or the Throughput line in `mailgoose admin
deliverability` falls well under the rate.

The same run showed that the deliverability report's "OVER WARNING: ..."
line read like an alert when no account was over the early warning; it was
the legend. It now says how many of the accounts shown are over it, and says
so when none are.

## 2026-11-21: Turning a Mailchimp export into contacts (MG-70; reversible defaults)

`contacts.PreviewMailchimpImport` says what importing a bundle (MG-69) would
do and writes nothing. `contacts.CreateMailchimpImport`, with the permission
box ticked, queues it as an import of kind `mailchimp`, which the import
worker runs like a CSV import: in batches of 1,000, resumable after a stop,
with the same holds and skip report. The API and CLI come in MG-72. This uses
the open Mailchimp decisions' defaults (1, 2, 3, 4, 6 and 7, below) and adds
these, each easy to change:

- **Statuses.** subscribed stays subscribed, with no confirmation email.
  pending becomes unconfirmed, with no email sent. unsubscribed stays
  unsubscribed, and cleaned becomes bounced. A member whose GDPR permissions
  refuse email marketing comes in unsubscribed. Non-subscribed
  (transactional) and archived members are skipped (`not_subscribed`,
  `archived`).
- **One row per address.** An address in several audiences takes the
  strictest status: cleaned, then unsubscribed, then subscribed, then
  pending. Its tags are every audience's tags, its groups as
  `Category: Group`, and `audience: <name>` for each audience when the
  export has more than one. Names come from the first member that has them.
  A tag name with a comma or line break, or longer than 50 characters, is
  renamed and listed in the preview. More than 1,000 different tags refuses
  the export (`too_many_tags`).
- **Contacts already here** only gain tags. One that's subscribed or
  unconfirmed is unsubscribed or bounced when Mailchimp says so; one that
  unsubscribed, bounced or complained is never put back on the list. An
  address on the suppression list (a deleted contact) is skipped
  (`suppressed`).
- **Consent.** Each new contact's consent record has list source `export`
  ("Mailchimp"), the file name and, for up to 20 of its audiences, its
  Mailchimp status, opt-in and confirm times and IPs, and GDPR permissions,
  as written.
- **Over the limit.** Suppressions import first. When the subscribed part
  would take a capped account (free, or a tester) past its contact limit, the
  import stops with status `waiting`, held for review as
  `over_contact_limit`, and nothing of that part imported, rather than the
  first 500. It carries on by itself once the account is on the paid plan and
  isn't a tester. Its contacts then stay held until an admin approves, like
  a CSV import over the limit. The preview shows the plan needed and its
  price.
- **Holds.** The list checks (MG-63) look at the addresses that would get
  campaigns and at the rows that aren't addresses. A first import of more
  than 2,000 such addresses is held, as for a CSV.
- **Confirming twice.** An idempotency key, by default the hash of the
  merged rows, makes a second confirm return the import already made. The
  same key for a different export is refused (`idempotency_key_reused`), and
  a failed import frees its key.
- **Skip report.** Skipped rows are listed with the Mailchimp file and row
  they came from. Rows the reader skipped past its first 1,000 per audience
  are counted as `invalid_row` but not listed.
- **Speed.** 100,000 members import in about a minute locally (without
  `-race`), well under the ticket's five minutes. The test runs only with
  `MAILGOOSE_SLOW_TESTS=1`.

## 2026-11-21: Reading Mailchimp's exports (MG-69; reversible defaults)

Picked while building the reader, `internal/mailchimp`. Mailchimp's public
help pages name the columns and kinds of file in its exports, but not exact
file names, how tags and groups are separated, or timestamp layouts, so these
are our reading of them. Each is easy to change, and the synthetic fixtures
should be checked against a real export when one is available.

- **What it reads.** The account export ZIP, an audience export ZIP or one
  audience CSV. An account export's reports, gallery, ecommerce, SMS, events
  and appointments folders are ignored and listed, never read.
- **Status from the file's name.** A member file's status comes from the
  word in its name (subscribed, unsubscribed, cleaned, nonsubscribed or
  transactional, archived, pending), or from a status column when it has
  one. A single CSV whose name and columns don't say is refused
  (`unknown_status`), rather than guessed as subscribed.
- **Audience names.** An account export's audience is the folder its files
  are in. An audience export or a single CSV doesn't name its audience, so
  the caller names it (default "Mailchimp").
- **Groups are named, not guessed.** A CSV doesn't say which columns are
  group categories and which are merge fields, so the reader reads as groups
  only the columns the caller names; any other column is dropped and listed
  (decision 6). Since MG-132 (Nov 25), any other column is a merge field. MG-72 lets the customer name them.
- **Tags and groups** are split on commas, each name optionally in double
  quotes so it can hold a comma.
- **GDPR permissions.** A column named for marketing permissions, or
  starting "GDPR", lists the permissions a member granted. A member refuses
  email marketing only when that column has a value with no email
  permission in it; a blank cell is no information, not a refusal.
- **Timestamps** are read in several common layouts as UTC; one in a layout
  the reader doesn't know is kept as written, unparsed.
- **Size.** The 1 GB limit counts the bytes of the files the reader uses, so
  a large gallery folder doesn't refuse an export. A template or campaign
  file over 5 MB is listed as too large rather than read.
  `MAILCHIMP_IMPORT_MAX_CONTACTS` (default 250,000) caps members across the
  whole export (decision 4).
- **Other limits.** A member file with more than 1,000 columns, or an
  audience whose files have more than 1,000 different columns between them,
  is refused (`too_many_columns`); Mailchimp allows about 80 merge fields.
  Only the first 1,000 skipped rows of an audience are listed, with every
  skipped row counted by reason. A tags, group or permission cell keeps at
  most 500 names, and the member is marked when some were left out.

## 2026-11-21: A no-domain account's missing From is its sign-in address (MG-108, owner decision; the details are reversible defaults)

From the MG-85 staging check: with `SHARED_SENDING_DOMAIN` set, an account
with no verified domain could already send from the shared domain with its
owner's sign-in address as the From, but an email with no From, on an
account with no default From, was refused with `missing_from` and a hint
that didn't mention it. The owner said yes on Nov 21: there, a missing From
defaults to the owner's sign-in address. The mail goes from `<sending
slug>@<shared domain>` under the account's name (MG-98), with the sign-in
address as Reply-To, exactly as when that address is set.

- **One place.** `senders.Resolver` applies it (`DefaultFrom`, and
  `Resolve` with an empty From), so test sends, launches, the email check,
  form confirmation emails and a form's `no_verified_from` problem agree.
  Shared sending off, or an account with a verified domain: no default, and
  a missing From is still `missing_from` (and still stops a double opt-in
  form).
- **Worked out when the From is read, not stored.** `from_email` stays null
  on the account and the email, so adding a domain or turning shared
  sending off takes effect at the next read. A launch
  keeps the From it was confirmed with, as for any From.
- **Said.** The test-send answer and the launch summary gain `default_from`
  (true when the default was used; `from`, `reply_to` and `sender` already
  name the shared address and the sign-in address). The account answer
  gains `default_from_email`: the sign-in address when the default applies,
  null otherwise. The CLI's `campaign test` and launch summary print "No
  From is set on the email or the account, so it goes as your sign-in
  address, ..." with how to set one, above the shared-domain nudge, and
  `account get` shows the empty From as going as the sign-in address. The
  email check's `shared_domain` warning starts with the same sentence.
- **Web app.** The Settings page's empty Default From address shows the
  sign-in address as its placeholder, with a note under it; the test result
  and the launch summary's shared-domain note say no From is set, linking
  to Settings. The designer's own From field is unchanged.
- **Unchanged:** an explicit From or Reply-To is resolved and checked as
  before (MG-85); the email's own From name is still never used on the
  shared domain; no migration.

## 2026-11-21: Launch settings in Terraform, two SES alarms and a stricter system DMARC (MG-93, from the architecture review; details are reversible defaults)

The settings prod changes at launch had no Terraform variable, so launch day
would have meant a rushed `infra/` change. Nothing alarmed on SES sends
nearing the platform cap (MG-87), or on SES saying "not now" for a long time,
which is how a paused or suspended SES account shows since MG-87.

- **`app_settings`** (`map(string)`) on `modules/stack`, set as environment
  variables on the API and worker. Each root sets `NEW_ACCOUNTS_TEST_MODE`,
  `SIGNUP_REVIEW`, `ABUSE_EMAIL`, `SEND_RATE_PER_SECOND`,
  `ACCOUNT_DAILY_SEND_LIMIT` and `PLATFORM_DAILY_SEND_LIMIT` explicitly, at
  the app's defaults (test mode `on`, review `all`, `abuse@` the system
  sending domain, 10 a second, 10,000 and 45,000). Prod's comments mark what
  changes at launch: test mode `off`; review stays `all` for the launch
  month, then `flagged`. Those launch values are still the owner's to set.
- **Plain settings only (reversible default):** the map can't set a name
  Terraform already sets (the database, queues, SES, URLs,
  `OPS_ALERT_EMAIL`, images, `APP_SECRETS_JSON`), and names with `SECRET`,
  `PASSWORD`, `TOKEN` or ending in `_KEY` are refused, since secrets go in
  `<env>/app`. Terraform's own values win anyway.
- **SES sends alarm** (`<env>-ses-daily-sends`): SES's account-wide `Send`
  count summed over CloudWatch's one-day period, at 80% of
  `PLATFORM_DAILY_SEND_LIMIT` (36,000), or of SES's quota
  (`ses_daily_quota`, 50,000) when the cap is 0. It's on the environment
  with `ses_reputation_alarms` (staging until prod runs). It counts all of
  SES's mail, so it can fire a little early, which is the safe side.
  CloudWatch's day may not line up with SES's rolling 24 hours, so it's an
  early warning; the cap is the hard stop.
- **Retry-later alarm** (`<env>-ses-retry-later`, each environment): a log
  metric filter on the worker's WARN line "the mail provider asked to retry
  later; the batch's unsent copies wait", alarming when lines show up in
  every 5 minutes for 30 minutes. The filter matches the message exactly, so
  a change to that line in `internal/sending/pipeline.go` needs the same
  change in `modules/monitoring`.
- **DMARC:** `dmarc_policy` on the stack sets the system sending domain's
  policy. Prod's `mail.mailgoose.app` is `quarantine`, since it carries only
  mailgoose's own mail; staging stays `none`. The shared sending domain has
  its own policy, `none`, until its reports are clean.
- **Cost:** two more alarms on staging (daily sends and retry later), one
  on prod while its reputation alarms are off, and one log metric in each,
  about $0.10 a month apiece past CloudWatch's free tier.
- **Not here:** reading SES's real quota from `GetAccount` instead of a
  configured number (app code), and the prod deploy route, which belongs
  with the account split (MG-99).

## 2026-11-21: Terraform keeps old ECS task definition revisions (MG-102; reversible default)

An apply that changed the API or worker task definition replaced it and
deregistered the old revision (the staging API's `:5` went this way during
the MG-85 apply), which removed the revision a rollback would point at.

- **`skip_destroy = true`** on `aws_ecs_task_definition.this`
  (`infra/modules/service`), for both services in both environments. On a
  replace, Terraform registers the new revision and only forgets the old one,
  which stays registered. Inactive revisions cost nothing.
- **Rollback** is pointing a service at an earlier revision by hand, or
  redeploying an older image; `infra/README.md`, "Rolling back to an earlier
  revision", has the commands.
- **Not done:** no automatic clean-up of old revisions. To undo, remove the
  line and apply; revisions kept until then stay until deregistered by hand.

## 2026-11-21: `.goreleaser.yaml` waits for the owner's merge too (owner decision)

The owner said yes on Nov 21 to adding `.goreleaser.yaml` to the files only
the owner merges. It decides which CLI builds ship and where they are
published (GitHub Releases on mailgoose-public, the Homebrew tap, the AUR),
alongside the release workflow in `.github/workflows/`, which the owner
already merges.

- **Owner-merge paths now:** `infra/`, `.github/workflows/`, `scripts/ci/`,
  the `Dockerfile`, the `Makefile`, `compose.yaml` and `.goreleaser.yaml`.
  The reviewer still reviews those PRs and leaves them for the owner.
- `CLAUDE.md`, `docs/mvp-tickets.md` and `docs/releasing.md` say so.

## 2026-11-21: An ended tester's batches already on the send queue send nothing (MG-107, bug fix; reversible defaults)

When a tester account's period ends (`tester_until` passed, MG-86), the
dispatcher holds its copies like a paused account's, but batches already on
the send queue still went out, because the worker checked only the pause and
the suspension when it started a batch and when it claimed each copy. That
was up to 10 batches per campaign (MG-89), within the tester's 100-a-day
limit. `mailgoose admin account` and `admin find` also showed an ended
tester as "Sending: on". The details below are reversible defaults.

- **The worker treats an ended tester like a paused account.** The
  dispatcher, a worker starting a batch and the claim of each copy now use
  one check (paused, suspended, or a tester whose `tester_until` has come,
  by the same clock). A batch claimed after the end sends nothing and its
  rows are handed back unsent, waiting as for a pause; a period that ends
  partway through a batch stops it before its next copy, as a pause
  mid-batch does. Nothing is skipped or failed, and no credits move: when
  an admin extends the period (`mailgoose admin tester grant`), the
  dispatcher batches the rest again and each copy still goes out once.
  Revoking it puts the account in test mode, whose own rule (MG-80) then
  skips copies to anyone but its test addresses.
- **Admin views.** `mailgoose admin account` shows an ended tester as
  "Sending: OFF: the tester period ended <date>", pointing to `tester
  grant`, and `admin find` shows "off: tester ended <date>" in its SENDING
  column. A pause or a suspension is still shown first. For this the admin
  account summary (`GET /v1/admin/accounts` and every admin account answer)
  gains `tester_until`, null when the account isn't a tester.
- **Unchanged:** launches and test sends were already refused at the end
  (`tester_limit`), the customer's banner and `mailgoose account get`
  already said it had ended, and no migration is needed.

## 2026-11-21: A rejected sign-up stays held after its suspension is lifted (MG-106, bug fix; reversible defaults)

Only a waiting review held back launches and forms (MG-66), so after
`mailgoose admin reject-signup` and then `mailgoose admin unsuspend` the
account launched campaigns and took form signups as if it had been
approved, while `mailgoose admin tester grant` already refused it with
`signup_not_approved`. The two now agree. The details below are reversible
defaults.

- **A rejected review holds the account back like a waiting one**, whatever
  the suspension state: launches are refused with the problem
  `signup_rejected` ("This account's sign-up review was rejected ...", at
  the summary and again at the confirm), and forms answer 403
  `form_closed`, storing nothing and sending nothing. While the account is
  also suspended, only `account_suspended` is reported, as before.
- **Test mode** (MG-80) is treated as for a waiting review: a rejected
  account in test mode may still launch to its confirmed test addresses and
  take their form signups, since it reaches no one else. Test sends work as
  for a waiting account.
- **`unsuspend` doesn't approve.** It leaves the review rejected, and the CLI
  says so and points to `mailgoose admin approve-signup`; the admin log
  records `signup_review: rejected` on the unsuspend.
- **`approve-signup` takes a rejected sign-up too**, not only a waiting one,
  and records what the review was (`review_was`). It doesn't lift a
  suspension: approving one that's still suspended leaves it suspended, and
  the CLI points to `unsuspend`. `reject-signup` still takes only a waiting
  review. Approving one that's already approved still answers 409
  `signup_not_waiting`.
- **Unchanged:** the web app's review banner and `in_review` on the session
  still mean waiting only; a rejected account that's been unsuspended sees
  the reason when it tries to launch. Nothing is migrated: rows already
  rejected are read the new way.

## 2026-11-21: Only test copies that may have gone count toward the day's tests (MG-101, bug fix; the details are reversible defaults)

`reserveTests` counted every copy of a test toward the 50 a day (MG-29)
before any was sent, and nothing gave a place back: a copy the send guard
refused (`mail.ErrNotThisEnvironment`), one SES rejected or throttled, and
the copies after it, which weren't tried, all counted. Refusals before the
reservation (an unverified From, a recipient not allowed, test mode, a
suppressed address, an unsafe link) never counted. This replaces MG-29's
"a test that fails at the mail provider still counts".

- **What gives its place back.** A copy that certainly didn't go
  (`mail.NotSent`): the guard refused it, the provider asked to retry later
  (`ErrRetryLater`, MG-87; tests don't wait, so it's refused), or the
  provider rejected it (`mail.ErrRejected`: an SES client error, or an
  invalid message). The copies after a failed one always give theirs back.
- **What still counts.** A copy with no answer (a timeout, a server fault,
  any error not marked), since it may have gone, so retries can't get
  round the limit with mail that went. Copies before the failure went.
- **Race-safe.** Places are still reserved under the account row's lock and
  given back by deleting their rows afterwards, so tests at once can't pass
  the limit; a place given back is free for the next test. A tester's
  credits (MG-86) count the same rows, so they come back too.
- **Said.** `test_send_failed` has `details.address` and `details.counted`,
  and its hint says whether the copy counts.

## 2026-11-21: The unverified-From error says the fixes where it's read (MG-100; the wording is a reversible default)

A test or launch whose From was on no verified domain and wasn't a verified
sender (MG-85) gave a hint of CLI commands only, which the web app showed as
it was. It never said that the owner's own sign-in address sends from the
shared domain as it is, or that the web app has a Sender addresses page.

- **The problem carries details.** `unverified_from` in a `not_ready` answer
  now has `from_email` (the From) and `shared_sending` (true when
  `SHARED_SENDING_DOMAIN` is set). The message stays neutral, naming no
  command.
- **The hint, read by the CLI and agents,** names `mailgoose
  sender-addresses add` and `mailgoose domain add` with their API routes
  (`POST /v1/sender-addresses`, `POST /v1/domains`) and, with shared
  sending on, says the sign-in address works as it is. With it off, it names
  only the domain fixes, as before.
- **The web app words its own** from the code and details: with shared
  sending on, it names the signed-in owner's address as working as it is,
  links to Sender addresses and to Domains; off, it links to Domains only.
  An `unverified_from` without the details still shows the API's message
  and hint.
- **The email check's message** (shared sending on) also says the sign-in
  address sends as it is. Its web rendering has no links yet.

## 2026-11-21: A sending pause takes over the past-due pause, so the payment doesn't lift it (MG-105, bug fix; reversible defaults)

When an account was already paused for its plan's payment (code
`subscription_past_due`) and a sending pause landed on it, the account kept
the billing reason and code. The new pause was still logged and counted
toward suspension, but when the payment went through billing saw a
past-due pause and lifted the whole pause, so a complaints or bounce pause
was lifted with nobody looking. Until then, launches showed only the
past-due message.

- **A pause landing on a past-due pause takes it over.** Its reason
  replaces the billing one and the code goes, so the payment going through
  no longer lifts it; someone has to (`mailgoose admin unpause`). This
  holds for every automatic sending pause, all through `pauseAccount`
  (`internal/sending/health.go`): a campaign's complaints or hard bounces
  (and a slice's, and a tester's stricter limits), the account-level pause
  on the last 30 days (MG-88, whose check now treats a past-due pause as
  not paused), and the third throttle (MG-61); and for the unsafe-link
  pause at launch (MG-64, `linkrisk.go`), which before did nothing on a
  paused account and now takes over a past-due pause, logs it and sends
  its alert. Any other existing pause (a person's, or an earlier sending
  pause) keeps its reason as before.
- **A person's pause too.** `mailgoose admin pause` already replaced the
  reason and cleared the code, so a payment never lifted it; that's now
  tested.
- **A payment lifts only a pause still coded as past due**, as before. The
  reverse order was already right: a payment going past due during another
  pause doesn't replace it (billing pauses only an unpaused account), and
  the payment then leaves it alone.
- **The payment is still shown as owed.** The past-due state stays on the
  subscription, so the web app's "paused for an unpaid fee" banner and
  `mailgoose plan get` still say so. A launch refused for another pause now
  also lists `subscription_past_due` after `account_paused` while the
  subscription is `past_due` or `unpaid`, saying that sending stays paused
  for that other reason after the payment goes through. An admin unpause
  while the payment is still owed puts the past-due pause back, as before.
- **Nothing is rewritten.** Accounts paused before this keep their reason
  and code; an account whose sending pause was hidden under a past-due one
  and already lifted by a payment isn't paused again.
## 2026-11-21: Table sizes in the CLI and the daily digest (MG-95; details are reversible defaults)

Every copy sent is one `campaign_recipients` row and one or two
`send_events` rows, kept 12 months, so those two tables are the first
growth cost (RDS storage, then the 30-day account queries), and nothing
showed how big they were. The details below were picked while building it
and are easy to change.

- **Where.** `mailgoose admin storage` (`GET /v1/admin/storage`, admins
  only): `campaign_recipients` and `send_events` first, then the largest
  other tables by size, 10 in all by default (`--limit` 1 to 50). `total`
  and `total_bytes` count every table in the schema.
- **What.** Size is `pg_total_relation_size` (the table with its indexes
  and TOAST). Rows are the planner's estimate, `pg_class.reltuples`, shown
  as an estimate; it's null ("not analysed") for a table never analysed
  (reltuples -1). No exact `count(*)`: on these tables it would read
  millions of rows.
- **History.** A new table, `table_size_snapshots` (migration 00045), gets
  every table's size and row estimate once a UTC day, written by the daily
  digest job in the transaction that claims the day, quiet day or not.
  Rows older than 8 weeks are deleted by the same job. So history exists
  only where the digest job runs (`OPS_ALERT_EMAIL` set).
- **The change over 7 days** is today's size less the size recorded on the
  UTC day exactly 7 days before. With no row from that day (the first week,
  or a day the job didn't run), the command shows "-", the API null, and
  the digest says "no size from 7 days ago to compare" rather than a
  number from another day.
- **The digest line** is the last line of the digest, one line for both
  tables: "Storage: campaign_recipients 1.2 GB (+80 MB in 7 days),
  send_events 640 MB (...)". It doesn't make a quiet day's digest go.
- **Not here:** the NAT gateway's per-GB cost on SES calls in prod and the
  SES interface endpoint as the switch past a few million sends a month
  belong in `infra/README.md`'s cost notes, which the owner merges, so they
  go with MG-93 or MG-99.

## 2026-11-21: Send throughput is measured per batch; the send pool waits for staging's numbers (MG-91 part 1; details are reversible defaults)

A worker takes one send message at a time (`MaxMessages: 1`) and
`HandleBatch` sends its rows one after another: claim, pace slot, SES call,
update. So each copy waits a whole SES round trip plus its database round
trips, and real throughput may sit well under `SEND_RATE_PER_SECOND` (the
architecture review guessed 3 to 5 a second against 10; never measured).
MG-91 measures first. This part adds the measurement; nothing about how a
batch sends has changed.

- **Logged.** At the end of every batch's send loop the worker logs `send
  batch finished` at INFO, with `campaign_id`, `account_id`, `attempt`,
  `rows` (in the batch), `sent`, `skipped` (contact gone or unsubscribed,
  or left out by test mode), `failed` (marked failed on the last attempt),
  `ended` (`done`, `halted` for a pause or stop, `retry_later` for an SES
  "not now", or `error`), `seconds` (wall clock from the loop's start to its
  end) and `copies_per_second` (`sent` over `seconds`), and the worker's
  `send_rate_per_second`. No addresses. A batch for a campaign that's
  already paused or stopped hands its rows back before the loop, as
  before, and logs nothing.
- **Recorded.** Each batch that sent at least one copy gets a row in
  `send_batch_timings` (migration 00044): its start and end, batch size,
  and copies sent, skipped and failed. The worker prunes rows older than 7
  days as it writes. Recording is best effort: a failure is logged as a
  warning and the batch's outcome stands. Deleting an account deletes its
  rows (they're in `AccountTables`).
- **Shown.** `mailgoose admin deliverability` (and `send_throughput` in
  `GET /v1/admin/deliverability`) ends with the last 24 hours across every
  account: batches, copies, the seconds when at least one batch was sending
  (overlapping batches merged), copies a second over that time, and the
  configured `SEND_RATE_PER_SECOND`. It also gives the batches' seconds
  added up and copies a second over those, which differs only when
  batches ran at once on several workers and shared the rate. Time between
  batches (the queue receive, the dispatcher's 2-second tick) isn't in
  either number; a test campaign's end-to-end rate can be read from the
  first and last log lines (see below).
- **SES mailbox simulator copies count** for throughput, since they're real
  SES calls, though they stay out of the bounce and complaint rates
  (MG-86). So a simulator-only run shows its throughput even when the
  report lists no accounts.
- **What's next (open):** the pool (step 2 of MG-91: a batch's rows sent
  by a small pool, default 4, each copy taking its own pace slot, keeping
  `MaxMessages: 1` and "miss one, never send two") is built only if the
  measured rate is well under `SEND_RATE_PER_SECOND`. The measured numbers
  are in the follow-up entry, "Staging sends at 94% of the configured
  rate": no pool.

**Measuring on staging** (needs the owner's AWS sign-in; after this is
deployed):

1. Use an account that's in full sending mode (`mailgoose admin account
   <id>` says `Mode: full`), not a tester account (MG-86 caps testers at
   100 copies a day), with at least 400 credits and room for 200 more
   contacts. Lists of 200 or fewer aren't sliced (MG-62), so each test
   campaign goes to at most 200.
2. Make a tag (`mailgoose tags create throughput-test`) and import 200
   simulator addresses with it: a CSV with an `email` column of
   `success+tp001@simulator.amazonses.com` to `success+tp200@...`, then
   `mailgoose import tp.csv --list-source other --list-source-detail "SES
   mailbox simulator addresses for a send throughput test"
   --permission-confirmed --tag throughput-test --wait`.
3. Make a campaign to that tag only (`mailgoose campaign create --name
   "Throughput test 1" --email <ready email> --tag throughput-test`), send
   it a test (`mailgoose campaign test <id>`), and launch it (`mailgoose
   campaign launch <id>`, then `--confirm` with the code once the owner
   says yes). Repeat once for a second campaign to the same tag, after the
   first has finished, for 400 copies in all.
4. Read `mailgoose admin deliverability` (the Throughput line), the worker's
   `send batch finished` lines (`aws logs filter-log-events --log-group-name
   /ecs/mailgoose-staging-worker --filter-pattern '{ $.msg = "send batch
   finished" }'`), and SES's own `MaxSendRate` (`aws sesv2 get-account`).
   Compare copies a second with `SEND_RATE_PER_SECOND` and with SES's rate.

## 2026-11-21: A daily cap on each form's new signups (MG-92, from the architecture review; reversible defaults)

Form signups were limited only to 10 a minute per IP and 600 a minute per
form, held in memory in each API task (MG-36), so a botnet that finds a form
could add tens of thousands of made-up contacts an hour across tasks. With
double opt-in off they become recipients who bounce and pause the account.

- **Cap (reversible default):** each form adds at most 1,000 new contacts in
  any rolling 24 hours, set by `FORM_DAILY_SIGNUP_LIMIT` (`0` means no cap).
  It's counted in Postgres (`form_signups`, one row per counted signup),
  under the account's row lock that `contacts.SignUp` already takes, so it
  holds across API tasks. Each form's rows older than a day are pruned as it
  takes new ones, so a form keeps at most a day's worth.
- **What counts (reversible default):** a submission that adds a contact.
  One from an address already on the list (subscribed, unconfirmed,
  unsubscribed, bounced) doesn't, since it adds nobody and its confirmation
  emails are already held to one an hour per address. Bots' dropped posts
  don't either. Consent records aren't counted instead, because deleting a
  contact deletes them, so deleting bot signups would reopen the form at
  once. Signups in the day before the migration are copied in.
- **Past the cap** every submission is refused alike, new address or not, so
  the answer doesn't tell who's on the list: 429 `form_signup_limit` with
  `Retry-After` (when enough signups age out), as JSON or the usual page
  ("Please try again tomorrow"). Nothing is stored and no email goes. Bots
  still get the success answer. `form get` lists the problem
  `signup_cap_reached`, saying when it lifts.
- **Notices (reversible defaults):** the first refusal emails the owner, from
  `notices@` the system sending domain (`KindSystem`), with what to check and
  how to turn on double opt-in if it's off, and alerts `OPS_ALERT_EMAIL`.
  They go at most once in a rolling 24 hours per form, stamped on the form
  (`signup_cap_noticed_at`) before sending, so two API tasks don't both send.
  A notice that fails to send is logged and not retried that day.
- **Unchanged:** the per-IP and per-minute limits stay as they are.
- **Open for the owner:** an optional captcha per form (the review's other
  suggestion) is new scope, not built. Whether owners can raise one form's
  cap is open too; for now it's one value for every form.

## 2026-11-21: The send guard checks the kind of mail from the system domain (MG-90; the zero-kind rule is a reversible default)

`mail.Guard` (2026-11-20, SES send isolation) let any message whose From was
on the system sending domain through before looking at its account or kind.
Launches and test sends already need a From on a domain the account
verified (or the shared domain), and the system domain can't be added as an
account's domain, so customer mail couldn't reach it; but the guard is meant
to check every message, and a later path that built a campaign with a
system From would have sent customer content as `mail.<domain>`.

- **The rule.** From the system domain, the guard lets through only
  `KindSystem` (sign-in codes, test and sender address confirm links, ops
  alerts and the daily digest, throttle and suspension notices) and
  `KindConfirm` (double opt-in confirmations). `KindTest` and
  `KindCampaign` from it are refused with `ErrNotThisEnvironment`, whatever
  the account, and the error names the kind. Other domains are checked as
  before, whatever the kind.
- **No kind (reversible default).** A message with no kind, or one that
  isn't one of the four, is refused from the system domain too: it isn't
  known to be mailgoose's own. Every place that builds a message sets its
  kind, and `Message.Validate` already refuses an unset one, so no flow
  relied on it.
- **Checked.** Every caller that sends from the system domain sets
  `KindSystem`, and their tests now send through the real guard. Signup
  confirmations go from the account's domain or the shared domain, not the
  system domain, so allowing `KindConfirm` there changes nothing today.

## 2026-11-21: The past-due pause doesn't count toward automatic suspension (MG-104, bug fix; reversible default)

An account is suspended on its second automatic pause in 30 days (MG-65),
counted from the `auto_pause` rows in the admin log. Billing logs its
past-due pause (`subscription_past_due`) as `auto_pause` too, so one failed
card and one complaints pause in a month suspended the account.

- **Only sending pauses count** (`suspendOnRepeat` in
  `internal/sending/suspend.go`): complaints and bounces, an account-level
  health pause, and an unsafe link at launch. The count leaves out
  `auto_pause` rows whose details `code` is `subscription_past_due`, so any
  new kind of sending pause counts without a change here. (Corrected
  2026-11-21, MG-96: an unsafe-link pause counts as an earlier pause, but it
  doesn't call `suspendOnRepeat` itself, so it never suspends on its own;
  whether it should is the open phishing-link question.)
- **Nothing is rewritten.** Existing rows stay as they are and are read the
  new way. The past-due pause is still logged as `auto_pause`, and the daily
  digest, `mailgoose admin log` and `mailgoose admin account` still show it.

## 2026-11-21: A campaign keeps at most 10 batches on the send queue (MG-89; details are reversible defaults)

The dispatcher put up to 2,000 of a campaign's rows on the send queue every
2-second tick, up to the account's daily room, so a 10,000-copy launch put
about 100 batches on the queue within seconds. The workers drain it at
`SEND_RATE_PER_SECOND` (10 by default), so the last batch waited well over
15 minutes and the send queue's age alarm, meant for a worker that's down,
stuck or too slow, fired on an ordinary send.

- **The cap** (`MaxWaitingBatches`, `internal/sending/pipeline.go`): a
  campaign may have 10 batches' worth of rows waiting, meaning enqueued and
  still `queued` (not yet claimed by a worker) within `RequeueAfter`. A
  batch is about 10 seconds of sending, so that's about 100 seconds of
  work per campaign at 10 a second (1,000 copies). The dispatcher tops it up
  on every tick, in whole batches (no trickle of small ones), so the
  workers never run dry and a campaign sends at the same rate as before.
  The account's daily limit, the platform cap (MG-87) and the 2,000-a-tick
  limit still apply; the smallest room wins. The 2,000 no longer binds
  (10 batches are at most 1,000) and stays as a backstop.
- **Rows held back after an SES "not now" (MG-87) count while they wait.**
  So a throttled campaign puts no more copies in front of SES meanwhile:
  each waiting campaign tries at most 10 copies a minute, one a batch. They
  stop counting at the very moment they can be batched again (their
  `enqueued_at` reaches `RequeueAfter` ago: the count takes later times,
  the batching earlier or equal ones), so a row is never both counted and
  waiting to be taken, and the held rows go out a minute later as before.
- **Recovery is unchanged:** rows whose batch never came stop counting and
  are batched again after `RequeueAfter` (an hour). If every batch of a
  campaign is lost, it waits that hour; before, its other rows were already
  on the queue anyway.
- **Slices, pauses and finishing are unchanged.** A full queue batches
  nothing, which the dispatcher already checks against the open rows
  before it calls a slice out or a campaign done.
- **The alarm's threshold stays 15 minutes.** The cap is per campaign, so
  ten or more big campaigns sending at once at 10 a second could still age
  the queue past it; that's a real backlog for the alarm to report. A
  platform-wide cap on waiting batches is the follow-up if it fires that
  way.

## 2026-11-21: Account-level pause on the last 30 days (MG-88; the details are reversible defaults)

The automatic pause (CMP-6, MG-79) judged one campaign at a time, and only
from 500 copies, so an account sending many campaigns under 500 each was
never paused automatically once its slicing window (MG-62) was over,
whatever its rates; its 30-day rates only held its daily limit down. MG-88
adds a second trigger beside the campaign check, which stays as it is. The
details below were picked while building it and are easy to change.

- **When.** On every hard bounce and complaint SES reports, after the
  campaign check, unless that paused the account. The campaign's
  throttle (MG-61) still happens first, so one event can throttle and then
  pause.
- **What's judged.** The account's copies over the last 30 days, counted
  the way the daily limit's "clean" check counts them, by the same limits:
  over 0.1% complaints (from 2 complaints) or 3% hard bounces, from 500
  copies over the 30 days. SES mailbox simulator copies are left out, as
  everywhere (MG-86).
- **How.** The same automatic pause as a campaign's: the account is paused,
  an `auto_pause` is logged as `automatic` (its target the campaign whose
  event was the last straw, its details the account's rates with
  `"scope": "account"`), the ops alert goes out, and it counts toward the
  automatic suspension at the second automatic pause in 30 days (MG-65).
  No campaign is marked as having paused it, so each can still pause the
  account on its own later.
- **Reason.** Account-level in its own words, so `mailgoose admin account`,
  the digest and the launch refusal read right: "It was paused
  automatically: over the last 30 days, 0.33% of the people sent this
  account's campaigns marked them as spam (2 of 600), over the 0.1% limit
  for an account." (or the hard-bounce version). The ops alert names the
  window and the campaign of the latest event instead of one campaign's
  numbers.
- **An account paused already**, for any reason, keeps its pause and reason,
  and nothing is logged or sent, so a run of events can't stack up pauses
  toward a suspension. Two events at once can't both pause it: the account
  row is locked before the pause, and only when the rates are over the
  line, so healthy accounts take no extra lock.
- **Tester accounts** keep their stricter per-campaign pause (MG-86) and
  get this one too, like the usual campaign limits. With at most 500
  credits for life it can only fire on a tester's whole budget.
- **No re-pause loop.** After an admin unpauses an account (an `unpause` by
  a person), or after any automatic pause logged with a campaign (an
  `auto_pause` with a `target_id`: a campaign's own pause, and also an
  account-level pause, which logs the campaign whose event tipped it), only
  copies sent since then count, and only bounces and
  complaints on those copies, so late complaints on copies already looked
  at don't count against new ones. The account needs 500 new copies over
  the line to be paused again; the reason then says "since sending was last
  unpaused (date)". An automatic unpause (the plan's payment going through)
  doesn't restart the window, since nobody looked at the sending. The
  daily limit's clean check is unchanged and still reads the full 30 days.
- **Merging.** App-only, no migration, so the reviewer merges.

Open for the owner: whether the account-level line should be stricter than
the per-campaign one (it's the same 0.1% and 3% now), and whether its
early warning should throttle an account the same way (not built; a
throttle still comes only from one campaign of 500 or more).

## 2026-11-21: Shared-domain mail goes under the account's name, and doesn't ramp without a domain (MG-98, owner decision; the lists and normalisation are reversible defaults)

The owner said yes (Nov 21) to closing MG-85's open question 1 ("tighter
limits for shared-domain senders?"). On the shared sending domain, the From
was `<the email's From name> <slug@shared domain>`, so an account could send
as "PayPal Support" from mailgoose's domain, and shared-domain senders grew
to the same 10,000 a day as accounts with a verified domain.

- **Name (owner decision).** On the shared domain the display name is always
  the account's name; an email's own From name (or the account's default
  From name) is used only on a verified domain of the account.
  `senders.Resolver` does it, so test sends, launches, signup confirmations
  and the email check agree. The email check's `shared_domain` warning names
  the account name it goes under.
- **Refused account names (owner decision; the details are reversible
  defaults).** Sign-up and rename refuse, with a 422
  `account_name_not_allowed` whose message says why, a name that contains
  `@`, one shaped like a domain (two or more labels and a top-level domain of
  letters, such as `paypal.com`, so `St.Louis` is refused too and `St. Louis`
  isn't), or one carrying a term on these lists (`internal/accountname`):
  - Brands refused anywhere in the name, even inside a word: PayPal,
    Mastercard, American Express, Wells Fargo, Bank of America, Citibank,
    JPMorgan, Chase Bank, Capital One, Western Union, MoneyGram, Cash App,
    Venmo, Coinbase, Binance, Apple Pay, Apple ID, Apple Support, iCloud,
    iTunes, Google Pay, Microsoft, Facebook, Instagram, WhatsApp, LinkedIn,
    Netflix, DocuSign, QuickBooks, Mailchimp, mailgoose, Mailer Daemon,
    Postmaster, Amazon Pay, Amazon Prime, Amazon Support.
  - Brands refused as a word or words of the name ("Amazon Store", not
    "Amazonia Coffee"): Amazon, Google, Gmail, eBay, Zelle, Stripe, Shopify,
    Klarna, Afterpay, Revolut, Amex, Intuit, FedEx, DHL, USPS, IRS, HMRC,
    Yahoo.
  - Brands that are everyday words, refused only when the name is the brand
    with at most generic words such as support, team, billing, account,
    security, service, store, official, the, inc or llc ("Apple Support",
    not "Big Apple Bagels"): Apple, Chase, Visa, Square, Meta, Discover,
    Citi, Target, Wise, Uber.
  - Payment and account-security terms, refused as a word or words: Billing,
    Invoice(s), Payment(s), Refund(s), Chargeback, Fraud, Wire Transfer, Bank
    Transfer, Direct Deposit, Tax Refund, Account Security, Security Alert,
    Account Verification, Verification, Password.
- **Normalisation (reversible default).** Done in Go, not SQL, so it doesn't
  depend on the database's encoding (the PR 192 review's point about
  `translate()`): NFKC then NFKD, combining accents and invisible format
  characters (zero-width spaces, joiners, soft hyphens) dropped, case
  folded, the ideographic full stop read as a dot, common lookalikes mapped
  (Cyrillic and Greek letters that look Latin, `0` to o, `1`, `i` and `|` to
  l, `3` e, `4` a, `5` and `$` s, `7` t, `8` b, `rn` m, `vv` w), then
  anything that isn't a letter or digit splits words. A brand spelt across
  words is caught ("Pay Pal", "P.a.y.P.a.l").
- **Names taken before this stay** until they're changed: sending the current
  name back unchanged in an update isn't refused, so the rest of the settings
  can still be saved. Nothing checks existing accounts' names.
- **Limit (owner decision).** With `SHARED_SENDING_DOMAIN` set, an account
  with no verified domain of its own stays at the new-account daily limit
  (`NEW_ACCOUNT_DAILY_SEND_LIMIT`, 1,000) and doesn't ramp. Its send limit
  says why, "Add your own domain to send more", with `needs_domain: true` in
  `GET /v1/account` (and in `mailgoose admin account --json`; corrected
  2026-11-21, MG-96: the plain admin view doesn't show it), a link to Domains in the
  web app's Settings, and `mailgoose domain add <your-domain>` in
  `mailgoose account get`. With the variable unset, nothing changes.
- **Details picked (reversible defaults):**
  - "Verified domain" means any domain of the account with status
    `verified`, whichever From a campaign uses; one that later fails puts the
    hold back.
  - Once it has one, the limit grows from when the account verified its
    first still-verified domain, if that's later than when it started (or
    than a lifted throttle), so a new domain starts at 1,000 too and doubles
    each clean week. An account that verified a domain long ago ramps as
    before.
  - A throttle (MG-61) still wins, and a limit staff set by hand
    (`daily_send_limit`, including a tester's 100) still stands over the
    hold.
- **The nudge stays** in test results, launch summaries and the email check.
- **MG-85's open question 1 is closed**; question 2 (which domain is the
  shared one in prod) stays open.

## 2026-11-21: SES throttling and quota errors wait; a platform daily send cap (MG-87, from the architecture review; details are reversible defaults)

The architecture review (#195, F3) found that any SES error failed a
campaign's whole tail in about ten minutes: the batch was retried, and on
the fifth try every unsent copy was marked `failed` and refunded. When SES
is only saying "not now", that loses copies that would have gone an hour
later. The SES quota (50,000 a day) belongs to the AWS account, so this
still matters after prod gets its own account.

- **Which errors wait** (`internal/mail/ses.go`): `TooManyRequestsException`,
  `LimitExceededException`, `SendingPausedException`,
  `AccountSuspendedException`, AWS's generic `Throttling` and
  `ThrottlingException`, and `MessageRejected` whose message says the quota
  or sending rate is exceeded ("Daily message quota exceeded", "Maximum
  sending rate exceeded"; matched on "quota exceeded" or "sending rate
  exceeded", any case). They're marked `mail.ErrRetryLater`, with the SES
  error still wrapped and the same text. Every other error is unchanged, so
  it still fails the copy on the fifth try.
- **What waiting does** (`internal/sending/pipeline.go`): the copy's claim is
  taken back with no error written, the batch's rows still `queued` are held
  back, and the batch returns success, so no SQS attempt is used and nothing
  is failed or refunded. Copies already sent in the batch stay sent. A send
  cut off by shutdown still keeps its claim, so a copy is never sent twice.
  One WARN log line per batch, with the campaign id and the error.
- **Backoff: one minute** (`RetryLaterAfter`). Handing the rows back as a
  pause does (clearing `enqueued_at`) would have the dispatcher batch them
  again on its next 2-second tick, asking a throttled SES again and again.
  Instead the rows are marked as enqueued `RequeueAfter` less a minute ago,
  so the dispatcher takes them again a minute later, and meanwhile they
  count against the daily limits as copies on their way. While SES stays
  over quota, each waiting campaign tries one copy a minute.
- **Platform daily cap:** `PLATFORM_DAILY_SEND_LIMIT`, default 45,000 (under
  the 50,000 SES quota, leaving room for sign-in, confirmation and test
  mail, which it doesn't count); `0` means no cap. The dispatcher counts
  campaign copies sent in the last 24 hours across every account, plus
  those enqueued and still on their way, the same way it counts an
  account's, and enqueues no more than the smaller room. Copies past the cap
  wait, as for the account's limit. Mailbox simulator copies are counted
  too, which errs on the safe side. Migration 00042 adds an index on
  `sent_at` so the count stays cheap. Two dispatchers running at the same
  moment could each fill the last of the room, so the cap can be passed by
  up to one tick's worth; the 5,000 of headroom covers that.
- **Infra follow-ups (MG-93, #202):** the CloudWatch alarm on SES sends
  nearing the quota, and reading the real quota from SES `GetAccount`
  instead of a configured number.

## 2026-11-21: More paths wait for the owner's merge (owner decision, "fine for now")

From the architecture review (#195, F2; ticket MG-97, #206). Every merge to
`main` deploys staging through CodeBuild, and the deploy runs
`scripts/ci/deploy-ecs.sh` with a role that can start an ECS task. A change to
the deploy script or the image build reached that role with only the
reviewer's check.

- **Owner-merge paths:** `scripts/ci/`, the `Dockerfile`, the `Makefile` and
  `compose.yaml` join `infra/` and `.github/workflows/`. The reviewer still
  reviews those PRs, checks the diff's file list before merging anything, and
  leaves a PR that touches any of them for the owner. The owner: "Yes, fine
  for now."
- **Authors (default, not yet confirmed):** the reviewer merges only PRs opened
  from a branch of this repository by the owner or the project's own agents,
  never from a fork or another author. Making the repository private, which
  the owner plans, makes this mostly moot; it's easy to drop.
- **The owner's settings, outside the repo:** branch protection on `main`
  (require a pull request and the four CI checks, Build and test, End-to-end,
  Lint and Docker build (no push); block force-pushes and deletion), and
  making the repository private. The public site moves to its own public
  repository first (see the entry below), since a private repository on
  GitHub's free plan can't publish GitHub Pages.
- Prod's own deploy route (a tag or branch the owner moves) is in MG-52 (#61)
  and MG-99 (#208).

## 2026-11-21: Public site moved to its own repository; CLI releases through package managers (owner decisions; the details are reversible defaults)

The owner wants this repository private. GitHub Pages on a free personal
account serves only public repositories, so the site moved out first, and
`go install` from this repository stops working once it's private, so the CLI
needs published downloads.

- **The site lives in gremlin-technologies/mailgoose-public (owner decision).**
  Public, published by its own Pages workflow, custom domain moved there on
  Nov 21 with no DNS change. It will also hold the knowledge base, under
  `site/docs/` (owner ask). This repository's `site/`, its Pages workflow and
  the two tests that checked the site's copies (`siteTokens.test.ts`,
  `sitePolicies.test.ts`) are gone. Supersedes "Where it lives" in the Nov 20
  public site entry below.
- **Generated pages stay generated from here (default).** `scripts/site/*.mjs`
  now write into a checkout of mailgoose-public next to this one
  (`SITE_DIR` overrides), and the result goes there as a PR. Nothing checks
  for drift automatically any more; `tokens.mjs --check` still does by hand.
- **The CLI ships through package managers (owner ask).** GoReleaser from this
  repository publishes GitHub Releases on mailgoose-public (tar.gz, zip, .deb,
  .rpm), a Homebrew cask in gremlin-technologies/homebrew-tap, and the AUR
  package `mailgoose-bin`. Scoop and winget wait. See `docs/releasing.md`.
- **Release workflow, run by hand (default).** Actions > Release CLI with a
  version, or a pushed `v*` tag. Its token is a fine-grained one with Contents
  write on mailgoose-public and homebrew-tap only; the AUR key is optional.
- **Keep this repository public until the first release works and the alpha
  guide points at it (owner's call to flip).**

## 2026-11-21: Alpha tester guide at mailgoose.app/alpha/ (owner ask; the details are reversible defaults)

The owner asked for a guide for alpha testers: how to test each area of the
app, as a page on mailgoose.app. It's `site/alpha/index.html`, in the site's
style and light only like the rest of the site.

- **Unlisted (default).** Nothing on the site links to it, and it carries
  `noindex, nofollow`; tester invites link to it. Adding it to the site's nav
  is one line in `site/index.html`.
- **Bug reports go to `#user-feedback` in the team Slack (owner decision).**
  Tester invites include the Slack access, so the page names the channel but
  carries no invite link or workspace address. Security problems go by direct
  message to whoever invited the tester, not to the channel.
- **It documents only what's on `main`.** The Mailchimp import, the shared
  sending domain on staging (MG-85's infra, PR 193) and a CLI installer are
  under "Coming soon"; the CLI is installed with `go install` meanwhile.

## 2026-11-21: Staging auto-deploy is live; how the GitHub connection is set up (confirmed on staging)

The owner set up the CodeBuild deploy from the runbook on Nov 21. Every merge
to `main` now deploys staging and posts to `#deployments` (first build
SUCCEEDED in about 6 minutes; `/readyz` answered with the merged commit).

- **What went wrong first:** CodeBuild couldn't create its GitHub webhook
  (`OAuthProviderException`). The connection had been finished as a "GitHub
  user" connection with the App installation box left blank, so the AWS
  Connector for GitHub app was never installed and couldn't see the repo.
  Fixed by recreating the connection and choosing **Install a new app** at
  that step. The runbook (`infra/README.md`) now says so.
- **The repo stays where it is:** `gremlin-technologies` is a personal GitHub
  account, not an organization, and that works. The move to a
  `gremlin-technologies-dev` organization, prepared for this, isn't needed and
  was dropped; it can come back if the owner wants an organization for other
  reasons.
- **IAM timing:** an apply that changes the CodeBuild role's policy can fail
  right after on the project update with "User is not authorized to access
  connection". Applying again a minute later worked with no changes.
- **Open, watch for it:** the role's policy names the connection only by its
  old-style ARN (`arn:aws:codestar-connections:...`). Real builds work, but
  IAM's policy simulator reported an explicit deny on the connection actions,
  which contradicts them, so the simulator isn't a reliable check here. If a
  later build fails with an authorization error naming the new-style ARN
  (`arn:aws:codeconnections:...`), add that form to the role's
  `GitHubConnection` statement in a small PR.
- The connection `mailgoose-deployment`, made by hand while testing, is
  unused. Deleting it is the owner's call.

## 2026-11-21: Optional custom domains: a shared sending domain with verified sender addresses (MG-85, owner ask; details are reversible defaults)

The owner asked (Nov 21) for custom domains to be optional: encouraged
heavily for deliverability and trust, since they're a barrier for small
business owners, while still verifying that the sender owns their email
address.

- **Design (MG-85):** with `SHARED_SENDING_DOMAIN` set, a From that isn't on
  a verified domain of the account sends when it's a verified sender of the
  account: the owner's sign-in address (proved at every sign-in, needs no
  slot) or a sender address confirmed by an emailed link. The message goes
  from the From name, or the account's name, at
  `<sending_slug>@<shared domain>`, with Reply-To the From address. A From on
  a verified domain is unchanged, and the owner's address never goes in the
  From unless its domain is verified. Unset, nothing changes.
- **Details picked (reversible defaults):**
  - `accounts.sending_slug` is made from the account's name at creation
    (accents folded, apostrophes dropped, anything else to hyphens, at most 32
    characters before a suffix), backfilled oldest account first, and never
    changed by a rename. A taken or reserved slug (postmaster, abuse, admin,
    administrator, hostmaster, webmaster, mailer-daemon, root, noreply,
    no-reply, bounce, bounces, support, security, info, mail, mailgoose), or
    one under 3 characters, gets `-` and 4 random hex characters.
  - Sender addresses copy test addresses' limits: at most 10 an account
    (pending included), links valid 7 days, a resend at most once a minute,
    at most 10 confirm emails an account in 24 hours.
  - An email's own Reply-To must also be a verified sender or on a verified
    domain, or the test, launch or email check refuses it with
    `unverified_reply_to`.
  - `mail.Guard` lets the shared domain through only for the account's own
    slug with at least one Reply-To and every Reply-To verified; its one-minute pass cache is keyed by
    the exact local part and Reply-Tos, so one pass can't cover another.
  - The nudge, in test results, launch summaries (web and CLI) and as an
    email check warning (`shared_domain`): "Sending from <slug>@<shared>,
    mailgoose's shared domain, with replies to <you>. Add your own domain for
    better deliverability and trust", with the `mailgoose domain add` command
    or a link to Domains.
  - Locally (`scripts/dev.sh`, `make run-api`, `compose.yaml`) the shared
    domain is `shared.localhost`.
- **Open questions for the owner:**
  1. ~~**Tighter limits for shared-domain senders?** Default: the same send
     limits, review and test mode as any other account for now; nothing extra
     is built.~~ Closed Nov 21 (MG-98, above): mail there goes under the
     account's name, and accounts without a verified domain stay at the
     new-account limit.
  2. **Which domain is the shared one?** Default: `SHARED_SENDING_DOMAIN`
     stays unset in prod, so prod is unchanged. Staging gets a subdomain of
     `staging.mailgoose.app` (assumed `shared.staging.mailgoose.app`) in a
     separate infra PR, which has to verify it in SES. For prod we recommend
     a separately registered domain, so a shared-domain reputation problem
     can't touch mailgoose.app or its sign-in mail.
## 2026-11-21: Light by default, dark mode a switch in Settings (owner decision; storage is a reversible default)

The owner decided: "light-only by default with a 'dark mode' toggle in
settings". This replaces "dark mode follows the system" in the two entries
below.

- **The public site is light only.** It has no settings page, so it has no
  switch. `scripts/site/tokens.mjs` copies only the app's light tokens, the
  site pages drop the light-text logo, and `siteTokens.test.ts` fails if any
  dark styling comes back.
- **The app is light until dark mode is turned on**, whatever the system
  setting. Settings has an Appearance panel with a "Dark mode" checkbox. It
  sets `data-theme="dark"` on `<html>`, which switches to the same dark tokens
  as before, and the logo swaps to its light-text version. The sign-in, CLI
  approval and policy pages follow it too.
- **Kept in the browser (default, reversible).** The choice is saved in
  `localStorage` (`mailgoose.theme`), so it holds per browser and needs no
  API, database or CLI change; other open tabs follow it. Keeping it on the
  account instead would mean a field on `/v1/account` and a CLI flag.

## 2026-11-21: "Save and exit" in the email editors (MG-83, owner ask; details are reversible defaults)

The owner found it unclear what to do when done editing an email, with going
"back" feeling unnatural, and asked for a "Save and exit" button even though
the editors save as you go. Both editors now have it as their primary button.
It sends any edit not yet saved at once, without the autosave pause, and once
everything is saved goes back to where the editor was opened from. Autosave
is unchanged.

Details picked while building:

- **Where it goes back to.** A link from a campaign's page (the email's name,
  and "Fix it in the editor") tells the editor which campaign it came from,
  and Save and exit goes back there; from anywhere else, it goes to the email
  list. Only a campaign page's own path is taken, so a crafted link can't send
  it elsewhere. It's carried in the browser's navigation state, not the URL,
  so reloading the editor forgets it and falls back to the email list.
- **A failed save stays.** On a version conflict or an error, it stays in the
  editor and shows why, and the edit is kept. Pressing it again sends edits
  whose save failed once more.
- **No pause to show "saved".** The save state turns to "All changes saved"
  and it leaves straight away, rather than lingering to show it.
- **The HTML editor's "All emails" link** is replaced by Save and exit. The
  block designer keeps its small back arrow, which now goes back to the same
  place.

## 2026-11-21: Tester accounts (MG-86, owner decision; limits and details are reversible defaults)

The owner asked for a tester mode: accounts for people invited to try
mailgoose before launch, held to a 500-credit budget "and any other
safeguards we think are necessary". It's separate from test mode (MG-80),
which keeps an account to its own test addresses; a tester sends real
campaigns to people who agreed to get them. The details below were picked
while building it and are easy to change.

- **Who.** Admins grant it with `mailgoose admin tester grant <id>`
  (`POST /v1/admin/accounts/{id}/grant-tester`), only to an account whose
  sign-up was approved or never held (MG-66) and that isn't suspended. A
  grant gives full sending. `mailgoose admin tester revoke` ends it and puts
  the account in test mode. Both are logged with a reason.
- **How long.** 30 days unless `--until` names an end (a date means the end
  of that day, UTC), at most 366 days. A second grant extends it, keeping its
  start, so credits used stay used; a grant after a revoke starts afresh. At
  its end the account can't launch or test, and copies still queued wait, as
  for a paused account, rather than being skipped; an admin extends or
  revokes it. (Corrected 2026-11-21, MG-96: the dispatcher holds them, but
  batches already on the send queue still go out, and the admin views say
  "Sending: on"; filed as MG-107, #225.)
- **Credits.** 500 for its life by default (`--credits` 1 to 10,000),
  counted from its start: campaign copies queued, sending or sent, and test
  sends. A skipped or failed copy gives its credit back. They're counted
  apart from the credit ledger, which still debits the account's own
  credits as for anyone; the tester budget is a cap on top. A launch whose
  audience needs more than are left is refused with `tester_limit` (when the
  summary is asked for and again at the confirm, with the account row
  locked), and so is a test send; nothing is queued or sent.
- **Contacts.** At most 500 counted contacts, whatever the plan; adds and
  CSV imports stop there. The Mailchimp import (MG-69 to MG-78) isn't built
  yet; it has to go through the same check.
- **Daily cap.** At most 100 campaign copies a day (the account's own lower
  limit, if any, stays), with the reason shown in its send limit.
- **Stricter pause.** A tester's campaign is paused, and the account with
  it, at 2 complaints on the campaign at any size, or with 20 or more copies
  at over 2% hard bounces and at least 3 of them. Other accounts' limits
  (MG-79) still apply too.
- **SES mailbox simulator.** Copies and test sends to
  `*@simulator.amazonses.com` use no tester credits, and testers may test to
  them without a verified domain. For every account, events for simulator
  copies are marked `simulated` and left out of bounce and complaint rates,
  auto-pauses, throttles and the deliverability report, because SES leaves
  them out of the AWS account's reputation. They still show in the
  campaign's own report and still change their contact (a simulated bounce
  marks the contact bounced), so a tester sees what a bounce does. They
  count toward the 100-a-day cap and the 50-a-day test cap, and the ledger
  debits them as for any copy.
- **Where it shows.** A banner across the web app ("Tester account: N of 500
  credits left", or that it has ended), the same in `mailgoose account get`
  and `GET /v1/account` (`tester`), the admin account view, and "tester
  until" in the deliverability report.
- **Merging.** App-only, so the reviewer merges; no infra change.

Proposals for the owner, not built: a pause that looks at a tester's whole
life, not one campaign; leaving simulator copies out of the daily cap and
the ledger; a `mailgoose admin tester list`; an email a few days before a
tester account ends; and a link in the banner for reporting bugs.

## 2026-11-21: Staging deploys on merge from CodeBuild, not GitHub OIDC (owner ask; the route is a recommended, reversible default)

The owner asked what it takes to deploy staging automatically on merge.

- **Confirmed against AWS's published policies (Nov 21):** the managed
  service control policy of both the Free Tier and the Paid Plan carries
  `DenyIAMRestrictedActions`, which denies `iam:*Provider*` on every resource
  with no exception. That is `iam:CreateOpenIDConnectProvider`, so upgrading
  to the Paid plan does not lift it. AWS says neither policy can be modified;
  the only documented way out is activating advanced features, which needs the
  Paid plan first, cannot be reversed, removes the spend limit for good and
  makes the owner the administrator of the AWS organization. Matches the
  explicit deny seen on Nov 17 (policy p-6tzxgdae) and the Nov 18 entry below.
- **Recommended route, built behind `enable_codebuild_deploy`:** a CodeBuild
  project in the account (`infra/modules/codebuild-deploy`). A GitHub webhook
  filtered to `PUSH` on `^refs/heads/main$` starts it, so only merged code
  runs with its role, and pull requests (including from forks of this public
  repository) never do. It reaches GitHub through a CodeConnections connection
  (a GitHub App), runs `scripts/ci/codebuild-deploy.sh` and then the same
  `scripts/ci/deploy-ecs.sh`, and posts its result as a check on the commit.
  CodeBuild, CodeConnections, ECR and ECS are all on the Free plan's service
  list and allowed by its policy. No AWS keys exist anywhere. Its role gets the
  same permissions as the GitHub deploy role (now shared in
  `infra/modules/deploy-policy`), plus its log group and the connection.
- **Ruled out:** a CodeBuild-hosted GitHub Actions runner (any workflow in a
  public repository, including a fork's pull request, could ask for the runner
  and its AWS role; CodeBuild's runner webhooks can't filter by branch), an IAM
  user with access keys in GitHub (long-lived keys), IAM Roles Anywhere (not on
  the plan's service list, and its private key would live in GitHub anyway).
- **Overlapping merges:** up to two builds run at once; each checks that its
  commit is still `main`'s head right before it deploys and stops quietly if
  not, so the newer merge wins.
- **Slack posts (owner ask, Nov 21):** each CodeBuild deploy posts deployed or
  failed to `#deployments` through a Slack incoming webhook. The URL is a
  secret, so it sits in Secrets Manager (empty until set by hand, read by the
  build role only), not in the repo, Terraform state or GitHub: GitHub
  secrets would not reach a CodeBuild build.
- **After every deploy (both routes, and by hand):** `deploy-ecs.sh` waits
  for `/readyz` to answer 200 with the new commit when `READYZ_URL` and
  `EXPECT_COMMIT` are set, and fails the deploy otherwise.
- **Cost (inferred, check the AWS calculator):** a deploy takes about 10
  build minutes on ARM small. AWS's free tier covers 100 minutes a month on
  that size; past it the ARM small rate is roughly a third of a cent a
  minute, so a few cents a deploy, paid from the credits.
- **Not decided here:** whether to activate advanced features later and
  switch to `.github/workflows/deploy-staging.yml` with OIDC (still dormant,
  now also checks `/readyz`), and how prod deploys. Prod moves to its own AWS
  account before beta, where the same module works unchanged.

## 2026-11-21: Public site restyled to match the app, and new logos (owner ask; the details are reversible defaults)

The owner asked for another design pass on mailgoose.app so it matches the
redesigned app. The copy is unchanged; this is a styling pass.

- **One set of tokens.** `site/assets/tokens.css` is generated from the app's
  `web/src/styles.css` by `scripts/site/tokens.mjs`, and
  `web/src/pages/siteTokens.test.ts` fails if the two drift. `site.css` only
  lays them out, with the app's rules: white pages, near-black text, the blue
  for actions and state, hairline-and-shadow cards, 120ms color changes.
- **Inter**, self-hosted from the same `@fontsource-variable/inter` file the
  app uses (latin subset), with its licence beside it.
- **Dark mode follows the system**, as in the app, because the tokens carry
  it. Default; dropping it means a light-only tokens file for the site.
  (Superseded the same day: the site is light only, see above.)
- **New logos (owner's, added at the owner's ask).** The wordmark (goose
  head and word) replaces the text wordmark in the app's side menu and the
  site header, with a light-text version in dark mode. The whole goose
  replaces the old mascot on the site's hero, 404 page and social card. The
  head, cropped square, is the favicon for both. Files in `docs/brand/`. The
  sign-in, CLI approval and policy pages in the app use it too (the owner's
  yes). This covers the logo part of MG-84.
- **Small markup changes:** a skip link, Lucide icons on the feature cards
  (the ones the app's menu uses), the CLI sample in a terminal card, and the
  goose on the 404 page (as `docs/brand.md` suggests).

## 2026-11-20: Per-customer deliverability report (MG-82, owner decision; details are reversible defaults)

The owner decided to show each customer's bounce and complaint rates from
data mailgoose already records (`campaign_recipients` and `send_events`),
instead of paying for AWS's deliverability dashboard. The details below
were picked while building MG-82 and are easy to change.

- **Where.** `mailgoose admin deliverability` (`GET
  /v1/admin/deliverability`, admins only, `--limit` 1 to 100, default 50,
  and `--json`), and a section in the daily abuse digest (MG-67). No web UI.
- **Who is listed.** Every account that sent campaign email in the last 7
  days, or had a hard bounce or complaint reported in them; closed accounts
  too, if they sent. `total` counts them all.
- **How it's counted.** Exactly as the digest counts the platform's rates:
  copies sent in the window, and the distinct recipients whose permanent
  bounce or complaint (campaign email only) was reported in it, over the last
  24 hours and 7 days. The platform and the per-account report share the same
  SQL, so the accounts add up to the platform. A complaint reported this week
  on a copy sent earlier counts this week, so an account can show complaints
  with nothing sent (its rate is then null).
- **Rates** are percentages rounded to 4 places in the API, null when
  nothing was sent in the window.
- **Worst first.** Accounts over the early warning over 7 days first (the
  configured `EARLY_WARNING_*` thresholds, 0.05% complaints or 2% hard bounces
  by default, with the same minimums as one account: 500 copies and 2
  complaints), then by how far their 7-day rates are over those thresholds
  (the larger of the two, as a multiple of its threshold), then their
  24-hour rates the same way, then the most copies sent.
- **State.** Each row says whether the account is suspended, paused,
  throttled (until when) or in test mode.
- **The digest section** lists the accounts over the early warning over 7
  days, by the rule above, so a small account with one complaint isn't
  flagged; the section states the rule and is left out when none are. It
  lists at most 20, worst first, and says how many more there are. Each
  names `mailgoose admin account` and, unless it's paused or suspended,
  `mailgoose admin pause`. An account over the early warning sends the
  digest on an otherwise quiet day; the subject says how many there are.
  They aren't counted as digest items (`ops_digests.items`), which stay
  throttles, pauses, suspensions, held imports and waiting sign-ups.

## 2026-11-20: Block designer rebuilt around typing on the email (owner ask; details are reversible defaults)

The owner asked for the drag-and-drop builder to be rebuilt with a modern look
and a smooth feel, using Mailchimp's editor as the reference for dragging and
inline editing, but keeping mailgoose's own simple blocks and options. Only
that editor's on-screen behavior was studied. Details:
`docs/design-system.md`, "The email editor".

- **Inline editing.** Headings, text blocks and button labels are typed on the
  canvas. Text blocks still store the MG-19 Markdown subset; the editor
  converts to and from it (`web/src/designer/richtext.ts`). Bold inside italic
  (and the reverse) can't be said in the subset, so only the outer one is kept.
- **Formatting uses the browser's own editing commands**
  (`document.execCommand`), which every current browser supports but which is
  marked obsolete. Default; swapping in an editing library later only touches
  `inline.tsx`.
- **Full-window editor**, with the app's side menu hidden while designing.
- **No API changes.** Every edit still goes through the block operations.
- **Open:** undo and redo, which need history the API doesn't keep.

## 2026-11-20: SES account alarms on staging, with an early warning (owner decision; levels are reversible defaults, MG-81)

The owner chose CloudWatch alarms on the SES account's own rates, emailed to
the alert address, over AWS's paid deliverability dashboard (Virtual
Deliverability Manager), which stays off.

- **Staging watches them now.** `Reputation.BounceRate` and
  `Reputation.ComplaintRate` belong to the AWS account that staging and prod
  share, and prod isn't running yet, so until now nothing watched them.
  Staging turns `ses_reputation_alarms` on and prod turns it off. When prod
  goes live, flip both, so one set of alarms fires, not two.
- **Two levels each:** an early warning at 2.5% bounces and 0.05%
  complaints, and the alarm at 4% and 0.08% (unchanged from MG-53). All sit
  under AWS's review line of 5% and 0.1%. Each emails when it fires and
  again when it clears.
- **Cost:** SES publishes these metrics to CloudWatch at no charge; each
  alarm is about $0.10 a month, so the four are about $0.40.

## 2026-11-20: SES ignores tag conditions on sends; the app checks the sending identity (owner decision)

Found while bringing up staging. The owner chose the fix on Nov 20, and that
a separate prod AWS account comes before beta.

- **What happened.** Every sign-up on staging failed with a 403 from SES: the
  API's task role wasn't allowed `ses:SendEmail` on the system sending
  identity. The role allowed sends only from identities and the configuration
  set tagged `Environment=<env>`, and both were tagged. PR #172 worked around
  it for the system identity by naming it and the configuration set by exact
  ARN with no tag condition.
- **The test.** A throwaway role in the AWS project, with one send each to a
  verified address, tried the tag condition on both resources, on the
  configuration set only and on identities only. All three were denied, each
  naming the resource that carried the condition. So SES never matches
  `aws:ResourceTag/...` for `ses:SendEmail`, on identities or configuration
  sets, even when the tags are there. Only the system identity was tested,
  and no AWS page found says why.
- **What it broke.** The worker sends campaigns, and the API sends test
  emails and double opt-in confirmations, from customers' own domain
  identities, whose ARNs aren't known ahead of time. Their only send
  permission was the tag-conditioned one, so those sends were denied, in
  staging and in prod.
- **The choice.** Each environment's API and worker roles may send
  (`ses:SendEmail`, `ses:SendRawEmail`, and `ses:SendBulkEmail` for the
  worker) as any identity in the account, with no tag condition, but only
  through that environment's own configuration set, named by exact ARN. The
  app checks every message before it goes out (`mail.Guard`, wrapped around
  the sender in the API and the worker): the From domain must be the system
  sending domain, or a domain (or a subdomain of one) that the message's
  account verified in this environment's database. Anything else is refused
  and never reaches SES. The other options were a separate AWS account for
  prod now, or accepting the shared scope with no check.
- **What it means.** Staging and prod share one AWS account (2026-11-17), and
  the Environment tag was meant to keep each environment's role from sending
  as the other's identities. For sends, that isolation now rests on our code,
  not on IAM: a bug in the check, or a staging task that's compromised, could
  send as a prod customer's domain. The check holds because SES keeps one
  identity per name in the account and an environment won't adopt an
  identity tagged for another account (internal/domains), so a domain
  verified in one environment's database belongs to that environment. One
  gap: a send from a subdomain uses the most specific identity SES has, so a
  staging account that verified `acme.com` sending from `news.acme.com`
  would use prod's identity if prod had verified `news.acme.com`. That needs
  control of `acme.com`'s DNS to set up.
- **Not changed.** Creating, reading, changing and deleting identities keep
  their tag conditions (`aws:RequestTag` and `aws:ResourceTag`). After the
  fix was applied to staging on Nov 20, the owner added, checked and deleted
  a made-up domain through the CLI (`infra/README.md`, "Bringing up staging
  for testing", step 8): every call succeeded with no `AccessDenied`, so SES
  does match tag conditions on these calls, unlike sends. A call with the
  wrong environment's tag wasn't tried.
- **Not tested yet.** A send from a customer's domain, end to end: it needs
  a domain with real DNS records verified in staging.
- **Follow-up before beta (owner, Nov 20).** The shared account stays for now,
  but prod must have an AWS account of its own before the first beta
  customer. Shared SES reputation and quotas mean staging's bounces or
  complaints could get prod's sending paused, and send isolation rests on app
  code. The likely shape: keep the current account (SES production access in
  review) as prod, and move staging to a new account that can stay in the SES
  sandbox. No work on it until then.

## 2026-11-20: Web app UI overhaul: white, neutral, shadow-based (owner decision; the details are reversible defaults)

The owner asked for a full UI overhaul of the web app, modeled on the restraint
of Stripe, Airbnb and Shopify, in mailgoose's colors: white pages, near-black
text, the blue only for actions and state, a minimal box-shadow look, simple
interactions and simple icons in the sidebar. The email editor is being
redesigned separately and is left alone. Reasoning and tokens:
`docs/design-system.md`.

- **Palette changes.** Pages and cards are white and text is near-black, where
  the earlier tokens used cream surfaces and charcoal text. Cream and the warm
  shade are no longer used in the app. The blue stays the deep periwinkle
  (`#5562a3`); beak orange survives only as the dot in the wordmark.
- **Inter, self-hosted** (`@fontsource-variable/inter`), and **Lucide icons**
  (`lucide-react`), both pinned. The CSP needs no change.
- **Side menu** gets icons and two headings (Marketing, Account).
- **Dark mode is kept**, since the app already followed the system setting.
  (Nov 21: now a switch in Settings, light by default; see the Nov 21 entry.)
- **Open:** whether "the blue" is the periwinkle used here. Default: yes.

## 2026-11-20: Public site at mailgoose.app on GitHub Pages (owner ask; hosting is a reversible default)

The owner asked for a page at https://mailgoose.app that explains the product,
lightly branded, so AWS sees a real site in the SES production access request.
It replaces GoDaddy's "coming soon" page.

- **Where it lives.** `site/` in this repository: plain HTML and CSS, no build
  step. A landing page plus static copies of the four policy pages, generated
  from `web/src/pages/Policies.tsx` by `scripts/site/policies.mjs` and checked
  by `web/src/pages/sitePolicies.test.ts`. The policy text is still the
  placeholder outline.
- **Hosting (default).** GitHub Pages, deployed by
  `.github/workflows/pages.yml` on pushes to `main` that touch `site/`. Free
  for a public repository, HTTPS on the apex, no AWS and no CloudFront, so the
  CDN and OIDC blocks don't hold it up. DNS stays at GoDaddy: apex `A`/`AAAA`
  records and a `www` CNAME change; the Microsoft 365 records and the
  `staging` delegation don't. Owner steps: `docs/public-site.md`.
- **Not decided here.** Whether the marketing site moves into AWS or another
  host later, and the final design. This page doesn't need to match it.

## 2026-11-20: Pause and early-warning limits tightened below AWS's review line (owner decision; numbers are reversible defaults, MG-79)

AWS reviews the whole SES account, which every customer shares, at 0.1%
complaints or 5% bounces, and may pause it at 0.5% or 10%. The old
per-customer pause (0.3% complaints) let one customer pull the account into
review before mailgoose stopped it. The owner asked to tighten it; the exact
numbers below were picked while building MG-79 and are easy to change.

- **Pause:** over 0.1% complaints or 3% hard bounces on a campaign of 500 or
  more (was 0.3% and 5%). The same limits decide whether an account's last
  30 days are clean for its limit to grow.
- **Early warning (throttle):** over 0.05% complaints or 2% hard bounces
  (complaints were 0.1%). `EARLY_WARNING_COMPLAINT_PERCENT` now takes 0.01
  to under 0.1, and `EARLY_WARNING_HARD_BOUNCE_PERCENT` 0.01 to under 3, so
  the warning still fires before the pause.
- **At least 2 complaints.** At 0.1%, a single complaint on any campaign
  under 1,000 copies would pause it, and one complaint is chance. A full
  campaign's (and an account's 30-day) complaint rate counts only from two
  complaints. Hard bounces need no minimum: 2% of 500 is already 10.
- **Slices are unchanged in kind:** a new account's first slice (MG-62) is
  still judged on any number of copies and complaints, so one complaint in
  a 200-copy slice still pauses, as before. Whether a slice should need a
  few complaints first stays an open question.
- **The daily abuse digest** (MG-67) judges the platform's rates by the same
  early warning, two-complaint minimum included.
- **Account-wide alarms** on SES's own rates are a separate infra change for
  the owner to merge.


## 2026-11-20: Test mode (MG-80, owner decision; details are reversible defaults)

The owner asked for a test mode that only allows sending to a set of up to 5
test addresses: internal testing accounts are locked to it by default, and
full sending is turned on for the people who help test it.

- **Two modes.** Each account's sending mode is `test` or `full`
  (`accounts.sending_mode`, `sending_mode` on the account in the API).
  Accounts made before MG-80 keep full sending.
- **New accounts.** `NEW_ACCOUNTS_TEST_MODE` (`on` or `off`, default `on`)
  decides whether new accounts start in test mode. **Prod must set it to
  `off` before launch.** The local stack sets it `off`.
- **Who test mode sends to.** Confirmed test addresses and the owner's own
  sign-in address, which is always allowed and takes no slot (it can't be
  added as a test address). Addresses match ignoring case.
- **Test addresses.** Up to 5, pending ones included. Each is confirmed by
  an emailed link (hashed token, valid 7 days; a resend replaces the link and
  is allowed at most once a minute). Listed, added, resent and removed in
  the web app, the API (`/v1/test-addresses`) and the CLI (`mailgoose
  test-addresses`); confirming needs no sign-in. Adding an address and
  resending its link email someone, so they need a full-scope key or a
  sign-in; a draft-scope key can list and remove them (changed in review).
- **Confirm email cap.** An account sends at most 10 confirm emails in any
  24 hours, adds and resends alike (429 `test_address_rate_limited` with
  `Retry-After`). Each is logged in `test_address_emails`, which outlives
  the address, so removing and re-adding addresses can't be used to mail
  strangers from mailgoose's own sender. A send that fails still counts.
  The email's subject is fixed ("Confirm a test address on mailgoose");
  the account's name appears only in the body. (Added in review.)
- **What test mode refuses.** A launch is refused, not queued (problem code
  `test_mode`, with how many recipients aren't test addresses). A test send
  to anyone else is refused (422 `test_mode`); in test mode a test send to a
  confirmed test address doesn't need a verified-domain address. A queued
  copy for anyone else is skipped at send time and its credit given back,
  with the reason in the recipient's `error`. Forms take signups only from
  test addresses (403 `test_mode`). Every refusal says it's because of test
  mode.
- **Sign-up review.** A test-mode account still waiting for its review may
  launch to its test addresses and take their form signups. Allowing full
  sending doesn't approve the review (open question below).
- **Admin.** `mailgoose admin test-mode` lists accounts in test mode (not
  closed ones); `allow-full-sending` and `set-test-mode` switch one, logged
  in `admin_actions` as `allow_full_sending` and `set_test_mode`.
- **Visible.** The web app shows a banner in test mode; `mailgoose account`
  and `mailgoose admin account` show the mode.

## 2026-11-20: Import from Mailchimp (owner decision)

Bending Spoons announced on 2026-11-19 that it will buy Mailchimp, closing in
early 2027. The owner asked for an "import from Mailchimp" option so Mailchimp
customers can bring over their audiences, templates and so on, and for
marketing to focus on them.

- **In scope.** An import from Mailchimp joins v1's scope. It runs once (or
  again, idempotently); it is not a sync.
- **Spec and tickets.** The spec is the [Import from Mailchimp Claude
  Doc](https://claude.ai/artifact/8Me7gKuU325VinXAoiNqYF); tickets MG-69 to
  MG-78 are issues #153 to #162, label `M11 Mailchimp import`. The build
  picks them up after its current queue.
- **Public formats only.** It is built from Mailchimp's public export formats
  and Marketing API documentation.
- **Every existing rule applies.** Imported contacts go through the same
  limits, holds and checks as a CSV import (CON-5, CON-6, CON-9, MG-61 to
  MG-66). The import adds signals for review, never exceptions.

The product choices inside it are open questions for the owner, listed under
Open questions with the default the tickets build on.

## 2026-11-19: Ops alert address and daily abuse digest (MG-67, reversible defaults)

Picked while building MG-67; easy to change.

- **One address for alarms and app alerts.** Terraform sets `OPS_ALERT_EMAIL`
  on the API and worker tasks from the existing `alert_email` variable (set
  in each environment's git-ignored `alerts.auto.tfvars`), so CloudWatch
  alarms, the app's alerts and the digest all reach the same place. Empty
  leaves `OPS_ALERT_EMAIL` unset.
- **The digest goes at 13:00 UTC** (`ABUSE_DIGEST_HOUR`, 0 to 23): 8 AM US
  Eastern in winter, 9 AM in summer. A worker started after the hour sends
  that day's digest late rather than skipping the day.
- **What it lists.** Throttles, pauses and suspensions logged in
  `admin_actions` in the 24 hours before it's built, automatic and by an
  admin alike, each with whether it still holds; every import held for
  review and every sign-up waiting for review, however old, since they wait
  on a person; and the platform's campaign complaint and hard-bounce rates
  over 24 hours and 30 days, counted as for one account.
- **Rates alone send it only when over the early warning** (0.1% complaints
  or 2% hard bounces by default, the `EARLY_WARNING_*` settings), and only on
  500 or more copies, the same floor as one account's check. Otherwise a
  quiet day (no items) sends nothing.
- **At most once a day.** The first worker task to look after the hour claims
  the day in `ops_digests` and commits that before sending, so a crash or a
  failed send loses that day's digest (the failure is logged as an error)
  rather than sending it twice. A quiet day is claimed too: anything later
  that day is in the next day's digest.
- **No digest without an address.** With `OPS_ALERT_EMAIL` unset the job
  doesn't run and claims nothing.

## 2026-11-19: Sign-up review (MG-66, reversible defaults)

Picked while building MG-66; easy to change.

- **`SIGNUP_REVIEW` defaults to `all`**, as the ticket says, for the beta and
  launch month; `flagged` and `off` are the other values. The setting applies
  at sign-up: changing it doesn't release or hold accounts already made.
  Accounts made before this change have no review and aren't held.
- **The local stack (`make dev`) runs with `SIGNUP_REVIEW=off`** unless it's
  set, so a local sign-up can launch straight away. The end-to-end tests in
  CI use that stack and launch campaigns; the review itself is covered by the
  Go tests.
- **Flags.** A disposable address (the vendored list, parent domains
  included), the 4th or later account from one IP in 24 hours, or an IP or
  company domain shared with a suspended account. Free-mail domains (a short
  hand-made list in `internal/emaillists`) never count against each other.
  Unconfirmed sign-ups count towards the IP limit too.
- **The ops email** goes when the waiting account confirms its address (its
  first sign-in), not when the sign-up form is sent, so abandoned sign-ups
  don't email anyone.
- **What a waiting account can't do** is launch campaigns (problem
  `account_in_review`) and take form signups (403 `form_closed`). Everything
  else, test sends included, works as for any account.
- **Approve** takes a reason like every admin action; the CLI fills in
  "Sign-up approved." when none is given. **Reject** logs `reject_signup` and
  suspends the account through the same code as `mailgoose admin suspend`,
  with the rejection reason as the suspension's. Rejecting an account that's
  suspended already leaves its suspension as it was.
- The owner isn't emailed when their account is approved; the note in the
  web app goes away on their next sign-in or reload.

## 2026-11-19: Terms versions (MG-68, reversible defaults)

Picked while building MG-68; easy to change.

- **One version for all four policy pages.** Terms, privacy policy,
  anti-spam policy and DPA share one version, because sign-up accepts the
  terms and anti-spam policy together and the DPA comes with the terms. The
  versions, their effective dates and what changed in each are kept in
  `internal/policy/policy.go`; `make generate` copies them to the web app.
- **A version is a date, `YYYY-MM-DD`.** The first is `2026-11-19`, the day
  the policy pages were published (MG-57). Accounts that signed up before
  this change were backfilled with it, at the time they signed up, with
  `via` = `backfill`.
- **Every new version asks everyone again.** Adding a version to
  `internal/policy` makes every account accept it before its next launch
  (`new_terms_not_accepted`). A typo fix that shouldn't ask anyone again
  shouldn't get a new version. Telling accounts by email ahead of a change
  isn't built.
- **Only launch is blocked.** Test sends, editing and campaigns already
  launched or scheduled carry on. The web app shows a prompt in place of
  every page until the person accepts, with links to what changed
  (`/policies/changes`) and the terms; it doesn't stop sign-out.
- **Accepting takes the current version only**, named exactly
  (`mailgoose account accept-terms --version <v>`), so nobody accepts a
  version they didn't read. Accepting the version already accepted adds no
  row. It needs a session or a full-scope key.
- **How it was accepted** is recorded as `web` (sign-up or the prompt in the
  web app), `cli` (the CLI's sign-up, or any request the CLI makes, known by
  its User-Agent), `api` (another API key) or `backfill`.
- **The history is kept when an account is deleted**, like the admin log,
  since it's the record of what the account agreed to.

## 2026-11-19: Link reputation check (MG-64, reversible defaults)

Picked while building MG-64; easy to change. The vendor is an open question
for the owner (below).

- **Google Web Risk, looked up per link** with `uris:search` on the malware,
  social engineering and unwanted software lists, by API key
  (`WEB_RISK_API_KEY` in the `<env>/app` secret). The ticket's default vendor.
- **Fails open.** No key, an error or no answer within 2 seconds (for every
  lookup together) lets the links through with a `link_safety_not_checked`
  warning and a log line. Sending never waits on Web Risk.
- **Cached in each API task's memory**, keyed by a hash of the link: a listed
  link for the time Web Risk gives (at most a day), a clean one for 30
  minutes, since Web Risk gives no time for those. That's long enough for one
  campaign's check, test, summary and launch to share one lookup. A cache in
  Postgres, shared between tasks, can come later if lookups grow.
- **Checked at the email check, the test send and the launch.** A listed link
  is an `unsafe_link` error; it stops a test send (422) and a launch, and at
  launch (either the summary or the confirm) also pauses the account like an
  automatic pause: the reason names the campaign and the link, the admin log
  gets an `auto_pause` entry with the links, and the ops address an alert. An
  account already paused keeps its pause and reason, and no second entry or
  alert is made.
- **A tracked link is looked up by its target.** One of mailgoose's own
  `/t/c/` links pasted into an email is read for where it goes.
- **Locally, without a key**, a fake lists Google's test pages
  (`https://testsafebrowsing.appspot.com/s/malware.html`, `phishing.html`,
  `unwanted.html`), so the check can be tried. Tests use the fake; nothing in
  CI calls Google.
- **A merge tag can't decide where a link goes.** A link that was only a
  tag, such as `{{first_name|https://shop.example}}`, went wherever each
  contact's field pointed, and the check only ever saw the fallback. Now
  only `{{unsubscribe_url}}` may be a whole link. Other tags may come only
  after a fixed `https://host/` (in the path, query or fragment) or in a
  `mailto:` address. This covers button and image links, text-block links,
  and every `href` in your own HTML (a `merge_tag_link` markup error).
  Saving refuses such a link, and the email check, test send and launch
  refuse one saved earlier. This replaces the "or a merge tag" in the MG-19
  links rule below. Checking each contact's links at send time instead
  would cost a lookup for each distinct link in every batch.

## 2026-11-19: Import list checks and list source (MG-63, reversible defaults)

Picked while building MG-63; easy to change.

- **Five list sources**, stored as `form`, `customers`, `personal`, `export`
  and `other` (with a description of up to 200 characters). The API, the CLI
  (`mailgoose import --list-source`, a required flag) and the import page all
  require one. Imports made before this have none.
- **The source is each contact's consent record.** Every contact an import adds
  gets a consent record with source `import`, no IP, the import's id and time,
  and the list source, its description and the file name as its wording. The
  CSV export's signup columns stay for form signups only.
- **The thresholds are config values** (`IMPORT_HOLD_*`, see the README),
  defaulting to the ticket's numbers: role plus disposable over 10% of valid
  rows, invalid over 5% of all rows, shared at least 50% of the file's distinct
  addresses and at least 200. They're first guesses to tune with real imports.
- **The percentages apply to small files too.** A 20-row file with 2 bad rows
  is held. Easy to add a minimum size if that proves noisy.
- **One reason is recorded,** the first that applies: shared list, then risky
  addresses, then invalid rows, then a large first import. The report still
  counts everything.
- **Role addresses** are a vendored list of 65 local parts (info, sales,
  admin, support, noreply ...), matched ignoring `+tags`, dots, dashes and
  underscores. **Disposable domains** are the CC0
  `disposable-email-domains` list (about 10,300 domains, taken 2026-11-19),
  matched on the domain or any parent domain. Both live in
  `internal/emaillists` with their source and date; refreshing them is a file
  swap.
- **The shared-list check compares hashes.** Each import keeps a SHA-256 of
  each distinct address (with a fixed prefix, the same for every account, so
  accounts can be compared), for as long as the import exists. "Shared" counts
  the file's addresses that are in any other account's imports, and records the
  account with most of them. Only admins see the shared count and that account's
  id; the customer sees a plain message and never another account's contacts.
  Hashes of common addresses can be guessed, so they're treated as personal
  data and deleted with the import, the account, or an erased contact.

## 2026-11-19: Sliced first sends (MG-62, reversible defaults)

Picked while building MG-62; each is easy to change.

- **Who is sliced.** An account in its first 30 days, or before its fourth
  launched campaign, whichever ends later. Decided at launch, so a scheduled
  campaign keeps the slice it was launched with.
- **The slice.** 10% of the recipients, rounded up, at least 200, picked at
  random so a bad batch of contacts added last can't hide at the end of the
  list. Lists of 200 or fewer go out whole. `SLICE_PERCENT`, `SLICE_MIN` and
  `SLICE_WAIT` (default 60m) change them.
- **The check uses the slice alone, whatever its size.** The usual check
  needs 500 copies; a slice of 200 would never reach it. So one complaint in
  a slice of 200 (0.5%) pauses the account. Still open for the owner (see
  Open questions).
- **Over the pause limits:** the account is paused through the automatic
  pause, the rest is skipped and its credits come back, and the campaign
  ends as cancelled, with its slice marked `stopped`.
- **Over the early-warning limits only:** the account is throttled (MG-61)
  and the rest held until the throttle lifts, then checked again against
  the pause limits and released or stopped. A campaign throttled already
  waits for the account's current throttle.
- **The campaign's status stays `sending` while it waits;** where it stands
  is in a new `slice` object on the campaign (`sending_slice`, `slice_hold`,
  `held`, `released`, `stopped` or `cancelled`, with the release time).
  This keeps the status list as it is for clients that switch on it.
- **The account can cancel the rest while it waits,** with the usual cancel.
  Nobody else gets it, and the credits come back. A campaign cancelled,
  stopped or suspended before the rest went has its slice marked
  `cancelled`, so the page and the CLI don't still say the rest is coming.

## 2026-11-19: Account suspension (MG-65, reversible defaults)

Picked while building MG-65; easy to change. Suspension leaves credits alone,
as the ticket says.

- **What a suspended account can still do.** Its owner can sign in to the web
  app (new sign-ins work; existing sessions end), which shows only a page with
  why, how to appeal and two downloads: contacts as CSV and campaigns as JSON.
  For 30 days the API answers its session's GET requests, so the export works;
  after that only who's signed in, the account and signing out. Everything
  else is 403 `account_suspended`. API keys and CLI logins are revoked, and a
  CLI login (code or device) is refused while it's suspended.
- **Campaigns.** Scheduled and sending campaigns are cancelled, the same as an
  admin stopping them: the unsent reservations come back. A batch on its way
  stops before its next email. Forms answer 403 `form_closed`.
- **Unsuspend** restores sign-in and sending only. Keys stay revoked, stopped
  campaigns stay stopped, and a pause stays until `mailgoose admin unpause`.
- **Automatic suspension** happens in the same transaction as the second
  automatic pause in 30 days, counted from the `auto_pause` log (sending
  pauses only, not the past-due one, since MG-104). Its actor is
  `automatic`, logged as `auto_suspend`. Other triggers call the same
  `sending.Suspend`.
- **Appeals** go by replying to the suspension email, whose Reply-To is
  `ABUSE_EMAIL` (default `abuse@` the system sending domain). The operators
  get a copy at `OPS_ALERT_EMAIL`.

## 2026-11-19: Early-warning throttle (MG-61, reversible defaults)

Picked while building MG-61; each is easy to change.

- **Thresholds.** 0.1% spam complaints or 2% hard bounces on a campaign of
  500 or more, set by `EARLY_WARNING_COMPLAINT_PERCENT` and
  `EARLY_WARNING_HARD_BOUNCE_PERCENT`. Each must sit under the 0.3% and 5%
  that pause. (Tightened on 2026-11-20 to 0.05% and 2%, under 0.1% and 3%;
  see that entry.) Still open for the owner (see Open questions).
- **When it's checked.** On every bounce and complaint SES reports, like the
  pause check, so a campaign is throttled once it's past 500 copies and over
  the line, while it's still sending, and one whose complaints come in days
  later is still caught. Each campaign throttles its account at most once.
- **How long.** Seven days from the last campaign over the line; another one
  meanwhile starts the seven days again (and counts towards the pause). The
  ramp then starts over at the new-account limit and doubles weekly.
- **Staff-set limits.** A throttle lowers an account's own daily limit to the
  new-account limit too, unless its own is lower already.
- **Third throttle.** The third within 30 days pauses the account through the
  automatic pause, with a reason that says so, instead of throttling it.
- **Notices.** The owner is emailed from `notices@` the system sending domain;
  the ops address gets the same alert as a pause, marked as a throttle.

## 2026-11-19: The image CDN can be turned off; off on staging for now (owner decision)

AWS refused staging's CloudFront distribution ("Your account must be verified
before you can add new CloudFront resources"); only AWS Support can lift that.
The owner is opening a case and chose, in his words, "Make the CDN optional".

- **`images_cdn`** (stack variable, default true) turns CloudFront on or off
  per environment. Staging sets it to false until AWS allows CloudFront;
  prod keeps the default.
- **Without the CDN the bucket stays private.** No public access, no public
  bucket policy. The API serves each image at `PUBLIC_BASE_URL/images/<key>` by
  redirecting to a presigned GET URL that lasts a few minutes, so the URLs in
  sent emails never expire. The API role gains `s3:GetObject` on the bucket.
  (Reversible default: a redirect rather than streaming the file through the
  API, so the API sends no image bytes.)
- **Turning it back on is the one variable.** With the CDN, `IMAGES_BASE_URL`
  is the CloudFront address and new uploads use it; images uploaded without it
  keep their API URLs, which the API goes on serving by presigned redirects
  with the CDN on (MG-24 review).

## 2026-11-19: Accessibility and browser pass (MG-59, reversible defaults)

Picked while building MG-59; easy to change.

- **Every web unit test also runs axe.** `renderApp` checks the rendered
  page against WCAG 2.2 AA and axe's best practices after each test, so a
  new screen can't merge with a violation. jsdom does no layout, so color
  contrast is left to the browser check below; preview frames (the
  customer's own email or form) are skipped.
- **A real-browser axe pass in CI.** After the end-to-end flow, Chromium
  runs axe, contrast included, on every main page, signed in and out.
- **The manual browser pass is automated.** The end-to-end flow runs in
  Chromium, Firefox, WebKit (standing in for Safari) and Edge on every pull
  request. A check on a real Mac and iPhone is left for the launch
  checklist.
- **Fixes it found:** an empty designer column was an empty list, and a
  heading block with no text was an empty heading. On the sign-in, sign-up
  and policy pages the logo and footer sat outside any landmark; they're now
  in a header and footer.
- **The session cookie isn't Secure on the local stack.** WebKit won't keep a
  Secure cookie from `http://localhost`, so sign-in failed there. The cookie
  drops Secure only for a plain-HTTP request straight to localhost or a
  loopback address with no `X-Forwarded-Proto`; anything through the load
  balancer, staging and prod included, stays Secure.

## 2026-11-19: End-to-end tests (MG-58, reversible defaults)

Picked while building MG-58; easy to change.

- **The local worker plays SES's mailbox simulator.** With the fake sender
  and no SES events queue, mail to `success@`, `bounce@`, `ooto@`,
  `suppressionlist@` or `complaint@simulator.amazonses.com` (a `+label` is
  allowed) gets the event SES would publish, a second later, through the
  same handler as the real queue. So bounces and complaints are tested end
  to end with no AWS, and the same addresses work against staging's real
  SES.
- **The CLI test is a shell script** (`scripts/e2e-cli.sh`, `make e2e-cli`)
  that runs only `mailgoose ... --json`, plus `curl` for the one-click
  unsubscribe a mail client would make. It signs up with the emailed code,
  makes a full API key and uses only that from then on.
- **The browser test is Playwright, Chromium only**
  (`web/e2e/`, `make e2e-web`). The other browsers are MG-59's manual pass.
  (Changed in MG-59: it runs in four browsers.)
- **Both run in a new `End-to-end` CI job** against `scripts/dev.sh`, with
  Postgres as a service and mail written to `.local/mail`. The runner's own
  Node is used, as in the Go job.
- **The test emails have no links to other sites,** because the email check
  follows every link and the tests shouldn't depend on another site being
  up. Click tracking stays covered by the unit tests.
- **Against staging,** the CLI script needs the mail it reads from
  `.local/mail`; running it there waits for a way to read staging's mail.

## 2026-11-19: Monitoring and alarms (MG-53, reversible defaults)

Picked while building MG-53; easy to change. The owner applies it and picks
the address alarms go to.

- **Error tracking is CloudWatch, not Sentry.** The app already logs JSON
  lines that ECS ships to CloudWatch Logs; a metric filter counts the
  `ERROR` lines per service and alarms at 5 in 5 minutes. No new vendor,
  account, secret or data leaving AWS. Sentry (or similar) can be added
  later for stack traces and grouping without changing the alarms.
- **Worker log lines carry `queue` and `message_id`**, the worker's
  counterpart to the API's `request_id`, added from the context so a
  handler's own lines carry them too.
- **Alarms go to one SNS topic per environment, by email.** The address is
  set in a git-ignored `alerts.auto.tfvars`, so no personal address is
  committed. With none set, alarms only show in the CloudWatch console.
- **Thresholds**: a queue's oldest message over 15 minutes; any message on
  a dead-letter queue; over 5% of API requests failing with a 5xx in 5
  minutes, judged from 20 requests; no healthy API task for 5 minutes; no
  api or worker task reporting for 10 minutes.
- **SES bounce and complaint rate alarms are in prod only**, since those
  metrics cover the whole AWS account that staging shares. They fire at
  4% bounces and 0.08% complaints, under AWS's review levels of 5% and
  0.1%. They start when prod is first applied. (Moved to staging until prod
  runs, with an earlier warning level, on 2026-11-20: see that entry.)
- **"Task health" uses metrics ECS and the load balancer send for free**
  (the target group's healthy hosts, and whether each service reports CPU),
  rather than turning on Container Insights, which costs extra.
- **Cost**: 10 alarms (12 in prod) and 2 log metrics per environment, roughly $2
  a month each beyond CloudWatch's free tier (10 alarms, 10 metrics).

## 2026-11-19: Policy pages (MG-57, reversible defaults)

Picked while building MG-57; easy to change. The legal text itself is the
owner's to supply.

- **Four pages in the web app, open to anyone:** `/terms`, `/privacy`,
  `/anti-spam` and `/dpa`. Each starts with a "Placeholder" notice and lists,
  section by section, what the final text must cover. The anti-spam page
  already states the rules the app enforces (confirmed opt-in by default, no
  bought lists, unsubscribe link, postal address, held imports, account
  pauses on bounces and complaints).
- **Sign-up links to all four**, in a new tab so the form isn't lost. The
  terms and anti-spam policy are what the checkbox accepts; the privacy
  policy and DPA are linked under it. `mailgoose signup --help` names the
  pages too.
- **The DPA is a page, not a document to sign.** Customers accept it with
  the terms. A countersigned PDF for customers who ask can come later.
- **Which version of the terms was accepted isn't recorded yet;** accounts
  keep `terms_accepted_at` only. Once the real text exists, a version (or
  date) per acceptance is worth adding, so a later change can ask people to
  accept again. (Done in MG-68, above.)

## 2026-11-19: Agent docs (MG-55, reversible defaults)

Picked while building MG-55; easy to change.

- **The agent guide is one Markdown file in the CLI**
  (`internal/cli/agentguide.md`), printed by `mailgoose docs` and copied
  to `docs/api/agent-guide.md`. A test checks every command it shows
  exists, so it can't drift from the CLI.
- **The API reference and `llms.txt` are generated by our own small Go
  tool** (`make docs`) into `docs/api/`, committed, and a test fails when
  they fall behind `api/openapi.yaml` or the CLI. No new npm or hosted docs
  service. Each operation names the CLI command that calls it.
- **They aren't served on a public site yet.** Publishing them (for
  example at mailgoose.app/llms.txt) waits on the marketing site and prod
  DNS.
- **"Every command has an example" means every command that runs.**
  Command groups (`mailgoose email`) only list their subcommands, and help
  topics (`exit-codes`) run nothing.

## 2026-11-19: Dashboard (MG-51, reversible defaults)

Picked while building MG-51; easy to change.

- **Each checklist step is read from the account itself**: a verified
  domain, at least one contact, at least one email, a campaign with a test
  sent (or launched), and a launched campaign. The last two look at the 50
  newest campaigns. Nothing is stored about the checklist, so it can't
  drift from what's true.
- **The checklist hides once all five steps are done.**
- **The latest five campaigns are listed**, linking to the report once one
  has been launched, and to the campaign otherwise.

## 2026-11-19: Credits and billing page (MG-50, reversible defaults)

Picked while building MG-50; easy to change.

- **The ticket's "next fee date and amount" is the plan's next payment**,
  since the fee became a card subscription on Nov 18: the renewal date and
  what the contacts' plan units cost then, before sales tax. A cancelled
  plan shows when it ends instead.
- **The "paused for an unpaid fee" banner shows while the subscription is
  `past_due` or `unpaid`**, on every signed-in page, and links to this page.
  It reads the plan again on each page change, so it goes away once the
  payment goes through. A plan in any status other than `active` or
  `trialing` (such as `incomplete`, a first payment waiting on the bank) is
  marked "Payment pending" rather than "Active".
- **Payments open Stripe's own pages.** The page only goes to an https
  address on stripe.com, and says so if the API answers with anything else.
- **The pack buttons list the four decided packs** (BIL-3). A server set up
  with other packs still prices the purchase itself; the buttons would need
  an API that lists packs to follow it.
- **The page answers at both `/credits` (the menu, and where a credit pack's
  checkout returns) and `/billing` (where the plan's checkout returns)**, and
  the menu item is now "Credits and billing".

## 2026-11-19: Signup form pages (MG-49, reversible defaults)

Picked while building MG-49; easy to change.

- **A new form is made from its name alone**, with the API's defaults
  (email only, double opt-in on), and opened to set the rest.
- **Form options are saved with a button, not autosaved**, because a saved
  change reaches the live form on a site at once (its tags, message and
  confirmation email).
- **The preview is the saved form's own embed code**, in a sandboxed frame
  that runs no scripts and can't submit. It refreshes after each save, so it
  shows exactly what a site gets.
- **Fields are email (always), then first and last name**, each with its own
  label and a required switch. A form keeps the order it was made with.
- **A form that goes to a page keeps its saved message.** The message box is
  hidden in that mode, but the API still needs a message, so an emptied one
  is left as it was saved rather than failing on a field nobody can see.

## 2026-11-19: Report page (MG-48, reversible defaults)

Picked while building MG-48; easy to change.

- **The report shows the CLI's numbers in the CLI's words**: each count with
  its share of the copies sent to one decimal place, opens labeled
  "(estimated)" with a line on why, and clicks per link in the email's order.
- **Numbers are tiles and links a list, not tables**, so the page reads on a
  phone without scrolling sideways.
- **While a campaign is sending, the report counts again every 5 seconds**,
  and a "Count again" button does it on demand. An archived report has no
  button, since its numbers no longer change.
- **The report is linked from the campaign's page** once it has been
  launched and not cancelled.

## 2026-11-19: Campaign pages (MG-47, reversible defaults)

Picked while building MG-47; easy to change.

- **A campaign is made as a draft first**, on its own page (name, email,
  recipients, send time, tracking), then opened to check, test and launch.
  Nothing is sent until the launch summary is confirmed.
- **The recipient count is live**: 0.3 seconds after the recipients change,
  the page asks the API how many subscribed contacts they reach now.
- **Send times are picked in the viewer's own time zone** and sent to the API
  in UTC.
- **The email picker lists the 100 newest emails.** An account with more can
  rename or duplicate one to bring it to the top; a search can come later.
- **Launch uses the same two calls as the CLI and agents**: the first answers
  with the summary and a code, the page shows the summary, and its confirm
  button sends the code back. The code itself is never shown, since the
  button is the person's yes.
- **Cancelling a scheduled campaign takes a second press**, because it can't
  be undone; moving its send time doesn't.
- **A sending campaign's page looks again every 5 seconds** until it has
  finished. Its numbers are the report page's job (MG-48).

## 2026-11-19: HTML code editor (MG-46, reversible defaults)

Picked while building MG-46; easy to change.

- **The editor is CodeMirror 6** (the `codemirror`, `@codemirror/lang-html`,
  `@codemirror/lint`, `@codemirror/state` and `@codemirror/view` packages, at
  pinned versions), not Monaco, which is several times bigger. It's loaded
  only when an HTML email is opened, so other pages don't download it.
- **The live preview renders the typed code in the browser**, in a sandboxed
  frame that runs no scripts, with merge tags filled from the same sample
  contact as the server's preview. It updates 0.3 seconds after typing
  stops, so it never waits on the API.
- **The API checks the markup by saving it.** Each pause in typing saves the
  code (0.8 seconds, as in the designer). Errors come back with their lines,
  are marked in the editor and listed under it, and leave the saved email as
  it was, so a broken draft is never what gets sent. CSS warnings show the
  same way but don't stop the save.
- **An empty HTML email offers a small starter template** with the
  unsubscribe link in it. An uploaded `.html` file replaces the code.
- **The Emails page asks blocks or HTML** when an email is created.
- **HTML emails hide the background color and content width settings**,
  which only blocks emails use.

## 2026-11-19: Designer properties, preview and autosave (MG-45, reversible defaults)

Picked while building MG-45; easy to change.

- **Text blocks are edited on the email as their Markdown**, with Bold,
  Italic, Link, list and merge tag buttons that write it, not as a
  word-processor-style editor. The stored format is that Markdown, so what
  people see while typing is what the CLI and agents see. A richer editor can
  replace it later without changing the API.
- **Autosave runs 0.8 seconds after the last edit**, and straight away when
  another block is selected, the view changes, a block is added, moved or
  deleted, or the page is left. Saves go one at a time, each with the version
  the last one returned. The browser warns before closing a tab with unsaved
  edits.
- **A refused save keeps the edit on screen**, shows the API's reason and
  reads "Not saved" until the next edit saves. A save that meets a newer
  version (someone else saved) drops the edit and reloads, as in MG-44.
- **The merge tag menu takes an optional fallback** and doesn't offer the
  unsubscribe link in the subject, preview text or button text.
- **The preview is the server's render (MG-25)** in a sandboxed frame that
  runs no scripts, filled in with the API's sample contact.
- **The image library shows 24 images at a time**, newest first, with a
  More button.

## 2026-11-19: Designer canvas (MG-44, reversible defaults)

Picked while building MG-44; easy to change.

- **Drag and drop uses the browser's own drag events**, with no library.
  Every block also has Move up, Move down, Duplicate and Delete buttons, which
  are the keyboard and touch way to do the same things.
- **Each change is saved at once** through the block operations API, with the
  email's version. If the email changed elsewhere (another tab, the CLI, an
  agent), the designer says so and reloads instead of overwriting it.
- **Image, button and social blocks ask for their details before they're
  added**, because the API won't take them empty. Headings, text and columns
  go in with starter content to edit.
- **The canvas draws its own preview of each block**, not the server's HTML
  render, so it stays quick. The exact render comes with the preview in MG-45
  and later tickets.
- **An Emails page lists emails and creates block emails**, so the designer
  can be reached. HTML emails open to a note until their editor (MG-46).

## 2026-11-19: Image upload (MG-24, reversible defaults)

Picked while building MG-24; easy to change.

- **The file goes base64-encoded in JSON** (`POST /v1/images`), like every
  other request, so the CLI, agents and the web app share one way in.
  Multipart or a raw body can be added later without breaking it.
- **Up to 1,000 images per account**, so the CDN isn't free file hosting.
  The image's row is added under the account's lock before the file is
  stored, so uploads at once can't pass the cap, and removed again if
  storing fails.
- **No deleting single images.** Sent emails keep pointing at their images,
  so a delete would break them in people's inboxes. An account's images are
  deleted with the account.
- **SVG isn't accepted.** Many mail clients don't show it, and it can carry
  scripts.
- **Images aren't resized or re-encoded**; they're served as uploaded.
- **Storage is an S3 bucket in us-east-2 behind CloudFront**, files cached
  for a year. The bucket and CDN are MG-23 (merged and applied by the
  owner). The API task role has put, delete and list access there (deleting
  an account deletes its images), and the tasks get `IMAGES_BUCKET`, plus
  `IMAGES_BASE_URL` when the CDN is on. Without `IMAGES_BUCKET` the API
  answers 503 to uploads. Local dev stores them in `.local/images`.
- **Without a CDN** (no `IMAGES_BASE_URL`, as on staging while AWS withholds
  CloudFront; see "The image CDN can be turned off"), the API serves images at
  `PUBLIC_BASE_URL/images/<key>` with a 302 to a presigned URL that lasts five
  minutes; the redirect may be cached for a minute. The API role has
  `s3:GetObject` there to presign.

## 2026-11-18: Contacts and tags pages (MG-42, reversible defaults)

Picked while building MG-42; easy to change.

- **Search looks in one field at a time**, email or name, picked next to the
  search box (email by default). The API's filters combine with AND, so one
  box can't search both.
- **A contact added by hand is unconfirmed unless "I have their permission"
  is ticked**, the same choice the import asks for, so nobody is mailed
  without it.
- **Bulk tagging works on the contacts ticked on the page** (up to 50 at a
  time), not on everything a filter matches. The API takes a filter too, so
  "tag all matching" can come later.
- **Import column menus start from a guess** at the usual headers (Email,
  E-mail Address, First name, Surname, Tags and the like). A field left
  unmatched is left out of the request, so the API looks for it under its
  usual headers, as it does for the CLI.
- **Menus list up to 1,000 tags.**

## 2026-11-18: The paid plan is a card subscription (owner decision, confirmed)

The owner: "Deducting credits feels confusing. Maybe we just stick to a
monthly fee with the option to set up annual at sign up for a slight
discount", and "$50 a year is good".

- **The paid plan is a Stripe card subscription:** $5 a month, or $50 a
  year (two months free) chosen when starting it. This replaces the earlier
  decision to take the $5 fee from credits at launch with yearly card
  billing later (2026-11-17 and the MVP decisions below).
- **Unchanged:** credit packs at $20 per 10,000, lasting 24 months; buying
  credits doesn't touch the plan. The free tier stays at 500 contacts and
  1,000 credits a month. The plan still covers the first 2,500 contacts,
  with $5 a month ($50 a year) for each further 10,000 or part of it.
- **Growth mid-period is billed from the next renewal, with no proration**
  (the owner, Nov 19: "Yes to both defaults", to charging at renewal).

## 2026-11-18: Paid plan subscription (MG-40, reversible defaults)

Picked while building the subscription; easy to change.

- **Plan units.** The subscription is one price times a quantity: one unit
  for up to 2,500 counted contacts, one more per further 10,000 or part of
  it, so 2,501 to 12,500 contacts is two units ($10 a month or $100 a year).
- **Prices live in config** (`PLAN_PRICES`, default `month:500,year:5000`)
  and each Checkout session carries the price, like the packs: no Stripe
  products to set up. Tax is added on top, as for packs.
- **Units follow contacts hourly, billed from the next renewal** (Stripe
  `proration_behavior: none`). Growth mid-period isn't charged until the
  renewal; the owner confirmed this on Nov 19 (see the paid plan entry).
- **Credit packs need the paid plan:** a free account gets 409
  `plan_required` and is pointed at `mailgoose plan upgrade`.
- **A live subscription makes the account paid** (no free grant, no contact
  cap), replacing "paid from the first purchase" (MG-39). Past due and unpaid
  still count as live while Stripe retries the card.
- **Past due pauses sending** (code `subscription_past_due`, its own launch
  problem code) and the pause lifts by itself when the payment goes through
  or the subscription ends. A pause for another reason isn't touched. Both
  are in the admin log as automatic.
- **Cancelling is in Stripe's customer portal** (`mailgoose plan manage`)
  and runs to the end of the paid period; then the account is free again
  and keeps its bought credits. Switching between monthly and yearly is
  cancel and start again for now, since the portal can only switch between
  Stripe products.
- **Coming back** after cancelling reuses the same Stripe customer.
- **Deleting an account cancels its subscription at once**, with no refund
  for the rest of the period, before anything is deleted; if Stripe can't be
  reached the delete fails (502) and can be retried.
- **Event order doesn't matter:** on each subscription event the webhook
  reads the subscription from Stripe as it is now and applies that, so two
  events in one second arriving the wrong way round can't leave a paying
  account free. The read happens before the webhook's database
  transaction, so a slow Stripe holds no connection or account lock; a read
  older than the one already applied changes nothing, and a redelivered
  event isn't read again. If Stripe doesn't answer, the webhook answers 503
  and Stripe sends the event again. Without a Stripe client (or if Stripe
  doesn't know the subscription), the event's own copy is applied: an older
  event changes nothing, and a new subscription's `incomplete` state doesn't
  replace a live one from the same second. An old subscription ending
  doesn't touch the current one. A second live subscription for one account
  isn't applied.
- **Past due under another pause:** when staff lift another pause while
  the plan's payment is past due, the past-due pause takes over. Staff
  lifting the past-due pause itself stands.
- **Unit changes** use a Stripe idempotency key naming the units before and
  after and the run, so a change back to an earlier quantity later the same
  day isn't answered from the earlier request.
- **Payments to sort out by hand** (a payment that adds no credits, one for
  a closed account, a second live subscription, a closed account with a
  live subscription) are logged as errors and emailed to `OPS_ALERT_EMAIL`
  when it's set. The email goes once the event is recorded, so a failed
  attempt that Stripe retries doesn't send it twice.
- **The worker checks hourly** for unit changes and for credits past their
  expiry.

## 2026-11-18: Buying credits with Stripe Checkout (MG-39, reversible defaults)

Picked while building MG-39; easy to change.

- **No Stripe products.** Pack prices live in config (`CREDIT_PACKS`,
  defaulting to the decided packs) and each Checkout session carries its
  pack's price, so Stripe needs no products or prices set up, and changing
  a price is a config change.
- **A small Stripe client** of our own (one form post), not the Stripe SDK.
- **Sales tax is added on top** of the pack price (`tax_behavior:
  exclusive`), worked out by Stripe Tax from the billing address Checkout
  asks for. Whether prices should include tax instead is left open below.
- **Receipts** go to the account's sign-in address, set on the session.
- **Keys** come from the `<env>/app` secret. Only prod may use a live key
  and prod only a live one; a wrong key turns buying credits off (with a log
  line) instead of stopping the server.
- **The webhook trusts the pack, not the session alone:** a paid session
  adds credits only if its amount and currency match the pack's price. One
  that doesn't is logged as an error and adds nothing.
- **Price changes apply to new checkouts.** Each session carries the price
  and credits it was opened at, and a paid session is credited at those, so
  changing `CREDIT_PACKS` while a checkout is open (they last up to 24
  hours) doesn't strand a payment. Only mailgoose's own key can set a
  session's metadata.
- **A payment for an account that's gone or closed** adds nothing, is
  logged as an error to refund by hand, and answers Stripe with 200 so it
  isn't retried for days.
- **Paid from the first purchase:** the account becomes paid when its first
  pack is paid for, and `paid_since` records when (the monthly fee, MG-40,
  counts from it). It gets no more free monthly grants. (Replaced the same
  day: the subscription makes an account paid; see the paid plan entries
  above.)

## 2026-11-18: Campaign reports (MG-38, reversible defaults)

Picked while building MG-38; easy to change.

- **Counted when asked**, not rolled up: the report is one query over the
  stored events, so it's as fresh as they are (well inside 5 minutes).
- **Recipients** are the copies actually sent; skipped ones aren't counted.
- **Bounced** counts hard bounces only. Soft bounces that later delivered
  aren't bounces.
- **Unsubscribes** count people who used this campaign's link, once each.
- **Credits used** is what the campaign holds net of what came back; while
  it's sending that includes credits for copies still to go.
- **Untracked campaigns** report opens and clicks as null, not 0.
- **Per-link clicks** are by the link's position in the email. A link
  whose address differs per copy (merge tags) shows only its site, so no
  one person's link is in the report.
- **12-month retention** is per campaign: once a finished campaign was
  launched more than 12 months ago, its report is saved and all its raw
  events deleted together, so its numbers don't drift. Other events are
  deleted when they're 12 months old. Unsubscribe and consent records and
  the send records themselves are not raw events and are kept.
- **A campaign still sending or paused** past 12 months keeps all its raw
  events, so its live report doesn't drift; it's archived once it's sent,
  cancelled or failed. Two pruners archiving the same campaign at once save
  it once; the second skips it.

## 2026-11-18: Open and click tracking (MG-37, reversible defaults)

Picked while building MG-37; easy to change.

- **What's tracked:** links in the HTML part to `http` or `https`
  addresses, up to 2,000 characters. The unsubscribe link, `mailto:` and
  other links, and the plain-text part are left alone. Test sends aren't
  tracked.
- **Tracked after personalizing**, per copy, so links filled in by merge
  tags are tracked too.
- **The link carries its destination**, signed with the account's
  unsubscribe key under its own label, so the redirect needs no lookup and
  a changed link can't redirect anywhere.
- **A click counts as an open** when the copy has none yet, since many mail
  apps block the pixel.
- **No IP address or browser** is stored with an open or click.
- **A click keeps only the link's site and path,** not its query, fragment
  or user info, where merge tags usually land; a path holding an address
  keeps only the site. The reader still goes to the whole link.
- **An account with no link key** is remembered for a minute (up to 10,000
  of them), so forged tokens naming it don't each read the database.
- **The pixel always loads**, even for a bad token, so mail apps show no
  broken image; only valid tokens are recorded.
- **Per-IP limit** of 20,000 a minute on `/t/`, well above other recipient
  pages, because mail providers fetch images through a few proxies.
- **Turning SES's OPEN and CLICK events off** in `infra/` is a separate PR
  for the owner to merge and apply; until then the worker drops them, as
  it already does.

## 2026-11-18: Send limits, account health and admin tools (MG-34, reversible defaults)

Picked while building MG-34; easy to change.

- **Limit schedule:** 1,000 a day for the first 7 days, then doubling each
  week (2,000, 4,000, 8,000) up to the 10,000 default, while the account's
  last 30 days are clean. An account that isn't clean is held at 1,000.
- **Clean** means the account's campaigns over 30 days are under 0.3%
  complaints and 5% hard bounces (judged on 500 or more sent), and none of
  them paused it. (0.1% and 3% since 2026-11-20, MG-79.)
- **Rates count people**, not events: two complaints from one recipient
  count once.
- **A campaign pauses its account once.** After an admin lifts the pause,
  more bounces on the same campaign don't pause it again. An account an
  admin had already paused keeps that pause and its reason.
- **Ops alert:** `OPS_ALERT_EMAIL` is optional; unset, an automatic pause is
  only logged as an error. Setting it on the ECS tasks is an infra change
  for the owner.
- **Who is an admin:** a flag on the user, granted only with `mailgoosed
  admin grant` from the server. Admin endpoints take a person's sign-in (CLI
  token or web session), never an API key.
- **Every admin action needs a reason** (500 characters at most), logged
  with who and when in `admin_actions`, which is kept when the account is
  deleted.
- **Credit grants:** at most 1,000,000 at a time, lasting 24 months like
  bought credits. They don't stand in for the free monthly grant.
- **Stopping a campaign** ends it `cancelled`, its unsent rows `skipped`
  ("stopped by mailgoose") with their credits back.

## 2026-11-18: SES events (MG-33, reversible defaults)

Picked while building MG-33; easy to change.

- **Soft bounces "in a row"** are counted per contact, across campaigns,
  and a delivery to that contact clears the count. `Undetermined` bounces
  count as soft.
- **A complaint outranks a bounce:** a complained contact never becomes
  `bounced`. Both stop all sending to the address.
- **Which mail changes a contact:** campaign copies, and double opt-in
  confirmations (matched to the account's contact by address). Test sends
  and mailgoose's own mail (sign-in codes) are stored but change no
  contact.
- **A copy with no recorded message id** (sent, but the record failed, or
  the event came first) is matched by its campaign tag and the bounced or
  complained address, among that campaign's recipients only.
- **An unsubscribed contact:** soft bounces leave it unsubscribed, so a
  form can still bring it back. A hard bounce marks it `bounced`, since
  the address is gone.
- **Duplicates:** an event is stored once, keyed by a hash of its body;
  SNS and SQS can deliver the same one more than once.
- **Kept events:** `send_events` holds no address and goes when the
  account is deleted. Reports (MG-38) and account health (MG-34) read it.

## 2026-11-18: Scheduled campaigns (MG-32, reversible defaults)

Picked while building MG-32; easy to change.

- **Cancel and reschedule need a full-scope key,** like launch, since they
  act on a launched campaign. Cancel asks for `--yes` in the CLI.
- **Only before sending starts.** A campaign already `sending` can't be
  cancelled or moved here; stopping one in flight is the kill switch
  (MG-34).
- **Cancelling can't be undone.** The recipients are marked skipped and
  every reserved credit comes back; to send it after all, make a new
  campaign.
- **Starting due campaigns:** the worker checks every 15 seconds, and the
  send dispatcher (which runs in the API when there's an SQS queue) also
  starts one it reaches first. Either way a conditional update starts it
  once.
- **Time zones:** times are stored and returned in UTC. The CLI shows them
  in the account's time zone and reads a time without an offset in it. The
  web app has no campaign pages yet; they'll do the same.

## 2026-11-18: Send pipeline (MG-31, reversible defaults)

Picked while building MG-31; easy to change.

- **Limits:** 10 emails a second across all workers
  (`SEND_RATE_PER_SECOND`), and per account 10,000 in any 24 hours, 1,000 in
  its first 7 days (CMP-7's number). An account's own `daily_send_limit`
  column overrides both; MG-34 (account health) is what will raise or lower
  it. The 24 hours are a rolling window, not a calendar day.
- **The rate is global,** kept by one row in Postgres that every worker
  takes its next slot from, so adding workers never raises it. SES's own
  account quota stays the outer limit. Only a copy that will really go out
  takes a slot: a row is claimed first, so skipped rows and a redelivered
  batch's sent rows don't use one (MG-31 review follow-up, 2026-11-19).
- **A batch stays invisible on the queue while it runs.** The rate is
  shared, so a batch can outlast the queue's 120-second visibility timeout;
  the worker extends it every 60 seconds until the batch is done, rather
  than letting SQS deliver it again and use up a try (MG-31 review
  follow-up, 2026-11-19).
- **A send cut off mid-way is not retried.** If a worker dies between
  claiming a row and recording it sent, the copy may have gone out, so
  after 10 minutes the row ends `failed` and its credit comes back. Missing
  one email is preferred to sending two (CAM-8). A copy that went out but
  couldn't be recorded is logged at error level with its message id, so it
  can be matched up by hand.
- **A refused send is retried** with the batch, up to 5 tries (the queue's
  redrive limit); then the row is `failed`, its credit back, and the message
  lands in the dead-letter queue.
- **The dispatcher runs in the API** when there's an SQS queue, because only
  the API's role may send to it (no infra change), and in the worker when
  there isn't (local).
- **MG-31 starts due scheduled campaigns.** MG-32 keeps cancelling and
  rescheduling.
- **A campaign where nothing went out ends `failed`;** if any copy went out
  it ends `sent`, with the failures counted on its rows.

## 2026-11-18: Form submissions and double opt-in (MG-36, reversible defaults)

Picked while building MG-36; easy to change.

- **Bots learn nothing.** A filled honeypot or a post under 2 seconds after
  the page opened gets the same success answer as a person and is dropped.
  The 2-second check needs the embed script; a plain HTML post has only the
  honeypot and the signed stamp. A missing or forged stamp is a visible 400,
  since it means the site's code is broken, not a bot.
- **Limits:** 10 posts a minute per IP and 600 a minute per form, in memory
  per API task like the API's own limits. Over them is a 429.
- **The answer doesn't depend on the address.** New, already subscribed,
  unsubscribed, bounced: the person sees the form's success message or
  redirect, so a form can't be used to learn who's on a list.
- **A double opt-in form needs a verified From.** Without one it refuses
  signups (503 `form_not_ready`) rather than adding people it can't confirm,
  and `form get` lists the problem.
- **Unsubscribed addresses come back only by confirming,** through any form,
  with or without double opt-in. A contact deleted after unsubscribing is the
  same (its suppression hash). Bounced and complained addresses get no
  email and stay as they are.
- **Existing contacts:** the form's tags are added and names only fill in
  blanks; a signup never overwrites a name.
- **At most one confirmation email per contact an hour**; a resubmission in
  that hour gets the normal answer and no email. Confirm links last 7 days.
  The hour is stamped in the signup's transaction, before the email goes,
  and cleared if the send fails, so posts that arrive together still send
  one (MG-36 review follow-up, 2026-11-19).
- **Opening a confirm link changes nothing;** the page's button confirms,
  because mail scanners open links.
- **Over the free contact limit** a signup or a confirmation is refused
  (409); the person is asked to try later. Nothing tells the account owner
  yet; MG-51's dashboard can. While the account is full, every signup gets
  that answer, including one from an address already on the list, so the
  answer still doesn't show who's on it; an existing contact's tags aren't
  added then (MG-36 review follow-up, 2026-11-19).
- **Counts are columns on the form** (`signups`: posts taken, a repeat
  counts again; `confirmations`: links used that left the contact
  subscribed), not computed from consent records, so deleting contacts
  doesn't change them. A link used by a contact that has since bounced or
  complained is recorded on its consent but not counted (MG-36 review
  follow-up, 2026-11-19).
- **Consent records** keep the time, IP, form, the form's wording (name,
  field labels, button, and with double opt-in the confirmation subject and
  text) and the confirmation time. Deleting the form keeps them; deleting or
  erasing the contact deletes them. The data request lists them all and the
  CSV export adds four `signup_` columns from the latest.

## 2026-11-18: Three open questions settled (owner decision, confirmed)

The owner accepted the defaults:

- **Sending domains stay as they are for now.** An unverified domain isn't
  taken over by another account after 72 hours; an account keeps a domain
  it added until it removes it. (MG-13)
- **An account can't move an unsubscribed contact back by hand.** People
  who unsubscribed come back only by signing up again through a form and
  confirming (MG-14, MG-36).
- **A partial block of 10,000 contacts rounds up** in the monthly fee:
  2,501 to 12,500 counted contacts is one extra block (MG-40). (Still holds
  for the paid plan's units.)

## 2026-11-18: Launch (MG-30, reversible defaults)

Picked while building MG-30; easy to change.

- **Only drafts can be changed, tested or launched.** A scheduled campaign
  has been confirmed as it is, so it's locked like a sending one. This
  replaces MG-27's "a scheduled campaign keeps a send time" (it can't be
  edited at all now) and MG-29's "only draft and scheduled campaigns can be
  tested". Changing a scheduled campaign's time, or taking it back to a
  draft, waits for MG-32's reschedule and cancel.
- **Recipients are fixed at launch**, scheduled campaigns included: the
  credits reserved match the people it goes to. Contacts who unsubscribe or
  bounce before their copy goes are skipped and their credit given back
  (MG-31).
- **The send queue starts as a Postgres outbox** (`send_queue`), written in
  the launch transaction. MG-31 moves due rows onto SQS, so a launch can't
  be lost between the database and the queue.
- **One code per campaign**, 8 characters from an alphabet without look-alike
  letters, shown as `XXXX-XXXX`. A new summary replaces the old code. Codes
  allow 5 wrong tries, then a new summary is needed.
- **Links are checked at the summary, not at the confirm**, so confirming
  doesn't wait on other sites. Link problems are warnings anyway.
- **The recipient count may change between summary and confirm** (a new
  signup, say). The confirm reserves for the count at that moment and
  answers with it. Contact changes don't make the code stale, unless the
  audience grew by more than a tenth (next bullet).
- **A code is refused when the audience grew by more than a tenth** of the
  summary's count, rounded up (MG-30 review follow-up, added 2026-11-19).
  The code remembers the summary's count; past the allowance the confirm
  answers `invalid_confirmation` with reason `audience_grew`, the count
  summarized and the count now, and nothing is launched. Fewer recipients
  than summarized always launch. The allowance lets a few signups during
  the 15 minutes through without a new summary. Open for the owner (see
  Open questions).
- **A campaign that reaches nobody, or whose send time has passed, is
  refused** rather than launched to nothing or sent late.
- **Accounts get `sending_paused_at` and `sending_paused_reason`** now, so
  launch can refuse a paused account; MG-34 sets them.

## 2026-11-18: Test sends (MG-29, reversible defaults)

Picked while building MG-29; easy to change.

- **Who a test can go to:** the account owner's address, or any address on
  a verified sending domain of the account, subdomains included, up to 5
  per test. Anything else is refused, so a test can't be used to mail
  strangers.
- **Tests skip no one silently; a suppressed address is refused.** An
  address whose contact unsubscribed, bounced or complained, or that a
  deleted contact left on the suppression list, gets
  `test_recipient_suppressed` rather than a test, since a send there costs
  reputation like any other. The owner's own address is never refused.
  (Added after the MG-29 review.)
- **50 a day is a rolling 24 hours**, counted per message, not per request.
  ~~A test that's counted and then fails at the mail provider still counts,
  so retries can't get round the limit.~~ Changed Nov 21 (MG-101, above):
  only a copy that may have gone still counts.
- **Only draft and scheduled campaigns can be tested.** A campaign that's
  sending or done gets a 409, before any readiness check.
- **A test must pass the same checks as a launch** (verified From, subject,
  postal address, merge tags), with every problem listed at once, so what's
  tested is what will send.
- **Merge tags come from the contact with the test address** when there is
  one; otherwise only the address is known and fallbacks show.
- **A test's unsubscribe link goes to `/u/test`**, which explains it was a
  test and changes nothing, rather than unsubscribing the tester.
- **The campaign records its last test's time and the campaign and email
  versions it was made from** (`last_test`), so MG-30 can tell whether
  anything changed since.
- **The API server now builds its mail sender whenever it has a database**,
  not only when it signs people in with its own sending domain, because
  test sends need it. Locally it's still the fake sender, which keeps mail
  in a folder.

## 2026-11-18: Unsubscribe links (MG-28, reversible defaults)

Picked while building MG-28; easy to change.

- **Opening the link doesn't unsubscribe; one click on its page does.**
  Mail security scanners open links in emails, so a GET that unsubscribed
  would remove people who never clicked. The mail app's one-click button
  (RFC 8058) posts and needs no page.
- **Tokens never expire** and name the account, contact and campaign,
  signed with a per-account key kept in the database (`unsubscribe_keys`),
  so no new server secret is needed and the API and workers can both make
  and check them. A tampered token fails its signature before anything is
  looked up.
- **Unsubscribe pages sit on the app's URL** (`WebURL`, `/u/<token>`), the
  same origin as the web app. The send workers (MG-31) need that URL to
  build links.
- **Unsubscribing records** the time, campaign and source (`link` or
  `one_click`). Records outlive the contact and the campaign, so a report's
  unsubscribe count (MG-38) stays right. Bounced and complained contacts
  stay as they are; an unconfirmed contact becomes unsubscribed.
- **The done page points to the account's signup form to come back.** No
  "resubscribe" button, which keeps the open question on resubscribing
  open.
- **The pages show the address and the account's name**, so a person with
  more than one address knows which one left.
- **The recipient pages are limited per IP only** (1,200 a minute), whatever
  Authorization header a request carries, so a client can't get a fresh
  bucket per header. A recipient over the limit gets a page with
  Retry-After, not the API's JSON, and a limited POST is logged as a
  warning so blocked one-click unsubscribes show up. (Added after the MG-28
  review.)

## 2026-11-18: Campaigns (MG-27, reversible defaults)

Picked while building MG-27; easy to change.

- **Recipients** are `{"all": true}` or `{"tag_ids": [...]}`, up to 20 tags,
  matched as any. A new campaign must say which; there's no default, so
  nothing goes to everyone by accident. A campaign whose only tags are
  deleted reaches nobody until it's given new recipients; it never falls
  back to everyone.
- **Status moves:** draft to scheduled or sending (launch); scheduled to
  sending, back to draft (unschedule) or cancelled; sending to sent,
  paused, failed or cancelled; paused to sending, cancelled or failed.
  Sent, cancelled and failed are final. Launch, the scheduler and pausing
  (MG-30 to MG-34) make the moves through `campaigns.SetStatus`; no
  endpoint changes status yet.
- **Only drafts can be deleted.** Anything past draft stays for its record;
  a scheduled campaign is cancelled instead (MG-32).
- **A scheduled campaign keeps a send time.** Setting it to "when launched"
  is refused; unscheduling comes with MG-32.
- **Send times** must be in the future and at most a year ahead.
- **Every edit moves `version` on**, and deleting a tag moves the version
  of the draft and scheduled campaigns that had it, so a launch
  confirmation code (MG-30) can go stale when the campaign changes.
  `version` on an update is optional; when given, a stale one is refused.
- **Deleting an email leaves its draft campaigns with no email**
  (`email_id: null`), which launch will refuse. Launched campaigns get a
  copy of the email (MG-30), so they're not affected.
- **`recipient_count`** is counted on every single-campaign response, not
  stored. Lists leave it out to stay fast.

## 2026-11-18: Signup forms (MG-35, reversible defaults)

Picked while building MG-35; easy to change.

- **Form posts go to `/f/{form_id}`** on the app's URL. MG-36 takes them.
  A post that asks for JSON gets `{message, redirect_url}` back, or the
  usual error; a plain post gets a redirect.
- **Each form has its own signing key** for the embed's timestamp, so no
  new server secret or infrastructure is needed. Deleting the form drops
  the key.
- **The timestamp is signed when the embed code is made**, not when the
  page loads, since a form with no script can't ask for one. The optional
  script also sends how long the page was open (`_mg_ms`), which MG-36 can
  use for the minimum time to submit. MG-36 may add a token endpoint if
  that proves too weak.
- **The honeypot field is named `website`**, hidden off screen and skipped
  by keyboards and screen readers.
- **Redirects must be https.**
- **Field order and labels** are set with `--file` (or the API); the flags
  cover the common cases: `--first-name` and `--last-name` take off,
  optional or required.

## 2026-11-19: Image storage bucket and CDN (MG-23, reversible defaults)

The owner asked for this as a PR to merge (Nov 19). Picked while writing it;
easy to change.

- **CDN address:** the distribution's own `*.cloudfront.net` name. A name
  like `img.mailgoose.app` needs an ACM certificate in us-east-1, which the
  AWS project's Region rule doesn't allow, so it waits.
- **Price class 100** (North America and Europe edges), the cheapest. Images
  still load everywhere, just from farther away outside those regions.
- **SSE-S3 encryption**, public access blocked, bucket owner enforced, and a
  bucket policy that refuses anything but TLS. Only the distribution may read.
- **The API task role** may put, delete and list objects in the bucket
  (uploads, and deleting an account's images). The worker gets no access.
- **Staging's bucket can be destroyed with images in it**; prod's can't
  (`force_destroy` follows `deletion_protection`).
- **No versioning:** an image's name never changes what it holds, and
  images are only deleted with their account.

## 2026-11-19: Email check hardening (MG-26 follow-up, reversible defaults)

From the MG-26 review; easy to change.

- **Link checks dial ports 80 and 443 only.** A link on another port is
  reported as not checked, so the check can't be used to probe other
  services from our addresses.
- **One account's checks fetch links at most 10 times a minute.** Checks
  past that still run and report everything else; their links come back as
  not checked, with when to try again. The limit is on the check endpoint
  only.
- **More ranges count as internal:** 240.0.0.0/4 (reserved), 2002::/16
  (6to4) and fec0::/10 (old site-local).
- **On a blocks email**, `missing_unsubscribe` reports the path `blocks`.

## 2026-11-18: Email check (MG-26, reversible defaults)

Picked while building MG-26; easy to change.

- **Which link problems block a launch:** a link that isn't a full web
  address, a page that answers 404 or 410, or a site whose name doesn't
  exist. Other error statuses (403, 429, 5xx) and timeouts are warnings,
  since many sites refuse automated requests. `http://` links are a
  warning.
- **Images without alt text are a warning**, not an error.
- **Size:** over 102 KB as rendered is an error; over 90 KB is a warning,
  since link tracking adds a little at send time.
- **Link limits:** 3 seconds per link, 10 seconds in all, 8 at a time, up
  to 50 links and 5 redirects. Links beyond those are reported as not
  checked.
- **Private addresses are never fetched.** The guard runs on the address
  each connection dials, with no proxy, so DNS names and redirects can't
  get around it.
- **The From address checked** is the email's own, else the account's
  default.
- **The check answers 200 with `ok: false`** when there are errors; a
  draft-scoped key may run it.

## 2026-11-18: Email preview (MG-25, reversible defaults)

Picked while building MG-25; easy to change.

- **Sample contact:** Alex Rivera, alex@example.com, with the unsubscribe
  link pointing at `#unsubscribe`. Previewing as a real contact can come
  with the email check or the designer.
- **No postal address yet** shows a placeholder footer in the preview
  instead of refusing it, so an email can be designed before Settings is
  filled in. Sending still refuses (CMP-2).
- **Mobile** is a wrapper page with the email in a 375 pixel iframe, so the
  email's own media queries apply in any browser.
- **Merge tag problems refuse the preview** (422 `invalid_merge_tags`)
  rather than showing the raw tag, so the same mistake can't slip through
  to a send.
- **The preview page is sandboxed** by its Content-Security-Policy: no
  scripts, forms or requests other than images, styles and fonts.
- **`--open` only at a terminal**, so an agent running the CLI never
  launches a browser on the person's machine by accident.

## 2026-11-18: HTML emails (MG-22, reversible defaults)

Picked while building MG-22; easy to change.

- **Errors stop the save**, not only the send: import, create and document
  replace all refuse markup with errors, so a stored html email is always
  sendable once it has content. Empty markup is allowed until the first
  import. A code editor that saves as you type (DES-10) may need a draft
  save that skips the check; that's for its ticket.
- **More than the ticket's list is refused:** frames (`frame`, `frameset`)
  with iframes, embedded objects (`object`, `embed`, `applet`), and
  `vbscript:` with `javascript:`. Mail clients don't show any of them.
  After review, also `data:` links, `<base>`, `<meta http-equiv="refresh">`
  and `javascript:` inside a `<style>` element.
- **The unsubscribe link must be a real link:** an `a` (or `area`) whose
  `href` is exactly `{{unsubscribe_url}}`. The tag inside a comment or as
  plain text doesn't count. `CompileHTML` runs the same check, so markup
  that was never imported can't be sent.
- **Malformed markup** means a non-void element that never closes, or an
  end tag that closes nothing or skips an open element. End tags HTML lets
  you leave out (`p`, `li`, `td`, `tr` and the like) aren't required.
- **102 KB is 104,448 bytes** (102 × 1,024), Gmail's clipping point.
- **The postal address footer** is added at send time, not on import, so
  it follows the account's current address. It's skipped when every line
  of the address already shows in the email's text (ignoring case and
  spacing).
- **The CSS warning list** is in the README and `emails.UnsupportedCSS`.

## 2026-11-18: Email renderer (MG-21, reversible defaults)

Picked while building MG-21; easy to change.

- ~~**Social links render as text** ("Instagram · Website"), not icons, until
  image hosting lands (MG-23). Icons need hosted images.~~ Replaced by the
  icons of MG-109 (2026-11-21).
- **HTML emails aren't rendered by the block renderer.** MG-22 validates
  them and adds the postal address footer.
- **No postal address, no render.** `Compile` refuses an account without
  one, so no campaign email can leave without it (CMP-2).
- **Merge values are HTML-escaped**, also inside links, and never
  URL-encoded. A link that is a whole tag (`{{unsubscribe_url}}`) is filled
  as is.
- **Fallbacks** work on first name, last name and email, up to 100
  characters, without `{` or `}`. The unsubscribe link takes none.
- **Links in text** must be `https://`, `http://`, `mailto:` or a whole
  merge tag; anything else is a lint error.
- **Look:** system font stack, 16px body text, near-black text on white,
  a light grey page, dark buttons by default. These are the email's
  defaults, not the app's brand; a customer's email shouldn't look like
  mailgoose.

## 2026-11-18: Deleting an account, and the settings pages (MG-43, reversible defaults)

Picked while building MG-43; easy to change. No ticket covered AUTH-6's API,
so MG-43 builds it along with the page.

- **Deletion is immediate**, not within 30 days: nothing waits in a queue, so
  nothing can be forgotten. AUTH-6 allows up to 30 days, so a grace period
  can be added later.
- **What stays:** the credit ledger (payments and refunds need it) and the
  account row, marked `closed` with its name set to "Deleted account" and the
  From name, From address and postal address cleared. Everything else with
  the account's id goes, including SES identities for its domains. A test
  fails when a new table with an `account_id` isn't listed as deleted or kept.
  Sign-in code rate-limit rows (by address) age out on their own.
- **Confirmation is the exact account name**, in the API (`?confirm=`), the
  CLI (`--confirm`) and the web page (typed). A mismatch is a 422
  `confirmation_mismatch`.
- **Who can:** a signed-in person or a full-scope key; a draft key gets 403.
- **A closed account gets no monthly free grant.**
- **New API keys default to draft scope** in the web form, since a key is
  usually for an agent or a script; full is one click away.
- **Brand tokens:** the palette in `docs/brand.md`, tuned for WCAG 2.2 AA:
  deep periwinkle `#5562A3` for primary buttons and links, charcoal text on
  a lightened cream, a darker warm grey `#8C7A72` for input borders (3:1),
  and beak orange only as decoration (it fails as a background for text).
  Dark mode uses a lighter periwinkle on a charcoal background. A test checks
  every pair.

## 2026-11-18: Block operation details (MG-20, reversible defaults)

Picked while building MG-20; easy to change.

- **One endpoint per operation**: list, add, update (PATCH the block's
  `fields`), move and remove under `/v1/emails/{id}/blocks`. Each change
  names the version read, like every other email change; remove takes it as
  `?version=`. Add, update and move answer with the block where it now is and
  the whole email; remove answers with the email.
- **Places:** `after` a block id on its own, or `index` (where the block ends
  up) at the top level, or `parent_id` plus `column` with an optional `index`.
  No place means last, which at the top level is just before the footer.
- **The footer is locked:** it can't be removed, moved or added, and nothing
  goes after it (422 `footer_locked`). Its text can still be updated.
- **Listing an html email's blocks** is a 422 `kind_mismatch`, not an empty
  list, so an agent learns it's on the wrong kind of email.
- **CLI:** `mailgoose email blocks list|add|update|move|remove`. Common fields
  have flags (`--text`, `--level`, `--align`, `--src`, `--alt`, `--href`,
  `--width`, `--color`, `--thickness`, `--height`, `--background-color`,
  `--text-color`); `--data` takes any fields as JSON and flags win over it.
  `--in` and `--column` place a block in a column. `--type columns` without
  `--data` starts with two empty columns. Without `--version` a change applies
  to the email as it is now. Removing a block needs no `--yes`.

## 2026-11-18: Email document details (MG-19, reversible defaults)

Picked while building MG-19; easy to change.

- **Text blocks hold a small Markdown subset** (`**bold**`, `*italic*`,
  `[text](https://...)`, `- ` and `1. ` lists, blank lines between
  paragraphs), not HTML, so agents can write them and the renderer (MG-21)
  decides the markup. Headings are one plain line.
- **Settings live in the document**, next to the blocks (DES-1), for both
  kinds. Fields a request leaves out take defaults: empty subject, preview
  text and From name, no From address or reply-to, background `#f4f4f5`,
  width 600 (480 to 800). From and reply-to are only checked as addresses
  here; the email check (MG-26) says whether From is at a verified domain.
- **Block ids** are optional in requests: a block without one gets `b_` and
  ten random characters. Ids a document brings are kept (1 to 40 letters,
  digits, `-` or `_`, unique in the document), so replacing a document with
  moved blocks keeps their ids. A duplicated email keeps the same ids.
- **The footer** is added at the end of a blocks document that lacks one, and
  a footer anywhere but last is refused. A column can't hold columns or a
  footer. A document holds at most 200 blocks, counting those in columns.
- **Versions:** the API requires the version read on every update and
  replace. The CLI uses the version in a `email get --json` file, or
  `--version`; with neither it reads the current version first, so a bare
  document from a person or agent replaces the email as it is now.
- **HTML emails** take up to 512 KB here; MG-22 adds the 102 KB sendable limit
  and the markup checks. The kind can't change after creation.
- **Links:** image `src` and social URLs must be http or https; button and
  image links may also be `mailto:` or a merge tag such as
  `{{unsubscribe_url}}`. MG-26 warns about plain http.
- **Scopes:** draft keys can do everything with emails.

## 2026-11-18: Contact export and data request details (MG-18, reversible defaults)

Picked while building MG-18; easy to change.

- **Export columns:** email, first_name, last_name, status, tags (names
  separated by commas), source, created_at, status_changed_at and
  permission_confirmed. The consent fields today are status, source,
  status_changed_at and, for imported contacts, whether the import confirmed
  permission (contacts now remember their import). Form consent records come
  with MG-36 and should add their columns here (done: the `signup_`
  columns).
- **Export is one streamed CSV** (`GET /v1/contacts/export`, `mailgoose
  export`), oldest first, with the same filters as listing contacts. Held
  contacts are included. Cells starting with `=`, `+`, `-` or `@` get a `'`
  in front so spreadsheets don't run them; imports strip it again.
- **Round trip:** imports now read a `status` column and a `tags` column
  (found under those headers, or named with `--map`). A status can only hold a
  contact back: unsubscribed, bounced and complained rows keep that status,
  unconfirmed rows stay unconfirmed, other values are ignored. Tags the
  account lacks are created; a file may name at most 200 different tags, and
  a tag name over 50 characters refuses the file. Contacts from one import
  keep the file's order.
- **Data request** (`GET /v1/contacts/{id}/data`, `mailgoose contacts
  export-data`): the contact, when each tag was added, the import that added
  it, and import skip rows with its address. Later tickets that store more
  about a contact (sends, events, consent) add it here.
- **Erase** (`DELETE /v1/contacts/{id}?erase=true`, `contacts delete
  --erase`): deletes the contact, blanks its address in import skip reports
  (the row and reason stay), and always leaves a suppression hash: the
  contact's status if it unsubscribed, bounced or complained, otherwise
  unsubscribed, so an old list can't bring the person back. An import still
  waiting to run holds its file until it finishes; the suppression hash makes
  it skip the address.
- **Scopes:** export, data and erase work with draft keys, like listing and
  deleting contacts already do.

## 2026-11-18: CSV import details (MG-17, reversible defaults)

Picked while building MG-17; easy to change.

- **Limits per import:** a file up to 10 MB and 100,000 rows, and at most 20
  tags. Larger files are refused (413 or 422 `file_too_large`,
  `too_many_rows`). The request body limit is raised for this one route only.
- **Imports wait in Postgres, not SQS.** The worker claims queued imports with
  a lease and works in batches of 1,000 rows, so a crash or deploy picks up
  where it stopped; after three stops the import fails. No infra change.
- **Existing contacts are skipped as `exists`** and left as they are, tags
  included. Repeats inside the file are `duplicate`, suppressed addresses are
  `suppressed`, rows that won't parse are `invalid_row`. A quote that never
  closes refuses the whole file, since every later row would be wrong.
- **Over the free limit:** rows past 500 counted contacts are skipped as
  `over_limit` and the import is held. Paid accounts have no cap.
- **"First import"** means no earlier import that didn't fail. A first import
  over 2,000 rows is held. Held contacts are stored but aren't campaign
  recipients until an admin approves them (MG-34). The contacts API doesn't
  show a held flag yet.
- **Columns:** named with `columns` (`--map` in the CLI) or detected from
  common headers; the delimiter (comma, semicolon or tab) is detected from the
  header line and a UTF-8 BOM is ignored. Names over 100 characters are cut,
  not skipped.
- **Tags must exist**, by name or id. A per-row tags column waits for MG-18's
  export round trip.
- **The file is deleted when the import finishes; the skipped-row report is
  kept**, and it holds the raw addresses. MG-18's erase should remove an
  address from it too.

## 2026-11-18: Contact limit details (MG-16, reversible defaults)

Picked while building MG-16; easy to change.

- **Counted contacts are subscribed plus unconfirmed**, as the ticket says.
  Unsubscribed, bounced and complained don't count, so adding an
  unsubscribed contact, or a suppressed address that comes back unsubscribed,
  works at the limit.
- **The limit is checked inside the write, with the account row locked**, so
  concurrent adds can't both take the last place. A free account at 500 gets
  402 `contact_limit`; the error body carries `details.limit` and
  `details.count`. Error bodies may now have an optional `details` object, and
  the CLI passes it through in `--json` errors.
- **Which routes check it:** creating a contact now, and a status change that
  makes a contact counted. Today no API status change can (an unsubscribed
  contact can't be subscribed again through the API), so the first real
  status-change route is form re-subscribe in MG-36. CSV import (MG-17) and
  form signups (MG-36) call the same check and add their own tests.
- **The plan comes from `accounts.plan`**; anything but `free` has no cap.

## 2026-11-18: Tag details (MG-15, reversible defaults)

Picked while building MG-15; easy to change.

- **Tag names are 1 to 50 characters on one line, without commas,** and
  unique per account ignoring case. Commas are kept out so a list of tags can
  be written `a,b` in CSV imports and CLI flags later.
- **Tags must exist before they're put on contacts;** tagging doesn't create
  them.
- **Bulk changes take up to 1,000 contact ids, or a filter** (email, name,
  status, another tag), and answer how many contacts were selected and how
  many changed. An empty filter means every contact; the CLI asks for
  `--all` to say so. Ids from another account are skipped, not refused.
- **Deleting a tag answers `contacts_untagged` and `campaigns_updated`.**
  Campaigns come with MG-27, which must take a deleted tag off draft and
  scheduled campaigns and count them; until then `campaigns_updated` is 0.
  (Done in MG-27.)
- **`listContacts` filters by `tag_id`**, which completes the tag filter
  MG-14 left for this ticket.

## 2026-11-18: Contact details (MG-14, reversible defaults)

Picked while building MG-14; easy to change.

- **A contact added through the API or CLI is subscribed unless the request
  says otherwise** (`unconfirmed` or `unsubscribed`). `source` is `api`, or
  `manual` for the web app; forms and imports set their own.
- **Only Amazon SES events set bounced and complained.** An unsubscribed,
  bounced or complained contact can't be moved back to subscribed or
  unconfirmed by the API, CLI or web app (422 `contact_suppressed`); the
  person subscribes again through a signup form with double opt-in. Anyone
  may unsubscribe a contact. Open for the owner: should an account be able to
  resubscribe someone who unsubscribed, with a consent note? (Settled
  2026-11-18: no.)
- **The suppression list keeps a SHA-256 of the account id and the address**,
  not the address. Re-adding a suppressed address, or changing a contact's
  address to one, gives it the suppressed status and removes the entry,
  since the contact now carries the status.
- **Search:** `email` and `name` match any part, ignoring case; `status` is
  exact. Lists are newest first. The tag filter comes with tags in MG-15.
  (Done in MG-15: `tag_id`.)
- **Campaigns pick recipients only through `contacts.Recipients`,** which
  returns subscribed contacts and nothing else. (MG-27 added
  `contacts.CountRecipients`, which counts the same way.)

## 2026-11-18: Mascot and UI direction (owner decision, confirmed)

The owner picked the goose in `docs/brand/mascot.png` as the mascot.

- **The UI's color palette is derived from the mascot.** The starting palette,
  sampled from the image, is in `docs/brand.md`.
- **The interface should be modern and sleek, but simple to use.**
- **Contrast is not settled.** The UI tickets check the palette against WCAG
  2.2 AA when they build design tokens and adjust shades where needed.
- This changes no UI work already merged; the web and editor tickets use
  `docs/brand.md` from here on.

## 2026-11-18: Sending domain details (MG-13, reversible defaults)

Picked while building MG-13; easy to change.

- **The MAIL FROM subdomain is `bounce.<domain>`,** with an MX to
  `feedback-smtp.us-east-2.amazonses.com` and an SPF TXT including
  `amazonses.com`. If its MX goes missing later, SES falls back to its own
  MAIL FROM rather than refusing to send.
- **The DMARC record is only suggested** (`v=DMARC1; p=none;`), and only when
  neither the domain nor, for a subdomain, its organizational domain has one.
  It doesn't count toward verification.
- **Verified means every required record is found and SES reports the
  identity verified for sending.** A record lookup that times out or errors
  counts as missing, with the error in `detail`.
- **The 5-minute re-check runs in the API service, not the worker.** Only the
  API's task role may read SES identities today, so this avoids an infra
  change. Due rows are claimed with `FOR UPDATE SKIP LOCKED`, so several API
  tasks don't check the same domain twice. It can move to the worker once
  the worker role has `ses:GetEmailIdentity`.
- **After 72 hours a pending domain is marked failed.** A manual
  `domain verify` on a failed domain checks again and, if the records are
  now right, verifies it; otherwise it starts another 72 hours. If SES itself
  had given up on DKIM, the identity is made again with new DKIM records, and
  the response says `records_changed: true`.
- **A domain belongs to one account.** Another account can take a name over
  only once the first account's attempt has failed. SES identities are tagged
  `mg_account=<id>` plus the environment tag; one SES already has that isn't
  tagged with this account is refused as `domain_unavailable`.
- **Known limit:** staging and prod share one AWS account, so SES has one
  identity per name across both, and the same customer domain can't be added
  in both environments at once.
- **mailgoose.app and the system sending domain, and their subdomains, can't
  be added.**
- **The From check (`RequireVerifiedFrom`) accepts an address at a verified
  domain or any of its subdomains,** which SES also allows.

## 2026-11-18: CLI sign-up (owner decision, confirmed)

The owner chose to allow sign-up from the CLI, answering the question left
open in MG-07.

- **`mailgoose signup` uses the same emailed one-time code as the web.** Step 1
  (`--email`, `--account-name`, `--accept-terms`) calls `createSignup` and
  emails a code; step 2 (`--email`, `--code`) calls the new
  `POST /v1/cli-tokens` (`createCliToken`), which uses the code like
  `createSession` but answers with a full-scope CLI token instead of a
  cookie. The CLI stores it like `mailgoose login`. The code lands in the
  address's inbox, so a person still has to read it and pass it on; an agent
  can't finish a sign-up alone.
- **Same limits as the web:** code emails are capped at 5 an hour per address
  and 20 an hour per IP (shared with `createSignIn`), a code locks after 5
  wrong tries on either path, 10 wrong codes an hour for one address (across
  codes and both paths) refuse even the right code until the hour passes,
  and the per-IP request limit applies.
- **`--accept-terms` is required** in step 1 and stands for the address
  owner's acceptance of the terms of service and the anti-spam policy, as the
  web checkbox does. (Reversible default.)
- **Both steps take flags and never prompt**, so agents and scripts can run
  them. An address that already has an account gets a sign-in code, and step
  2 then signs the CLI in to that account. (Reversible default.)
- `createSignup` leaves the CLI parity allowlist.

## 2026-11-18: Web app shell details (MG-41, reversible defaults)

Picked while building MG-41; easy to change.

- **The API serves the web app from its own origin.** The image builds
  `web/dist` and sets `WEB_DIR=/srv/web`; every GET or HEAD that no API route
  matches gets the app (index.html for page paths, the file for assets), and
  `/v1`, `/healthz` and `/readyz` stay the API's. One origin means the session
  cookie and the same-origin check need no CORS or `WEB_ORIGINS`, and the CLI's
  `/device` link (built from `PUBLIC_BASE_URL`) lands on the app. A separate
  `app.` host can come later with `WEB_ORIGINS`.
- **Plain React with React Router, no UI kit or data library.** The typed
  openapi-fetch client from MG-02 talks to the API; pages handle errors through
  one helper that shows the API's message and hint.
- **The app's pages:** `/signup`, `/sign-in`, `/device?code=` (the CLI approval
  page, signed in only, outside the app layout) and a signed-in layout with
  Dashboard, Emails, Campaigns, Contacts, Tags, Signup forms, Domains, API keys,
  Credits and Settings. Reports live under each campaign. Signed-out visitors
  go to sign in and come back after (`?next=`, same-site paths only).
- **Static file rules:** hashed files under `/assets` cache for a year;
  index.html is `no-cache`; dotfiles and missing files with an extension are
  404s. The app is served with a Content-Security-Policy that allows only its
  own scripts and refuses framing (`frame-ancestors 'none'`, `X-Frame-Options:
  DENY`), so the approval page can't be clickjacked.
- **CI runs the web checks through `go test`** (`internal/web`): ESLint, the
  TypeScript check, the Vitest tests and a production build, like the OpenAPI
  checks from MG-02. That keeps `.github/workflows` unchanged; a separate web
  job can replace it once a workflow change is due anyway.
- **The sign-up page's terms line has no links yet;** the policy pages come
  with MG-57. (Done in MG-57, Nov 19.)

## 2026-11-18: CLI device login details (MG-10, reversible defaults)

Picked while building MG-10; easy to change.

- **User codes are 8 letters, shown as `XXXX-XXXX`,** from 20 consonants, so
  they can't spell words or be misread (no vowels, no I, O, U or Y). They're
  matched without regard to case or the dash. Requests last 10 minutes and
  the CLI polls every 5 seconds; polling faster gets `slow_down` (429), and
  the CLI adds 5 seconds each time. Expired requests are deleted a day later.
- **The token is a full-scope CLI token** (`mg_cli_…`), named after the
  computer (`client_name`, the hostname), and shown once, to the first poll
  after approval. It doesn't expire on its own; `mailgoose logout` or a
  later `login` for the same API URL revokes it.
- **Where the token is kept:** the OS keychain (service `mailgoose`, account
  = API URL), through `zalando/go-keyring`, which needs no cgo. Where there's
  no keychain (a Linux box without a Secret Service, for one), it goes in the
  config file, mode 0600, and `login` says so.
- **Credential order:** `MAILGOOSE_API_KEY`, then the login for the API URL,
  then the config file's `api_key`. AUTH-4 asks for the environment key to win
  over a stored login; putting a login ahead of a saved `api_key` is the
  default picked here, since logging in is the newer, deliberate act.
- **Logout keeps the token if the API can't be reached,** so it can be
  revoked on a retry instead of staying live on the server with no way to
  find it. A token the API already rejects (401) is just removed.
- **Approving and denying need a web session**, not an API key or CLI token,
  so an agent holding a key can't approve its own sign-in. These three
  operations are on the CLI parity allowlist; the approval page is MG-41.

## 2026-11-18: Account settings details (MG-11, reversible defaults)

Picked while building MG-11; easy to change.

- **`PATCH /v1/account` changes only the fields sent**, and `null` removes the
  default From name, From address or postal address. The name and time zone
  can't be removed. In the CLI, an empty flag value (`--from-email ""`)
  removes.
- **The postal address is 1 to 8 non-blank lines, at most 500 characters.**
  Blank lines and spaces at line ends are dropped. It isn't checked against
  any address database. `missing_for_send` in the response lists what a
  campaign can't launch without (today only `postal_address`) for MG-26 and
  MG-30 to use.
- **Time zones are IANA names checked against Go's embedded zone database.**
  `Local`, offsets such as `+05:00` and padded names are refused. New
  accounts start on `UTC`.
- **The From address is only checked for format here.** Whether its domain
  is verified is checked at test send and launch (MG-13), so a person can
  set it before adding the domain.
- **Draft keys can change account settings**, since the draft scope only
  excludes launching, billing and key management.

## 2026-11-18: Credit ledger details (MG-12, reversible defaults)

Picked while building MG-12; easy to change.

- **Grants and expiries are applied when the account is next read or
  debited, not by a scheduled job.** Every credits read or debit first
  catches the account up under its row lock, so the result is the same as a
  job running at each anniversary, with nothing to schedule or monitor.
- **The anniversary is the activation time.** A free account activated on
  Jan 31 at 09:00 gets its grants on Feb 28, Mar 31, Apr 30 and so on, each
  at 09:00 UTC (short months use their last day).
- **No backfill.** An account untouched for three months gets one grant (the
  current month's) when it's next read, not three.
- **Credits come in lots.** Each grant or purchase is a lot with its own
  expiry; debits use the lot that expires first and record which lots they
  took from, so expiring a lot removes exactly what's left of it, and a
  release puts credits back in the lots they came from (latest expiry first).
  Credits released after their lot expired are expired again at once.
- **Paid accounts get no free grant.** What happens to a free account's
  grants when it buys its first pack is MG-39's call.
- **Reading credits is allowed to draft keys**; buying them (MG-39) will need
  a full key.

## 2026-11-18: API key details (MG-09, reversible defaults)

Picked while building MG-09; easy to change.

- **`mg_live_` means production, `mg_test_` means staging and local.** The
  ticket names both prefixes without saying what "test" means; with no test
  mode in the MVP, the prefix shows which environment a key works in.
  CLI tokens start `mg_cli_`.
- **Secrets are 160 random bits, stored as SHA-256**, not Argon2id: a random
  secret that long can't be brute-forced from its hash, and a fast hash keeps
  every request's lookup cheap.
- **50 active API keys per account.** CLI tokens don't count.
- **`last_used_at` is updated at most once a minute per key**, so a busy key
  isn't a write on every request. Keys list it "to the minute".
- **Revoking a key from the CLI needs `--yes`**, since it can't be undone and
  the CLI never prompts.
- **Idempotency-Keys are scoped to the account and the credential** (API key,
  CLI token or signed-in person), not the account alone, so a draft key can
  never replay a response made for a full key, such as a new key's secret.
- **Rate limits stay per credential** (a hash of the `Authorization` header,
  which is per key without a database lookup); web sessions are limited per
  session. Wrong bearer secrets are limited to 30 a minute per IP, after which
  the API answers 429 without looking them up.
- **A draft key gets 403 `insufficient_scope` on every operation marked
  `x-required-scope: full`** in the spec. Today that's the three key
  operations; launch and billing operations get the mark when they're built.
- **Key management needs a full-scope key or a web session**, so the web app
  can manage keys too.

## 2026-11-18: Web sign-in details (MG-08, reversible defaults)

Picked while building MG-08; easy to change.

- **Code-request limits:** 5 an hour per address and 20 an hour per IP,
  counted together for sign-up and sign-in and kept in Postgres so they hold
  across API tasks. Addresses with no account count too, so the limit can't
  be used to tell which addresses have one.
- **Wrong codes are capped per address across codes:** 10 an hour, counted
  for every address whether or not it has an account or a live code. Over
  the cap, even the right code gets 429 with `Retry-After` until the oldest
  wrong one is an hour old. The per-code lock (5 tries) alone would allow 25
  guesses an hour with 5 fresh codes. (Asked for in review.)
- **Code requests for one address take a Postgres advisory lock**, so two at
  the limit can't both pass. The per-IP count can still be off by a few in a
  burst.
- **Sign-in never says whether an address has an account:** the same 202
  either way, and no email to an unknown address. An account that hasn't
  finished signing up gets its sign-up code.
- **Cross-site protection is a same-origin check, not a token.** Browser
  requests that change something and carry no `Authorization` header must come
  from the API's own origin or one in `WEB_ORIGINS` (Go's
  `http.CrossOriginProtection`, which reads `Sec-Fetch-Site` and `Origin`).
  API keys and non-browser clients aren't affected. The public signup-form
  endpoint (MG-36) will need an exception when it lands, since it takes posts
  from any site.
- **Sign-in and the session endpoints have no CLI command** and are in the
  CLI parity allowlist; the CLI signs in with `mailgoose login` (MG-10).

## 2026-11-18: Sign-up details (MG-07, reversible defaults)

Picked while building MG-07; easy to change, and the owner may want to.

- **Codes come from `signin@` the system sending domain**, named "mailgoose",
  with the code in the subject so it shows in a notification.
- **Signing up with an address that already has an active account** gets the
  same 202 and an email with a sign-in code instead of a new account. A
  pending account that signs up again gets a new code and takes the newer
  account name. One email a minute per address at most.
- **Codes are hashed with Argon2id** (OWASP minimum settings, per-code salt).
  A six-digit code has only a million values, so a plain hash would fall to
  brute force if the table leaked.
- **Sign-up and the web session endpoint have no CLI command** and are in
  `api/cli-parity-allowlist.yaml`: signing up accepts the terms on the web
  page, and the CLI gets access through `mailgoose login` (MG-10). The owner
  then chose to allow sign-up from the CLI (see "CLI sign-up", 2026-11-18), so
  `createSignup` now has a command.
- **A wrong code locks after 5 tries** already in MG-07, since the endpoint
  exists now; MG-08 adds the per-address and per-IP limits on requesting codes.

## 2026-11-18: OpenAPI pipeline (MG-02, reversible defaults)

Picked while building MG-02; technical and easy to change.

- **Tools:** Redocly CLI lints the spec (`recommended-strict`, so warnings fail
  too; settings in `api/redocly.yaml`), oapi-codegen generates the Go types and
  a `net/http` server interface, and openapi-typescript plus openapi-fetch make
  the TypeScript client. The contract test validates responses with
  libopenapi-validator, which handles OpenAPI 3.1.
- **CI runs the checks as Go tests**, not as new workflow steps, so this PR
  doesn't touch `.github/workflows` and stays within what the reviewer can
  merge. `internal/api/apigen` tests run the lint and the two freshness checks;
  they install the `web/` npm packages with `npm ci` when needed and fail in CI
  if Node is missing. A later workflow PR (the owner merges those) can move
  them to their own steps.
- **The TypeScript client lives in a minimal `web/` package** (package.json,
  the generated `schema.d.ts` and a small `client.ts`). MG-41 builds the web
  app around it.

## 2026-11-18: API conventions (MG-01, reversible defaults)

Picked while building MG-01; technical and easy to change.

- **Rate limits are counted in memory on each API task**, 600 requests a
  minute per API key (or per IP without credentials) by default
  (`RATE_LIMIT_PER_MINUTE`). With N tasks a key can get up to N times that;
  fine while staging and prod run one or two tasks. Move the buckets to
  Postgres if it needs to be exact.
- **Idempotency keys live in Postgres** (`idempotency_keys`), so every task sees
  them. Until API keys exist (MG-09) they are scoped by a hash of the
  `Authorization` header, and requests without credentials skip idempotency;
  MG-09 switches the scope to the account.

## 2026-11-18: How prod gets DNS (MG-60): default, still open for the owner

A reversible default, picked while writing the prod Terraform. The owner has not
confirmed it.

- **Default:** keep mailgoose.app at GoDaddy and delegate only `api`, `app` and
  `mail` to Route 53, one zone each, the same way `staging` is delegated
  (`infra/prod-dns`, NS records added at GoDaddy by hand).
- **Nothing forces the apex into Route 53.** SES domain verification (Easy DKIM
  CNAMEs), the custom MAIL FROM domain (`bounce.mail`) and DMARC all live under
  `mail.mailgoose.app`; ACM validation CNAMEs live under `api` and `app`. A
  delegation changes only the name it is added at, so the Microsoft 365 records
  at the apex (MX, SPF, autodiscover, verification TXT) are untouched.
- **Checked against live DNS on Nov 18:** no record exists at or under `api`,
  `app`, `mail`, `bounce.mail` or `_dmarc.mail`, there is no wildcard record, and
  there is no CAA record, so the delegations cannot shadow anything and ACM can
  issue.
- **Cost of the default:** three zones instead of one (about $1.50/month), and
  twelve NS records added by hand at GoDaddy. Moving the whole domain would
  instead mean copying every GoDaddy record exactly, including the live mail
  ones, and changing the name servers at the registrar, which puts mail at risk
  if anything is missed.

## 2026-11-18: CI deploy without OIDC (MG-52): what blocks it, and the default

Found by reading AWS's published project policies; **not yet confirmed against
the live account** (needs the owner's AWS sign-in, see the MG-52 PR for the
commands).

- **The denying statement:** `DenyIAMRestrictedActions` in the AWS-managed
  service control policy for the project's plan. It denies `iam:*Provider*`,
  which matches `iam:CreateOpenIDConnectProvider`. The Free Tier policy and the
  Paid Plan policy both carry it, so upgrading to the Paid plan does not lift
  it. It is attached by AWS to the managed organization the project belongs to,
  and AWS documents these policies as not modifiable by the project owner. The
  policy id recorded on Nov 17 (p-6tzxgdae) should be one of those two.
- **Nothing narrower is possible from inside the managed setup.** The only
  documented way to remove the statement is activating advanced features (which
  needs a Paid upgrade first). Activation cannot be reversed, makes the owner
  the administrator of the AWS organization, and removes the spend limit.
  Afterwards the owner can keep the guardrails and exempt only
  `iam:CreateOpenIDConnectProvider` for the GitHub provider.
- **Default until the owner decides (reversible):** keep pushing images by hand
  with `make push-ecr`. The deploy role, the staging deploy workflow and the
  deploy script are merged but dormant: the role is off in Terraform, and the
  workflow skips itself until the repository variable `STAGING_DEPLOY_ROLE_ARN`
  exists. No AWS keys go into GitHub in any case.
- Still open, see below.

## 2026-11-18: No personal names in the repo

Decided by the owner: "as a rule, let's not refer to me ... in the repo. just
gremlin technologies is fine". Docs, code, commit messages, PRs and issues say
"Gremlin Technologies", or "the owner" where a role reads better. Earlier
mentions were replaced.

## 2026-11-18: Open and click tracking source (default)

Picked as a reversible default while writing the tickets, after review of
PR 7. Opens and clicks come only from our own pixel and signed redirects
(MG-37). SES's own open and click tracking is turned off for the configuration
set, because with both on, links would be wrapped twice, opens counted twice,
and the per-campaign off switch wouldn't turn tracking off. SES events are used
for delivery, bounce, complaint, reject and delay only (MG-33).

## 2026-11-18: Reviewer agent merges PRs

Decided by the owner: "i want this to be as autonomous as possible. delegate a
reviewer agent and if it passes their review, allow them to merge it."

- A separate reviewer agent reviews every PR. It merges when CI is green, the PR
  meets its ticket's acceptance criteria, and it follows `CLAUDE.md`. Otherwise
  it sends the PR back with comments. The author never merges its own PR.
- PRs touching `infra/` (Terraform) or `.github/workflows/` (CI and deploy
  credentials) wait for the owner to merge. The owner: "Keep those for me". The
  reviewer still reviews them.

## 2026-11-18: MVP decisions

Decided by the owner ("All defaults" to the ten proposals). Full requirements, with
acceptance criteria, are in `docs/mvp-requirements.md`.

- **Billing ships in the MVP.** Stripe Checkout credit packs, and the $5 account
  fee taken from credits. Yearly card billing comes after the MVP. (Replaced
  the same day: the paid plan is a card subscription, $5 a month or $50 a
  year. See the entry at the top.)
- **Web sign-in:** emailed one-time codes, no passwords. The CLI signs in with a
  browser device flow; agents use API keys.
- **One person per account.** No team members in the MVP.
- **HTML emails are edited as code only.** No click-to-edit in the preview.
- **Agent launch confirmation:** `campaign launch` without confirmation returns a
  summary and a one-time code; `campaign launch --confirm <code>` launches after
  the person says yes in the agent's chat.
- **Send queue: SQS** (already in the Terraform), not River on Postgres.
- **One audience per account,** organized with tags. No separate lists.
- **CLI only.** No MCP server in the MVP.
- **Open and click tracking** on by default, with a per-campaign switch off.
- **Tech confirmed:** RDS Postgres, ECS Fargate, SES with SNS events, Terraform,
  one REST API with an OpenAPI spec shared by the web app, CLI and agents, and
  designs stored as JSON blocks rendered server-side.

## 2026-11-17: Domain, DNS, and first apply

Decided by the owner.

- **Domain: mailgoose.app** (registered at GoDaddy).
- **DNS stays at GoDaddy** for the root domain, which carries live Microsoft 365
  email and the website. Only `staging.mailgoose.app` is delegated to Route 53.
- **Staging only for now.** Prod waits until there's an app to run. The staging
  ECS services start at 0 tasks until the first image is in ECR.

Open: how prod gets DNS (move all of mailgoose.app to Route 53, or delegate
`api`, `app` and `mail` individually). See `infra/README.md`, "DNS".

Found during the first apply, not decided:

- **No GitHub OIDC deploys yet.** The AWS project's managed service control
  policy denied `iam:CreateOpenIDConnectProvider` (explicit deny, policy
  p-6tzxgdae), though AWS's published project SCPs don't list it. The OIDC
  provider and the staging deploy role are switched off
  (`create_github_oidc_provider`, `enable_github_deploy`). Reversible default:
  turn them back on once the project allows it (AWS Support, or activating
  advanced features). Open: how CI deploys until then, without storing AWS keys
  in GitHub.
- **AWS plan: Free** ($100 credits, expires 2027-05-18). Everything staging uses
  is on the Free plan's service list.

## 2026-11-17: AWS Region

Decided by the owner.

- **Region: us-east-2.** The Gremlin Technologies AWS project is assigned us-east-2, and the
  project allows Regional resources only there. All Terraform (state bucket,
  backends, provider defaults) now uses us-east-2. Global services such as
  CloudFront, and WAF or CloudWatch Logs tied to them, may use us-east-1 when
  required. Cross-Region features (replication, multi-Region keys, backups to a
  second Region, Route 53 latency/geo/failover routing) are not available.

## 2026-11-17

Decided by the owner in the PRD scoping call and follow-ups.

### Product

- **Fresh start.** An earlier mailgoose repo exists; it is not binding.
- **Surfaces.** Web app and a full CLI, both at launch, at parity.
- **Scope.** Designer, contacts with basic tags, campaign sending, signup forms,
  basic reports. Everything else out of scope at first. Very simple automations
  (such as a welcome email) may come later.
- **Tagging.** Basic tags only.
- **Designer.** Drag-and-drop block editor, plus bring-your-own HTML that gets
  parsed and validated. Imported HTML is edited in a code editor whose preview
  updates live.
- **CLI and blocks.** Designer blocks can be created and edited through the CLI,
  so LLMs can build emails block by block.
- **Signup forms.** We generate embed code; double opt-in on by default.
- **Launching.** Test send and launch from the CLI, with a confirm step. An agent
  may launch a campaign, but only after a quick confirmation from the person in
  the agent's chat window.
- **Reports.** Basic per-campaign numbers only.

### Pricing

- Free tier: 500 contacts and 1,000 credits a month, sending only from a
  verified domain.
- Paid accounts: $5 a month (includes the first 2,500 contacts, then $5 per
  extra 10,000 contacts) plus credits at $20 per 10,000.
- Credits last 24 months from purchase.
- The $5 fee comes out of credits by default; yearly card billing ($60) is the
  alternative. (Replaced 2026-11-18: a card subscription, $5 a month or $50 a
  year.)
- The first plan ($15 per 10,000, no account fee) was dropped as not viable once
  fully loaded costs were counted (about $0.70 per 1,000 emails). The chosen plan
  models at about 56% margin at 1,000 paying customers. See `docs/pricing.md`.

### Tech

- **Languages.** Go for backend, workers and CLI. TypeScript and React for the
  web app and editor (chosen over Rust).
- **Hosting.** AWS from day one (chosen over Render).
- **Recommended at the time, confirmed on 2026-11-18** (see that entry):
  - Postgres on RDS
  - ECS Fargate for the API and workers
  - SQS for the send queue
  - SES for sending, with bounce and complaint events through SNS
  - Terraform for infrastructure
  - One REST API with an OpenAPI spec, shared by the editor, CLI and agents
  - Designs stored as JSON blocks, rendered server-side to email-safe HTML

- **One AWS account** for staging and prod. The two are kept apart by name
  prefixes, separate state keys and VPCs, and `Environment` tags that scope each
  environment's SES permissions. Separate accounts can come later if needed.
- **No standby (Multi-AZ) for the production database for now.** Turn it on once
  there are paying customers; it roughly doubles the database cost.

### Process

- Dev plan and ticketing come after the PRD, not yet. (Superseded 2026-11-18:
  MVP tickets are in `docs/mvp-tickets.md`.)
- Cloud Claude writes code on branches and opens PRs; the owner's local Claude
  Code does anything needing the owner's AWS sign-in; the owner merges. See `CLAUDE.md`.
  (Merging changed 2026-11-18: a reviewer agent merges.)

## Open questions

- Form builder: columns on forms, such as first and last name side by
  side? (Default: one column; the owner left it out for now, Dec 4. See
  `docs/form-builder.md`.)
- Hosted form pages: a custom slug or domain, and letting search engines
  index them? (Default: the form's id, and not indexed.)
- Form builder: an existing contact signing up again. (Default: posted and
  hidden values fill only blank fields; tag choices only add tags.)
- Form builder: adding a required field or consent to a form already on
  sites. (Default: the builder warns that old code stops taking signups
  until replaced; the server enforces the saved form.)
- Automations: which sources fire triggers? (Default: `signed_up` only
  from forms, and only when the contact becomes subscribed; imports never
  fire triggers; tags gained while unconfirmed fire at confirmation. See
  `docs/automations.md`.)
- Automations: can a contact go through one more than once? (Default: once,
  unless the automation's repeat setting is on; one run at a time.)
- Automations: editing a live one. (Default: edits go to a draft; publishing
  moves runs by step id, ends runs on removed steps, and copies the emails
  then. Triggers during a pause are dropped.)
- Automations: copies that can't go out. (Default: skipped after 7 days
  waiting for credits or held; no priority over campaign copies; no
  first-send slicing.)
- Automations: limits. (Default: 20 automations, 50 steps, if/else 5 deep,
  waits up to 365 days, automations setting each other off up to 3 deep.)
- Automations: should a bulk tag change that starts runs need its own
  confirm? (Default: no; turning the automation on is the confirm, and the
  web app's bulk tag dialog says what it will start.)
- Test mode: should the owner's own sign-in address be allowed without
  taking one of the 5 test-address slots? (Default: yes, always allowed and
  takes no slot. MG-80.)
- Test mode and sign-up review: may a test-mode account still waiting for
  review launch to its test addresses, and should allowing full sending also
  approve the review? (Default: it may launch to test addresses; allowing
  full sending doesn't approve the review. MG-80.)
- Mailchimp import: do imported subscribed contacts skip re-confirmation?
  (Default: yes, once the permission box is ticked, with Mailchimp's opt-in
  and confirm times and IPs in each consent record. MG-70.)
- Mailchimp import: how are unsubscribed and cleaned contacts kept? (Default:
  as ordinary contacts with status unsubscribed or bounced, not counted, and
  imported even when the rest is held. Other option: a hashed suppression
  entry only. MG-70.)
- Mailchimp import: several Mailchimp audiences into mailgoose's one audience.
  (Default: merged, with an `audience: <name>` tag; an address unsubscribed or
  cleaned in any audience is suppressed. MG-70.)
- Mailchimp import: size and pricing. (Default: no special pricing; the
  preview shows the plan needed; an import over the limit is held until the
  subscription covers it; at most 250,000 contacts per import during the beta.
  A switcher offer is a marketing call. MG-70, MG-77.)
- Mailchimp import: does a large import need the owner's approval? (Default:
  yes, through the existing holds, unchanged, with Mailchimp signals shown on
  held imports. MG-77.)
- Mailchimp import: merge fields beyond name (address, phone, birthday,
  custom). (Default since Nov 25: they come over as contact fields, matched
  by name or made as new fields in Mailchimp's order up to the plan's field
  limit, the rest left out and listed; the person can change which. Earlier
  default: dropped and listed in the preview. MG-69, MG-70, MG-132.)
- Mailchimp import: pending contacts. (Default: unconfirmed, no email sent.
  MG-70.)
- Mailchimp import: the OAuth path needs a registered Mailchimp app. (Default:
  the upload path ships first; the owner registers the app before MG-73 goes
  live. MG-73.)
- Mailchimp import: contacts already in mailgoose. (Default: they only gain
  tags, and a subscribed or unconfirmed one is unsubscribed or bounced when
  Mailchimp says so; nothing is put back on the list. MG-70.)
- Mailchimp import: after an import that waited for the paid plan carries
  on, are its contacts still held for an admin's approval? (Default: yes,
  like a CSV import over the limit. Other option: release them once the plan
  covers them. MG-70.)
- Mailchimp import: which CSV columns are groups. (Default: only the columns
  the customer names; any other column is dropped and listed. MG-69, MG-72.)
- Mailchimp import: how many past campaigns come over as emails, and what
  happens to `*|IF:...|*` blocks. (Default: the newest 10, up to 100 if the
  customer asks; conditionals are left in with an error to fix by hand.
  MG-71.)
- How does prod get DNS? Default is to delegate only `api`, `app` and `mail`
  (see 2026-11-18); awaiting the owner's confirmation and the GoDaddy step.
  (Blocks MG-60.)
- Keep CodeBuild for CI deploys, or activate advanced features (irreversible)
  and switch to GitHub OIDC? Default: CodeBuild deploys staging on every push
  to `main` (2026-11-21). Prod's deploy route is open until it has its own
  account.
- Launch confirm: how far may the audience grow between the summary and
  the confirm before the code is refused? (Default: a tenth of the
  summary's count, rounded up. Other options: refuse any growth, or allow
  any growth the credits cover. MG-30 review follow-up.)
- Anything in the earlier mailgoose repo worth reusing? (Default: no, fresh
  start.)
- Deleting an account that still has bought credits: are they refunded or
  forfeited? (Default: forfeited; the ledger keeps them as billing records.
  MG-43, for MG-39 and MG-40 to settle.)
- Early-warning thresholds that throttle an account: 0.05% complaints and 2%
  hard bounces, under a pause at 0.1% and 3%, counting complaints from two?
  (Default: those; the warning ones are config values. The owner asked to
  tighten them below AWS's review line; the numbers are MG-79's pick, see
  2026-11-20.)
- A new account's first slice is checked against the pause limits however
  small it is, so one complaint in 200 pauses the account: is that strict
  enough to keep, or should a slice need a few complaints first? (Default:
  as the ticket says, the same limits on the slice alone. MG-62, see
  2026-11-19.)
- Should pack prices include sales tax, or have it added at checkout?
  (Default: added on top, which is usual for US software. See 2026-11-18,
  MG-39.)
- Which address takes suspension appeals? (Default: `ABUSE_EMAIL`, else
  `abuse@` the system sending domain, which has to be a real mailbox or
  alias. MG-65.)
- Which vendor checks links for phishing and malware? (Default: Google Web
  Risk, licensed for commercial use and free up to 100,000 lookups a month.
  MG-64.)
