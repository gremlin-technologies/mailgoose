package api

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/gremlin-technologies/mailgoose/internal/mail"
)

// automationTestsUsedUp is readyAutomation with the day's 50 test sends
// used.
func automationTestsUsedUp(t *testing.T, h http.Handler) {
	t.Helper()
	readyAutomation(t, h)
	id, _ := addedAutomations.Load(t)
	v, _ := testDBs.Load(t)
	if _, err := v.(*pgxpool.Pool).Exec(t.Context(), `
		INSERT INTO test_sends (account_id, sent_at)
		SELECT account_id, now() - interval '1 hour' FROM automations, generate_series(1, 50) WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
}

// automationMailDown is readyAutomation with a mail provider that refuses
// everything.
func automationMailDown(t *testing.T, h http.Handler) {
	t.Helper()
	readyAutomation(t, h)
	v, _ := outboxes.Load(t)
	v.(*mail.Fake).Err = errors.New("the provider is down")
}

// TestAutomationTestSend: each send step's email goes to the owner, in
// order, marked as a test; a stranger is refused; a refused copy names its
// step.
func TestAutomationTestSend(t *testing.T) {
	srv := authServer(t)
	h := srv.Handler()
	fullKey(func(*testing.T) *Server { return srv })(t)
	readyAutomation(t, h)
	v, _ := outboxes.Load(t)
	outbox := v.(*mail.Fake)
	outbox.Reset()

	rec := do(t, h, bearer(automationAction("test", ""))(t))
	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("test: %d %s", rec.Code, body)
	}
	for _, want := range []string{`"to":"key@example.com"`, `"sent":2`, `"skipped":0`, `"sent_today":2`, `"daily_limit":50`,
		`"step_id":"st_send01"`, `"status":"sent"`, `"reason":null`, `"from":{"email":"hello@patsbakery.com"`, `"problems":[]`} {
		if !strings.Contains(body, want) {
			t.Errorf("result lacks %s: %s", want, body)
		}
	}
	if strings.Index(body, "st_send01") > strings.Index(body, "st_send02") {
		t.Errorf("steps out of order: %s", body)
	}
	sent := outbox.Sent()
	if len(sent) != 2 {
		t.Fatalf("%d sent", len(sent))
	}
	for _, s := range sent {
		if !strings.HasPrefix(s.Message.Subject, "[Test] ") || s.Message.Kind != mail.KindTest || s.Message.To.Email != "key@example.com" {
			t.Errorf("copy %+v", s.Message)
		}
	}

	// Another address goes by a campaign test's rules.
	rec = do(t, h, bearer(automationAction("test", `{"to":"stranger@example.com"}`))(t))
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"test_recipient_not_allowed"`) {
		t.Errorf("stranger: %d %s", rec.Code, rec.Body)
	}

	outbox.Err = errors.New("ses: send: i/o timeout")
	rec = do(t, h, bearer(automationAction("test", ""))(t))
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), `"step_id":"st_send01"`) {
		t.Errorf("provider down: %d %s", rec.Code, rec.Body)
	}
}
