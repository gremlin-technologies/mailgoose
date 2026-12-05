package signups

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gremlin-technologies/mailgoose/internal/forms"
)

// MG-155: signups through a form's hosted page, and what the page shows.

// hostedPost is a person's submission from the form's hosted page: its
// stamp was made as the page loaded.
func (h *harness) hostedPost(email string) Submission {
	s := h.post(email)
	s.Stamp = forms.HostedStamp(h.form.SigningKey, h.form.ID, h.now.Add(-30*time.Second))
	return s
}

func TestHostedSignupsCountAndSayHosted(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	res, err := h.submit(h.hostedPost("ann@example.com"))
	if err != nil || !res.Hosted || !res.ConfirmSent {
		t.Fatalf("hosted: %+v %v", res, err)
	}
	res, err = h.submit(h.post("bob@example.com"))
	if err != nil || res.Hosted {
		t.Fatalf("embed: %+v %v", res, err)
	}
	f, err := h.svc.Forms.Get(ctx, h.acc, h.form.ID)
	if err != nil || f.Signups != 2 || f.HostedSignups != 1 {
		t.Fatalf("counts: %+v %v", f, err)
	}
	sources := map[string]string{}
	rows, err := h.db.Query(ctx, `SELECT c.email, k.source FROM consents k JOIN contacts c ON c.id = k.contact_id WHERE k.form_id = $1`, h.form.ID)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var email, source string
		if err := rows.Scan(&email, &source); err != nil {
			t.Fatal(err)
		}
		sources[email] = source
	}
	rows.Close()
	if sources["ann@example.com"] != SourceHosted || sources["bob@example.com"] != SourceForm {
		t.Fatalf("consent sources: %v", sources)
	}
	// A hosted signup is confirmed and counted like any other.
	if _, err := h.svc.Confirm(ctx, h.confirmToken(t)); err != nil {
		t.Fatal(err)
	}
	if _, confirms := h.counts(t); confirms != 1 {
		t.Errorf("confirmations: %d", confirms)
	}
	// A bot's post through the page counts nowhere.
	bot := h.hostedPost("bot@example.com")
	bot.Honeypot = "https://spam.example"
	if res, err := h.submit(bot); err != nil || !res.Dropped {
		t.Fatalf("bot: %+v %v", res, err)
	}
	if f, _ := h.svc.Forms.Get(ctx, h.acc, h.form.ID); f.HostedSignups != 1 {
		t.Errorf("hosted signups after a bot: %d", f.HostedSignups)
	}
}

func TestHostedPage(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	p, err := h.svc.HostedPage(ctx, h.form.ID)
	if err != nil || p.Refused != nil || p.AccountName != "Pat's Bakery" || !p.Branded || p.Title() != "Pat's Bakery" {
		t.Fatalf("page: %+v %v", p, err)
	}
	title := "Bakery news"
	if _, err := h.svc.Forms.Update(ctx, h.acc, h.form.ID, forms.Changes{PageTitle: &title}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.Exec(ctx, `UPDATE accounts SET plan = 'paid' WHERE id = $1`, h.acc); err != nil {
		t.Fatal(err)
	}
	if p, err = h.svc.HostedPage(ctx, h.form.ID); err != nil || p.Branded || p.Title() != "Bakery news" {
		t.Fatalf("paid, titled: %+v %v", p, err)
	}

	// An account that can't take signups: the page says so, as the post does.
	if _, err := h.db.Exec(ctx, `UPDATE accounts SET suspended_at = now(), suspended_reason = 'Spam.', suspended_by = 'test' WHERE id = $1`, h.acc); err != nil {
		t.Fatal(err)
	}
	if p, err = h.svc.HostedPage(ctx, h.form.ID); err != nil || !errors.Is(p.Refused, ErrFormClosed) {
		t.Fatalf("suspended: %+v %v", p, err)
	}
	if _, err := h.db.Exec(ctx, `UPDATE accounts SET suspended_at = NULL, suspended_reason = NULL, suspended_by = NULL WHERE id = $1`, h.acc); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.Exec(ctx, `UPDATE forms SET draft = true WHERE id = $1`, h.form.ID); err != nil {
		t.Fatal(err)
	}
	if p, err = h.svc.HostedPage(ctx, h.form.ID); err != nil || !errors.Is(p.Refused, ErrFormDraft) {
		t.Fatalf("draft: %+v %v", p, err)
	}

	// Off, or no such form, or a closed account: no page.
	off := false
	if _, err := h.svc.Forms.Update(ctx, h.acc, h.form.ID, forms.Changes{Hosted: &off}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.HostedPage(ctx, h.form.ID); !errors.Is(err, ErrFormNotFound) {
		t.Errorf("off: %v", err)
	}
	if _, err := h.svc.HostedPage(ctx, "00000000-0000-0000-0000-000000000000"); !errors.Is(err, ErrFormNotFound) {
		t.Errorf("no such form: %v", err)
	}
	// A post from a page that was open when it was switched off still
	// counts: the form takes signups as before.
	if res, err := h.submit(h.hostedPost("cat@example.com")); err != nil || !res.Hosted {
		t.Errorf("post after the page went off: %+v %v", res, err)
	}
}
