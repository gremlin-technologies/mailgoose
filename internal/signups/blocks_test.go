package signups

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/gremlin-technologies/mailgoose/internal/forms"
)

// blockForm turns the harness's form into one with every field block
// (MG-150): a text field, a dropdown, tag choices, consent and a hidden
// value. It returns the tag choices' tag ids, news and deals.
func (h *harness) blockForm(t *testing.T, doubleOptIn bool) (news, deals string) {
	t.Helper()
	ctx := context.Background()
	for _, f := range [][2]string{{"company", "Company"}, {"size", "Team size"}, {"origin", "Origin"}} {
		if _, err := h.db.Exec(ctx, `INSERT INTO contact_fields (account_id, key, name, created_at, updated_at) VALUES ($1, $2, $3, now(), now())`,
			h.acc, f[0], f[1]); err != nil {
			t.Fatal(err)
		}
	}
	for name, id := range map[string]*string{"news": &news, "deals": &deals} {
		if err := h.db.QueryRow(ctx, `INSERT INTO tags (account_id, name) VALUES ($1, $2) RETURNING id`, h.acc, name).Scan(id); err != nil {
			t.Fatal(err)
		}
	}
	layout := fmt.Sprintf(`[
	  {"type": "heading", "text": "Join us", "level": 1, "align": "left"},
	  {"type": "email", "label": "Email"},
	  {"type": "first_name", "label": "First name"},
	  {"type": "field", "key": "company", "label": "Company"},
	  {"type": "field", "key": "size", "input": "dropdown", "label": "Team size", "required": true, "options": ["Small", "Large"]},
	  {"type": "tag_choices", "question": "I'm interested in", "required": true, "choices": [
	    {"tag_id": %q, "label": "News"}, {"tag_id": %q, "label": "Deals"}]},
	  {"type": "consent", "text": "I agree to the [privacy policy](https://example.com/privacy)."},
	  {"type": "hidden", "key": "origin", "value": "footer"},
	  {"type": "button", "text": "Join"}
	]`, news, deals)
	var raws []json.RawMessage
	if err := json.Unmarshal([]byte(layout), &raws); err != nil {
		t.Fatal(err)
	}
	var err error
	if h.form, err = h.svc.Forms.Update(ctx, h.acc, h.form.ID, forms.Changes{Blocks: &raws, DoubleOptIn: &doubleOptIn}); err != nil {
		t.Fatal(err)
	}
	return news, deals
}

// blockPost is a valid post to the block form.
func (h *harness) blockPost(email string, tags ...string) Submission {
	sub := h.post(email)
	sub.Fields = map[string]string{"company": "Acme", "size": "Small"}
	sub.Tags = tags
	sub.Consent = forms.ConsentValue
	return sub
}

// contactData is a contact's field values and tag ids.
func (h *harness) contactData(t *testing.T, email string) (map[string]string, []string) {
	t.Helper()
	var fields map[string]string
	var tags []string
	if err := h.db.QueryRow(context.Background(), `
		SELECT c.fields, coalesce((SELECT array_agg(ct.tag_id::text ORDER BY ct.tag_id) FROM contact_tags ct WHERE ct.contact_id = c.id), '{}')
		FROM contacts c WHERE c.account_id = $1 AND c.email = $2`, h.acc, email).Scan(&fields, &tags); err != nil {
		t.Fatalf("contact %s: %v", email, err)
	}
	return fields, tags
}

// TestBlockSignupNewContact: a new contact gets the posted values, the
// hidden value and the ticked tags with the form's own; names the form
// doesn't have are ignored, and a post can't set a hidden value.
func TestBlockSignupNewContact(t *testing.T) {
	h := newHarness(t)
	news, deals := h.blockForm(t, false)
	sub := h.blockPost("ann@example.com", strings.ToUpper(news))
	sub.Fields["origin"] = "set by the post"
	sub.Fields["nope"] = "not on the form"
	sub.Fields["company"] = "  Acme  "
	if _, err := h.submit(sub); err != nil {
		t.Fatal(err)
	}
	fields, tags := h.contactData(t, "ann@example.com")
	if want := map[string]string{"company": "Acme", "size": "Small", "origin": "footer"}; !maps.Equal(fields, want) {
		t.Errorf("fields %v, want %v", fields, want)
	}
	want := []string{h.tag, news}
	slices.Sort(want)
	if !slices.Equal(tags, want) || slices.Contains(tags, deals) {
		t.Errorf("tags %v, want %v", tags, want)
	}

	// An optional field left blank stores nothing.
	sub = h.blockPost("bo@example.com", deals)
	delete(sub.Fields, "company")
	if _, err := h.submit(sub); err != nil {
		t.Fatal(err)
	}
	if fields, _ := h.contactData(t, "bo@example.com"); !maps.Equal(fields, map[string]string{"size": "Small", "origin": "footer"}) {
		t.Errorf("blank company: fields %v", fields)
	}
}

