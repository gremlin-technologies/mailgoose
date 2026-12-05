package contacts

import (
	"context"
	"fmt"
	"sort"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// automation adds an automation to the account whose live version has
// trigger (a JSON object) and whose draft has draftTrigger, with status
// active, paused or draft (no live version). Turning automations on is
// MG-139, so it's done in the database.
func (h *harness) automation(t *testing.T, account, status, trigger, draftTrigger string) string {
	t.Helper()
	ctx := context.Background()
	def := func(tr string) string { return `{"trigger":` + tr + `,"reentry":false,"steps":[]}` }
	var id string
	if err := h.svc.DB.QueryRow(ctx, `INSERT INTO automations (account_id, name, draft, created_at, updated_at)
		VALUES ($1, 'A' || gen_random_uuid(), $2, now(), now()) RETURNING id`, account, def(draftTrigger)).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if status == "draft" {
		return id
	}
	if _, err := h.svc.DB.Exec(ctx, `
		WITH v AS (INSERT INTO automation_versions (automation_id, version, definition, published_at) VALUES ($1, 1, $2, now()))
		UPDATE automations SET status = $3, live_version = 1, activated_at = now(),
			paused_reason = CASE WHEN $3 = 'paused' THEN 'owner' END WHERE id = $1`, id, def(trigger), status); err != nil {
		t.Fatal(err)
	}
	return id
}

func tagTrigger(typ, tagID string) string {
	return fmt.Sprintf(`{"type":%q,"tag_id":%q}`, typ, tagID)
}

func signupTrigger(formID string) string {
	if formID == "" {
		return `{"type":"signed_up","form_id":null}`
	}
	return fmt.Sprintf(`{"type":"signed_up","form_id":%q}`, formID)
}

func (h *harness) form(t *testing.T) string {
	t.Helper()
	var id string
	if err := h.svc.DB.QueryRow(context.Background(), `INSERT INTO forms (account_id, name, blocks, success_message, confirm_subject, confirm_text, signing_key)
		VALUES ($1, 'Footer', '[{"type":"email"},{"type":"button","text":"Go"}]', 'Thanks', 'Confirm', 'Please', '\x00') RETURNING id`, h.acc).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// event is an automation event as a test checks it.
type event struct {
	Type, Email, TagID, FormID, Source string
	Depth                              int
}

// takeEvents returns the account's automation events in order and deletes
// them, so the next check starts afresh.
func (h *harness) takeEvents(t *testing.T) []event {
	t.Helper()
	ctx := context.Background()
	rows, err := h.svc.DB.Query(ctx, `
		SELECT e.type, c.email, coalesce(e.tag_id::text, ''), coalesce(e.form_id::text, ''), e.source, e.depth
		FROM automation_events e JOIN contacts c ON c.id = e.contact_id
		WHERE e.account_id = $1 ORDER BY e.id`, h.acc)
	if err != nil {
		t.Fatal(err)
	}
	evs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (event, error) {
		var e event
		return e, r.Scan(&e.Type, &e.Email, &e.TagID, &e.FormID, &e.Source, &e.Depth)
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.DB.Exec(ctx, `DELETE FROM automation_events WHERE account_id = $1`, h.acc); err != nil {
		t.Fatal(err)
	}
	return evs
}

func (h *harness) wantEvents(t *testing.T, what string, want ...event) {
	t.Helper()
	got := h.takeEvents(t)
	// A bulk change records its events in contact_id (uuid) order, which is
	// random from run to run, so compare them by email. The sort is stable,
	// so one contact's events keep the order they were recorded in.
	byEmail := func(es []event) {
		sort.SliceStable(es, func(i, j int) bool { return es[i].Email < es[j].Email })
	}
	byEmail(got)
	byEmail(want)
	if len(got) != len(want) {
		t.Errorf("%s: events %+v, want %+v", what, got, want)
		return
	}
	for i := range got {
		if got[i] != want[i] {
			t.Errorf("%s: event %d = %+v, want %+v", what, i, got[i], want[i])
		}
	}
}

// inTx runs f in a transaction and commits it.
func (h *harness) inTx(t *testing.T, f func(tx pgx.Tx) error) {
	t.Helper()
	ctx := context.Background()
	tx, err := h.svc.DB.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := f(tx); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestTagEventsOnlyForAMatchingActiveAutomation(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	vip, news := h.tag(t, "vip").ID, h.tag(t, "news").ID
	pat := h.add(t, "pat@example.com", StatusSubscribed)
	h.add(t, "sam@example.com", StatusSubscribed)
	h.add(t, "una@example.com", StatusUnconfirmed)
	all := Selection{Filter: &Filter{}}
	toggle := func(tag string, src EventSource) {
		t.Helper()
		if _, err := h.svc.UntagContacts(ctx, h.acc, tag, all, src); err != nil {
			t.Fatal(err)
		}
		if _, err := h.svc.TagContacts(ctx, h.acc, tag, all, src); err != nil {
			t.Fatal(err)
		}
	}

	toggle(vip, FromAPI)
	h.wantEvents(t, "no automation")

	// A draft's trigger, a paused automation and another account's active
	// automation don't count.
	h.automation(t, h.acc, "draft", "null", tagTrigger("tag_added", vip))
	h.automation(t, h.acc, "paused", tagTrigger("tag_added", vip), tagTrigger("tag_added", vip))
	otherTag, err := h.svc.CreateTag(ctx, h.acc2, "vip")
	if err != nil {
		t.Fatal(err)
	}
	h.automation(t, h.acc2, "active", tagTrigger("tag_added", otherTag.ID), "null")
	toggle(vip, FromAPI)
	h.wantEvents(t, "draft, paused and other account")

	// An active automation's live trigger counts, not its draft's: vip's
	// additions fire, news's don't, and nor do removals. Only subscribed
	// contacts' changes are recorded.
	h.automation(t, h.acc, "active", tagTrigger("tag_added", vip), tagTrigger("tag_added", news))
	toggle(vip, FromApp)
	h.wantEvents(t, "live tag_added",
		event{Type: EventTagAdded, Email: "pat@example.com", TagID: vip, Source: "app"},
		event{Type: EventTagAdded, Email: "sam@example.com", TagID: vip, Source: "app"})
	toggle(news, FromApp)
	h.wantEvents(t, "another tag")

	// Tagging a contact that already has the tag changes nothing and
	// records nothing.
	if ch, err := h.svc.TagContacts(ctx, h.acc, vip, Selection{IDs: []string{pat.ID}}, FromAPI); err != nil || ch.Changed != 0 {
		t.Fatalf("retag: %+v %v", ch, err)
	}
	h.wantEvents(t, "no change")

	h.automation(t, h.acc, "active", tagTrigger("tag_removed", vip), "null")
	if ch, err := h.svc.UntagContacts(ctx, h.acc, vip, all, FromAPI); err != nil || ch.Matched != 3 || ch.Changed != 3 {
		t.Fatalf("untag: %+v %v", ch, err)
	}
	h.wantEvents(t, "live tag_removed",
		event{Type: EventTagRemoved, Email: "pat@example.com", TagID: vip, Source: "api"},
		event{Type: EventTagRemoved, Email: "sam@example.com", TagID: vip, Source: "api"})
}

func TestSetTagAndRollback(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	vip := h.tag(t, "vip").ID
	pat := h.add(t, "pat@example.com", StatusSubscribed)
	h.automation(t, h.acc, "active", tagTrigger("tag_added", vip), "null")
	h.automation(t, h.acc, "active", tagTrigger("tag_removed", vip), "null")

	// A change that rolls back records nothing.
	tx, err := h.svc.DB.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := SetTag(ctx, tx, h.acc, pat.ID, vip, true, Origin{Source: FromAutomation, Depth: 1}, h.now); err != nil || !ok {
		t.Fatalf("set in tx: %v %v", ok, err)
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM automation_events`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("in the transaction: %d events %v", n, err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	h.wantEvents(t, "rolled back")
	if c, _ := h.svc.Get(ctx, h.acc, pat.ID); len(c.Tags) != 0 {
		t.Errorf("tag kept after rollback: %+v", c.Tags)
	}

	// An automation's step passes its source and depth.
	set := func(add bool, contactID string, depth int) bool {
		t.Helper()
		var ok bool
		h.inTx(t, func(tx pgx.Tx) error {
			var err error
			ok, err = SetTag(ctx, tx, h.acc, contactID, vip, add, Origin{Source: FromAutomation, Depth: depth}, h.now)
			return err
		})
		return ok
	}
	if !set(true, pat.ID, 2) || set(true, pat.ID, 2) {
		t.Error("SetTag should change the contact once")
	}
	if !set(false, pat.ID, 3) || set(false, pat.ID, 3) {
		t.Error("SetTag should untag the contact once")
	}
	h.wantEvents(t, "automation steps",
		event{Type: EventTagAdded, Email: "pat@example.com", TagID: vip, Source: "automation", Depth: 2},
		event{Type: EventTagRemoved, Email: "pat@example.com", TagID: vip, Source: "automation", Depth: 3})

	// Another account's contact, or no contact at all, changes nothing.
	other, err := h.svc.Create(ctx, h.acc2, CreateInput{Email: "pat@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if set(true, other.ID, 0) || set(true, "not-a-uuid", 0) {
		t.Error("SetTag changed a contact outside the account")
	}
	h.wantEvents(t, "outside the account")

	tx, err = h.svc.DB.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := SetTag(ctx, tx, h.acc, pat.ID, vip, true, Origin{Source: "robot"}, h.now); err == nil {
		t.Error("an unknown source was taken")
	}
}

// A bulk change records every contact's event in the statement that
// changes the tags: the rows share one transaction and one command id.
func TestBulkTagEventsInOneStatement(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	vip := h.tag(t, "vip").ID
	h.automation(t, h.acc, "active", tagTrigger("tag_added", vip), "null")
	if _, err := h.svc.DB.Exec(ctx, `
		INSERT INTO contacts (account_id, email, status, source, created_at, updated_at, status_changed_at)
		SELECT $1, 'c' || i || '@example.com', 'subscribed', 'import', now(), now(), now() FROM generate_series(1, 10000) AS i`, h.acc); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	ch, err := h.svc.TagContacts(ctx, h.acc, vip, Selection{Filter: &Filter{}}, FromApp)
	if err != nil || ch.Matched != 10000 || ch.Changed != 10000 {
		t.Fatalf("tag: %+v %v", ch, err)
	}
	t.Logf("tagged 10,000 contacts in %s", time.Since(start))
	var events, commands int
	if err := h.svc.DB.QueryRow(ctx, `
		SELECT (SELECT count(*) FROM automation_events WHERE account_id = $1 AND type = 'tag_added' AND source = 'app'),
			(SELECT count(DISTINCT (x, c)) FROM (
				SELECT xmin::text AS x, cmin::text AS c FROM automation_events WHERE account_id = $1
				UNION ALL SELECT xmin::text, cmin::text FROM contact_tags WHERE tag_id = $2) AS r)`, h.acc, vip).Scan(&events, &commands); err != nil {
		t.Fatal(err)
	}
	if events != 10000 || commands != 1 {
		t.Errorf("%d events written by %d statements, want 10000 by 1", events, commands)
	}
}

func TestSignupAndConfirmEvents(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	vip, news := h.tag(t, "vip").ID, h.tag(t, "news").ID
	footer, popup := h.form(t), h.form(t)
	h.automation(t, h.acc, "active", signupTrigger(""), "null")
	h.automation(t, h.acc, "active", tagTrigger("tag_added", vip), "null")
	h.automation(t, h.acc, "active", tagTrigger("tag_added", news), "null")
	signUp := func(email, form string, optIn bool, tags ...string) *SignUpResult {
		t.Helper()
		var res *SignUpResult
		h.inTx(t, func(tx pgx.Tx) error {
			var err error
			res, err = SignUp(ctx, tx, h.acc, SignUpInput{Email: email, TagIDs: tags, DoubleOptIn: optIn, FormID: form, Now: h.now})
			return err
		})
		return res
	}
	confirm := func(id, form string) {
		t.Helper()
		h.inTx(t, func(tx pgx.Tx) error {
			_, err := Confirm(ctx, tx, h.acc, id, form, h.now)
			return err
		})
	}

	// Single opt-in: the new contact signs up, then gains the form's tag.
	signUp("pat@example.com", footer, false, vip)
	h.wantEvents(t, "single opt-in",
		event{Type: EventSignedUp, Email: "pat@example.com", FormID: footer, Source: "form"},
		event{Type: EventTagAdded, Email: "pat@example.com", TagID: vip, FormID: footer, Source: "form"})

	// Already subscribed: no signup, but a tag it didn't have fires.
	signUp("pat@example.com", popup, false, vip, news)
	h.wantEvents(t, "already subscribed",
		event{Type: EventTagAdded, Email: "pat@example.com", TagID: news, FormID: popup, Source: "form"})

	// Double opt-in: nothing until it confirms; then it signs up and each
	// tag it has counts as added. Confirming again changes nothing.
	sam := signUp("sam@example.com", footer, true, vip, news)
	h.wantEvents(t, "unconfirmed")
	confirm(sam.ContactID, footer)
	first, second := vip, news // the held tags come in id order
	if news < vip {
		first, second = news, vip
	}
	h.wantEvents(t, "confirmed",
		event{Type: EventSignedUp, Email: "sam@example.com", FormID: footer, Source: "confirm"},
		event{Type: EventTagAdded, Email: "sam@example.com", TagID: first, FormID: footer, Source: "confirm"},
		event{Type: EventTagAdded, Email: "sam@example.com", TagID: second, FormID: footer, Source: "confirm"})
	confirm(sam.ContactID, footer)
	h.wantEvents(t, "confirmed again")

	// A contact that unsubscribed signs up again when it confirms, even
	// from a single opt-in form; the form may be gone by then.
	lee := h.add(t, "lee@example.com", StatusUnsubscribed)
	signUp("lee@example.com", footer, false)
	h.wantEvents(t, "unsubscribed signup")
	confirm(lee.ID, "")
	h.wantEvents(t, "unsubscribed confirmed",
		event{Type: EventSignedUp, Email: "lee@example.com", Source: "confirm"})
}

func TestSignedUpMatchesTheTriggersForm(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	footer, popup := h.form(t), h.form(t)
	h.automation(t, h.acc, "active", signupTrigger(popup), "null")
	for _, f := range []string{footer, popup} {
		h.inTx(t, func(tx pgx.Tx) error {
			_, err := SignUp(ctx, tx, h.acc, SignUpInput{Email: "a" + f[:8] + "@example.com", FormID: f, Now: h.now})
			return err
		})
	}
	evs := h.takeEvents(t)
	if len(evs) != 1 || evs[0].FormID != popup || evs[0].Type != EventSignedUp {
		t.Errorf("events %+v, want the popup's signup only", evs)
	}
}

func TestSubscribingInTheAppCountsHeldTags(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	vip := h.tag(t, "vip").ID
	h.automation(t, h.acc, "active", tagTrigger("tag_added", vip), "null")
	una := h.add(t, "una@example.com", StatusUnconfirmed)
	if _, err := h.svc.TagContacts(ctx, h.acc, vip, Selection{IDs: []string{una.ID}}, FromApp); err != nil {
		t.Fatal(err)
	}
	h.wantEvents(t, "unconfirmed")
	if _, err := h.svc.Update(ctx, h.acc, una.ID, UpdateInput{FirstName: set("Una")}); err != nil {
		t.Fatal(err)
	}
	h.wantEvents(t, "other change")
	if _, err := h.svc.Update(ctx, h.acc, una.ID, UpdateInput{Status: set(StatusSubscribed), Source: FromApp}); err != nil {
		t.Fatal(err)
	}
	h.wantEvents(t, "subscribed",
		event{Type: EventTagAdded, Email: "una@example.com", TagID: vip, Source: "app"})
}

func TestImportEventsAreRecordedAsImports(t *testing.T) {
	h := newHarness(t)
	vip, news := h.tag(t, "vip").ID, h.tag(t, "news").ID
	h.automation(t, h.acc, "active", tagTrigger("tag_added", vip), "null")
	h.automation(t, h.acc, "active", tagTrigger("tag_added", news), "null")
	im := h.importFile(t, ImportInput{ListSource: ListSourceForm, CSV: []byte("email,tags\nana@example.com,news\n"),
		Tags: []string{"vip"}, PermissionConfirmed: true})
	if im.Imported != 1 {
		t.Fatalf("import = %+v", im)
	}
	h.wantEvents(t, "import",
		event{Type: EventTagAdded, Email: "ana@example.com", TagID: vip, Source: "import"},
		event{Type: EventTagAdded, Email: "ana@example.com", TagID: news, Source: "import"})
}

// Deleting a tag or a contact takes its events with it: a deleted tag or
// contact fires nothing.
func TestDeletedTagOrContactTakesItsEvents(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	vip, news := h.tag(t, "vip").ID, h.tag(t, "news").ID
	h.automation(t, h.acc, "active", tagTrigger("tag_added", vip), "null")
	h.automation(t, h.acc, "active", tagTrigger("tag_added", news), "null")
	pat := h.add(t, "pat@example.com", StatusSubscribed)
	h.add(t, "sam@example.com", StatusSubscribed)
	for _, tg := range []string{vip, news} {
		if _, err := h.svc.TagContacts(ctx, h.acc, tg, Selection{Filter: &Filter{}}, FromAPI); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.svc.DeleteTag(ctx, h.acc, vip); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.Delete(ctx, h.acc, pat.ID); err != nil {
		t.Fatal(err)
	}
	h.wantEvents(t, "after deletes",
		event{Type: EventTagAdded, Email: "sam@example.com", TagID: news, Source: "api"})
}
