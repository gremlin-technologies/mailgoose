package automations

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/gremlin-technologies/mailgoose/internal/contacts"
)

// runnerHarness is a harness whose clock moves only when a test moves it.
type runnerHarness struct {
	*harness
	clock time.Time
	n     int
}

func newRunnerHarness(t *testing.T) *runnerHarness {
	t.Helper()
	h := &runnerHarness{harness: newHarness(t), clock: time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)}
	h.svc.Now = func() time.Time { return h.clock }
	h.svc.Copies = fakeCopies{}
	return h
}

// fakeCopies queues a run's copy as a bare campaign_recipients row, one
// per run and campaign, without credits; the sending package's tests run
// send steps through the real pipeline.
type fakeCopies struct{}

func (fakeCopies) Queue(ctx context.Context, tx pgx.Tx, accountID, campaignID string, runID int64, contactID string,
	now time.Time) (Copy, error) {
	c := Copy{}
	err := tx.QueryRow(ctx, `SELECT id, status FROM campaign_recipients WHERE campaign_id = $1 AND run_id = $2`,
		campaignID, runID).Scan(&c.ID, &c.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		c.New, c.Status = true, "queued"
		err = tx.QueryRow(ctx, `INSERT INTO campaign_recipients (account_id, campaign_id, contact_id, run_id, created_at)
			VALUES ($1, $2, $3, $4, $5) RETURNING id`, accountID, campaignID, contactID, runID, now).Scan(&c.ID)
	}
	return c, err
}

func (fakeCopies) Check(ctx context.Context, tx pgx.Tx, copyID int64) (Copy, error) {
	c := Copy{ID: copyID}
	err := tx.QueryRow(ctx, `SELECT status FROM campaign_recipients WHERE id = $1`, copyID).Scan(&c.Status)
	return c, err
}

func (h *runnerHarness) advance(d time.Duration) { h.clock = h.clock.Add(d) }

