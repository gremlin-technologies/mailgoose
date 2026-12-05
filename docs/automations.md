# Automations

Gremlin Technologies, Dec 4, 2026. Status: **built** (MG-135 to MG-148,
Dec 4 to 5, 2026). The owner asked for basic automation (Dec 4): sign-up and
tag triggers to start, and a modern builder that lays each automation out as
a vertical flowchart, trigger at the top, steps and branches flowing down.
This page was the spec the MG-135 to MG-148 tickets were built from; the
**As built** notes in each section say where the build settled a choice or
differs from the first draft, and `docs/decisions.md` (Dec 4 and 5) has
every such choice in full.

Lines marked **Default** are product choices made so the tickets could be
built; each is reversible and listed again at the end for the owner to
confirm or change. Everything else follows from rules the app already has.

**Where it lives:** the definition, steps, lifecycle checks, runner and
reports in `internal/automations`; backing campaigns, copies, turning on
and testing in `internal/sending` (`automation*.go`); the endpoints in
`internal/api` (`automation*.go`, spec in `api/openapi.yaml`); the
`mailgoose automation` commands in `internal/cli` (`automation*.go`); the
web app's pages in `web/src/automations/`; the worker loop in
`cmd/mailgoosed`. The agent guide's worked example (below, "API and CLI")
is checked end to end in Go (`internal/api/automation_e2e_test.go`) and
against the local stack (`scripts/e2e-cli.sh`).

## What it is, and what it isn't

An automation is a trigger and a short list of steps. When the trigger
happens to a contact, the contact starts a **run** through the steps: send an
email, wait, add or remove a tag, or go down one of two paths depending on
the contact. Nothing more.

