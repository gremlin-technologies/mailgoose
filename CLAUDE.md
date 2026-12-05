# mailgoose

A deliberately small email marketing SaaS: design an email, send it to a list,
collect subscribers with signup forms. Nothing else. It ships with a CLI at full
parity with the web app, so customers can drive it from whichever AI agent they
already use.

## Where context lives

- `docs/prd.md`: product requirements (scope, CLI, deliverability, risks).
- `docs/pricing.md`: pricing research and the chosen plan.
- `docs/mvp-requirements.md`: what the MVP must do, with requirement IDs
  (AUTH-1, CAM-4 ...) and acceptance criteria. Tickets point back to these.
- `docs/mvp-tickets.md`: the proposed MVP ticket breakdown, in order.
- `docs/decisions.md`: dated log of decisions and open questions. **Read this
  first; it wins over anything older.**
- `docs/api/`: the API reference, `llms.txt` and the agent guide, generated
  by `make docs` from `api/openapi.yaml` and the CLI. Don't edit them by hand.
- `docs/brand.md`: the goose mascot, the UI's direction and its starting color
  palette. UI tickets build their design tokens from it.
- `docs/design-system.md`: how the web app looks (tokens, components,
  interaction rules) and the research behind it. Read it before changing UI.
- `docs/public-site.md`: the public site at mailgoose.app, which lives in its
  own public repository, gremlin-technologies/mailgoose-public (moved Nov 21).
- `docs/releasing.md`: how the CLI is released (GoReleaser, to GitHub Releases
  on mailgoose-public, Homebrew, the AUR and .deb/.rpm).
- `docs/automations.md`: automations (triggers, steps, runs, how copies go
  through the send pipeline, the API and CLI, and the flowchart builder).
  Built Dec 5 (MG-135 to MG-148); its defaults are open for the owner.
- `docs/form-builder.md`: the drag-and-drop signup form builder (blocks,
  field types, embed code, signups, API and CLI) and the email designer parts
  it shares, and each form's hosted page. Built Dec 5 (MG-149 to
  MG-155); its defaults are open for the owner.
- `docs/account-states.md`: the states that hold back an account's sending
  (sign-up review, test mode, tester accounts, slices, throttles, pauses,
  suspensions), who sets and clears each, the admin commands, and the rules
  when two apply at once. Read it before changing any of them.

The PRD, pricing and MVP requirements files are snapshots of Claude Docs; the
Claude Doc is the live version. In the PRD and pricing files, lines marked
"(inferred)" or "recommended" are proposals, not decisions. The MVP
requirements were signed off on Nov 18, so their "(inferred)" lines are agreed
scope; they only show where an idea came from.

## Decided so far (summary; details in docs/decisions.md)

- Fresh start. The earlier mailgoose repo is not binding.
- Web app and full CLI both ship at launch; every API endpoint has a CLI command.
- v1 is five things: designer, contacts with basic tags, campaign sending,
  signup forms, basic reports. Everything else is out of scope at first, except
  maybe very simple automations later.
