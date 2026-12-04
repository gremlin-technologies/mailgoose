-- +goose Up

-- Automations (MG-135, docs/automations.md): a trigger and a short list of
-- steps, kept as a definition document. The draft is what the builder, API
-- and CLI edit; turning an automation on (a later ticket) copies the draft
-- into automation_versions and points live_version at it. draft_version
-- counts the draft's changes, for optimistic saves as emails have.
-- step_ids holds every step id the automation has ever been given, so a
-- removed step's id is never handed out again. Names are unique ignoring
-- case.
CREATE TABLE automations (
    id            uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id    uuid        NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    name          text        NOT NULL,
    status        text        NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'active', 'paused')),
    paused_reason text,
    draft         jsonb       NOT NULL CHECK (jsonb_typeof(draft) = 'object'),
    draft_version integer     NOT NULL DEFAULT 1 CHECK (draft_version >= 1),
    live_version  integer,
    step_ids      text[]      NOT NULL DEFAULT '{}',
    activated_at  timestamptz,
    created_at    timestamptz NOT NULL,
    updated_at    timestamptz NOT NULL,
    CHECK (status = 'paused' OR paused_reason IS NULL),
    CHECK (status = 'draft' OR live_version IS NOT NULL)
);
CREATE UNIQUE INDEX automations_account_name ON automations (account_id, lower(name));

-- Each published definition, numbered from 1 per automation. Runs keep the
-- version they started on.
CREATE TABLE automation_versions (
    automation_id uuid        NOT NULL REFERENCES automations (id) ON DELETE CASCADE,
    version       integer     NOT NULL CHECK (version >= 1),
    definition    jsonb       NOT NULL CHECK (jsonb_typeof(definition) = 'object'),
    published_at  timestamptz NOT NULL,
    PRIMARY KEY (automation_id, version)
);

ALTER TABLE automations ADD CONSTRAINT automations_live_version
    FOREIGN KEY (id, live_version) REFERENCES automation_versions (automation_id, version) DEFERRABLE INITIALLY DEFERRED;

-- +goose Down
ALTER TABLE automations DROP CONSTRAINT automations_live_version;
DROP TABLE automation_versions;
DROP TABLE automations;