// TestBlockSignupRules: each rule of a post against the form's blocks,
// with the error naming the field by its label.
func TestBlockSignupRules(t *testing.T) {
	h := newHarness(t)
	news, _ := h.blockForm(t, false)
	other := "00000000-0000-4000-8000-000000000001"
	for name, tc := range map[string]struct {
		change      func(*Submission)
		field, text string
	}{
		"required dropdown empty": {func(s *Submission) { s.Fields["size"] = " " }, "field_size", "Please choose team size."},
		"dropdown not an option": {func(s *Submission) { s.Fields["size"] = "Medium" }, "field_size",
			"Please choose one of the options for team size."},
		"dropdown case differs": {func(s *Submission) { s.Fields["size"] = "small" }, "field_size",
			"Please choose one of the options for team size."},
		"text too long": {func(s *Submission) { s.Fields["company"] = strings.Repeat("é", 501) }, "field_company",
			"Company can be at most 500 characters, on one line."},
		"text on two lines": {func(s *Submission) { s.Fields["company"] = "Acme\nInc" }, "field_company",
			"Company can be at most 500 characters, on one line."},
		"required tag choices none ticked": {func(s *Submission) { s.Tags = nil }, "tags",
			"Please tick at least one choice for I'm interested in."},
		"tag not a choice": {func(s *Submission) { s.Tags = []string{news, other} }, "tags",
			"Please pick from the choices for I'm interested in."},
		"the form's own tag isn't a choice": {func(s *Submission) { s.Tags = []string{news, h.tag} }, "tags",
			"Please pick from the choices for I'm interested in."},
		"consent missing": {func(s *Submission) { s.Consent = "" }, "consent", "Please tick the box to agree before signing up."},
		"consent not yes": {func(s *Submission) { s.Consent = "no" }, "consent", "Please tick the box to agree before signing up."},
	} {
		sub := h.blockPost("ann@example.com", news)
		tc.change(&sub)
		_, err := h.submit(sub)
		var ie *InvalidError
		if !errors.As(err, &ie) || ie.Field != tc.field || ie.Message != tc.text {
			t.Errorf("%s: %v, want %s: %s", name, err, tc.field, tc.text)
		}
	}
	var n int
	if err := h.db.QueryRow(context.Background(), `SELECT count(*) FROM contacts WHERE account_id = $1`, h.acc).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d contacts after refusals (%v)", n, err)
	}

	// Each limit's edge is taken: 500 characters, a required text field
	// filled in, and consent as JSON's true.
	sub := h.blockPost("ann@example.com", news)
	sub.Fields["company"] = strings.Repeat("é", 500)
	sub.Consent = "true"
	if _, err := h.submit(sub); err != nil {
		t.Errorf("500 characters: %v", err)
	}

	// A required text field must be filled in, named by its label.
	ctx := context.Background()
	var raws []json.RawMessage
	blocks, _ := json.Marshal(h.form.Blocks)
	_ = json.Unmarshal(blocks, &raws)
	raws[3] = json.RawMessage(`{"id": "co", "type": "field", "key": "company", "label": "Company", "required": true}`)
	var err error
	if h.form, err = h.svc.Forms.Update(ctx, h.acc, h.form.ID, forms.Changes{Blocks: &raws}); err != nil {
		t.Fatal(err)
	}
	sub = h.blockPost("cy@example.com", news)
	delete(sub.Fields, "company")
	var ie *InvalidError
	if _, err := h.submit(sub); !errors.As(err, &ie) || ie.Field != "field_company" || ie.Message != "Please fill in company." {
		t.Errorf("required text: %v", err)
	}

	// Tag choices that aren't required take a post with none ticked; a
	// form with no tag choices ignores posted tags.
	raws[5] = json.RawMessage(fmt.Sprintf(`{"type": "tag_choices", "choices": [{"tag_id": %q}]}`, news))
	if h.form, err = h.svc.Forms.Update(ctx, h.acc, h.form.ID, forms.Changes{Blocks: &raws}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.submit(h.blockPost("di@example.com")); err != nil {
		t.Errorf("optional tag choices: %v", err)
	}
	raws = slices.Delete(raws, 5, 6)
	if h.form, err = h.svc.Forms.Update(ctx, h.acc, h.form.ID, forms.Changes{Blocks: &raws}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.submit(h.blockPost("ed@example.com", other)); err != nil {
		t.Errorf("tags on a form without choices: %v", err)
	}
	if _, tags := h.contactData(t, "ed@example.com"); !slices.Equal(tags, []string{h.tag}) {
		t.Errorf("ed's tags %v", tags)
	}
}

// TestBlockSignupExistingContact: an existing contact keeps the values it
// has; posted and hidden values fill only blank fields, and ticked tags
// are added.
func TestBlockSignupExistingContact(t *testing.T) {
	h := newHarness(t)
	news, deals := h.blockForm(t, false)
	ctx := context.Background()
	if _, err := h.db.Exec(ctx, `
		INSERT INTO contacts (account_id, email, first_name, status, source, fields) VALUES ($1, 'ann@example.com', NULL, 'subscribed', 'api', '{"company": "Old Co"}'),
			($1, 'bo@example.com', 'Bo', 'subscribed', 'api', '{"company": "Bo Ltd", "size": "Large", "origin": "import"}')`, h.acc); err != nil {
		t.Fatal(err)
	}
	if _, err := h.submit(h.blockPost("ann@example.com", news)); err != nil {
		t.Fatal(err)
	}
	fields, tags := h.contactData(t, "ann@example.com")
	if want := map[string]string{"company": "Old Co", "size": "Small", "origin": "footer"}; !maps.Equal(fields, want) {
		t.Errorf("ann's fields %v, want %v", fields, want)
	}
	want := []string{h.tag, news}
	slices.Sort(want)
	if !slices.Equal(tags, want) {
		t.Errorf("ann's tags %v, want %v", tags, want)
	}

	// Every field and the name filled: nothing changes but the tags, and
	// the contact's updated_at stays.
	var before string
	_ = h.db.QueryRow(ctx, `SELECT updated_at::text FROM contacts WHERE email = 'bo@example.com'`).Scan(&before)
	if _, err := h.submit(h.blockPost("bo@example.com", deals)); err != nil {
		t.Fatal(err)
	}
	fields, tags = h.contactData(t, "bo@example.com")
	if want := map[string]string{"company": "Bo Ltd", "size": "Large", "origin": "import"}; !maps.Equal(fields, want) {
		t.Errorf("bo's fields %v, want %v", fields, want)
	}
	if !slices.Contains(tags, deals) || slices.Contains(tags, news) {
		t.Errorf("bo's tags %v", tags)
	}
	var after string
	_ = h.db.QueryRow(ctx, `SELECT updated_at::text FROM contacts WHERE email = 'bo@example.com'`).Scan(&after)
	if after != before {
		t.Errorf("updated_at %s -> %s with no field filled", before, after)
	}
}

// TestBlockSignupConsentWording: the consent record says what the form
// showed: each field's label, the tag choices and the consent text.
func TestBlockSignupConsentWording(t *testing.T) {
	h := newHarness(t)
	news, _ := h.blockForm(t, true)
	if _, err := h.submit(h.blockPost("ann@example.com", news)); err != nil {
		t.Fatal(err)
	}
	var raw []byte
	if err := h.db.QueryRow(context.Background(), `SELECT wording FROM consents WHERE account_id = $1`, h.acc).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"form_name":       "Footer",
		"fields":          []any{"Email", "First name", "Company", "Team size"},
		"tag_choices":     []any{map[string]any{"question": "I'm interested in", "choices": []any{"News", "Deals"}, "required": true}},
		"consent":         "I agree to the [privacy policy](https://example.com/privacy).",
		"button_text":     "Join",
		"double_opt_in":   true,
		"confirm_subject": forms.DefaultConfirmSubject,
		"confirm_text":    forms.DefaultConfirmText,
	}
	gotJSON, _ := json.Marshal(got)
	wantJSON, _ := json.Marshal(want)
	if string(gotJSON) != string(wantJSON) {
		t.Errorf("wording\n got %s\nwant %s", gotJSON, wantJSON)
	}
}

