-- +goose Up

-- Send steps in automation runs (MG-141, docs/automations.md "Copies go
-- through the campaign send pipeline" and "When a copy can't go out").

-- Why a send step didn't send, as a code: no_credits, tester_limit,
-- waited_too_long, test_mode, suppressed, send_failed, cancelled or
-- no_campaign. Null for every other step, and for a copy that was sent.
-- While a run waits for credits its unfinished send step says no_credits.
ALTER TABLE automation_run_steps ADD COLUMN reason text;

-- When the owner was last told that this automation's runs are waiting for
-- credits; the runner tells them at most once a day per automation.
ALTER TABLE automations ADD COLUMN credits_noticed_at timestamptz;

-- The active runs waiting on a copy at a send step, which every pass of
-- the runner checks so a run moves on as soon as its copy is done.
CREATE INDEX automation_runs_waiting ON automation_runs (copy_id) WHERE status = 'active' AND copy_id IS NOT NULL;

-- +goose Down
DROP INDEX automation_runs_waiting;
ALTER TABLE automations DROP COLUMN credits_noticed_at;
ALTER TABLE automation_run_steps DROP COLUMN reason;
