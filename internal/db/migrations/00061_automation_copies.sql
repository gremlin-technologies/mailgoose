-- +goose Up

-- Automation copies through the campaign send pipeline (MG-138,
-- docs/automations.md "Copies go through the campaign send pipeline").
--
-- Each send step of a published automation has a backing campaign: a
-- campaigns row of kind 'automation', with the step's copy of the email in
-- launch as a launched campaign has it, and a send_queue row that never
-- finishes. The customer's campaign lists, counts, launches and schedules
-- only see kind 'campaign'.
ALTER TABLE campaigns ADD COLUMN kind text NOT NULL DEFAULT 'campaign'
    CHECK (kind IN ('campaign', 'automation'));

-- A copy for a run is a campaign_recipients row on the step's backing
-- campaign with the run's id. automation_runs comes with the runner
-- (MG-140), which adds the foreign key; until then run_id is a plain
-- bigint, the type automation_runs.id will have.
ALTER TABLE campaign_recipients ADD COLUMN run_id bigint;

-- A campaign's recipients stay one row per contact. A backing campaign has
-- one row per run instead (a contact can go through an automation again),
-- so a retried step never queues a second copy. The run index isn't
-- partial: run_id is null on every campaign row, and nulls never clash in
-- a unique index, so it constrains only automation rows, and it keeps an
-- index leading with campaign_id over every row, which the old constraint
-- gave the queries that look up a campaign's rows.
ALTER TABLE campaign_recipients DROP CONSTRAINT campaign_recipients_campaign_id_contact_id_key;
CREATE UNIQUE INDEX campaign_recipients_campaign_contact ON campaign_recipients (campaign_id, contact_id) WHERE run_id IS NULL;
CREATE UNIQUE INDEX campaign_recipients_campaign_run ON campaign_recipients (campaign_id, run_id);

-- Which backing campaign each send step of an automation sends through.
-- Deleting the automation or the campaign removes the row; ending a
-- backing campaign's copies first is sending.EndBackingCampaigns.
CREATE TABLE automation_send_steps (
    automation_id uuid NOT NULL REFERENCES automations (id) ON DELETE CASCADE,
    step_id       text NOT NULL,
    campaign_id   uuid NOT NULL UNIQUE REFERENCES campaigns (id) ON DELETE CASCADE,
    PRIMARY KEY (automation_id, step_id)
);

-- +goose Down
DROP TABLE automation_send_steps;
DELETE FROM campaign_recipients WHERE run_id IS NOT NULL;
DELETE FROM campaigns WHERE kind = 'automation';
DROP INDEX campaign_recipients_campaign_run;
DROP INDEX campaign_recipients_campaign_contact;
ALTER TABLE campaign_recipients ADD CONSTRAINT campaign_recipients_campaign_id_contact_id_key UNIQUE (campaign_id, contact_id);
ALTER TABLE campaign_recipients DROP COLUMN run_id;
ALTER TABLE campaigns DROP COLUMN kind;