// TestBlockSignupTagEvents: ticked tag choices reach automations as
// tag_added from the form, like the form's own tags.
func TestBlockSignupTagEvents(t *testing.T) {
	h := newHarness(t)
	news, deals := h.blockForm(t, false)
	ctx := context.Background()
	for _, tag := range []string{news, deals, h.tag} {
		def := fmt.Sprintf(`{"trigger":{"type":"tag_added","tag_id":%q},"reentry":false,"steps":[]}`, tag)
		if _, err := h.db.Exec(ctx, `
			WITH a AS (INSERT INTO automations (account_id, name, draft, status, live_version, activated_at, created_at, updated_at)
				VALUES ($1, 'A ' || $3, $2, 'active', 1, now(), now(), now()) RETURNING id)
			INSERT INTO automation_versions (automation_id, version, definition, published_at) SELECT id, 1, $2, now() FROM a`,
			h.acc, def, tag); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.submit(h.blockPost("ann@example.com", news)); err != nil {
		t.Fatal(err)
	}
	rows, err := h.db.Query(ctx, `SELECT tag_id::text, source, form_id::text FROM automation_events WHERE account_id = $1 AND type = 'tag_added' ORDER BY tag_id`, h.acc)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var tag, source, form string
		if err := rows.Scan(&tag, &source, &form); err != nil {
			t.Fatal(err)
		}
		got = append(got, tag+" "+source+" "+form)
	}
	want := []string{news + " form " + h.form.ID, h.tag + " form " + h.form.ID}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("events %v, want %v", got, want)
	}
}
