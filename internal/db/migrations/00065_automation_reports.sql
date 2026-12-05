-- +goose Up

-- Automation reports and runs (MG-142, docs/automations.md "Reports").

-- An automation's runs, newest first, for its report's counts and its runs
-- list; and the same by status, for the list filtered to active, completed
-- or exited runs.
CREATE INDEX automation_runs_automation ON automation_runs (automation_id, id);
CREATE INDEX automation_runs_automation_status ON automation_runs (automation_id, status, id);

-- +goose Down
DROP INDEX automation_runs_automation_status;
DROP INDEX automation_runs_automation;