It stays small on purpose (the PRD's "non-platform" bar). Out of scope for
now: other triggers (dates and birthdays, campaign opens or clicks, API
events, contact field changes), goals and exit conditions, A/B or percentage
splits, paths that join back together, send windows and quiet hours,
per-contact frequency caps, webhooks, pre-built recipes, and starting
existing contacts (no backfill). Each can be a later ticket if customers ask.

**Default (naming):** the web app, API and CLI call them **automations**
(side menu "Automations", `/v1/automations`, `mailgoose automation`). One
contact's way through an automation is a **run**.

## Triggers

An automation has exactly one trigger.

| Trigger | Fires when | Options |
| --- | --- | --- |
| **Signs up through a form** (`signed_up`) | A contact becomes subscribed through a signup form: at the signup with single opt-in, at the confirmation with double opt-in. | Any form, or one form. |
| **Tag is added** (`tag_added`) | A contact gains the tag (it didn't have it before). | One tag. |
| **Tag is removed** (`tag_removed`) | A contact loses the tag. | One tag. |

Rules for every trigger:

- **Only subscribed contacts start a run.** An unconfirmed contact never gets
  an automation email, so a run never starts for one.
- **Default: tags gained while unconfirmed count at confirmation.** A
  double-opt-in form puts its tags on the contact before it confirms. When
  the contact confirms, each tag it still has fires `tag_added` then, so a
  "tag is added" automation behaves as the person expects. A tag removed
  while unconfirmed fires nothing.
- **Default: a form submission from an already subscribed contact doesn't
  fire `signed_up`** (they didn't sign up; they were already on the list).
  New tags the form adds still fire `tag_added`. Other option: fire it on
  every form submission.
- **Default: only forms fire `signed_up`.** A contact added in the web app,
  through the API or the CLI, or by an import doesn't. Other option: any new
  subscribed contact except imports. A customer who adds contacts through
  the API can use a tag trigger.
- **Default: imports never fire triggers.** Tags put on contacts by a CSV
  import, a paste or a Mailchimp import don't start runs, so an import can't
  turn into a mass send of welcome emails to an old list. Tags added in the
  web app, through the API or the CLI (one contact or in bulk), by a form, or
  by another automation do fire.
- **No backfill.** Turning an automation on doesn't start runs for contacts
  that already have the tag or signed up before; only changes from then on
  count.
- A tag deleted from the account fires nothing for the contacts that had it.
  A deleted contact fires nothing.

### Who changes a tag

Every place that writes `contact_tags` already goes through the contacts
package (create and update contact, bulk tag, form signup, confirm, imports,
Mailchimp import). Each write also records an **automation event** in the
same transaction, with its source (`app`, `api`, `form`, `confirm`,
`automation`, `import`), so a trigger is never lost and never fires for a
change that rolled back. Events from `import` are stored for the record but
start nothing (above). A test lists every writer of `contact_tags` and fails
when a new one doesn't record events.

To keep the outbox small, an event is only written when the account has an
active automation with a matching trigger type; processed events are pruned
after 7 days.

**As built (MG-137):** create and update contact don't write tags; every
writer that does (bulk tag and untag, form signup, CSV, paste and Mailchimp
imports, and MG-140's tag steps through `contacts.SetTag`) goes through
`contacts.writeTags`, which changes the tags and records their events in
one statement; deleting a tag is the one allowlisted writer. Events are
written only for subscribed contacts: confirming records `signed_up`, then
`tag_added` (source `confirm`) for each tag the contact has, and moving an
unconfirmed contact to subscribed in the web app or API records its tags
the same way (no `signed_up`). The match is on the live trigger's type and
its tag, or for `signed_up` any form or the same form. A deleted contact or
tag takes its events with it.

## Steps

| Step | What it does | Settings |
| --- | --- | --- |
| **Send email** (`send_email`) | Sends one of the account's emails to the contact. | The email; open and click tracking (on by default, as for campaigns). |
| **Wait** (`wait`) | Holds the run for a while. | An amount and a unit: minutes, hours or days. 1 minute to 365 days. |
| **Add tag** (`add_tag`) | Puts a tag on the contact. | One tag. |
| **Remove tag** (`remove_tag`) | Takes a tag off the contact. | One tag. |
| **If/else** (`branch`) | Sends the contact down the **Yes** or **No** path. | One condition (below). |

Branch conditions, one per if/else:

- has the tag / doesn't have the tag;
- a contact field is set / is empty / equals a value (case and surrounding
  spaces ignored);
- opened / clicked the email of an earlier send step on the same path
  (tracked opens and clicks only, so that step must have tracking on; opens
  carry the same caveat the reports' tooltip gives, since some mail apps open
  every email).

"Doesn't" is the No path, so there are no negated conditions to choose from.
A branch is always the last step of its path: the Yes and No paths each go on
with their own steps and end on their own. Paths don't join back together,
which keeps the flowchart a tree that always reads top to bottom.

A send step's email is an ordinary email from the Emails list, picked or
made from the step. **Default:** an email a draft or live automation uses
can't be deleted (`email_in_use`), as a field in use can't be (MG-133); the
email's page says which automations use it.

## Turning it on, and changing it

An automation is `draft`, `active` or `paused`.

- **Draft.** Edited freely; saved as you go (autosave, as the designer does).
  Nothing runs.
- **Turning on** (`activate`) checks the automation the way a launch checks a
  campaign (MG-30): every send step's email passes the email check (MG-26)
  and the link check (MG-64), the From address is one the account may send
  from, every tag, field and form it names still exists, and the account
  isn't suspended, in review or otherwise refused a launch. Problems come
  back listed, each pointing at its step. It then shows a summary (the
  trigger, how many emails, the longest path) and needs a confirm. **Agents
  confirm like a campaign launch:** without `--confirm` the API returns the
  summary and a one-time code; the agent asks the person in its chat and
  sends the code back. Turning on makes the draft the live version.
- **Default: editing an active automation edits a draft of it.** Runs carry
  on with the live version until the changes are published. **Publish
  changes** runs the same checks and confirm as turning on, and says how
  many runs it affects. Runs keep their place by step id: a run waiting on a
  step that still exists carries on from there in the new version (a wait
  keeps the due time it already had); a run sitting on a step the new
  version removed ends (`step_removed`). A changed trigger only affects
  events from then on.
- **Default: emails are fixed when published.** Turning on and publishing
  take a copy of each send step's email, as a launch does. Editing the email
  afterwards changes nothing that's sent until the automation is published
  again; the builder shows "Email changed since it was published" on the
  step.
- **Pausing** stops new runs and holds the ones in progress where they are.
  **Default: triggers during a pause are dropped, not saved for later.**
  Waits keep counting; on resume, overdue steps run straight away. A paused
  automation can be edited directly (its draft); Resume publishes the changes
  with the same checks and confirm.
- **Deleting** is allowed for a draft or paused automation and ends its runs.
- **Default: suspension pauses every automation** (`paused_reason:
  suspended`); unsuspending doesn't resume them, the owner does.

**As built (MG-139):** the checks are a campaign launch's for each send
step's email (its launch problems, email check errors and unsafe links,
which pause the account as at launch), plus the draft's own `problems` and
the account's; each problem on a step names it (`step_id`). Turning on
needs no test send and no credits, since each copy is paid for when it's
queued. The code is kept in `automation_confirm_codes`, one per
automation, for 15 minutes and 5 tries as a launch's is, and is good for
one action and the draft and emails exactly as summarized. The summary's
longest path is the one with the most waiting, then the most steps (an
if/else counts as one), then the most emails. Publishing with nothing
changed is 409 `no_changes`; a publish where only an email changed makes a
new version with the same definition. Resuming with nothing to publish
needs no code. Pause and discard-changes are allowed to draft-scope keys;
activate, publish and resume need a full key. An owner's pause leaves
`paused_reason` null.

## Runs

- **One run at a time per contact per automation.** A unique index on
  active runs enforces it.
- **Default: a contact goes through an automation once.** A per-automation
  setting, "Contacts can go through this more than once" (off), lets a
  contact start again once its earlier run has ended.
- **A run ends** when it reaches the end of a path (`completed`), or exits:
  the contact unsubscribed, bounced, complained, went back to unconfirmed
  or was deleted (`contact_unsubscribed`, `contact_bounced`,
  `contact_complained`, `contact_unconfirmed`, `contact_deleted`), the
  owner took it out (`removed`), the automation was deleted
  (`automation_deleted`), or its step was removed (`step_removed`). The status is checked before every step. A copy that
  waited too long doesn't end the run: the step is skipped and the run
  moves on (below; as built in MG-141).
- **Default: removing the trigger tag doesn't end the run.** A branch can
  check for the tag when that matters.
- A contact can be in several automations at once.
- **Default: automations can set each other off, three deep.** A tag added or
  removed by an automation fires other automations' triggers, so one
  automation can hand a contact to the next. Each event carries a depth
  (from a person or form: 0; from an automation's step: its run's depth plus
  one), and an event deeper than 3 starts nothing. The builder then shows
  "Stopped a loop between automations" on the automations involved, so two
  automations that keep tagging each other can't loop forever.

## How runs are carried out

The worker gets one more loop, `automations.Run`, every 2 seconds, like the
import loop (`cmd/mailgoosed`, `runWorker`). Each pass:

1. **Events.** Takes unprocessed events (`FOR UPDATE SKIP LOCKED`, up to 500)
   and, for each active automation whose trigger matches, starts a run if the
   rules above allow it, then marks the event processed. Event and run start
   share a transaction, so a crash repeats the event and the unique index
   stops a second run.
2. **Due runs.** Takes runs whose `due_at` has come (same locking, up to 500)
   and carries out the current step, each run in its own transaction:
   - Before the step, it records `(run, step)` in `automation_run_steps`
     (primary key). A conflict means the step already ran (a retry after a
     crash), so it only moves on. Every step therefore runs at most once per
     run, and paths never loop, so there's nothing to run twice.
   - `wait` sets `due_at`; `add_tag`/`remove_tag` change the tag through the
     contacts package (recording events at the run's depth plus one);
     `branch` reads the contact and picks the path.
   - `send_email` queues a copy (below) and sets the run to wait for it. The
     run moves on when the copy is sent, skipped or failed, so two emails in
     a row go out in order.
3. Logs counts at INFO (events, runs started, steps run, copies queued),
   like the send batches do.

**As built (MG-140):** `automations.Service.Run` runs a pass every 2
seconds in the worker (`RunPass`; straight away again when a part of the
pass took 500). Events are taken in one transaction, each in a savepoint,
so a failing event waits for the next pass and the rest go ahead; a run
starts at its version's first step, due at once, so a tag added to a
subscribed contact is carried out in the same pass. Due runs of active
automations are taken one at a time, each in its own transaction, and a
run moves through every step it can (tags, if/else, send) until it waits or
ends; a run whose step fails is tried again a minute later
(`RunRetryAfter`). A run waits *on* its wait step: the step is recorded
unfinished when the wait starts and finished when it's over, so a publish
keeps the wait's due time. A contact moved back to unconfirmed ends its runs
(`contact_unconfirmed`, added to the reasons), and a deleted contact's runs
end (`contact_deleted`) when they next come due. An event deeper than 3
sets `loop_stopped_at` on the automations its trigger matched and on the
one whose step made it (`automation_events.automation_id`); the API and
`automation get` show it, and publishing clears it. Send steps send from
MG-141 (below, "When a copy can't go out"). The other defaults are listed in
`docs/decisions.md` (Dec 5, MG-140).

### Copies go through the campaign send pipeline

Each send step of a published automation has a **backing campaign**: a row in
`campaigns` with `kind = 'automation'`, `status = 'sending'` while the
automation is active (`paused` while it's paused), and the step's copy of
the email in `launch`, exactly as a launched campaign has it. A copy for a
run is a `campaign_recipients` row on that campaign with the run's id. The
send pipeline then does everything it already does for a campaign copy:

- the account's daily limit and ramp, the free plan's 1,000 a day, the
  platform's daily cap and the send rate, shared with campaigns;
- pause, suspension, ended tester and over-the-contact-limit holds
  (`accountHalted`), and SES backpressure (MG-87);
- suppression and `CanReceive` at claim time, and test mode (a copy for an
  address that isn't a test address is skipped and the run moves on);
- the "Sent by mailgoose" footer on free accounts, unsubscribe links and
  List-Unsubscribe headers, merge tags with field values, open and click
  tracking;
- SES events: bounces, complaints, deliveries, opens and clicks land on the
  backing campaign, so the existing report code counts them, and they count
  toward the account's health (MG-88).

What changes in the pipeline:

- Backing campaigns never finish: `finishIfDone` skips `kind =
  'automation'`, and queuing a copy moves the campaign's `send_queue` row's
  `run_at` to now so the dispatcher picks it up on its next tick.
- `campaign_recipients` gains `run_id`; its unique key becomes
  `(campaign_id, contact_id)` for campaign rows and `(campaign_id, run_id)`
  for automation rows (two partial unique indexes), so one run gets one copy
  per step however often the step is retried.
- Each copy takes one credit when it's queued (`credits.Debit`, type reserve,
  the campaign's credit reference), and a skipped or failed copy gives it
  back, as campaign copies do.
- Campaign lists, counts, the campaigns page, scheduled and launch code paths
  leave backing campaigns out (`kind = 'campaign'`).
- **Default:** a new account's first-send slicing (MG-62) doesn't apply to
  automation copies, which trickle out one contact at a time. The
  per-campaign throttle and pause checks look at a backing campaign's last
  30 days of copies, with the same minimums (500 copies), and the account's
  rolling 30-day check (MG-88) counts automation copies with everything else.
- **Default: no priority.** Automation copies and campaign copies share the
  daily room in the order the dispatcher reaches them, so a big campaign can
  hold a welcome email until the next day's room. Other option: batch
  automation copies first.
- **As built (MG-138):** `sending.BackingCampaign` makes or refreshes a send
  step's backing campaign from its email (status `sending`, with the name
  the caller gives, which notices quote, linked in
  `automation_send_steps`), and
  `sending.QueueCopy` queues one copy for a run: one row and one credit per
  `(campaign_id, run_id)`, answering `queued`, `already_queued`,
  `no_credits` or `tester_limit`. `run_id` is a plain `bigint` until the
  runner (MG-140) adds `automation_runs` and its foreign key; the run index
  isn't partial, as nulls never clash. A backing campaign with nothing
  queued parks its `send_queue` row an hour ahead. `GET`, `PATCH`,
  `DELETE`, launch, test, schedule, cancel and stop on a backing campaign's
  id answer 404, as for a campaign that doesn't exist; the reports endpoints
  still read it by id, for MG-142. `admin campaigns` leaves backing
  campaigns out, and a suspension holds their copies rather than cancelling
  them. `sending.EndBackingCampaigns` skips an automation's queued copies
  and cancels its backing campaigns; deleting an automation calls it.
  **As built (MG-139):** MG-139, not MG-140, added `automation_runs` and the
  foreign key from `campaign_recipients.run_id`; turning on, publishing,
  pausing, resuming and discarding changes are as above, with the defaults
  listed in `docs/decisions.md` (Dec 4, MG-139).

### When a copy can't go out

- **No credits.** **Default:** the run waits at the send step and tries again
  every hour; the owner gets one notice a day per automation ("Welcome
  series is waiting for credits"). After 7 days the copy is skipped and the
  run moves on.
- **Held** (paused, over a limit, out of daily room). The copy stays queued
  as a campaign copy does. **Default:** a copy still queued 7 days after it
  was queued is skipped (`waited_too_long`) and the run moves on, so nobody
  gets a "welcome" weeks late.
  **As built (MG-138):** the dispatcher skips it with its credit back, also
  while the backing campaign is paused or the account held.
- **Failed** (the send pipeline's last attempt failed): recorded on the run,
  and the run moves on.

**As built (MG-141):** a send step queues the run's copy with
`sending.QueueCopy` through `automations.Copies` (the worker sets
`sending.AutomationCopies`, since the sending package imports
automations), stores the row on the run (`copy_id`) and waits. Each pass
of the runner first wakes the runs whose copies are sent, skipped or
failed, so the next step follows in the same pass; a waiting run is also
looked at hourly as a backstop. The step records `sent`, `skipped` or
`failed`, with a code in `automation_run_steps.reason` (`no_credits`,
`tester_limit`, `waited_too_long`, `test_mode`, `suppressed`,
`send_failed`, `cancelled`, `no_campaign`) and a sentence in `detail`, and
`copy_id` is cleared. With no credits the step stays unfinished
(`no_credits`), the run tries hourly, and seven days after it reached the
step the step is skipped; the owner gets a notice from notices@ at most
once a day per automation (`automations.credits_noticed_at`), pointing to
the Billing page. A tester out of tester credits skips the step at once
(`tester_limit`). A copy skipped because its contact can't get mail is
recorded on the step before the run exits for that contact. The other
defaults are listed in `docs/decisions.md` (Dec 5, MG-141).

## Limits

One per-plan config value each, the same on free and paid (every feature is
free, docs/pricing.md), in `GET /v1/plan`:

- **Default:** 20 automations per account (any status), `automation_limit`.
- **Default:** 50 steps per automation, and if/else nested at most 5 deep.
- Waits from 1 minute to 365 days.
- Automation copies cost one credit each and count toward every daily limit
  (above). There's no separate allowance.

## Data model

New tables (one migration per ticket, additive):

- `automations`: id, account_id, name, status (`draft`, `active`,
  `paused`), `paused_reason`, `draft` (jsonb definition), `draft_version`
  (for optimistic saves, as emails have), `live_version` (null until turned
  on), `activated_at`, `step_ids` (every step id it has given out, MG-135),
  `loop_stopped_at` (MG-140), `credits_noticed_at` (MG-141), created_at,
  updated_at.
- `automation_versions`: automation_id, version, definition (jsonb),
  published_at. Primary key (automation_id, version).
- `automation_confirm_codes` (MG-139): the one pending turn-on, publish or
  resume code per automation, with what it was summarized for.
- `automation_send_steps`: automation_id, step_id, campaign_id (the backing
  campaign). Unique (automation_id, step_id).
- `automation_events`: id (bigserial), account_id, contact_id, type
  (`signed_up`, `tag_added`, `tag_removed`), tag_id, form_id, source, depth,
  automation_id (whose step made it, MG-140), created_at, processed_at.
- `automation_runs`: id (bigserial), account_id, automation_id, contact_id,
  version, status (`active`, `completed`, `exited`), step_id, due_at,
  copy_id (the `campaign_recipients` row it waits for), depth, started_at,
  ended_at, end_reason. Unique (automation_id, contact_id) where status is
  `active`; index on (due_at) where status is `active`.
- `automation_run_steps`: run_id, step_id, started_at, finished_at, outcome
  (`done`, `yes`, `no`, `sent`, `skipped`, `failed`), reason (a send
  step's code, MG-141), detail. Primary key (run_id, step_id).
- Indexes on `automation_runs` (automation_id, id) and (automation_id,
  status, id) for reports and the runs list (MG-142).

Changed: `campaigns.kind` (`campaign` default, `automation`);
`campaign_recipients.run_id` and the two partial unique indexes.

### The definition document

Stored as JSON, like an email's blocks, so the web app, API and CLI edit the
same thing:

```json
{
  "trigger": { "type": "tag_added", "tag_id": "…" },
  "reentry": false,
  "steps": [
    { "id": "st_8k2m4q", "type": "send_email", "email_id": "…", "tracking": true },
    { "id": "st_p3x9wd", "type": "wait", "amount": 2, "unit": "days" },
    { "id": "st_c7n1ba", "type": "branch",
      "condition": { "type": "opened", "step_id": "st_8k2m4q" },
      "yes": [ { "id": "st_r5t2hz", "type": "add_tag", "tag_id": "…" } ],
      "no":  [ { "id": "st_v6y8je", "type": "send_email", "email_id": "…", "tracking": true } ] }
  ]
}
```

Step ids are made by the server, short and stable, and never reused within
an automation. Saving validates the shape (types, ids, a branch last in its
path, limits); turning on and publishing add the checks above. A draft may be
saved incomplete (a send step with no email yet), with each gap reported as a
problem on its step.

**As built (MG-135):** names are 1 to 100 characters on one line, unique
ignoring case (`automation_exists`). The API allows no trigger (a
`no_trigger` problem, with `step_id` null as every trigger problem has);
the CLI's `create` asks for one. A document that can't be right however
it's finished is refused (422 `invalid_definition`, with the path): an
unknown field or type, a wait outside 1 minute to 365 days, more than 50
steps, if/else more than 5 deep, an if/else that isn't last on its path, a
repeated or ill-formed id. One that is only unfinished saves, each gap a
problem (`missing_email`, `missing_wait`, `missing_step`,
`step_not_before`, `tracking_off` ...). A wait's unit is days and a send
step's tracking on when left out. A rename doesn't change `draft_version`.
An active automation can't be deleted (409 `automation_active`); pause it
first.

## API and CLI

Every endpoint has a CLI command with `--json` (parity check, MG-04). The CLI
is `mailgoose automation` (alias `automations`).

| API | CLI |
| --- | --- |
| `GET /v1/automations` | `automation list` |
| `POST /v1/automations` | `automation create <name> --trigger tag_added --tag <tag>` |
| `GET /v1/automations/{id}` | `automation get <automation>` (draft and live, with problems) |
| `PATCH /v1/automations/{id}` | `automation rename`, `automation update <automation> --reentry`, `automation trigger <automation> …` |
| `DELETE /v1/automations/{id}` | `automation delete <automation>` |
| `GET`/`PUT /v1/automations/{id}/definition` | `automation export <automation>` / `automation import <automation> --file automation.json` |
| `POST /v1/automations/{id}/steps` (after a step, or first on a branch's path) | `automation step add <automation> send_email --email <email> [--after <step> \| --path <step>:yes]` |
| `PATCH /v1/automations/{id}/steps/{step}` | `automation step update <automation> <step> …` |
| `DELETE /v1/automations/{id}/steps/{step}` | `automation step remove <automation> <step>` (a branch takes its paths with it) |
| `POST /v1/automations/{id}/steps/{step}/move` | `automation step move <automation> <step> --after <step>` |
| `POST /v1/automations/{id}/activate` (summary and code, or `confirm`) | `automation activate <automation> [--confirm <code>]` |
| `POST /v1/automations/{id}/publish` (same) | `automation publish <automation> [--confirm <code>]` |
| `POST /v1/automations/{id}/pause` | `automation pause <automation>` |
| `POST /v1/automations/{id}/resume` (publishes waiting changes, with the same confirm when there are any) | `automation resume <automation> [--confirm <code>]` |
| `POST /v1/automations/{id}/discard-changes` | `automation discard-changes <automation>` |
| `POST /v1/automations/{id}/test` | `automation test <automation> [--to <address>]` |
| `GET /v1/automations/{id}/report` | `automation report <automation>` |
| `GET /v1/automations/{id}/runs` | `automation runs <automation> [--status active]` |
| `DELETE /v1/automations/{id}/runs/{run}` | `automation runs remove <automation> <run>` |
| `POST /v1/tags/{tag}/contacts/preview` (MG-147: what a bulk tag change would start; changes nothing) | `tags add\|remove <tag> … --dry-run` |

- Step operations take the draft's `draft_version` and refuse a stale one
  (409 `version_conflict`, with `details.current_draft_version`), as block
  operations do. A change that leaves the draft as it was (importing the
  same document, moving a step to where it is) saves nothing and keeps the
  `draft_version`.
- **As built (MG-136):** a path is named `trigger` (the main path) or an
  if/else's id with `:yes` or `:no`. Add and move take `after` (a step on
  the path) or `path` (first on it); an add with neither goes last on the
  main path. Nothing goes after an if/else, an if/else is added only at the
  end of a path, and a step moves only along its own path; each of these is
  a 422 `invalid_position`. An unknown step is a 404 `step_not_found`. A
  client can't choose a new step's id; an imported document's steps keep
  theirs, steps without one get new ids, and an id the automation once had
  for a step it no longer has is refused, since every id given out is kept
  in `automations.step_ids`.
- A tag, field, email or form an automation names that has since been
  deleted shows as a problem (`tag_deleted`, `field_deleted`,
  `email_deleted`, `form_deleted`) on its step, or on the trigger, worked
  out whenever problems are. Deleting a tag or field isn't refused for it;
  deleting an email is (`email_in_use`, naming the automations), and every
  email answer lists its `automations`.
- **Test** sends every send step's email, in path order, to the owner's
  address or a confirmed test address, now, with no waits and no tags
  changed, through the test-send path (MG-29), its limits and credits.
  **As built (MG-143):** `to` is one address, checked as a campaign
  test's are (the owner's by default; one on a verified sending domain, or
  in test mode a confirmed test address); the draft is tested whatever the
  automation's status, and nothing about it changes. Each copy counts
  toward the 50 test emails a day (a test that would go over sends
  nothing), uses no credits (a tester's credits count per copy) and carries
  `[Test] ` and the test unsubscribe page. A send step with problems (the
  draft's own, such as `missing_email`, the email's launch problems,
  `check_failed` or `unsafe_link`) is skipped and listed with its `reason`
  and `problems`, and the rest still go; an unsafe link doesn't pause the
  account here. A draft with no send step is 422 `no_send_steps`; one whose
  steps are all skipped is 200 with nothing sent. A draft-scope key may
  test. A refused copy is 502 `test_send_failed` with `details.step_id`.
- Tag changes made through the API, CLI or web app answer as today. **Default:
  no extra gate on bulk tag changes.** A person or agent turned the
  automation on with a confirm, which is the consent to send; the web app's
  bulk tag dialog says which active automations the change will start, and
  for how many contacts, before it's applied. A draft-only API key (AUTH-4)
  can change tags, and so start runs, but can't turn an automation on or
  publish it.
- The agent guide (`internal/cli/agentguide.md`) gets an automation section
  with a worked example: a three-email welcome series built step by step,
  tested, then turned on with the person's code.
  **As built (MG-148):** the guide's "Automations" section opens with the
  rule that an agent never turns an automation on or publishes changes on
  its own (the code goes back only after the person's yes in its chat), then
  the worked example: a "Welcome series" on the tag `new-customer`, built
  with `automation step add` (send the welcome, wait 2 days, an if/else on
  opened, a tips email on Yes and a reminder on No), tested with
  `automation test`, turned on with `automation activate` and its
  `--confirm <code>`, and read with `automation report` and `automation
  runs`. The reference for the other commands follows. Two checks keep it
  true: a Go test (`TestAutomationWelcomeSeriesEndToEnd`, in
  `internal/api`) builds it through the API the CLI calls, turns it on with
  the code, tags a subscribed contact, runs the worker's runner and send
  pipeline on a test clock, and checks the welcome and, two days on, the
  reminder go out with the contact's first name and `company` filled in,
  then that the run completes; the CLI smoke test (`scripts/e2e-cli.sh`)
  runs the guide's commands against the local stack up to turning it on and
  tagging a contact, and checks the first copy arrives with its merge
  fields (the 2-day wait can't be sped up there). A CLI test checks every
  flag the guide's code blocks pass exists.

## Reports

- **Per automation:** runs started, active now, completed, and exited by
  reason; all time and the last 30 days.
- **Per step:** how many runs reached it and how many are on it now; for a
  branch, how many went Yes and No; for a send step, the backing campaign's
  numbers (sent, delivered, opened, clicked, bounced, unsubscribed,
  complained), from the existing report code.
- **Runs list:** contact, status, current step, started, ended and why.
  The contact's page lists the automations it's in.

**As built (MG-142):** `GET /v1/automations/{id}/report` (`automation
report`) gives `all_time` and `last_30_days`, each with `started`,
`active`, `completed`, `exited` and `exited_by_reason` (every reason, zeros
included). The last 30 days count the runs that *started* in them, so the
same runs add up (`active` is those still active). `steps` are the live
version's steps in path order, counted over every run whichever version it
was on (step ids are never reused); a step a published version removed
isn't listed. `reached` counts the runs with a row for the step in
`automation_run_steps`, plus active runs on it not yet started on it, so
`here_now` is never more than `reached`. A send step carries its backing
campaign's `campaign_id` and full campaign `report`. `GET
/v1/automations/{id}/runs` (`automation runs`) lists runs newest first by
id (the cursor is the last id), with `status` to filter; `DELETE
…/runs/{run}` (`automation runs remove`, with `--yes`) ends an active run
at once (`removed`); a queued copy it waits for is skipped with its credit
back and its step recorded `skipped` (`cancelled`), a copy already being
sent goes, and a wait is left unfinished. Repeating it answers the run as
it is; a run that ended otherwise is 409 `run_ended`. A contact's `GET`
has `automations`: each automation it's in, or whose newest run there
ended in the last 30 days, with that run. A draft-scope key reads reports
and runs, but can't remove a run.

**As built (MG-144):** each item of `GET /v1/automations` (`automation
list`) carries a `summary`: `started_last_30_days` and `completed` (all
time), the same as its report's `last_30_days.started` and
`all_time.completed`, counted for the whole page in one query, so the
Automations page needs no report per row.

## The builder

### What we take from Mailchimp's flow builder

Mailchimp's Customer Journey Builder (now "Marketing Automation Flows") was
the reference the owner named. From its public help pages (read Dec 4, 2026;
they describe behaviour, not visuals):

- **Borrow:** steps added with a **+** on the map or by dragging from a side
  panel; a step is clicked to edit its settings and saved; each step has a
  menu (copy, pause, remove); statuses Draft, Active and Paused; a
  conditional split with a **Yes** path and a second path; a re-entry
  setting ("Contacts can re-enter flow") with a wait before re-entry; the
  trigger can't be edited while the flow is active; pausing holds contacts
  where they are, and a delay that ran out during a pause releases its
  contacts on resume; prebuilt starting flows (welcome, birthday). [1][2][3][5]
- **Simplify:** Mailchimp has four kinds of rule (conditional split,
  percentage split, wait for trigger, time delay), about a dozen actions, up
  to three triggers and five entry filters per flow, up to five conditions
  per split, delays by length or to a date, paths that merge, per-step
  pause, and exit conditions tied to a connected store. mailgoose keeps one
  trigger, five steps, one condition per if/else, delays by length only,
  paths that never merge, and pausing the whole automation only. Dragging
  steps from a palette is left out too: the **+** is enough for five step
  types, and works with a keyboard and on a phone.
- **Not covered by the help pages:** how the map is drawn, zoom, counts on
  the map and the empty state. The choices below are ours.

Sources: [1] [About Customer Journeys](https://mailchimp.com/help/about-customer-journeys/),
[2] [Edit a Customer Journey Map](https://mailchimp.com/help/edit-customer-journey-map/),
[3] [Use If/Else Rules](https://mailchimp.com/help/use-if-else-rules/),
[4] [Use Time Delay Rules](https://mailchimp.com/help/use-time-delay-rules/),
[5] [All the Marketing Automation Flow Triggers](https://mailchimp.com/help/all-the-starting-points/),
[6] [Use Percentage Split Rules](https://mailchimp.com/help/use-percentage-split-rules/),
[7] [Use Wait for Trigger Rules](https://mailchimp.com/help/use-wait-for-trigger-rules/),
[8] [Customer Journey Builder](https://mailchimp.com/features/automations/customer-journey-builder/).

### Tech: React DOM nodes with SVG connectors, not a canvas

The flowchart is a tree that always reads top to bottom, so it needs no
layout engine and no free placement: nested flexbox columns lay it out (a
path is a column of step cards; an if/else puts its Yes and No paths side by
side under it), and each connector is a small inline SVG between two cards,
so lines move with the layout for free. Steps are ordinary React components
styled with the design system's tokens.

- **Not `<canvas>`:** a canvas draws pixels, so text, focus, hit testing,
  screen readers, zoom-sharp rendering and the axe and Playwright checks the
  web app already runs (e2e) would all have to be rebuilt by hand.
- **Not React Flow (or another node-graph library):** those are built for
  free-form graphs a person drags around, and need a layout library (dagre or
  ELK) to auto-lay out a tree. That's a dependency and a viewport model for a
  layout CSS already does. Worth revisiting if paths ever merge or people
  ask to place steps freely.
- Zoom is a CSS `transform: scale()` on the chart with **−**, **+** and
  **Fit** buttons (and Ctrl/⌘ with the wheel); panning is the page's own
  scrolling, plus drag-to-pan on empty space.

**As built (MG-145):** `/automations/{id}` draws the draft, read-only, with
`Flowchart` (`web/src/automations/Flowchart.tsx`; its words and keyboard
map are in `flow.ts`, for MG-146 to share). A path is an `<ol>` in a flex
column; an if/else's Yes and No paths are two equal grid columns under its
card, each opening with an SVG that draws half the line across and down,
so the split sits under the card's middle. Each connector is its own small
`aria-hidden` SVG. The chart sits in a dotted frame that scrolls sideways
inside itself; zoom is `transform: scale()` on the chart, inside a box that
takes the scaled size (measured with a `ResizeObserver`) so scrolling
covers exactly what's drawn: − and + step through 25% to 150%, Ctrl/⌘ with
the wheel zooms smoothly, Fit fits the width and the window's height, never
above 100%. Dragging empty space with the mouse pans (sideways in the
frame, up and down by scrolling the page). The page keeps the name, status
and the link back; the trigger line under the name went, since the trigger
card says it. Clicking a card selects it (`aria-pressed`); the selection
(`"trigger"` or a step id) is the page's state, passed in as
`selected`/`onSelect`, for MG-146's panel. The card words and other
defaults are in `docs/decisions.md` (Dec 5, MG-145).

### Layout

- **Top bar:** the automation's name (click to rename), its status
  (Draft, Active, Paused), "Unpublished changes" when the draft differs from
  the live version, and one primary button: **Turn on**, **Publish changes**
  or **Resume**. A menu holds Test, Pause, Discard changes, Settings
  (repeats) and Delete.
- **Chart:** centred in the page on a faint dotted background, white cards
  with hairline borders and the design system's shadow, connectors in the
  border color. From the top:
  1. **Trigger card:** a lightning icon and a sentence, "When a contact gains
     the tag **Customers**" or "When a contact signs up through **any
     form**". Empty: "Choose a trigger", outlined in the accent color.
  2. **Step cards**, one per step, each a Lucide icon, the step's kind and a
     sentence: "Send **Welcome**", "Wait **2 days**", "Add tag **VIP**",
     "If **opened Welcome**". A wait is drawn smaller, as a pill on the line
     ("⏱ 2 days"), so the eye reads the emails and the gaps between them.
  3. **If/else:** the card's line splits into two columns labelled **Yes**
     and **No**, each its own path with its own **+**, each ending on its
     own.
  4. **End:** a small "End" pill at the bottom of each path.
- **Adding:** a **+** on every connector, and under the last step of each
  path. It opens a small menu of the five step kinds, each with a one-line
  description. Picking one inserts it and opens its settings. An if/else
  can only go at the end of a path (the menu shows it greyed out with "Goes
  at the end of a path" elsewhere).
- **Settings panel:** clicking a card opens its settings in a panel on the
  right, like the designer's properties panel (MG-45), and selects the card.
  Send email: pick an email (with its preview thumbnail and subject), or
  "New email", which opens the designer and returns here; the tracking
  switch. Wait: amount and unit. Tags: a tag picker that can make a tag.
  If/else: the condition, in a sentence built from pickers. Trigger: the
  type and its tag or form. Changes save as they're made. The panel's footer
  has Delete (a branch asks first, naming how many steps its paths hold).
- **Moving a step:** **Move up** and **Move down** in the panel and the
  card's menu (within its path). No dragging in the first version.
- **Problems:** a card with a problem gets a red dot and its panel says what
  to fix; the top bar says "2 things to fix before turning on", and clicking
  it selects the first. Turning on with problems isn't possible.
- **Active or paused:** each card shows its counts under the sentence ("38
  here now · 412 passed"; a send card "412 sent · 61% opened · 9% clicked";
  a branch shows Yes and No counts on the two lines). Clicking a send card's
  numbers opens its report.
- **Empty automation:** a new automation opens straight into the chart with
  only the empty trigger card and a single **+** under it, plus a short line
  beside it: "Start with a trigger, then add an email." No templates in the
  first version (out of scope above); a "Welcome series" starter is the
  first candidate later.
- **The Automations page:** a table like Campaigns: name, trigger, status,
  started in the last 30 days, completed; **New automation** asks for a name
  and a trigger, then opens the chart.
  **As built (MG-144):** the side menu's Automations (Lucide `workflow`)
  sits right after Campaigns. The list is one page sorted by name, the
  trigger in words ("Signs up through Newsletter form", "Tag VIP added",
  "Tag VIP removed", "Signs up through any form"), its status, and the
  counts from each item's `summary` (below), with "3 of 20 automations"
  under it. With none, the empty state is one line and **New
  automation**. **New automation** is a dialog: a name, the trigger as
  three choices (form signup first, with "Any form" by default), then a
  form picker or a tag picker whose "New tag…" makes the tag at once and
  picks it; a tag trigger needs its tag before it's made. It opens
  `/automations/{id}`, which shows the name, status and trigger until the
  chart (MG-145). At `automation_limit` (`GET /v1/plan`) the button is
  replaced by the limit's message.
- **Turning on and publishing** use a dialog like the launch's: the summary,
  the check's warnings, and a confirm.
- **Phones:** the chart works at phone width (the columns of a wide branch
  scroll sideways inside the chart, never the page), and the settings panel
  becomes a bottom sheet.
- **As built (MG-146):** the chart edits the draft through the step
  endpoints above; nothing new in the API or CLI. A **+** sits on the line
  above each step and above each End (only that one offers an if/else);
  each step card has a ⋯ menu (Move up, Move down, Delete). A click, Enter
  or Space opens the card's settings in a panel on the right (a bottom
  sheet under 720px), which takes focus and closes with Escape, back to
  the card. Choices save at once and typed values shortly after the last
  key, all through one queue that sends each change with the
  `draft_version` the last one left; a `version_conflict` reloads the
  automation with a message. A new wait starts at 1 day. An if/else whose
  paths hold steps, and anything deleted with the Delete key, asks first.
  The top bar has the name (click to rename), the status, "Unpublished
  changes" and "N things to fix", which opens the first. **New email**
  opens the designer, whose Save and exit comes back to the step
  (`?step=`). Every other choice is in `docs/decisions.md` (Dec 5,
  MG-146).
- **As built (MG-147):** the top bar has one primary button, **Turn on**
  (a draft), **Resume** (paused) or **Publish changes** (active, with draft
  changes or a send step's email edited since it was published), and a
  ⋯ **More actions** menu: Test, Pause, Discard changes, Settings (the
  repeat setting) and Delete. Items that can't be used are shown greyed
  with why ("Pause it first" on Delete while active). The primary button
  opens a dialog that asks the API for the summary (activate, publish or
  resume without `confirm`), shows when it starts, the steps, the longest
  way through, contacts in progress, each email (subject, From, replies,
  changed since published), removed steps and the runs they end, test
  mode, the shared-domain nudge and the email check's warnings, each
  linked to its step; **Not yet** or the confirm button, which sends the
  code back. A `not_ready` answer lists the problems, each a link that
  closes the dialog and opens that step. A resume with nothing to publish
  is done on the first call. Pause is at once (nothing is lost);
  Discard changes and Delete ask first. **Test** asks for an address,
  the owner's by default, and lists skipped steps with their problems.
  On an active or paused automation each card shows its counts from
  `GET …/report` under it, "38 here now · 412 passed", or on a send card
  "412 sent · 61% opened · 9% clicked" (shares of delivered, as the
  campaign report counts them; "N here now" first only when some wait
  there), which opens that step's report in a dialog, since backing
  campaigns have no page; an if/else's lines read "Yes · 300" and "No ·
  112". A send card whose email changed since publishing says so. The
  counts load once with the page and after each change, with "Count
  again"; they don't poll. The loop warning (`loop_stopped_at`) shows
  under the top bar. **Runs** (`?tab=runs`) lists runs, filtered by
  status, with the step in words and **Take out** (asks first). Contacts'
  bulk tag asks `POST /v1/tags/{tag}/contacts/preview` first and, when
  any active automation would start, names each with its count before
  applying; the email designer's settings show **Used in** with Delete
  email; a contact's page lists its automations.

### Accessibility and keyboard

- The chart is semantic: the steps of a path are an ordered list; an if/else
  holds two labelled groups ("Yes path", "No path"), each with its own list.
  Connectors are `aria-hidden`.
- Each card is a button whose name reads its sentence and place ("Step 3,
  Send email Welcome"); each **+** is a button named for where it inserts
  ("Add a step after Wait 2 days").
- Tab follows reading order. Up and Down move between cards on a path, Left
  and Right between the Yes and No paths, Enter opens the panel, Escape
  closes it and returns focus to the card, Delete asks to delete the step.
- The e2e suite runs axe on the builder with a branch open, as it does for
  other pages, and checks the keyboard path through a branch.
- UI text names no CLI commands (MG-121).
- **As built (MG-145):** names come from each card's own text, with its
  place visually hidden in front ("Step 3, Send email Welcome", "Yes path,
  step 1, Add tag VIP", "Trigger, When a contact gains the tag VIP"); a
  card with a problem adds ", needs a fix". Up and Down follow a path
  (Up from a path's first card to its if/else, Down from an if/else to its
  Yes path, or No when Yes is empty); Left and Right go to the same place
  on the other path of the nearest if/else (its last card if shorter), or
  of the next if/else out when that path is empty. Arrows only move
  focus; Enter, Space or a click selects, and Escape clears the selection
  until MG-146 adds the panel. The "Yes" and "No" pills on the lines are
  hidden from screen readers, since the groups carry the words. The e2e
  flow walks a branch by keyboard and runs axe on it at desktop and phone
  width.

## Defaults for the owner

Every **Default** above, in one list:

1. Named "automations"; a contact's way through one is a "run".
2. `signed_up` fires only for forms, only when the contact becomes
   subscribed (not for one already subscribed).
3. Imports never fire triggers.
4. Tags gained while unconfirmed fire at confirmation.
5. A contact goes through an automation once, unless the automation allows
   repeats; one run at a time.
6. Removing the trigger tag doesn't end a run.
7. Automations can set each other off, up to three deep.
8. Editing a live automation edits a draft; publishing moves runs by step
   id and ends runs on removed steps; emails are copied when published.
9. Triggers during a pause are dropped; suspension pauses automations.
10. An email in use can't be deleted.
11. Copies waiting for credits or held more than 7 days are skipped.
12. No priority between automation and campaign copies; no first-send
    slicing for automation copies.
13. 20 automations, 50 steps, if/else 5 deep, waits up to 365 days.
14. No extra gate on bulk tag changes; turning on and publishing need the
    confirm (agents use the code).
15. Tag changes on contacts that aren't subscribed record no event; moving
    an unconfirmed contact to subscribed in the web app or API counts its
    tags, as a confirmation does (MG-137).
