package sending

import (
	"context"
	"errors"
	"testing"

	"github.com/gremlin-technologies/mailgoose/internal/automations"
	"github.com/gremlin-technologies/mailgoose/internal/emails"
	"github.com/gremlin-technologies/mailgoose/internal/mail"
)

// testedAutomation adds an automation whose draft sends the harness's
// email (st_send01), waits, adds a tag, then branches: Yes sends a second
// email (st_yes001); No sends an email with no subject (st_no0001) and a step
// with no email (st_no0002).
func testedAutomation(t *testing.T, h *harness) string {
	t.Helper()
	ctx := context.Background()
	mk := func(name, settings string) string {
		doc, err := emails.ParseDocument(emails.KindBlocks, []byte(`{"settings":`+settings+`,"blocks":[{"id":"t","type":"text","text":"Hello"}]}`))
		if err != nil {
			t.Fatal(err)
		}
		e, err := h.svc.Emails.Create(ctx, h.acc, name, emails.KindBlocks, doc)
		if err != nil {
			t.Fatal(err)
		}
		return e.ID
	}
	second, broken := mk("Second", `{"subject":"Second"}`), mk("Broken", `{}`)
	var tag, id string
	if err := h.db.QueryRow(ctx, `INSERT INTO tags (account_id, name) VALUES ($1, 'vip') RETURNING id`, h.acc).Scan(&tag); err != nil {
		t.Fatal(err)
	}
	draft := `{"trigger":{"type":"tag_added","tag_id":"` + tag + `"},"reentry":false,"steps":[
		{"id":"st_send01","type":"send_email","email_id":"` + h.email.ID + `"},
		{"id":"st_wait01","type":"wait","amount":2,"unit":"days"},
		{"id":"st_tag001","type":"add_tag","tag_id":"` + tag + `"},
		{"id":"st_if0001","type":"branch","condition":{"type":"has_tag","tag_id":"` + tag + `"},
			"yes":[{"id":"st_yes001","type":"send_email","email_id":"` + second + `"}],
			"no":[{"id":"st_no0001","type":"send_email","email_id":"` + broken + `"},{"id":"st_no0002","type":"send_email"}]}]}`
	if err := h.db.QueryRow(ctx, `
		INSERT INTO automations (account_id, name, draft, created_at, updated_at) VALUES ($1, 'Welcome series', $2, now(), now()) RETURNING id`,
		h.acc, draft).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// TestAutomationTest: each send step's email goes to the owner in path
// order, marked as a test; steps with problems are skipped and listed;
// nothing else happens.
func TestAutomationTest(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	id := testedAutomation(t, h)
	res, err := h.svc.TestAutomation(ctx, h.acc, id, "", baseURL)
	if err != nil {
		t.Fatal(err)
	}
	if res.To != "pat@home.example" || res.Sent != 2 || res.Skipped != 2 || res.SentToday != 2 || len(res.Steps) != 4 {
		t.Fatalf("result %+v", res)
	}
	want := []struct{ step, status, reason string }{
		{"st_send01", TestStepSent, ""}, {"st_yes001", TestStepSent, ""},
		{"st_no0001", TestStepSkipped, MissingSubject}, {"st_no0002", TestStepSkipped, automations.ProblemMissingEmail},
	}
	for i, w := range want {
		s := res.Steps[i]
		reason := ""
		if len(s.Problems) > 0 {
			reason = s.Problems[0].Code
		}
		if s.StepID != w.step || s.Status != w.status || reason != w.reason {
			t.Errorf("step %d: %+v, want %+v", i, s, w)
		}
	}
	if res.Steps[0].From.Email != "hello@patsbakery.com" || res.Steps[1].Name != "Second" || res.Steps[3].EmailID != nil {
		t.Errorf("steps %+v", res.Steps)
	}
	sent := h.fake.Sent()
	if len(sent) != 2 {
		t.Fatalf("%d sent", len(sent))
	}
	for i, subject := range []string{"[Test] Fresh bread, friend", "[Test] Second"} {
		m := sent[i].Message
		if m.Subject != subject || m.To.Email != "pat@home.example" || m.Kind != mail.KindTest || m.CampaignID != "" {
			t.Errorf("copy %d: %+v", i, m)
		}
	}
	var rows, nulls, runs, tagged int
	if err := h.db.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE campaign_id IS NULL) FROM test_sends WHERE account_id = $1`,
		h.acc).Scan(&rows, &nulls); err != nil || rows != 2 || nulls != 2 {
		t.Errorf("test_sends %d (%d without a campaign) %v", rows, nulls, err)
	}
	if err := h.db.QueryRow(ctx, `SELECT (SELECT count(*) FROM automation_runs WHERE automation_id = $1),
		(SELECT count(*) FROM contact_tags)`, id).Scan(&runs, &tagged); err != nil || runs != 0 || tagged != 0 {
		t.Errorf("runs %d, tags %d, %v", runs, tagged, err)
	}
	if a := h.automation(t, id); a.Status != automations.StatusDraft || a.DraftVersion != 1 {
		t.Errorf("automation %s %d", a.Status, a.DraftVersion)
	}

	// Another address goes by a campaign test's rules: one on a verified
	// domain goes, a stranger is refused and nothing goes.
	h.fake.Reset()
	if res, err := h.svc.TestAutomation(ctx, h.acc, id, "Sam@PatsBakery.com", baseURL); err != nil || res.To != "sam@patsbakery.com" || res.SentToday != 4 {
		t.Errorf("to sam: %+v %v", res, err)
	}
	h.fake.Reset()
	var re *RecipientError
	if _, err := h.svc.TestAutomation(ctx, h.acc, id, "stranger@example.com", baseURL); !errors.As(err, &re) || len(h.fake.Sent()) != 0 {
		t.Errorf("to a stranger: %v, %d sent", err, len(h.fake.Sent()))
	}
}

// TestAutomationTestLimits: the day's tests count each copy, and a test
// that would go over sends nothing; a draft with no send step has nothing
// to test.
func TestAutomationTestLimits(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	id := testedAutomation(t, h)
	if _, err := h.db.Exec(ctx, `INSERT INTO test_sends (account_id, sent_at) SELECT $1, $2 FROM generate_series(1, $3)`,
		h.acc, h.now.Add(-1e9), TestsPerDay-1); err != nil {
		t.Fatal(err)
	}
	var le *LimitError
	if _, err := h.svc.TestAutomation(ctx, h.acc, id, "", baseURL); !errors.As(err, &le) || le.Sent != TestsPerDay-1 {
		t.Errorf("over the limit: %v", err)
	}
	if len(h.fake.Sent()) != 0 || h.testsCounted(t) != TestsPerDay-1 {
		t.Errorf("%d sent, %d counted", len(h.fake.Sent()), h.testsCounted(t))
	}

	if _, err := h.db.Exec(ctx, `UPDATE automations SET draft = jsonb_set(draft, '{steps}', '[{"id":"st_wait01","type":"wait","amount":1,"unit":"days"}]') WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.TestAutomation(ctx, h.acc, id, "", baseURL); !errors.Is(err, ErrNoSendSteps) {
		t.Errorf("no send steps: %v", err)
	}
	if _, err := h.svc.TestAutomation(ctx, h.acc, "00000000-0000-4000-8000-000000000000", "", baseURL); !errors.Is(err, automations.ErrNotFound) {
		t.Errorf("unknown: %v", err)
	}
}
