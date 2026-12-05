package sending

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/gremlin-technologies/mailgoose/internal/automations"
	"github.com/gremlin-technologies/mailgoose/internal/campaigns"
)

// draftAutomation adds an automation whose draft starts when a contact
// gains a tag, sends the harness's email (st_send01), waits two days
// (st_wait01) and sends it again (st_send02).
func draftAutomation(t *testing.T, h *harness) string {
	t.Helper()
	ctx := context.Background()
	var tag, id string
	if err := h.db.QueryRow(ctx, `INSERT INTO tags (account_id, name) VALUES ($1, 'vip') RETURNING id`, h.acc).Scan(&tag); err != nil {
		t.Fatal(err)
	}
	draft := `{"trigger":{"type":"tag_added","tag_id":"` + tag + `"},"reentry":false,"steps":[
		{"id":"st_send01","type":"send_email","email_id":"` + h.email.ID + `"},
		{"id":"st_wait01","type":"wait","amount":2,"unit":"days"},
		{"id":"st_send02","type":"send_email","email_id":"` + h.email.ID + `"}]}`
	if err := h.db.QueryRow(ctx, `
		INSERT INTO automations (account_id, name, draft, created_at, updated_at) VALUES ($1, 'Welcome series', $2, now(), now()) RETURNING id`,
		h.acc, draft).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// turnOn turns the automation on through its summary and code.
func turnOn(t *testing.T, h *harness, id string) *AutomationPublished {
	t.Helper()
	ctx := context.Background()
	_, err := h.svc.ActivateAutomation(ctx, h.acc, id, "", nil)
	var c *AutomationConfirmationRequired
	if !errors.As(err, &c) {
		t.Fatalf("summary: %v", err)
	}
	out, err := h.svc.ActivateAutomation(ctx, h.acc, id, c.Code, nil)
	if err != nil {
		t.Fatalf("turn on: %v", err)
	}
	return out
}

func (h *harness) backing(t *testing.T, automationID string) map[string]string {
	t.Helper()
	rows, err := h.db.Query(context.Background(), `
		SELECT s.step_id, c.status FROM automation_send_steps s JOIN campaigns c ON c.id = s.campaign_id
		WHERE s.automation_id = $1`, automationID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var step, status string
		if err := rows.Scan(&step, &status); err != nil {
			t.Fatal(err)
		}
		out[step] = status
	}
	return out
}

func (h *harness) automation(t *testing.T, id string) *automations.Automation {
	t.Helper()
	a, err := (&automations.Service{DB: h.db, Now: func() time.Time { return h.now }}).Get(context.Background(), h.acc, id)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestAutomationSummary(t *testing.T) {
	h := newHarness(t)
	id := draftAutomation(t, h)
	_, err := h.svc.ActivateAutomation(context.Background(), h.acc, id, "", nil)
	var c *AutomationConfirmationRequired
	if !errors.As(err, &c) {
		t.Fatalf("summary: %v", err)
	}
	s := c.Summary
	if s.Action != AutomationActivate || s.Name != "Welcome series" || s.Steps != 3 || len(s.Emails) != 2 ||
		s.LongestPath.Steps != 3 || s.LongestPath.Emails != 2 || s.LongestPath.Wait != 48*time.Hour ||
		s.DraftVersion != 1 || s.LiveVersion != nil || len(s.RemovedSteps) != 0 {
		t.Errorf("summary %+v", s)
	}
	if s.Emails[0].StepID != "st_send01" || s.Emails[1].StepID != "st_send02" || s.Emails[0].From.Email != "hello@patsbakery.com" ||
		s.Emails[0].EmailVersion != h.email.Version {
		t.Errorf("emails %+v", s.Emails)
	}
	if !c.ExpiresAt.Equal(h.now.Add(CodeTTL)) || len(c.Code) == 0 {
		t.Errorf("code %q until %s", c.Code, c.ExpiresAt)
	}
	// Nothing changed.
	if a := h.automation(t, id); a.Status != automations.StatusDraft || len(h.backing(t, id)) != 0 {
		t.Errorf("after the summary: %s %v", a.Status, h.backing(t, id))
	}
}

// TestAutomationCodeOutdated: a code is for the draft and emails as they
// were summarized.
func TestAutomationCodeOutdated(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	id := draftAutomation(t, h)
	_, err := h.svc.ActivateAutomation(ctx, h.acc, id, "", nil)
	var c *AutomationConfirmationRequired
	if !errors.As(err, &c) {
		t.Fatalf("summary: %v", err)
	}
	if _, err := h.db.Exec(ctx, `UPDATE emails SET version = version + 1 WHERE id = $1`, h.email.ID); err != nil {
		t.Fatal(err)
	}
	_, err = h.svc.ActivateAutomation(ctx, h.acc, id, c.Code, nil)
	var ce *CodeError
	if !errors.As(err, &ce) || ce.Reason != CodeOutdated {
		t.Errorf("email changed: %v", err)
	}
}

// TestSuspendPausesAutomations: suspending an account pauses its active
// automations, holding their backing campaigns rather than ending them,
// and lifting it resumes nothing (MG-139).
func TestSuspendPausesAutomations(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	active := draftAutomation(t, h)
	turnOn(t, h, active)

	// One the owner paused stays as it was.
	if _, err := h.db.Exec(ctx, `UPDATE tags SET name = 'old' WHERE account_id = $1`, h.acc); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.Exec(ctx, `UPDATE automations SET name = 'First' WHERE id = $1`, active); err != nil {
		t.Fatal(err)
	}
	owned := draftAutomation(t, h)
	turnOn(t, h, owned)
	if _, err := h.svc.PauseAutomation(ctx, h.acc, owned); err != nil {
		t.Fatal(err)
	}

	sus, err := h.suspend(t, Automatic, "Too many complaints.")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(sus.AutomationsPaused, []string{active}) || len(sus.CampaignsStopped) != 0 {
		t.Errorf("suspension %+v", sus)
	}
	a := h.automation(t, active)
	if a.Status != automations.StatusPaused || a.PausedReason == nil || *a.PausedReason != automations.PausedSuspended {
		t.Errorf("active automation: %s %v", a.Status, a.PausedReason)
	}
	for _, id := range []string{active, owned} {
		if st := h.backing(t, id); st["st_send01"] != campaigns.StatusPaused || st["st_send02"] != campaigns.StatusPaused {
			t.Errorf("backing campaigns of %s: %v", id, st)
		}
	}
	if a := h.automation(t, owned); a.PausedReason != nil {
		t.Errorf("owner's pause became %v", *a.PausedReason)
	}
	var details string
	if err := h.db.QueryRow(ctx, `SELECT details::text FROM admin_actions WHERE account_id = $1 AND action = $2`,
		h.acc, ActionAutoSuspend).Scan(&details); err != nil || !strings.Contains(details, active) {
		t.Errorf("logged %s %v", details, err)
	}
	if n := SuspensionNotice(*sus, "", ""); !strings.Contains(n, "automations were paused") {
		t.Errorf("notice %s", n)
	}

	// While suspended, it can't be resumed.
	_, err = h.svc.ResumeAutomation(ctx, h.acc, active, "", nil)
	var nr *NotReadyError
	if !errors.As(err, &nr) || !slices.ContainsFunc(nr.Problems, func(p Problem) bool { return p.Code == AccountSuspended }) {
		t.Errorf("resume while suspended: %v", err)
	}

	// Lifting the suspension resumes nothing.
	if _, err := h.db.Exec(ctx, `UPDATE accounts SET suspended_at = NULL, suspended_reason = NULL, suspended_by = NULL WHERE id = $1`, h.acc); err != nil {
		t.Fatal(err)
	}
	if a := h.automation(t, active); a.Status != automations.StatusPaused {
		t.Errorf("after the suspension: %s", a.Status)
	}
	out, err := h.svc.ResumeAutomation(ctx, h.acc, active, "", nil)
	if err != nil || out.Automation.Status != automations.StatusActive || out.Automation.PausedReason != nil || out.Version != nil {
		t.Fatalf("resume: %+v %v", out, err)
	}
	if st := h.backing(t, active); st["st_send01"] != campaigns.StatusSending {
		t.Errorf("resumed backing campaigns: %v", st)
	}
}

// TestUnsafeLinkInAutomationPausesAccount: an unsafe link in a send step's
// email refuses turning on and pauses the account, as at launch (MG-64).
func TestUnsafeLinkInAutomationPausesAccount(t *testing.T) {
	h := newHarness(t)
	f, a := withLink(t, h, phishing)
	relist(h, f, phishing)
	id := draftAutomation(t, h)
	_, err := h.svc.ActivateAutomation(context.Background(), h.acc, id, "", nil)
	var nr *NotReadyError
	if !errors.As(err, &nr) || !slices.ContainsFunc(nr.Problems, func(p Problem) bool {
		return p.Code == UnsafeLink && p.Details["step_id"] == "st_send01"
	}) {
		t.Fatalf("turn on: %v", err)
	}
	paused, reason := h.pause(t)
	if !paused || !strings.Contains(reason, phishing) || !strings.Contains(reason, `"Welcome series"`) {
		t.Errorf("paused %v, reason %q", paused, reason)
	}
	ap := h.autoPauses(t)
	if len(ap) != 1 || ap[0]["target"] != id {
		t.Fatalf("admin log %+v", ap)
	}
	if len(a.subjects) != 1 || !strings.Contains(a.texts[0], "automation") {
		t.Errorf("alerts %v %v", a.subjects, a.texts)
	}
}

// TestDeleteAutomationEndsItsRuns: deleting a paused automation ends its
// runs and its backing campaigns, whose queued copies are skipped.
func TestDeleteAutomationEndsItsRuns(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	id := draftAutomation(t, h)
	turnOn(t, h, id)
	if err := h.svc.DeleteAutomation(ctx, h.acc, id); !errors.Is(err, automations.ErrActive) {
		t.Errorf("delete an active one: %v", err)
	}
	if _, err := h.svc.PauseAutomation(ctx, h.acc, id); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.Exec(ctx, `
		INSERT INTO automation_runs (account_id, automation_id, contact_id, version, status, step_id, due_at, started_at)
		SELECT $1, $2, id, 1, 'active', 'st_wait01', now(), now() FROM contacts WHERE account_id = $1`, h.acc, id); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.DeleteAutomation(ctx, h.acc, id); err != nil {
		t.Fatal(err)
	}
	var status, reason string
	if err := h.db.QueryRow(ctx, `SELECT status, end_reason FROM automation_runs WHERE automation_id = $1`, id).Scan(&status, &reason); err != nil ||
		status != "exited" || reason != automations.EndAutomationDeleted {
		t.Errorf("run %s %s %v", status, reason, err)
	}
	var cancelled int
	if err := h.db.QueryRow(ctx, `SELECT count(*) FROM campaigns WHERE account_id = $1 AND kind = 'automation' AND status = 'cancelled'`,
		h.acc).Scan(&cancelled); err != nil || cancelled != 2 {
		t.Errorf("backing campaigns cancelled: %d %v", cancelled, err)
	}
	if err := pgx.BeginFunc(ctx, h.db, func(tx pgx.Tx) error {
		_, err := automations.Lock(ctx, tx, h.acc, id)
		return err
	}); !errors.Is(err, automations.ErrNotFound) {
		t.Errorf("still there: %v", err)
	}
}