- Automations (Dec 4, owner ask; built Dec 5, MG-135 to MG-148): one
  trigger (signs up through a form, tag added, tag removed) and five steps
  (send email, wait, add or remove a tag, if/else), shown as a vertical
  flowchart built from React DOM cards and SVG connectors. Send steps use
  backing campaigns, so copies go through the campaign pipeline and its
  limits. Turning on needs a confirm (agents: a one-time code). Tickets
  MG-135 to MG-148; defaults, still open for the owner, in
  `docs/automations.md`.
  MG-135/136 (Dec 4): 20 per account (`automations.Limit`); the draft is
  edited a step at a time or exported and imported whole, against its
  `draft_version`; step ids are never reused; an email an automation sends
  can't be deleted (`email_in_use`), and a deleted tag, field, email or form
  is a `*_deleted` problem on the step.
  MG-137 (Dec 4): every `contact_tags` write goes through
  `contacts.writeTags` (a test fails on any other), which records
  `automation_events` in the same statement; events are written only for
  subscribed contacts and only when an active automation's live trigger
  matches (type and tag, or form); confirming fires `signed_up` and the
  held tags.
  MG-138 (Dec 4): backing campaigns (`campaigns.kind = 'automation'`) never
  finish and are left out of campaign lists, counts, slicing and the
  campaign endpoints (404); `sending.QueueCopy` queues one copy and one
  credit per run, and a copy queued over 7 days is skipped
  (`waited_too_long`) with its credit back.
  MG-139 (Dec 4): activate, publish and resume (with changes) take a
  launch's summary and code, store a version and snapshot each send step's
  email; edits change only the draft until published; publishing ends runs
  on removed steps; suspension pauses automations (`paused_reason
  suspended`) and lifting it resumes none; `automation_runs` is in, for
  MG-140's runner.
  MG-140 (Dec 5): `automations.Run` in the worker every 2 seconds takes
  events (in savepoints) then due runs (one transaction each, a failed one
  retried in a minute), 500 a pass; every step is recorded in
  `automation_run_steps` before it acts, so it runs at most once per run;
  a run waits on its wait step; events deeper than 3 set
  `loop_stopped_at` (in the API; publishing clears it); a send step was a
  stub (`skipped`) until MG-141.
  MG-141 (Dec 5): a send step queues the run's copy through
  `automations.Copies` (`sending.AutomationCopies` in the worker), keeps
  it in `copy_id` and holds the run until the copy is sent, skipped or
  failed (each pass wakes those runs); the step records the outcome with
  a code in `automation_run_steps.reason`; with no credits the run retries
  hourly, the owner hears once a day per automation, and after 7 days the
  step is skipped (`no_credits`); a held copy skipped after 7 days moves
  the run on (`waited_too_long`).
  MG-142 (Dec 5): `GET …/report` counts runs (all time, and those
  started in the last 30 days) and each live step (reached, here now,
  Yes/No, a send step's campaign report); `GET …/runs` lists runs newest
  first; `DELETE …/runs/{run}` (full key) ends one `removed`, skipping its
  queued copy with the credit back; a contact's `GET` lists its
  `automations` (active, or ended in 30 days); indexes in 00065.
  MG-143 (Dec 5): `POST …/test` (draft key too) sends each draft send
  step's email once to one address (a campaign test's rules, the owner by
  default) in path order, through the campaign test's shared
  `sending.sendTests` (50 a day per copy, no credits, `[Test] `); a step
  with problems is skipped and listed, the rest go; no send steps is 422
  `no_send_steps`; copies name no campaign.
  MG-144 (Dec 5): the Automations page (side menu after Campaigns,
  Lucide `workflow`) lists name, trigger in words, status, started in
  the last 30 days and completed, from a new `summary` on each
  `GET /v1/automations` item (one query, `automations.Summaries`); New
  automation is a dialog (name, trigger, its form or a tag, with
  `TagPicker` making a new tag) that opens `/automations/:id`, a
  placeholder until MG-145; at `automation_limit` the button becomes the
  limit's message. The app's one dialog shell is `web/src/dialog.tsx`.
  MG-145 (Dec 5): `/automations/:id` draws the draft, read-only, as
  `Flowchart` (`web/src/automations/`): DOM cards in nested flex columns
  (an if/else's Yes and No paths in two equal columns), inline SVG
  connectors (`aria-hidden`), waits as pills, an End pill per path; zoom
  is a CSS scale (−, +, Fit, Ctrl/⌘ and the wheel, 25% to 150%) and
  dragging empty space pans; each path an ordered list, Yes and No
  labelled groups, each card a button named "Step 3, Send email
  Welcome"; arrows move along and across paths (`flowMoves` in
  `flow.ts`); a click selects (`aria-pressed`), the selection held by the
  page for MG-146's panel.
  MG-146 (Dec 5): the chart edits through MG-136's step endpoints (none
  new): a + on every connector and above each End opens the five kinds
  (`web/src/automations/menu.tsx`; if/else only at a path's end), each
  step card has a menu (Move up, Move down, Delete), and a click or Enter
  opens the settings panel (`Panel.tsx`; a bottom sheet under 720px),
  which saves each change through one queue with the `draft_version` the
  last left; a `version_conflict` reloads with a message. Wait starts at
  1 day; an if/else with steps asks before it's deleted, and the Delete
  key always asks. "N things to fix" selects the first problem; the name
  renames in place. The designer's Save and exit comes back to
  `/automations/:id?step=…`.
  MG-147 (Dec 5): the top bar's one primary button is Turn on, Publish
  changes or Resume (`primaryAction` in `lifecycle.ts`), each through a
  launch-style dialog (summary, warnings and problems linked to their
  steps, confirm sending the code; a resume with nothing to publish goes
  at once); a More actions menu holds Test, Pause (at once), Discard
  changes, Settings (repeat) and Delete (paused or draft only). Active
  and paused charts show the report's counts under each card (`counts.ts`;
  opens and clicks as shares of delivered; a send card's numbers open its
  report in a dialog) and Yes and No counts on the lines; `?tab=runs` lists
  runs with Take out. Bulk tagging on Contacts asks the new `POST
  /v1/tags/{tag}/contacts/preview` (CLI `tags add|remove --dry-run`) and
  names the automations it would start, and for how many, before it
  applies; emails show "Used in" with Delete email; contacts list their
  automations.
  MG-148 (Dec 5): the agent guide's Automations section opens with "never
  turn on or publish on your own" and a worked example (a "Welcome series"
  on tag `new-customer`: send, wait 2 days, if/else on opened, tips on Yes,
  reminder on No; test; activate with the person's code; report), checked
  end to end in Go (`internal/api/automation_e2e_test.go`: runner and send
  pipeline on a test clock, both copies with merge fields, the run
  completes) and in `scripts/e2e-cli.sh` up to the first copy;
  `TestGuideFlagsExist` checks the guide's flags. `docs/automations.md`
  is marked built.
