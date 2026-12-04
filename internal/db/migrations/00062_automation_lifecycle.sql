-- +goose Up

-- Turning automations on, publishing, pausing and resuming (MG-139,
-- docs/automations.md "Turning it on, and changing it").

-- Runs (docs/automations.md "Runs", Data model): one contact's way through
-- an automation. The runner that starts and moves them is MG-140; this
-- ticket makes the table so publishing can end the runs on removed steps
-- and count them in its summary, and adds the foreign key from
-- campaign_recipients.run_id that MG-138 left for it.
--
-- status is active, completed or exited; an exited run's end_reason says
-- why. step_id is the step the run is on (or waits at), due_at when it
-- next moves, copy_id the copy it waits for at a send step, version the
-- automation version it follows (publishing moves the runs it keeps to the
-- new version). depth is how deep in a chain of automations setting each
-- other off it started (docs/automations.md "Runs").
--
-- automation_id isn't a foreign key: a deleted automation's runs are ended
-- (automation_deleted) and kept, as its copies are, so the account's
-- sending history stays whole. A deleted contact leaves its runs with no
-- contact, as it leaves its copies.
CREATE TABLE automation_runs (
    id            bigserial   PRIMARY KEY,
    account_id    uuid        NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    automation_id uuid        NOT NULL,
    contact_id    uuid        REFERENCES contacts (id) ON DELETE SET NULL,
    version       integer     NOT NULL CHECK (version >= 1),
    status        text        NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'completed', 'exited')),
    step_id       text,
    due_at        timestamptz,
    copy_id       bigint      REFERENCES campaign_recipients (id) ON DELETE SET NULL,
    depth         integer     NOT NULL DEFAULT 0 CHECK (depth >= 0),
    started_at    timestamptz NOT NULL,
    ended_at      timestamptz,
    end_reason    text CHECK (end_reason IN ('contact_unsubscribed', 'contact_bounced', 'contact_complained',
        'contact_deleted', 'removed', 'automation_deleted', 'step_removed', 'waited_too_long')),
    CHECK ((status = 'active') = (ended_at IS NULL)),
    CHECK ((status = 'exited') = (end_reason IS NOT NULL))
);
-- One run at a time per contact per automation.
CREATE UNIQUE INDEX automation_runs_one_active ON automation_runs (automation_id, contact_id) WHERE status = 'active';
-- The runner's queue: active runs by when they're due.
CREATE INDEX automation_runs_due ON automation_runs (due_at) WHERE status = 'active';
-- A contact's runs, for its page and for deleting it.
CREATE INDEX automation_runs_contact ON automation_runs (contact_id);
-- A copy's run, for the copy_id foreign key's deletes.
CREATE INDEX automation_runs_copy ON automation_runs (copy_id) WHERE copy_id IS NOT NULL;

ALTER TABLE campaign_recipients ADD CONSTRAINT campaign_recipients_run_id_fkey
    FOREIGN KEY (run_id) REFERENCES automation_runs (id);

-- The one-time code a summary hands out for turning an automation on,
-- publishing its changes or resuming it with changes (as campaign launch
-- codes do, CAM-4): one per automation, stored hashed, for the action and
-- draft_version it was issued for and the versions of the emails its send
-- steps had (emails, email id to version). It lasts 15 minutes and allows
-- 5 wrong tries.
CREATE TABLE automation_confirm_codes (
    automation_id uuid        PRIMARY KEY REFERENCES automations (id) ON DELETE CASCADE,
    account_id    uuid        NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    action        text        NOT NULL CHECK (action IN ('activate', 'publish', 'resume')),
    code_hash     bytea       NOT NULL,
    draft_version integer     NOT NULL,
    emails        jsonb       NOT NULL DEFAULT '{}',
    expires_at    timestamptz NOT NULL,
    attempts      integer     NOT NULL DEFAULT 0,
    created_at    timestamptz NOT NULL
);

-- +goose Down
DROP TABLE automation_confirm_codes;
ALTER TABLE campaign_recipients DROP CONSTRAINT campaign_recipients_run_id_fkey;
DROP TABLE automation_runs;
