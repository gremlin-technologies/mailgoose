-- +goose Up

-- Automation events (MG-137, docs/automations.md "Who changes a tag"): the
-- outbox automation triggers are read from. A row is written in the same
-- transaction as the change it records (a contact gains or loses a tag, or
-- becomes subscribed through a form), and only when the account has an
-- active automation whose live trigger matches it, so a trigger is never
-- lost and never fires for a change that rolled back. The runner (MG-140)
-- takes unprocessed rows in id order and sets processed_at; processed rows
-- are pruned after 7 days.
--
-- source is who made the change; depth is 0 for a change from a person, a
-- form or an import, and a run's depth plus one for an automation's step.
-- A deleted contact or tag fires nothing, so its events go with it. form_id
-- isn't a foreign key: a deleted form's trigger no longer matches anyway.
CREATE TABLE automation_events (
    id           bigserial   PRIMARY KEY,
    account_id   uuid        NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    contact_id   uuid        NOT NULL REFERENCES contacts (id) ON DELETE CASCADE,
    type         text        NOT NULL CHECK (type IN ('signed_up', 'tag_added', 'tag_removed')),
    tag_id       uuid        REFERENCES tags (id) ON DELETE CASCADE,
    form_id      uuid,
    source       text        NOT NULL CHECK (source IN ('app', 'api', 'form', 'confirm', 'automation', 'import')),
    depth        integer     NOT NULL DEFAULT 0 CHECK (depth >= 0),
    created_at   timestamptz NOT NULL,
    processed_at timestamptz,
    CHECK ((type = 'signed_up') = (tag_id IS NULL))
);
-- The runner's queue: unprocessed events, oldest first.
CREATE INDEX automation_events_unprocessed ON automation_events (id) WHERE processed_at IS NULL;
-- The pruner's: processed events by when.
CREATE INDEX automation_events_processed ON automation_events (processed_at) WHERE processed_at IS NOT NULL;
-- Deleting a contact or a tag removes its events.
CREATE INDEX automation_events_contact ON automation_events (contact_id);
CREATE INDEX automation_events_tag ON automation_events (tag_id) WHERE tag_id IS NOT NULL;

-- Every tag or signup change asks whether the account has an active
-- automation, so that lookup is indexed.
CREATE INDEX automations_active ON automations (account_id) WHERE status = 'active';

-- +goose Down
DROP INDEX automations_active;
DROP TABLE automation_events;