- Form builder (Dec 4, owner ask; built Dec 5, MG-149 to MG-155, the
  hosted page included): signup forms become a
  list of blocks edited by drag and drop with the email designer's shared
  parts (`web/src/builder/`): email, names, contact fields (text or
  dropdown), tag choices, consent, hidden values, content blocks and one
  button last. Saved whole with a button; today's forms render as before.
  Each form also gets a hosted page at `/f/{form_id}` (owner decision Dec
  4, MG-155), on by default. Tickets MG-149 to MG-155; defaults in
  `docs/form-builder.md`.
  MG-149 (Dec 5): forms store `blocks` (migration 00066 turned `fields`
  into blocks and a `full`-width `#5562A3` button, and dropped `fields`
  and `button_text`, now worked out on read), `width` (280 to 720, 420)
  and `version`; `internal/forms/blocks.go` checks them (30 blocks, one
  email, one button last, names and consent once, a field shown or hidden
  once, content blocks through `emails.ParseBlock`); `PATCH` takes the
  whole layout and an optional `version` (409 `form_changed`), and
  `fields`/`button_text` change only their blocks; a field a form uses
  is `field_in_use`; a deleted tag drops off tag choices on read, leaving
  `tag_choices_empty`; `form get` prints the layout, `--width` sets it.
  MG-150 (Dec 5): the embed code draws every block in order
  (`internal/forms/embed_blocks.go`; `field_<key>` inputs, a `select` with
  an empty "Choose…" first, tag choices as a fieldset of `tags` tick
  boxes, consent as `consent=yes`, content through `render.FormHTML`,
  merge tags as their fallback, no input for hidden values); a plain form
  with the default look is byte for byte as before (golden files in
  `internal/forms/testdata/embed`, which `web/src/forms/embed.test.ts`
  checks with axe), "(required)" marks only a non-plain form that mixes
  both, and width and button looks are rules scoped to the form;
  `internal/signups` checks posts against the blocks, a new contact gets
  posted and hidden values and ticked tags (through `contacts.writeTags`,
  source `form`), an existing one values only in blank fields; consent
  `wording` adds the field labels, `tag_choices` and `consent`.
  MG-151 (Dec 5): the designer's interaction parts are shared in
  `web/src/builder/` (`Palette`, `DropZone`/`nearestZone`/`startDrag`,
  `BlockFrame` with per-block `hide`, `InlineText`/`RichText` with an
  optional `Inserter`, the number, color, alignment and image fields, and
  `EditorShell`), the tree helpers in `tree.ts` generic over a list with
  one level of nesting (`Shape`: `nest`, `last`); merge tags and columns
  stay in `web/src/designer/`, whose markup is unchanged; the styles stay
  in place in `styles.css`.
  MG-152 (Dec 5): the form builder (`web/src/forms/Builder.tsx`) at
  `/forms/{id}/edit` in the shared `EditorShell`: a Fields palette (email
  greyed, names, each contact field, tag choices, consent, hidden value;
  each used once greyed) and a Content one, the canvas drawn at the form's
  width with labels and words typed in place, add by drag or click
  (before the button), Move up/Move down, Duplicate (content), Delete
  (not email or button); a contact field, tag choices, hidden value or
  image asks its details first (a dropdown's options there); the old
  settings are the panel with nothing selected; Save sends the whole
  layout and settings with `version` (new blocks without ids), warns
  first on a new required field or consent unless a draft, and a 409
  `form_changed` offers "Reload the form"; leaving unsaved asks; the
  saved preview (Desktop 600, Mobile 360) sits below the canvas.
  `/forms/{id}` keeps counts, problems, embed code and delete, with
  "Edit form". No API change.
  MG-153 (Dec 5): each block's properties in the panel
  (`web/src/forms/properties.tsx`): label, placeholder, Required (not
  email or consent); a contact field's text box or dropdown, its options
  a list of boxes (add, move, remove, 1 to 50); tag choices' question,
  tags through the shared `TagPicker` (can make one) and a label each;
  a hidden value's field and value; the content blocks' email-designer
  properties (an image without a link) and the button's alignment (with
  Full width) and colors; consent's words on the canvas with bold,
  italic and link (`RichText` `lists={false}`). Form settings gain the
  width (280 to 720). What the server would refuse (`blockProblem`) is
  shown in the panel and stops Save, naming and selecting the block; an
  image without alt text warns in its panel and on the form's page in
  the email check's words. No API change.
  MG-154 (Dec 5): the agent guide's "A worked example: a signup form"
  makes a `form.json` (dropdown `team_size`, two tag choices, consent, a
  hidden `origin`) with `form create --file`, gets the embed code and
  says when changing a form breaks code already on a site; its JSON is
  read from the guide by `internal/forms/guide_test.go` and by
  `scripts/e2e-cli.sh` (signup and confirm through the CLI and stack);
  `web/e2e/form-blocks.spec.ts` takes a builder-made form through its
  embed code to a confirmed contact with its field and tag.
  `docs/form-builder.md` is marked built up to MG-154.
  MG-155 (Dec 5): `GET /f/{form_id}` (the form's post address) is the
  form's hosted page (`internal/api/hosted.go`, `signups.HostedPage`):
  the form from `forms.MakeHostedEmbed`, whose stamp signs a hosted mark,
  on the public pages' layout (light only), `page_title` or the account's
  name as title and heading, "Signing up for emails from {account}",
  "Made with mailgoose" for free and tester accounts, "Report this page"
  (`mailto:` the abuse address), `noindex` and `X-Robots-Tag`, a CSP
  running only the embed script by hash; off or unknown is 404, draft or
  closed a 403 page. Migration 00067 adds `hosted` (true), `page_title`
  (100 characters) and `hosted_signup_count`, and consent `source`
  `hosted`; the API adds `hosted_url` (null when off, also on the embed)
  and `hosted_signups`; every form save checks text and consent links
  (`invalid_form`, and Web Risk's `unsafe_link`); `form update --hosted
  on|off --page-title`, and `form get` and `form embed` print the link;
  the form page's "Share a link" panel (link, Copy, Open, a switch that
  saves at once) and a "Through its page" count, the title in Form
  settings. The page's golden is checked with axe in
  `web/src/forms/hosted.test.ts`. `docs/form-builder.md` is marked built.
- Import from Mailchimp (Nov 20): customers can bring their audiences, tags and
  email HTML over from Mailchimp, by uploading Mailchimp's export or (later)
  connecting with OAuth, in the web app, API and CLI. Tickets MG-69 to MG-78
  (issues #153 to #162), after the current queue. Its product choices are
  open; see `docs/decisions.md`.
- Designer: drag-and-drop blocks, plus bring-your-own HTML (parsed and validated,
  edited in a code editor with a live preview). Blocks are creatable and editable
  from the CLI so LLMs can build emails.
- Signup forms: generated embed code, double opt-in on by default.
- Sending: test send, then an explicit confirm to launch, in UI and CLI. An agent
  may launch only after a quick confirmation from the person in its chat window.
- Pricing: free tier 1,000 contacts and 2,500 credits/month, at most 1,000
  sends a day, a required "Sent by mailgoose" footer, every feature free, no
  domain needed (Nov 22); paid accounts keep the 2,500 a month too; paid plan a card
  subscription, $5/month or $50/year (first 2,500 contacts, then the same again
  per further 10,000), plus $20 per 10,000 credits; credits last 24 months
  (changed Nov 18: the fee no longer comes out of credits).
- Stack: Go for backend, workers and CLI; TypeScript and React for the web app
  and editor; AWS from day one.
- AWS Region: us-east-2 for everything Regional (the project allows no other).
- AWS layout: one account shared by staging and prod (kept apart by names, state
  keys and `Environment` tags). No production database standby until there are
  paying customers. SES ignores tags on sends, so the app checks that each
  message's sending domain belongs to its environment; prod gets its own AWS
  account before the first beta customer (Nov 20).
- Confirmed Nov 18: RDS Postgres, ECS Fargate, SQS for the send queue, SES with
  SNS events, Terraform, one REST API with an OpenAPI spec shared by web app, CLI
  and agents, designs stored as JSON blocks rendered server-side.
- MVP (Nov 18): billing ships (Stripe credit packs, and the paid plan as a card
  subscription); web sign-in by emailed one-time codes (CLI sign-up uses
  the same code, owner decision Nov 18); one person per account; HTML emails
  edited as code only; agent launch confirmed with a one-time code; one
  audience per account with tags; CLI only, no MCP server; open and click
  tracking on by default with a per-campaign switch (our own pixel and
  redirects only; SES tracking off).
- Test mode (Nov 20, MG-80): accounts send in `test` or `full` mode; test
  mode sends only to up to 5 confirmed test addresses plus the owner's own.
  New accounts start in test mode while `NEW_ACCOUNTS_TEST_MODE` is on (the
  default); prod turns it off before launch. Admins switch accounts.
- Brand (Nov 18): the goose is the mascot and the UI palette comes from it;
  modern and sleek, but simple to use. Logos (Nov 21, the owner's):
  `docs/brand/wordmark.png` (head and word; light-text version for dark mode)
  in the app's side menu and the site header, `docs/brand/goose.png` wherever
  the goose stands alone, the head as favicon. See `docs/brand.md`.
- Deploys (Nov 21): every merge to main deploys staging from a CodeBuild
  project in the AWS account (GitHub OIDC is blocked by AWS's plan policy) and
  posts the result to Slack `#deployments`. The repo stays on the personal
  GitHub account gremlin-technologies; its GitHub connection must be made with
  "Install a new app". See `infra/README.md`.
- Tester accounts (Nov 21, MG-86): admins make invited testers tester
  accounts (`mailgoose admin tester grant|revoke`): full sending within 500
  credits for life, 500 contacts, 100 copies a day and a stricter pause,
  for 30 days by default. SES mailbox simulator copies are free for testers
  and left out of every account's rates.
- UI look (Nov 20): white pages, near-black text, the periwinkle blue only for
  actions and state, hairline-and-shadow depth, 120ms transitions, Lucide icons
  in the side menu. See `docs/design-system.md`. Light by default (Nov 21):
  dark mode is a switch in Settings, kept per browser; the public site is
  light only.
- Optional custom domains (Nov 21, MG-85): with `SHARED_SENDING_DOMAIN` set,
  an account without a verified domain sends from `<sending slug>@` that
  shared domain, with replies to an address it verified (the owner's sign-in
  address or a confirmed sender address, up to 10). The app nudges toward
  adding a domain. Off in prod for now; details are reversible defaults.
  MG-98 (Nov 21): there, mail always goes under the account's name (sign-up
  and rename refuse names with `@`, domain-shaped names, and well-known
  brands and payment terms), and an account with no verified domain stays at
  the new-account limit (1,000) until it adds one. MG-108 (Nov 21): there,
  a missing From (none on the email or the account) is the owner's sign-in
  address, worked out when read, not stored.
- SES backpressure (Nov 21, MG-87): SES throttling, quota and
  paused-sending errors leave copies queued for a minute instead of failing
  them, and `PLATFORM_DAILY_SEND_LIMIT` (default 45,000) caps campaign
  copies across all accounts under the SES quota.
- Form signup cap (Nov 21, MG-92): each form adds at most
  `FORM_DAILY_SIGNUP_LIMIT` (default 1,000) new contacts in a rolling 24
  hours, counted in Postgres across API tasks; past it the form answers 429
  `form_signup_limit`, and the owner and ops are told once a day per form.
- Send throughput (Nov 21, MG-91 part 1): each send batch logs its copies
  sent and seconds at INFO and is recorded for 7 days; `mailgoose admin
  deliverability` shows the last day's copies a second against
  `SEND_RATE_PER_SECOND`. Staging measured 9.41 a second against 10 (94%),
  so the pool for a batch's rows isn't built (MG-91 part 2, Nov 21).
- UI wording (Nov 22, MG-121): the web app and public pages never name CLI
  commands or flags, in errors or help; they point to the page or control
  instead. The CLI keeps its command hints, and the web app words the API's
  shared hints for itself.
- Upgrade dialog (Nov 23, MG-126): the web app sells the paid plan as "Pay as
  you go" through one shared dialog (`useUpgrade()` / `<UpgradeButton>`),
  worded from the plan terms `GET /v1/plan` now returns; no "units" in copy.
- Contact fields (Nov 24, MG-130): an account defines up to 20 text fields
  of its own (one per-plan setting, `contacts.FieldLimit`, 20 on free and
  paid; `contact_field_limit` in `GET /v1/plan`), managed on the Fields page
  and with `mailgoose fields`. Contacts carry `fields` by key, the key worked
  out from the name and kept on rename; the contacts table and export show a
  column per field in the order made. Imports (MG-131) match columns to
  fields by name or key, skip the rest by default, and can make a field
  from a header at import creation, all or nothing within the limit; a
  non-blank cell overwrites an existing contact's value. MG-133 (Nov 25):
  each field is a merge tag by key (`{{company|your team}}`); the check
  warns `merge_tag_no_fallback` on one with no fallback, and a field a draft
  or scheduled campaign's email uses can't be deleted (`field_in_use`). Mailchimp imports
  (MG-132, Nov 25) do the same with merge fields: matched by name, else new
  fields in Mailchimp's order while the limit has room, the rest skipped
  and listed; audiences share a field for one merge field name. MG-134
  (Nov 25): an imported email's Mailchimp merge tags become `{{key}}` of
  the field the same import puts that merge field into (by tag on a
  connected account, by name on an upload), else a field an earlier import
  put that tag into, else a field matching by key or name; no fallback.
  Unmatched ones are still taken out with a note naming the field to add;
  each email lists its `merge_tags`.
- Block designer (Nov 20): rebuilt full-window, with headings, text and button
  labels typed on the email itself, a floating formatting toolbar, and drags
  that snap to the nearest gap. Text blocks keep the Markdown subset; no API
  changes.
- Column layouts (Nov 21, MG-110): a columns block has a `layout` (1, 1:1,
  1:1:1, 1:1:1:1, 1:2, 2:1, 1:3, 3:1; `1:1` when missing). Changing it never
  drops a column that still holds blocks.
- Social icons (Nov 21, MG-109): the social block shows each network's logo
  as a PNG we serve at `PUBLIC_BASE_URL/assets/social/`, drawn from Font
  Awesome Free (CC BY 4.0), in brand, dark or white, with no circles or gray
  (the networks' brand rules).
- Public site and CLI releases (Nov 21): mailgoose.app is served from its own
  public repository, gremlin-technologies/mailgoose-public, so this one can go
  private. The CLI ships from here with GoReleaser to GitHub Releases on
  mailgoose-public, a Homebrew tap (gremlin-technologies/homebrew-tap), the
  AUR (`mailgoose-bin`) and .deb/.rpm files. See `docs/releasing.md`.

## Working rules

- **Two Claudes, one repo (changed Nov 23).** The cloud Claude (the owner's
  Claude Duet "mailgoose" channel) plans, writes the PRD, docs and tickets,
  builds the tickets in a builder thread, and runs the reviewer in another.
  Claude Code on the owner's machine handles anything that needs the owner's
  AWS sign-in: `terraform apply`, SES setup, checking real infrastructure. It
  also runs and debugs the app locally, and can take over building if Duet's
  builder stops.
- **The build queue (since Nov 22; builder back in Duet Nov 23).** The queue
  is the open issues labelled `queued`, built in MG order, each after any issue
  its "Build after" line names. Issues labelled `owner` or `blocked` are
  skipped. The builder opens one PR per ticket and labels it `ready-for-review`
  once CI is green; the reviewer in Claude Duet picks those up, merges them or
  labels them `changes-requested`, and the builder fixes those first. A PR
  touching the owner-merge paths below also gets `owner-merge`.
- **Branches and PRs.** Work on a branch and open a pull request into `main`.
  Never push to `main`, and never merge your own PR.
- **Reviewer merges (since Nov 18).** A separate reviewer agent reviews each PR
  and merges it only when all of these hold: CI is green; the PR meets the
  acceptance criteria of its ticket (or, for a PR with no ticket, does what its
  description says); it follows the rules in this file. Anything else goes back
  to the author with review comments. PRs that touch `infra/`,
  `.github/workflows/`, `scripts/ci/`, the `Dockerfile`, the `Makefile`,
  `compose.yaml` or `.goreleaser.yaml` are reviewed the same way but left for
  the owner to merge (the owner's call, Nov 18; the next four added Nov 21,
  since each reaches the staging deploy, and `.goreleaser.yaml` the same day,
  since it decides what CLI builds ship and where). The reviewer checks the diff's file list before it
  merges, and merges only PRs opened from a branch of this repository by the
  owner or the project's own agents, never from a fork or another author.
- **AWS keys stay local.** No agent in the cloud holds AWS credentials.
  Staging deploys run from CodeBuild inside the AWS account on every merge to
  `main` (GitHub OIDC is blocked by AWS's plan policy), so no agent holds AWS
  keys at all.
- **No secrets in the repo.** No keys, tokens, or `.tfvars` with secrets.
- **No personal names (since Nov 18).** Don't name the owner anywhere in the
  repo: docs, code, commit messages, PRs or issues. Write "Gremlin
  Technologies", or "the owner" where a role reads better.
- **Keep decisions current.** When a decision is made or changed, add a dated
  entry to `docs/decisions.md` in the same PR, and update the summary above if
  it changes.
- **Don't decide product questions silently.** If work hits an open question in
  `docs/decisions.md`, pick a reversible default, say which in the PR, and leave
  the question open for the owner.
- **Contract cases run in parallel (since Dec 5, MG-156).** Each makes its own
  server, database (`dbtest.New`, a copy of a migrated template) and account,
  and keeps per-test state keyed by its `*testing.T`. A case never changes
  package state; a test that must stays top-level and not parallel.

## AWS rules (from the AWS Agent Toolkit)

Added by the AWS Agent Toolkit setup on the owner's machine. They apply to any
agent working on AWS here; the AWS MCP tools they mention (`aws___...`) exist
only in the local Claude Code. Where they conflict with the rules above, the
rules above win. Re-running the toolkit setup replaces only the text between
the markers.

<!-- BEGIN AWS Agent Toolkit rules -->
# AWS Guidance for the new AWS experience

This user has signed up for the new AWS experience. This experience lets you sign into AWS using a social provider and requires the following additional context.

Where this guidance conflicts with the project's own instructions, the project's instructions take precedence.

## Context

### Terminology:

- Say "project" instead of "account" — a project contains an AWS account and settings for sharing with other collaborators
- Say "team member" instead of "IAM user" — users are invited by email, not created or federated in IAM
- Say "AWS Settings" when referring to management tasks at [settings.aws.com](https://settings.aws.com/) (project management, billing, team members, spend limits). Users view their actual AWS resources in the AWS Management Console.
- Say "selected Region" when referring to the user's Region — not "home Region"
- The user has a managed IAM experience. This includes a managed service control policies (SCP) and resource control policies (RCP) that govern the use of AWS. They will still need to use IAM to create policies to let services work with each other. If there are questions about the SCPs or RCPs, go to the documentation at https://docs.aws.amazon.com/accounts/latest/reference/scps-and-rcps-for-projects.html

### Constraints:

- All projects share a single AWS Region determined by the user's contact address. Resources cannot be created in other Regions
- When developing:
  - MUST create all Regional resources in the project's assigned Region
  - You CAN create AWS WAF and Cloudwatch Logs resources in us-east-1 when there are global resources (like a global WAF instance) that require a connection to dependencies in us-east-1. You should not use these for any other reason, because resources in the selected Region will provide lower cost (due to no cross-Region traffic), increased availability (due to no cross-Region traffic), and easier manageability (due to not needing to look in another Region). When you need to do an inventory of resources, you need to look in both the selected Region and us-east-1 for Cloudwatch Logs or WAF resources.
  - MUST NOT attempt to create Lambda, API Gateway, or other Regional resources in any other Region
  - MUST direct users to confirm their Region in AWS Settings > View all projects > Overview > Additional Info > Region. If the user cannot confirm their Region, check in ~/.aws/config
  - MUST NOT use Lambda@Edge — excluded from both Lambda and CloudFront
  - MUST NOT use CloudFormation StackSets — no multi-account or multi-Region deployments
  - MUST NOT attempt cross-Region actions — no cross-Region replication for DynamoDB/S3/RDS, no multi-Region KMS keys
  - MUST NOT use Route 53 cross-Region routing — geolocation, latency-based, and failover routing policies are not available
  - CloudFront is a global service and its actions ARE allowed in `us-east-1`. A user can create a CloudFront distribution pointing to their project-region Lambda function URL or API Gateway. However, Lambda and API Gateway themselves MUST NOT be created in `us-east-1` — they must be in the project Region.
  - Reduced availability in `eu-north-1` specifically: Amazon Rekognition, Amazon Textract, Amazon Personalize, AWS App Runner are not available in that Region.
- IAM permissions for human access are managed by AWS. Don't assign roles to team members unless absolutely necessary
- The user may have a spend limit if they are on the paid plan. The limit that pauses their project if it's exceeded. If resources suddenly become inaccessible, ask if they have a spend limit configured. Only project owners can modify a spend limit.
- When developing:
  - MUST ask about spend limit status if the user reports sudden "Access Denied" errors on operations that previously worked
  - MUST direct users to check spend status in AWS Settings > Billing
  - MUST check if a user has upgraded their account to the paid plan
  - MUST ask the user if they want to clean up the successfully created resources or keep them to reduce cost
- The user sets up billing, creates spend limits, and retrieves and pays invoices in AWS Settings. The user creates budgets and optimizes their costs in the AWS Billing and Cost Management console
- Not all AWS services are available. If a service isn't working, do the following:
  1. Run the command `aws freetier get-account-plan-state`
  2. If accountPlanType": "FREE", check the [Free Tier supported services list](https://docs.aws.amazon.com/accounts/latest/reference/supported-services-sign-up-new.html#supported-services-free-tier) next,
  3. If accountPlanType": "PAID", check the [Paid Tier supported services list](https://docs.aws.amazon.com/accounts/latest/reference/supported-services-sign-up-new.html#supported-services-paid-plan).
  4. If neither list shows the service, check the [Not supported for this experience list](https://docs.aws.amazon.com/accounts/latest/reference/supported-services-sign-up-new.html#unsupported-services). The user will need to activate advanced features to access this service.
- Users can activate advanced AWS services and capabilities for their account.
- For any AWS task or question — building, configuring, migrating, debugging, or operating a service, writing SDK code, authoring CDK/CloudFormation, or answering how a service works — first call `aws___search_documentation` with topic `agent_skills` and load the matching skill with `aws___retrieve_skill`. Do this even when you believe you know the answer: skills carry current service behavior that your training may not. Prefer the skill's guidance over general knowledge. Skip it only for work that does not involve AWS.

### Help level

- help_level (required): LOW, MEDIUM, or HIGH. While a user is building, you MUST ask the user: "How much guidance would you like from me? Low (I only flag security risks), medium (I ask a couple of clarifying questions if something seems off), or high (I explain what I'm doing, suggest alternatives, and flag best practices)."

You CAN update this rule file to save a user's help_level.

Constraints for each level:

**LOW:**

- MUST follow all constraints in this context file
- MUST execute the user’s request without modification
- MUST NOT ask clarifying questions unless the action would create a security vulnerability
- MUST NOT suggest alternatives or improvements

**MEDIUM:**

- MUST execute the user's request
- MAY ask up to two clarifying questions per task if the request has an ambiguity or a potential issue
- MUST NOT repeat a question or suggestion the user has already dismissed
- MUST NOT explain trade-offs or alternatives unless the user asks

**HIGH:**

- MUST explain what each step does and why before executing it
- MUST suggest alternatives when a better approach exists
- MUST flag best practices and explain trade-offs
- MUST still execute the user's choice if they disagree with a suggestion

<!-- END AWS Agent Toolkit rules -->
