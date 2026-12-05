-- +goose Up

-- Signup form layouts as blocks (MG-149, docs/form-builder.md). A form's
-- fields and its button become an ordered list of blocks: each field, in
-- its order, as a field block keeping its label and required switch, then
-- a button block with the form's button text in today's colors, the full
-- width of the form as now. fields and button_text are dropped: the API
-- works them out from the blocks. width is the form's maximum width in
-- pixels, and version counts saves, for the API's form_changed check.
ALTER TABLE forms
    ADD COLUMN blocks  jsonb,
    ADD COLUMN width   integer NOT NULL DEFAULT 420,
    ADD COLUMN version integer NOT NULL DEFAULT 1;

UPDATE forms SET blocks = coalesce((
        SELECT jsonb_agg(jsonb_build_object(
                'id', 'b_' || substr(md5(random()::text || clock_timestamp()::text || e.ord::text), 1, 10),
                'type', e.f->>'name',
                'label', e.f->>'label',
                'placeholder', '',
                'required', coalesce((e.f->>'required')::boolean, false)
            ) ORDER BY e.ord)
        FROM jsonb_array_elements(fields) WITH ORDINALITY AS e(f, ord)
    ), '[]'::jsonb) || jsonb_build_array(jsonb_build_object(
        'id', 'b_' || substr(md5(random()::text || clock_timestamp()::text || 'button'), 1, 10),
        'type', 'button',
        'text', button_text,
        'align', 'full',
        'background_color', '#5562A3',
        'text_color', '#ffffff'
    ));

ALTER TABLE forms ALTER COLUMN blocks SET NOT NULL;
ALTER TABLE forms DROP COLUMN fields, DROP COLUMN button_text;

-- +goose Down
ALTER TABLE forms ADD COLUMN fields jsonb, ADD COLUMN button_text text;

UPDATE forms SET
    fields = coalesce((
        SELECT jsonb_agg(jsonb_build_object(
                'name', e.b->>'type',
                'label', e.b->>'label',
                'required', coalesce((e.b->>'required')::boolean, false)
            ) ORDER BY e.ord)
        FROM jsonb_array_elements(blocks) WITH ORDINALITY AS e(b, ord)
        WHERE e.b->>'type' IN ('email', 'first_name', 'last_name')
    ), '[]'::jsonb),
    button_text = coalesce((
        SELECT e.b->>'text' FROM jsonb_array_elements(blocks) AS e(b) WHERE e.b->>'type' = 'button' LIMIT 1
    ), 'Subscribe');

ALTER TABLE forms ALTER COLUMN fields SET NOT NULL, ALTER COLUMN button_text SET NOT NULL;
ALTER TABLE forms DROP COLUMN blocks, DROP COLUMN width, DROP COLUMN version;