// contact makes a contact of the account with status.
func (h *runnerHarness) contact(t *testing.T, status string) string {
	t.Helper()
	h.n++
	var id string
	if err := h.svc.DB.QueryRow(context.Background(), `INSERT INTO contacts (account_id, email, status, source)
		VALUES ($1, $2, $3, 'manual') RETURNING id`, h.acc, fmt.Sprintf("c%d@example.com", h.n), status).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func (h *runnerHarness) setStatus(t *testing.T, contactID, status string) {
	t.Helper()
	if _, err := h.svc.DB.Exec(context.Background(), `UPDATE contacts SET status = $2 WHERE id = $1`, contactID, status); err != nil {
		t.Fatal(err)
	}
}

// automation makes an active automation of the account whose draft and
// live version 1 are doc, with TAG_* in it replaced by the tag ids given.
func (h *runnerHarness) automation(t *testing.T, name, doc string, tags map[string]string) string {
	t.Helper()
	for k, v := range tags {
		doc = strings.ReplaceAll(doc, k, v)
	}
	d := mustParse(t, doc)
	ctx := context.Background()
	a, err := h.svc.Create(ctx, h.acc, name, d.Trigger, d.Reentry)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.DB.Exec(ctx, `
		WITH v AS (INSERT INTO automation_versions (automation_id, version, definition, published_at) VALUES ($1, 1, $2, now()))
		UPDATE automations SET draft = $2, status = 'active', live_version = 1, activated_at = now() WHERE id = $1`,
		a.ID, doc); err != nil {
		t.Fatal(err)
	}
	return a.ID
}

func (h *runnerHarness) setAutomationStatus(t *testing.T, id, status string) {
	t.Helper()
	if _, err := h.svc.DB.Exec(context.Background(), `UPDATE automations SET status = $2 WHERE id = $1`, id, status); err != nil {
		t.Fatal(err)
	}
}

// setTag changes a contact's tag as the API does, recording its event.
func (h *runnerHarness) setTag(t *testing.T, contactID, tagID string, add bool, src contacts.EventSource) {
	t.Helper()
	ctx := context.Background()
	if err := pgx.BeginFunc(ctx, h.svc.DB, func(tx pgx.Tx) error {
		_, err := contacts.SetTag(ctx, tx, h.acc, contactID, tagID, add, contacts.Origin{Source: src}, h.clock)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func (h *runnerHarness) hasTag(t *testing.T, contactID, tagID string) bool {
	t.Helper()
	var has bool
	if err := h.svc.DB.QueryRow(context.Background(), `SELECT EXISTS (SELECT 1 FROM contact_tags WHERE contact_id = $1 AND tag_id = $2)`,
		contactID, tagID).Scan(&has); err != nil {
		t.Fatal(err)
	}
	return has
}

func (h *runnerHarness) pass(t *testing.T) Pass {
	t.Helper()
	p, err := h.svc.RunPass(context.Background(), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// startRun puts a contact in an automation at its first step, due now, as
// an event would.
func (h *runnerHarness) startRun(t *testing.T, automationID, contactID string, firstStep string) int64 {
	t.Helper()
	var id int64
	if err := h.svc.DB.QueryRow(context.Background(), `
		INSERT INTO automation_runs (account_id, automation_id, contact_id, version, step_id, due_at, started_at)
		VALUES ($1, $2, $3, 1, $4, $5, $5) RETURNING id`, h.acc, automationID, contactID, firstStep, h.clock).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

type runRow struct {
	ID        int64
	Contact   string
	Status    string
	Step      string
	EndReason string
	Depth     int
	DueAt     *time.Time
}

// runs lists an automation's runs, oldest first.
func (h *runnerHarness) runs(t *testing.T, automationID string) []runRow {
	t.Helper()
	rows, err := h.svc.DB.Query(context.Background(), `
		SELECT id, coalesce(contact_id::text, ''), status, coalesce(step_id, ''), coalesce(end_reason, ''), depth, due_at
		FROM automation_runs WHERE automation_id = $1 ORDER BY id`, automationID)
	if err != nil {
		t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (runRow, error) {
		var r runRow
		err := row.Scan(&r.ID, &r.Contact, &r.Status, &r.Step, &r.EndReason, &r.Depth, &r.DueAt)
		return r, err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func (h *runnerHarness) run(t *testing.T, id int64) runRow {
	t.Helper()
	var aid string
	if err := h.svc.DB.QueryRow(context.Background(), `SELECT automation_id::text FROM automation_runs WHERE id = $1`, id).Scan(&aid); err != nil {
		t.Fatal(err)
	}
	for _, r := range h.runs(t, aid) {
		if r.ID == id {
			return r
		}
	}
	t.Fatalf("no run %d", id)
	return runRow{}
}

// runSteps lists the steps a run recorded as "step:outcome", in step id
// order; an unfinished one has outcome "-".
func (h *runnerHarness) runSteps(t *testing.T, runID int64) []string {
	t.Helper()
	rows, err := h.svc.DB.Query(context.Background(), `
		SELECT step_id || ':' || coalesce(outcome, '-') FROM automation_run_steps WHERE run_id = $1 ORDER BY step_id`, runID)
	if err != nil {
		t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestRunnerStartsRunsOnlyWhereAllowed(t *testing.T) {
	h := newRunnerHarness(t)
	ctx := context.Background()
	vip, done := h.tag(t, h.acc, "vip"), h.tag(t, h.acc, "done")
	tags := map[string]string{"TAG_VIP": vip, "TAG_DONE": done}
	doc := `{"trigger":{"type":"tag_added","tag_id":"TAG_VIP"},"steps":[{"id":"st_aaaaaa","type":"add_tag","tag_id":"TAG_DONE"}]}`
	a := h.automation(t, "Welcome", doc, tags)
	paused := h.automation(t, "Paused", doc, tags)
	h.setAutomationStatus(t, paused, StatusPaused)

	// A subscribed contact gaining the tag starts a run, carried out in
	// the same pass.
	pat := h.contact(t, contacts.StatusSubscribed)
	h.setTag(t, pat, vip, true, contacts.FromAPI)
	p := h.pass(t)
	if p.Events != 1 || p.RunsStarted != 1 || p.StepsRun != 1 || p.RunsCompleted != 1 || p.Failed != 0 {
		t.Errorf("first pass %+v", p)
	}
	if got := h.runs(t, a); len(got) != 1 || got[0].Contact != pat || got[0].Status != RunCompleted || got[0].Depth != 0 {
		t.Errorf("runs %+v", got)
	}
	if !h.hasTag(t, pat, done) {
		t.Error("the add tag step didn't add the tag")
	}
	if got := h.runs(t, paused); len(got) != 0 {
		t.Errorf("the paused automation started %+v", got)
	}

	// An unconfirmed contact records no event, so starts nothing; an
	// import's event is processed and starts nothing.
	unconfirmed := h.contact(t, contacts.StatusUnconfirmed)
	h.setTag(t, unconfirmed, vip, true, contacts.FromAPI)
	imported := h.contact(t, contacts.StatusSubscribed)
	h.setTag(t, imported, vip, true, contacts.FromImport)
	// An event whose contact unsubscribed before the pass starts nothing.
	gone := h.contact(t, contacts.StatusSubscribed)
	h.setTag(t, gone, vip, true, contacts.FromAPI)
	h.setStatus(t, gone, contacts.StatusUnsubscribed)
	// An automation paused after the event drops it, and resuming doesn't
	// bring it back.
	late := h.contact(t, contacts.StatusSubscribed)
	h.setTag(t, late, vip, true, contacts.FromAPI)
	h.setAutomationStatus(t, a, StatusPaused)
	p = h.pass(t)
	if p.Events != 3 || p.RunsStarted != 0 {
		t.Errorf("second pass %+v", p)
	}
	h.setAutomationStatus(t, a, StatusActive)
	if p := h.pass(t); p.Busy() {
		t.Errorf("after resuming %+v", p)
	}
	if got := h.runs(t, a); len(got) != 1 {
		t.Errorf("runs %+v", got)
	}
	var left int
	if err := h.svc.DB.QueryRow(ctx, `SELECT count(*) FROM automation_events WHERE processed_at IS NULL`).Scan(&left); err != nil || left != 0 {
		t.Errorf("%d events left %v", left, err)
	}
}

func TestRunnerSignedUpTrigger(t *testing.T) {
	h := newRunnerHarness(t)
	ctx := context.Background()
	footer, other := h.form(t, h.acc), h.form(t, h.acc)
	anyForm := h.automation(t, "Any", `{"trigger":{"type":"signed_up"},"steps":[]}`, nil)
	oneForm := h.automation(t, "One", `{"trigger":{"type":"signed_up","form_id":"FORM"}}`, map[string]string{"FORM": footer})
	signUp := func(contactID, formID string) {
		t.Helper()
		if _, err := h.svc.DB.Exec(ctx, `INSERT INTO automation_events (account_id, contact_id, type, form_id, source, created_at)
			VALUES ($1, $2, 'signed_up', $3, 'form', now())`, h.acc, contactID, formID); err != nil {
			t.Fatal(err)
		}
	}
	pat, sam := h.contact(t, contacts.StatusSubscribed), h.contact(t, contacts.StatusSubscribed)
	signUp(pat, footer)
	signUp(sam, other)
	if p := h.pass(t); p.Events != 2 || p.RunsStarted != 3 || p.RunsCompleted != 3 {
		t.Errorf("pass %+v", p)
	}
	if got := h.runs(t, anyForm); len(got) != 2 {
		t.Errorf("any form: %+v", got)
	}
	// A run with no steps completes straight away.
	if got := h.runs(t, oneForm); len(got) != 1 || got[0].Contact != pat || got[0].Status != RunCompleted {
		t.Errorf("one form: %+v", got)
	}
}

func TestRunnerOneRunAtATimeAndReentry(t *testing.T) {
	h := newRunnerHarness(t)
	vip := h.tag(t, h.acc, "vip")
	tags := map[string]string{"TAG_VIP": vip}
	once := h.automation(t, "Once", `{"trigger":{"type":"tag_added","tag_id":"TAG_VIP"},
		"steps":[{"id":"st_aaaaaa","type":"wait","amount":1,"unit":"days"}]}`, tags)
	again := h.automation(t, "Again", `{"trigger":{"type":"tag_added","tag_id":"TAG_VIP"},"reentry":true,
		"steps":[{"id":"st_aaaaaa","type":"wait","amount":1,"unit":"days"}]}`, tags)
	pat := h.contact(t, contacts.StatusSubscribed)
	retag := func() {
		t.Helper()
		h.setTag(t, pat, vip, false, contacts.FromAPI)
		h.setTag(t, pat, vip, true, contacts.FromAPI)
	}
	statuses := func(id string) string {
		t.Helper()
		var out []string
		for _, r := range h.runs(t, id) {
			out = append(out, r.Status)
		}
		return strings.Join(out, ",")
	}

	h.setTag(t, pat, vip, true, contacts.FromAPI)
	if p := h.pass(t); p.RunsStarted != 2 || p.StepsRun != 2 {
		t.Errorf("first pass %+v", p)
	}
	// While a run is active, the trigger again starts nothing.
	retag()
	if p := h.pass(t); p.Events != 1 || p.RunsStarted != 0 {
		t.Errorf("while active %+v", p)
	}
	h.advance(24 * time.Hour)
	if p := h.pass(t); p.RunsCompleted != 2 {
		t.Errorf("waits over %+v", p)
	}
	// Once it ended, only the automation with reentry starts again.
	retag()
	if p := h.pass(t); p.RunsStarted != 1 {
		t.Errorf("again %+v", p)
	}
	if got, want := statuses(once), "completed"; got != want {
		t.Errorf("once: %s", got)
	}
	if got, want := statuses(again), "completed,active"; got != want {
		t.Errorf("again: %s", got)
	}
}

func TestRunnerWaitsAndHoldsWhilePaused(t *testing.T) {
	h := newRunnerHarness(t)
	after := h.tag(t, h.acc, "after")
	a := h.automation(t, "Wait", `{"trigger":{"type":"signed_up"},"steps":[
		{"id":"st_aaaaaa","type":"wait","amount":2,"unit":"hours"},
		{"id":"st_bbbbbb","type":"wait","amount":30,"unit":"minutes"},
		{"id":"st_cccccc","type":"add_tag","tag_id":"TAG"}]}`, map[string]string{"TAG": after})
	pat := h.contact(t, contacts.StatusSubscribed)
	start := h.clock
	id := h.startRun(t, a, pat, "st_aaaaaa")

	h.pass(t)
	r := h.run(t, id)
	if r.Step != "st_aaaaaa" || r.DueAt == nil || !r.DueAt.Equal(start.Add(2*time.Hour)) {
		t.Fatalf("waiting %+v", r)
	}
	if got := h.runSteps(t, id); !slices.Equal(got, []string{"st_aaaaaa:-"}) {
		t.Errorf("steps %v", got)
	}
	// Not due yet: nothing moves.
	h.advance(time.Hour)
	if p := h.pass(t); p.Busy() {
		t.Errorf("early %+v", p)
	}
	// The first wait is over: the second starts.
	h.advance(time.Hour)
	if p := h.pass(t); p.StepsRun != 1 {
		t.Errorf("second wait %+v", p)
	}
	r = h.run(t, id)
	if r.Step != "st_bbbbbb" || !r.DueAt.Equal(start.Add(150*time.Minute)) {
		t.Errorf("second wait %+v", r)
	}
	// Paused, the run holds past its time; resumed, it goes straight on.
	h.setAutomationStatus(t, a, StatusPaused)
	h.advance(time.Hour)
	if p := h.pass(t); p.Busy() {
		t.Errorf("paused %+v", p)
	}
	if h.hasTag(t, pat, after) {
		t.Error("ran while paused")
	}
	h.setAutomationStatus(t, a, StatusActive)
	if p := h.pass(t); p.StepsRun != 1 || p.RunsCompleted != 1 {
		t.Errorf("resumed %+v", p)
	}
	if !h.hasTag(t, pat, after) || h.run(t, id).Status != RunCompleted {
		t.Error("didn't finish once resumed")
	}
	if got := h.runSteps(t, id); !slices.Equal(got, []string{"st_aaaaaa:done", "st_bbbbbb:done", "st_cccccc:done"}) {
		t.Errorf("steps %v", got)
	}
}

func TestRunnerTagSteps(t *testing.T) {
	h := newRunnerHarness(t)
	ctx := context.Background()
	add, remove := h.tag(t, h.acc, "add"), h.tag(t, h.acc, "remove")
	tags := map[string]string{"TAG_ADD": add, "TAG_REMOVE": remove}
	a := h.automation(t, "Tags", `{"trigger":{"type":"signed_up"},"steps":[
		{"id":"st_aaaaaa","type":"add_tag","tag_id":"TAG_ADD"},
		{"id":"st_bbbbbb","type":"remove_tag","tag_id":"TAG_REMOVE"},
		{"id":"st_cccccc","type":"remove_tag","tag_id":"TAG_REMOVE"}]}`, tags)
	// Automations triggered by those tags, so their events are recorded.
	watchAdd := h.automation(t, "Watch add", `{"trigger":{"type":"tag_added","tag_id":"TAG_ADD"},"steps":[]}`, tags)
	h.automation(t, "Watch remove", `{"trigger":{"type":"tag_removed","tag_id":"TAG_REMOVE"},"steps":[]}`, tags)
	pat := h.contact(t, contacts.StatusSubscribed)
	h.setTag(t, pat, remove, true, contacts.FromAPI)
	if _, err := h.svc.DB.Exec(ctx, `DELETE FROM automation_events`); err != nil {
		t.Fatal(err)
	}
	id := h.startRun(t, a, pat, "st_aaaaaa")
	if _, err := h.svc.DB.Exec(ctx, `UPDATE automation_runs SET depth = 2 WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if p := h.pass(t); p.StepsRun != 3 || p.RunsCompleted != 1 {
		t.Errorf("pass %+v", p)
	}
	if !h.hasTag(t, pat, add) || h.hasTag(t, pat, remove) {
		t.Error("tags not changed")
	}
	// Each change recorded its event at the run's depth plus one, from the
	// automation; removing a tag it no longer has changes nothing.
	rows, err := h.svc.DB.Query(ctx, `SELECT type, source, depth, automation_id::text FROM automation_events ORDER BY type`)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		var typ, src, aid string
		var depth int
		if err := rows.Scan(&typ, &src, &depth, &aid); err != nil {
			t.Fatal(err)
		}
		got = append(got, fmt.Sprintf("%s %s %d %t", typ, src, depth, aid == a))
	}
	if want := []string{"tag_added automation 3 true", "tag_removed automation 3 true"}; !slices.Equal(got, want) {
		t.Errorf("events %v", got)
	}
	var detail string
	if err := h.svc.DB.QueryRow(ctx, `SELECT detail FROM automation_run_steps WHERE run_id = $1 AND step_id = 'st_cccccc'`, id).
		Scan(&detail); err != nil || !strings.Contains(detail, "didn't have the tag") {
		t.Errorf("detail %q %v", detail, err)
	}
	// The next pass starts the runs the changes call for, at depth 3.
	if p := h.pass(t); p.RunsStarted != 2 {
		t.Errorf("next pass %+v", p)
	}
	if got := h.runs(t, watchAdd); len(got) != 1 || got[0].Depth != 3 {
		t.Errorf("watch add: %+v", got)
	}
}

func TestRunnerBranchConditions(t *testing.T) {
	h := newRunnerHarness(t)
	ctx := context.Background()
	vip, yes, no := h.tag(t, h.acc, "vip"), h.tag(t, h.acc, "yes"), h.tag(t, h.acc, "no")
	var company, gone string
	if err := h.svc.DB.QueryRow(ctx, `INSERT INTO contact_fields (account_id, key, name, created_at, updated_at)
		VALUES ($1, 'company', 'Company', now(), now()) RETURNING id`, h.acc).Scan(&company); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.DB.QueryRow(ctx, `SELECT gen_random_uuid()::text`).Scan(&gone); err != nil {
		t.Fatal(err)
	}
	tags := map[string]string{"TAG_VIP": vip, "TAG_YES": yes, "TAG_NO": no, "FIELD": company, "GONE": gone}
	// One automation per condition: send (whose copy, when the case has
	// one, was sent already), then the if/else, whose paths tag the
	// contact yes or no.
	branch := func(name, cond string) string {
		return h.automation(t, name, `{"trigger":{"type":"signed_up"},"steps":[
			{"id":"st_ssssss","type":"send_email","tracking":true},
			{"id":"st_bbbbbb","type":"branch","condition":`+cond+`,
				"yes":[{"id":"st_yyyyyy","type":"add_tag","tag_id":"TAG_YES"}],
				"no":[{"id":"st_nnnnnn","type":"add_tag","tag_id":"TAG_NO"}]}]}`, tags)
	}
	// backing gives a's send step a backing campaign, and the run its copy
	// with the engagement given.
	backing := func(a string, run int64, contactID string, events ...string) {
		t.Helper()
		var campaign string
		if err := h.svc.DB.QueryRow(ctx, `INSERT INTO campaigns (account_id, name, all_contacts, status, launched_at, kind)
			VALUES ($1, 'Backing', true, 'sending', now(), 'automation') RETURNING id`, h.acc).Scan(&campaign); err != nil {
			t.Fatal(err)
		}
		var copyID int64
		if err := h.svc.DB.QueryRow(ctx, `
			WITH s AS (INSERT INTO automation_send_steps (automation_id, step_id, campaign_id) VALUES ($1, 'st_ssssss', $2))
			INSERT INTO campaign_recipients (account_id, campaign_id, contact_id, status, run_id) VALUES ($3, $2, $4, 'sent', $5)
			RETURNING id`, a, campaign, h.acc, contactID, run).Scan(&copyID); err != nil {
			t.Fatal(err)
		}
		for _, typ := range events {
			var link any
			if typ == "click" {
				link = 1
			}
			if _, err := h.svc.DB.Exec(ctx, `INSERT INTO engagement_events (account_id, campaign_id, recipient_id, type, link)
				VALUES ($1, $2, $3, $4, $5)`, h.acc, campaign, copyID, typ, link); err != nil {
				t.Fatal(err)
			}
		}
	}

	cases := []struct {
		name, cond string
		// setup prepares the contact, and the run's copy for the
		// engagement conditions.
		setup func(contactID string, a string, run int64)
		want  string
	}{
		{"has tag", `{"type":"has_tag","tag_id":"TAG_VIP"}`, func(c, _ string, _ int64) { h.setTag(t, c, vip, true, contacts.FromAPI) }, "yes"},
		{"hasn't tag", `{"type":"has_tag","tag_id":"TAG_VIP"}`, nil, "no"},
		{"deleted tag", `{"type":"has_tag","tag_id":"GONE"}`, nil, "no"},
		{"field set", `{"type":"field_set","field_id":"FIELD"}`, fields(t, h, `{"company":"Acme"}`), "yes"},
		{"field not set", `{"type":"field_set","field_id":"FIELD"}`, fields(t, h, `{"company":"  "}`), "no"},
		{"field empty", `{"type":"field_empty","field_id":"FIELD"}`, nil, "yes"},
		{"field not empty", `{"type":"field_empty","field_id":"FIELD"}`, fields(t, h, `{"company":"Acme"}`), "no"},
		{"deleted field is empty", `{"type":"field_empty","field_id":"GONE"}`, fields(t, h, `{"company":"Acme"}`), "yes"},
		{"field equals", `{"type":"field_equals","field_id":"FIELD","value":"acme inc"}`, fields(t, h, `{"company":" ACME Inc "}`), "yes"},
		{"field differs", `{"type":"field_equals","field_id":"FIELD","value":"acme"}`, fields(t, h, `{"company":"Acme Inc"}`), "no"},
		{"opened", `{"type":"opened","step_id":"st_ssssss"}`, func(c, a string, run int64) { backing(a, run, c, "open") }, "yes"},
		{"not opened", `{"type":"opened","step_id":"st_ssssss"}`, func(c, a string, run int64) { backing(a, run, c) }, "no"},
		{"no copy", `{"type":"opened","step_id":"st_ssssss"}`, nil, "no"},
		{"clicked", `{"type":"clicked","step_id":"st_ssssss"}`, func(c, a string, run int64) { backing(a, run, c, "open", "click") }, "yes"},
		{"opened, not clicked", `{"type":"clicked","step_id":"st_ssssss"}`, func(c, a string, run int64) { backing(a, run, c, "open") }, "no"},
	}
	type started struct {
		run     int64
		contact string
	}
	var runs []started
	for i, c := range cases {
		a := branch(fmt.Sprintf("Case %d", i), c.cond)
		pat := h.contact(t, contacts.StatusSubscribed)
		id := h.startRun(t, a, pat, "st_ssssss")
		if c.setup != nil {
			c.setup(pat, a, id)
		}
		runs = append(runs, started{id, pat})
	}
	if p := h.pass(t); p.RunsCompleted != len(cases) || p.StepsRun != 3*len(cases) || p.Failed != 0 {
		t.Errorf("pass %+v", p)
	}
	for i, c := range cases {
		r := runs[i]
		send := "st_ssssss:skipped"
		if strings.HasPrefix(c.cond, `{"type":"opened"`) || strings.HasPrefix(c.cond, `{"type":"clicked"`) {
			if c.name != "no copy" {
				send = "st_ssssss:sent"
			}
		}
		want := []string{"st_bbbbbb:" + c.want, send}
		other := "st_nnnnnn:done"
		if c.want == "no" {
			other = "st_yyyyyy:done"
		}
		got := h.runSteps(t, r.run)
		if c.want == "yes" {
			want = append(want, "st_yyyyyy:done")
		} else {
			want = append([]string{want[0]}, "st_nnnnnn:done", want[1])
		}
		if !slices.Equal(got, want) || slices.Contains(got, other) {
			t.Errorf("%s: steps %v, want %v", c.name, got, want)
		}
		if h.hasTag(t, r.contact, yes) != (c.want == "yes") || h.hasTag(t, r.contact, no) != (c.want == "no") {
			t.Errorf("%s: wrong path's tag", c.name)
		}
	}
}

// fields is a setup that sets the contact's field values.
func fields(t *testing.T, h *runnerHarness, values string) func(string, string, int64) {
	return func(contactID, _ string, _ int64) {
		t.Helper()
		if _, err := h.svc.DB.Exec(context.Background(), `UPDATE contacts SET fields = $2 WHERE id = $1`, contactID, values); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRunnerExits(t *testing.T) {
	h := newRunnerHarness(t)
	ctx := context.Background()
	after := h.tag(t, h.acc, "after")
	a := h.automation(t, "Exits", `{"trigger":{"type":"signed_up"},"steps":[
		{"id":"st_aaaaaa","type":"wait","amount":1,"unit":"hours"},
		{"id":"st_bbbbbb","type":"add_tag","tag_id":"TAG"}]}`, map[string]string{"TAG": after})
	cases := []struct {
		name   string
		change func(contactID string)
		want   string
	}{
		{"unsubscribed", func(c string) { h.setStatus(t, c, contacts.StatusUnsubscribed) }, EndContactUnsubscribed},
		{"bounced", func(c string) { h.setStatus(t, c, contacts.StatusBounced) }, EndContactBounced},
		{"complained", func(c string) { h.setStatus(t, c, contacts.StatusComplained) }, EndContactComplained},
		{"unconfirmed", func(c string) { h.setStatus(t, c, contacts.StatusUnconfirmed) }, EndContactUnconfirmed},
		{"deleted", func(c string) {
			if _, err := h.svc.DB.Exec(ctx, `DELETE FROM contacts WHERE id = $1`, c); err != nil {
				t.Fatal(err)
			}
		}, EndContactDeleted},
		{"still subscribed", func(string) {}, ""},
	}
	ids := make([]int64, len(cases))
	contactIDs := make([]string, len(cases))
	for i := range cases {
		contactIDs[i] = h.contact(t, contacts.StatusSubscribed)
		ids[i] = h.startRun(t, a, contactIDs[i], "st_aaaaaa")
	}
	if p := h.pass(t); p.StepsRun != len(cases) {
		t.Fatalf("waits %+v", p)
	}
	for i, c := range cases {
		c.change(contactIDs[i])
	}
	h.advance(time.Hour)
	if p := h.pass(t); p.RunsExited != len(cases)-1 || p.RunsCompleted != 1 {
		t.Errorf("pass %+v", p)
	}
	for i, c := range cases {
		r := h.run(t, ids[i])
		wantStatus := RunExited
		if c.want == "" {
			wantStatus = RunCompleted
		}
		if r.Status != wantStatus || r.EndReason != c.want || r.DueAt != nil {
			t.Errorf("%s: %+v", c.name, r)
		}
		if c.want != "" {
			// It ended at the wait, before the next step.
			if r.Step != "st_aaaaaa" || slices.Contains(h.runSteps(t, ids[i]), "st_bbbbbb:done") {
				t.Errorf("%s: went on: %+v %v", c.name, r, h.runSteps(t, ids[i]))
			}
		}
	}

	// A run on a step its version doesn't have ends too.
	pat := h.contact(t, contacts.StatusSubscribed)
	id := h.startRun(t, a, pat, "st_zzzzzz")
	h.pass(t)
	if r := h.run(t, id); r.Status != RunExited || r.EndReason != EndStepRemoved {
		t.Errorf("missing step: %+v", r)
	}
}

func TestRunnerNeverRunsAStepTwice(t *testing.T) {
	h := newRunnerHarness(t)
	ctx := context.Background()
	first, second := h.tag(t, h.acc, "first"), h.tag(t, h.acc, "second")
	tags := map[string]string{"TAG_1": first, "TAG_2": second}
	a := h.automation(t, "Crash", `{"trigger":{"type":"signed_up"},"steps":[
		{"id":"st_aaaaaa","type":"add_tag","tag_id":"TAG_1"},
		{"id":"st_bbbbbb","type":"wait","amount":1,"unit":"hours"},
		{"id":"st_cccccc","type":"remove_tag","tag_id":"TAG_2"}]}`, tags)
	// An automation on the first tag, so its event is recorded.
	h.automation(t, "Watch", `{"trigger":{"type":"tag_added","tag_id":"TAG_1"},"steps":[]}`, tags)
	pat := h.contact(t, contacts.StatusSubscribed)
	h.setTag(t, pat, second, true, contacts.FromAPI)
	id := h.startRun(t, a, pat, "st_aaaaaa")

	// A crash after the add tag step, before its transaction commits:
	// nothing of it stays, and the run is tried again a minute later.
	crash := errors.New("crash")
	var calls []string
	h.svc.afterStep = func(_ int64, step string) error {
		calls = append(calls, step)
		return crash
	}
	if p := h.pass(t); p.Failed != 1 || p.StepsRun != 0 {
		t.Errorf("crashed pass %+v", p)
	}
	if !slices.Equal(calls, []string{"st_aaaaaa"}) {
		t.Errorf("hook calls %v", calls)
	}
	r := h.run(t, id)
	if h.hasTag(t, pat, first) || r.Step != "st_aaaaaa" || r.Status != RunActive || !r.DueAt.Equal(h.clock.Add(RunRetryAfter)) {
		t.Errorf("after the crash: %+v", r)
	}
	if got := h.runSteps(t, id); len(got) != 0 {
		t.Errorf("steps recorded %v", got)
	}
	// Not retried before its minute is up.
	if p := h.pass(t); p.Busy() {
		t.Errorf("retried early %+v", p)
	}

	// Run again: the step runs once.
	h.svc.afterStep = nil
	h.advance(RunRetryAfter)
	if p := h.pass(t); p.StepsRun != 2 || p.Failed != 0 {
		t.Errorf("retry %+v", p)
	}
	if !h.hasTag(t, pat, first) {
		t.Error("tag not added on the retry")
	}
	var events int
	if err := h.svc.DB.QueryRow(ctx, `SELECT count(*) FROM automation_events WHERE source = 'automation' AND tag_id = $1`, first).
		Scan(&events); err != nil || events != 1 {
		t.Errorf("%d events %v", events, err)
	}

	// A crash once the wait is over, after the remove tag step, leaves the
	// wait to finish again and the tag where it was.
	h.advance(time.Hour)
	h.svc.afterStep = func(_ int64, step string) error {
		if step == "st_cccccc" {
			return crash
		}
		return nil
	}
	if p := h.pass(t); p.Failed != 1 {
		t.Errorf("second crash %+v", p)
	}
	if !h.hasTag(t, pat, second) || !slices.Equal(h.runSteps(t, id), []string{"st_aaaaaa:done", "st_bbbbbb:-"}) {
		t.Errorf("after the second crash: %v", h.runSteps(t, id))
	}
	h.svc.afterStep = nil
	h.advance(RunRetryAfter)
	if p := h.pass(t); p.StepsRun != 1 || p.RunsCompleted != 1 {
		t.Errorf("second retry %+v", p)
	}
	if h.hasTag(t, pat, second) ||
		!slices.Equal(h.runSteps(t, id), []string{"st_aaaaaa:done", "st_bbbbbb:done", "st_cccccc:done"}) {
		t.Errorf("finished: %v", h.runSteps(t, id))
	}

	// A step already recorded for a run (a retry after a crash that got as
	// far as committing it) isn't carried out again; the run moves on.
	sam := h.contact(t, contacts.StatusSubscribed)
	id = h.startRun(t, a, sam, "st_aaaaaa")
	if _, err := h.svc.DB.Exec(ctx, `INSERT INTO automation_run_steps (run_id, step_id, started_at, finished_at, outcome)
		VALUES ($1, 'st_aaaaaa', now(), now(), 'done')`, id); err != nil {
		t.Fatal(err)
	}
	if p := h.pass(t); p.StepsRun != 1 {
		t.Errorf("recorded step %+v", p)
	}
	if h.hasTag(t, sam, first) || h.run(t, id).Step != "st_bbbbbb" {
		t.Errorf("ran the recorded step again: %+v", h.run(t, id))
	}
}

func TestRunnerStopsLoops(t *testing.T) {
	h := newRunnerHarness(t)
	ctx := context.Background()
	ping, pong := h.tag(t, h.acc, "ping"), h.tag(t, h.acc, "pong")
	tags := map[string]string{"TAG_PING": ping, "TAG_PONG": pong}
	// Each takes the other's tag off and puts it back on, so each sets
	// the other off, for ever but for the depth limit.
	a := h.automation(t, "Ping", `{"trigger":{"type":"tag_added","tag_id":"TAG_PING"},"reentry":true,"steps":[
		{"id":"st_aaaaaa","type":"remove_tag","tag_id":"TAG_PONG"},
		{"id":"st_bbbbbb","type":"add_tag","tag_id":"TAG_PONG"}]}`, tags)
	b := h.automation(t, "Pong", `{"trigger":{"type":"tag_added","tag_id":"TAG_PONG"},"reentry":true,"steps":[
		{"id":"st_aaaaaa","type":"remove_tag","tag_id":"TAG_PING"},
		{"id":"st_bbbbbb","type":"add_tag","tag_id":"TAG_PING"}]}`, tags)
	bystander := h.automation(t, "Other", `{"trigger":{"type":"signed_up"},"steps":[]}`, nil)
	pat := h.contact(t, contacts.StatusSubscribed)
	h.setTag(t, pat, ping, true, contacts.FromAPI)

	stopped := 0
	for i := 0; i < 10; i++ {
		p := h.pass(t)
		stopped += p.LoopsStopped
		if !p.Busy() {
			break
		}
	}
	if stopped != 1 {
		t.Errorf("%d loops stopped", stopped)
	}
	depths := func(id string) []int {
		var out []int
		for _, r := range h.runs(t, id) {
			if r.Status != RunCompleted {
				t.Errorf("run %+v", r)
			}
			out = append(out, r.Depth)
		}
		return out
	}
	if got := depths(a); !slices.Equal(got, []int{0, 2}) {
		t.Errorf("ping depths %v", got)
	}
	if got := depths(b); !slices.Equal(got, []int{1, 3}) {
		t.Errorf("pong depths %v", got)
	}
	for _, id := range []string{a, b, bystander} {
		got, err := h.svc.Get(ctx, h.acc, id)
		if err != nil {
			t.Fatal(err)
		}
		if flagged := got.LoopStoppedAt != nil; flagged != (id != bystander) {
			t.Errorf("%s flagged %v", got.Name, got.LoopStoppedAt)
		}
	}
}

func TestRunnerRetriesAFailingRunWithoutHoldingOthers(t *testing.T) {
	h := newRunnerHarness(t)
	done := h.tag(t, h.acc, "done")
	a := h.automation(t, "Two", `{"trigger":{"type":"signed_up"},"steps":[{"id":"st_aaaaaa","type":"add_tag","tag_id":"TAG"}]}`,
		map[string]string{"TAG": done})
	pat, sam := h.contact(t, contacts.StatusSubscribed), h.contact(t, contacts.StatusSubscribed)
	bad := h.startRun(t, a, pat, "st_aaaaaa")
	good := h.startRun(t, a, sam, "st_aaaaaa")
	h.svc.afterStep = func(run int64, _ string) error {
		if run == bad {
			return errors.New("boom")
		}
		return nil
	}
	if p := h.pass(t); p.Failed != 1 || p.RunsCompleted != 1 {
		t.Errorf("pass %+v", p)
	}
	if h.run(t, good).Status != RunCompleted || h.run(t, bad).Status != RunActive {
		t.Errorf("good %+v, bad %+v", h.run(t, good), h.run(t, bad))
	}
}
