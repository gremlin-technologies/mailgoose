-- +goose Up

-- The automation runner (MG-140, docs/automations.md "How runs are carried
-- out"). automation_runs came with MG-139; this adds what the runner needs
-- beside it.

-- Each step a run has carried out, recorded before the step does anything
-- and in the same transaction, so a step runs at most once per run: a
-- retry that finds its row only moves on. outcome and finished_at stay
-- null while a wait step is waiting (it's recorded when the wait starts
-- and finished when it's over). outcome is done (a wait, or a tag step),
-- yes or no (an if/else), sent, skipped or failed (a send step); detail
-- says more, for a person.
CREATE TABLE automation_run_steps (
    run_id      bigint      NOT NULL REFERENCES automation_runs (id) ON DELETE CASCADE,
    step_id     text        NOT NULL,
    started_at  timestamptz NOT NULL,
    finished_at timestamptz,
    outcome     text CHECK (outcome IN ('done', 'yes', 'no', 'sent', 'skipped', 'failed')),
    detail      text,
    PRIMARY KEY (run_id, step_id),
    CHECK ((finished_at IS NULL) = (outcome IS NULL))
);

-- When the runner last stopped a loop between automations on this one:
-- an event more than 3 deep that its trigger matched, or that one of its
-- steps made (docs/automations.md "Runs"). Publishing clears it.
ALTER TABLE automations ADD COLUMN loop_stopped_at timestamptz;

-- The automation whose step made an event (source automation), so a
-- stopped loop can be shown on both ends. Not a foreign key: a deleted
-- automation's events are processed all the same.
ALTER TABLE automation_events ADD COLUMN automation_id uuid;

-- A contact moved back to unconfirmed ends its runs too.
ALTER TABLE automation_runs DROP CONSTRAINT automation_runs_end_reason_check;
ALTER TABLE automation_runs ADD CONSTRAINT automation_runs_end_reason_check CHECK (end_reason IN ('contact_unsubscribed',
    'contact_bounced', 'contact_complained', 'contact_unconfirmed', 'contact_deleted', 'removed', 'automation_deleted',
    'step_removed', 'waited_too_long'));

-- +goose Down
UPDATE automation_runs SET end_reason = 'contact_unsubscribed' WHERE end_reason = 'contact_unconfirmed';
ALTER TABLE automation_runs DROP CONSTRAINT automation_runs_end_reason_check;
ALTER TABLE automation_runs ADD CONSTRAINT automation_runs_end_reason_check CHECK (end_reason IN ('contact_unsubscribed',
    'contact_bounced', 'contact_complained', 'contact_deleted', 'removed', 'automation_deleted', 'step_removed',
    'waited_too_long'));
ALTER TABLE automation_events DROP COLUMN automation_id;
ALTER TABLE automations DROP COLUMN loop_stopped_at;
DROP TABLE automation_run_steps;
