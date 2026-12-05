-- +goose Up

-- A hosted page for each signup form (MG-155, docs/form-builder.md "Hosted
-- page"). hosted switches the form's page at /f/{form_id} on or off: on for
-- every form, those already made included. page_title is the page's title;
-- empty means the account's name. hosted_signup_count counts the
-- submissions that came through the page, which signup_count counts too.
-- A consent record from the page has source 'hosted'.
ALTER TABLE forms
    ADD COLUMN hosted              boolean NOT NULL DEFAULT true,
    ADD COLUMN page_title          text    NOT NULL DEFAULT '',
    ADD COLUMN hosted_signup_count integer NOT NULL DEFAULT 0;

ALTER TABLE consents DROP CONSTRAINT consents_source_check;
ALTER TABLE consents ADD CONSTRAINT consents_source_check CHECK (source IN ('form', 'hosted', 'import'));

-- +goose Down
UPDATE consents SET source = 'form' WHERE source = 'hosted';
ALTER TABLE consents DROP CONSTRAINT consents_source_check;
ALTER TABLE consents ADD CONSTRAINT consents_source_check CHECK (source IN ('form', 'import'));
ALTER TABLE forms
    DROP COLUMN hosted,
    DROP COLUMN page_title,
    DROP COLUMN hosted_signup_count;
