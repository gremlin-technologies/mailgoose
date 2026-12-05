package sending

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/gremlin-technologies/mailgoose/internal/automations"
	"github.com/gremlin-technologies/mailgoose/internal/contacts"
	"github.com/gremlin-technologies/mailgoose/internal/mail"
)

// Send steps in automation runs (MG-141): the runner queues each copy
// through QueueCopy and the send pipeline sends it.

// running is a harness with an automation turned on, its runner on the
// harness's clock, and a pipeline to send its copies.
type running struct {
	*harness
	automation string
	tag        string
	runner     *automations.Service
	copies     *flakyCopies
	p          *Pipeline
	// backing is each send step's backing campaign.
	backing map[string]string
}

// flakyCopies is AutomationCopies that fails after queuing or checking a
// copy as many times as it's told, as a crash before the run's
// transaction commits would.
type flakyCopies struct {
	AutomationCopies
	failQueue, failCheck int
}

func (f *flakyCopies) Queue(ctx context.Context, tx pgx.Tx, accountID, campaignID string, runID int64, contactID string,
	now time.Time) (automations.Copy, error) {
	c, err := f.AutomationCopies.Queue(ctx, tx, accountID, campaignID, runID, contactID, now)
	if err == nil && f.failQueue > 0 {
		f.failQueue--
		return c, errors.New("crash after queuing")
	}
	return c, err
}

func (f *flakyCopies) Check(ctx context.Context, tx pgx.Tx, copyID int64) (automations.Copy, error) {
	c, err := f.AutomationCopies.Check(ctx, tx, copyID)
	if err == nil && f.failCheck > 0 {
		f.failCheck--
		return c, errors.New("crash after checking")
	}
	return c, err
}

// runningHarness is an established account with credits, whose automation
// (draft, with TAG for the trigger's tag and EMAIL for the harness's
// email) starts when a contact gains the tag, turned on.
func runningHarness(t *testing.T, credits int, draft string) *running {
	t.Helper()
	ctx := context.Background()
	h := newHarness(t)
	if _, err := h.db.Exec(ctx, `UPDATE accounts SET created_at = $2 WHERE id = $1`, h.acc, h.now.AddDate(0, -1, 0)); err != nil {
		t.Fatal(err)
	}
	if credits > 0 {
		h.buy(t, credits)
	}
	h.svc.AssetsURL = baseURL
	r := &running{harness: h, copies: &flakyCopies{}, p: h.pipeline(fastLimits), backing: map[string]string{}}
	if err := h.db.QueryRow(ctx, `INSERT INTO tags (account_id, name) VALUES ($1, 'welcome') RETURNING id`, h.acc).Scan(&r.tag); err != nil {
		t.Fatal(err)
	}
	draft = strings.ReplaceAll(strings.ReplaceAll(draft, "TAG", r.tag), "EMAIL", h.email.ID)
	if err := h.db.QueryRow(ctx, `
		INSERT INTO automations (account_id, name, draft, created_at, updated_at) VALUES ($1, 'Welcome series', $2, now(), now()) RETURNING id`,
		h.acc, draft).Scan(&r.automation); err != nil {
		t.Fatal(err)
	}
	turnOn(t, h, r.automation)
	notices := &Notices{Mail: h.fake, From: mail.Address{Name: "mailgoose", Email: "notices@mail.example"}}
	r.runner = &automations.Service{DB: h.db, Now: func() time.Time { return h.now }, Copies: r.copies,
		CreditsNotice: notices.WaitingForCredits}
	rows, err := h.db.Query(ctx, `SELECT step_id, campaign_id::text FROM automation_send_steps WHERE automation_id = $1`, r.automation)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var step, campaign string
		if err := rows.Scan(&step, &campaign); err != nil {
			t.Fatal(err)
		}
		r.backing[step] = campaign
	}
	return r
}

// sendWaitSend sends the email, waits two days and sends it again.
const sendWaitSend = `{"trigger":{"type":"tag_added","tag_id":"TAG"},"reentry":false,"steps":[
	{"id":"st_send01","type":"send_email","email_id":"EMAIL"},
	{"id":"st_wait01","type":"wait","amount":2,"unit":"days"},
	{"id":"st_send02","type":"send_email","email_id":"EMAIL"}]}`

// start tags the contact, as the API does, so a run starts on the next
// pass.
func (r *running) start(t *testing.T, contactID string) {
	t.Helper()
	ctx := context.Background()
	if err := pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		_, err := contacts.SetTag(ctx, tx, r.acc, contactID, r.tag, true, contacts.Origin{Source: contacts.FromAPI}, r.now)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func (r *running) pass(t *testing.T) automations.Pass {
	t.Helper()
	p, err := r.runner.RunPass(context.Background(), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// send dispatches and sends every batch.
func (r *running) send(t *testing.T) {
	t.Helper()
	q := &recorded{}
	dispatch(t, r.p, q)
	for _, x := range q.take() {
		if err := r.p.HandleBatch(context.Background(), x, 1); err != nil {
			t.Fatal(err)
		}
	}
}

// steps lists a contact's run steps as "step:outcome:reason", with "-"
// for what's null, in the order they started.
func (r *running) steps(t *testing.T, contactID string) []string {
	t.Helper()
	rows, err := r.db.Query(context.Background(), `
		SELECT s.step_id || ':' || coalesce(s.outcome, '-') || ':' || coalesce(s.reason, '-')
		FROM automation_run_steps s JOIN automation_runs x ON x.id = s.run_id
		WHERE x.automation_id = $1 AND x.contact_id = $2 ORDER BY s.started_at, s.step_id`, r.automation, contactID)
	if err != nil {
		t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return out
}

type runState struct {
	Status, Step, EndReason string
	Copy                    *int64
	DueAt                   *time.Time
}

func (r *running) run(t *testing.T, contactID string) runState {
	t.Helper()
	var s runState
	if err := r.db.QueryRow(context.Background(), `
		SELECT status, coalesce(step_id, ''), coalesce(end_reason, ''), copy_id, due_at FROM automation_runs
		WHERE automation_id = $1 AND contact_id = $2`, r.automation, contactID).
		Scan(&s.Status, &s.Step, &s.EndReason, &s.Copy, &s.DueAt); err != nil {
		t.Fatal(err)
	}
	return s
}

// copyRows counts the run copies of a contact by status, across the
// automation's backing campaigns.
func (r *running) copyRows(t *testing.T, contactID string) map[string]int {
	t.Helper()
	rows, err := r.db.Query(context.Background(), `
		SELECT c.status, count(*) FROM campaign_recipients c JOIN automation_send_steps s ON s.campaign_id = c.campaign_id
		WHERE s.automation_id = $1 AND c.contact_id = $2 GROUP BY c.status`, r.automation, contactID)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]int{}
	for rows.Next() {
		var s string
		var n int
		if err := rows.Scan(&s, &n); err != nil {
			t.Fatal(err)
		}
		out[s] = n
	}
	return out
}

// campaignsSent lists the backing campaigns of the copies sent, in the
// order they went out.
func (r *running) campaignsSent() []string {
	var out []string
	for _, s := range r.fake.Sent() {
		if s.Message.Kind == mail.KindCampaign {
			out = append(out, s.Message.CampaignID)
		}
	}
	return out
}

// noticesSent counts the waiting for credits notices sent.
func (r *running) noticesSent() int {
	n := 0
	for _, s := range r.fake.Sent() {
		if s.Message.Kind == mail.KindSystem && s.Message.Subject == "Welcome series is waiting for credits" {
			n++
		}
	}
	return n
}

// TestAutomationRunSendsInOrder: a run through send, wait, send sends
// both copies through the pipeline, one after the other, each waiting
// for the one before; passes in between queue nothing more.
func TestAutomationRunSendsInOrder(t *testing.T) {
	r := runningHarness(t, 10, sendWaitSend)
	sam := r.automationSam(t)
	r.start(t, sam)
	if p := r.pass(t); p.RunsStarted != 1 || p.CopiesQueued != 1 || p.Failed != 0 {
		t.Fatalf("first pass %+v", p)
	}
	if got := r.steps(t, sam); !slices.Equal(got, []string{"st_send01:-:-"}) {
		t.Errorf("waiting on the copy: %v", got)
	}
	if s := r.run(t, sam); s.Step != "st_send01" || s.Copy == nil || !s.DueAt.Equal(r.now.Add(automations.CopyCheckEvery)) {
		t.Errorf("run %+v", s)
	}
	// While the copy waits, passes leave the run where it is.
	r.now = r.now.Add(time.Second)
	if p := r.pass(t); p.Busy() {
		t.Errorf("pass while queued %+v", p)
	}
	r.send(t)
	if got := r.campaignsSent(); !slices.Equal(got, []string{r.backing["st_send01"]}) {
		t.Fatalf("sent %v", got)
	}
	// The next pass wakes the run, records the copy and starts the wait.
	r.now = r.now.Add(time.Second)
	if p := r.pass(t); p.CopiesDone != 1 || p.StepsRun != 1 || p.CopiesQueued != 0 {
		t.Errorf("after the send %+v", p)
	}
	if got := r.steps(t, sam); !slices.Equal(got, []string{"st_send01:sent:-", "st_wait01:-:-"}) {
		t.Errorf("after the send: %v", got)
	}
	if s := r.run(t, sam); s.Step != "st_wait01" || s.Copy != nil {
		t.Errorf("run %+v", s)
	}

	r.now = r.now.Add(48 * time.Hour)
	if p := r.pass(t); p.CopiesQueued != 1 {
		t.Errorf("after the wait %+v", p)
	}
	// A pass before it goes queues nothing more.
	r.now = r.now.Add(time.Second)
	r.pass(t)
	if c := r.copyRows(t, sam); c["sent"] != 1 || c["queued"] != 1 {
		t.Errorf("copies %v", c)
	}
	r.send(t)
	r.now = r.now.Add(time.Second)
	if p := r.pass(t); p.RunsCompleted != 1 {
		t.Errorf("last pass %+v", p)
	}
	if got := r.campaignsSent(); !slices.Equal(got, []string{r.backing["st_send01"], r.backing["st_send02"]}) {
		t.Errorf("sent %v", got)
	}
	if got := r.steps(t, sam); !slices.Equal(got, []string{"st_send01:sent:-", "st_wait01:done:-", "st_send02:sent:-"}) {
		t.Errorf("steps %v", got)
	}
	if s := r.run(t, sam); s.Status != automations.RunCompleted || s.Copy != nil {
		t.Errorf("run %+v", s)
	}
	if b := r.balance(t); b != 8 {
		t.Errorf("balance %d after two copies", b)
	}
}

// TestAutomationRunBackToBackSends: two send steps in a row go out in
// order for each run: the second is queued only once the first is sent.
func TestAutomationRunBackToBackSends(t *testing.T) {
	r := runningHarness(t, 10, `{"trigger":{"type":"tag_added","tag_id":"TAG"},"reentry":false,"steps":[
		{"id":"st_send01","type":"send_email","email_id":"EMAIL"},
		{"id":"st_send02","type":"send_email","email_id":"EMAIL"}]}`)
	sam := r.automationSam(t)
	var reader string
	if err := r.db.QueryRow(context.Background(), `
		INSERT INTO contacts (account_id, email, first_name, status, source) VALUES ($1, 'reader@example.com', 'Reader', 'subscribed', 'api')
		RETURNING id`, r.acc).Scan(&reader); err != nil {
		t.Fatal(err)
	}
	r.start(t, sam)
	r.start(t, reader)
	if p := r.pass(t); p.RunsStarted != 2 || p.CopiesQueued != 2 {
		t.Fatalf("first pass %+v", p)
	}
	r.send(t)
	r.now = r.now.Add(time.Second)
	if p := r.pass(t); p.CopiesDone != 2 || p.CopiesQueued != 2 {
		t.Errorf("second pass %+v", p)
	}
	r.send(t)
	r.now = r.now.Add(time.Second)
	if p := r.pass(t); p.RunsCompleted != 2 {
		t.Errorf("third pass %+v", p)
	}
	byAddress := map[string][]string{}
	for _, s := range r.fake.Sent() {
		byAddress[s.Message.To.Email] = append(byAddress[s.Message.To.Email], s.Message.CampaignID)
	}
	want := []string{r.backing["st_send01"], r.backing["st_send02"]}
	for _, addr := range []string{"sam@patsbakery.com", "reader@example.com"} {
		if !slices.Equal(byAddress[addr], want) {
			t.Errorf("%s got %v, want %v", addr, byAddress[addr], want)
		}
	}
}

// TestAutomationRunWaitsForCredits: with no credits the run waits at the
// send step and tries every hour, the owner hears once a day, and after 7
// days the step is skipped (no_credits) and the run moves on.
func TestAutomationRunWaitsForCredits(t *testing.T) {
	r := runningHarness(t, 0, sendWaitSend)
	sam := r.automationSam(t)
	var reader string
	if err := r.db.QueryRow(context.Background(), `
		INSERT INTO contacts (account_id, email, status, source) VALUES ($1, 'reader@example.com', 'subscribed', 'api') RETURNING id`,
		r.acc).Scan(&reader); err != nil {
		t.Fatal(err)
	}
	start := r.now
	r.start(t, sam)
	r.start(t, reader)
	if p := r.pass(t); p.RunsStarted != 2 || p.CopiesQueued != 0 || p.Failed != 0 {
		t.Fatalf("first pass %+v", p)
	}
	if got := r.steps(t, sam); !slices.Equal(got, []string{"st_send01:-:no_credits"}) {
		t.Errorf("waiting for credits: %v", got)
	}
	if s := r.run(t, sam); s.Step != "st_send01" || s.Copy != nil || !s.DueAt.Equal(r.now.Add(automations.CreditsRetryEvery)) {
		t.Errorf("run %+v", s)
	}
	// One notice for the automation, though two runs wait.
	if n := r.noticesSent(); n != 1 {
		t.Errorf("%d notices", n)
	}
	m := r.fake.Sent()[0].Message
	if !strings.EqualFold(m.To.Email, "pat@home.example") || m.AccountID != r.acc || !strings.Contains(m.Text, `"Welcome series"`) ||
		!strings.Contains(m.Text, "Billing page") || strings.Contains(m.Text, "mailgoose credits") {
		t.Errorf("notice %+v", m)
	}

	// Hourly tries for 7 days: a notice a day, nothing queued.
	for range 167 {
		r.now = r.now.Add(time.Hour)
		if p := r.pass(t); p.CopiesQueued != 0 || p.Failed != 0 || p.StepsRun != 0 {
			t.Fatalf("at %v: %+v", r.now.Sub(start), p)
		}
	}
	if n := r.noticesSent(); n != 7 {
		t.Errorf("%d notices in 7 days", n)
	}
	if s := r.run(t, sam); s.Step != "st_send01" {
		t.Errorf("before 7 days: %+v", s)
	}
	// 7 days after reaching the step, it's skipped and the run moves on.
	r.now = start.Add(automations.CreditsMaxWait)
	if p := r.pass(t); p.StepsRun != 2 || p.CopiesQueued != 0 {
		t.Errorf("after 7 days %+v", p)
	}
	if got := r.steps(t, sam); !slices.Equal(got, []string{"st_send01:skipped:no_credits", "st_wait01:-:-"}) {
		t.Errorf("after 7 days: %v", got)
	}
	if s := r.run(t, sam); s.Step != "st_wait01" || s.Status != automations.RunActive {
		t.Errorf("run %+v", s)
	}
	if n := r.noticesSent(); n != 7 || len(r.campaignsSent()) != 0 {
		t.Errorf("%d notices, %d copies", n, len(r.campaignsSent()))
	}
}

// TestAutomationRunCreditsComeBack: a run waiting for credits queues its
// copy on the first try after credits arrive.
func TestAutomationRunCreditsComeBack(t *testing.T) {
	r := runningHarness(t, 0, sendWaitSend)
	sam := r.automationSam(t)
	r.start(t, sam)
	r.pass(t)
	r.now = r.now.Add(3 * time.Hour)
	r.pass(t)
	r.buy(t, 5)
	r.now = r.now.Add(30 * time.Minute)
	if p := r.pass(t); p.CopiesQueued != 0 {
		t.Errorf("tried before the hour %+v", p)
	}
	r.now = r.now.Add(30 * time.Minute)
	if p := r.pass(t); p.CopiesQueued != 1 {
		t.Errorf("credits back %+v", p)
	}
	if got := r.steps(t, sam); !slices.Equal(got, []string{"st_send01:-:-"}) {
		t.Errorf("queued: %v", got)
	}
	r.send(t)
	r.now = r.now.Add(time.Second)
	r.pass(t)
	if got := r.steps(t, sam); !slices.Equal(got, []string{"st_send01:sent:-", "st_wait01:-:-"}) {
		t.Errorf("sent: %v", got)
	}
}

// TestAutomationRunCopyNotSent: a copy skipped for test mode, suppression
// or waiting too long, or failed, moves the run on with its outcome and
// reason.
func TestAutomationRunCopyNotSent(t *testing.T) {
	ctx := context.Background()
	detail := func(r *running, contactID string) string {
		t.Helper()
		var d string
		if err := r.db.QueryRow(ctx, `
			SELECT coalesce(s.detail, '') FROM automation_run_steps s JOIN automation_runs x ON x.id = s.run_id
			WHERE x.contact_id = $1 AND s.step_id = 'st_send01'`, contactID).Scan(&d); err != nil {
			t.Fatal(err)
		}
		return d
	}

	t.Run("test mode", func(t *testing.T) {
		r := runningHarness(t, 10, sendWaitSend)
		r.testMode(t)
		sam := r.automationSam(t)
		r.start(t, sam)
		r.pass(t)
		r.send(t)
		r.now = r.now.Add(time.Second)
		r.pass(t)
		if got := r.steps(t, sam); !slices.Equal(got, []string{"st_send01:skipped:test_mode", "st_wait01:-:-"}) {
			t.Errorf("steps %v", got)
		}
		if d := detail(r, sam); !strings.Contains(d, "test mode") || len(r.campaignsSent()) != 0 {
			t.Errorf("detail %q, sent %v", d, r.campaignsSent())
		}
	})

	t.Run("suppressed", func(t *testing.T) {
		r := runningHarness(t, 10, sendWaitSend)
		sam := r.automationSam(t)
		r.start(t, sam)
		r.pass(t)
		if _, err := r.db.Exec(ctx, `UPDATE contacts SET status = 'bounced' WHERE id = $1`, sam); err != nil {
			t.Fatal(err)
		}
		r.send(t)
		r.now = r.now.Add(time.Second)
		if p := r.pass(t); p.RunsExited != 1 {
			t.Errorf("pass %+v", p)
		}
		// The step records the skipped copy; the run then ends, as its
		// contact can't get mail.
		if got := r.steps(t, sam); !slices.Equal(got, []string{"st_send01:skipped:suppressed"}) {
			t.Errorf("steps %v", got)
		}
		if s := r.run(t, sam); s.Status != automations.RunExited || s.EndReason != automations.EndContactBounced || s.Copy != nil {
			t.Errorf("run %+v", s)
		}
	})

	t.Run("waited too long", func(t *testing.T) {
		r := runningHarness(t, 10, sendWaitSend)
		if _, err := r.db.Exec(ctx, `UPDATE accounts SET sending_paused_at = $2 WHERE id = $1`, r.acc, r.now); err != nil {
			t.Fatal(err)
		}
		sam := r.automationSam(t)
		r.start(t, sam)
		r.pass(t)
		r.now = r.now.Add(CopyMaxWait)
		r.send(t)
		// The run is due by then anyway (CopyCheckEvery), so no pass
		// needs to wake it.
		if p := r.pass(t); p.StepsRun != 1 || p.Failed != 0 {
			t.Errorf("pass %+v", p)
		}
		if got := r.steps(t, sam); !slices.Equal(got, []string{"st_send01:skipped:waited_too_long", "st_wait01:-:-"}) {
			t.Errorf("steps %v", got)
		}
		if s := r.run(t, sam); s.Status != automations.RunActive || s.Step != "st_wait01" {
			t.Errorf("run %+v", s)
		}
		if b := r.balance(t); b != 10 {
			t.Errorf("balance %d", b)
		}
	})

	t.Run("failed", func(t *testing.T) {
		r := runningHarness(t, 10, sendWaitSend)
		sam := r.automationSam(t)
		r.start(t, sam)
		r.pass(t)
		// The pipeline's last attempt failed.
		if _, err := r.db.Exec(ctx, `UPDATE campaign_recipients SET status = 'failed', error = 'MessageRejected' WHERE contact_id = $1`,
			sam); err != nil {
			t.Fatal(err)
		}
		r.now = r.now.Add(time.Second)
		r.pass(t)
		if got := r.steps(t, sam); !slices.Equal(got, []string{"st_send01:failed:send_failed", "st_wait01:-:-"}) {
			t.Errorf("steps %v", got)
		}
		if d := detail(r, sam); !strings.Contains(d, "MessageRejected") {
			t.Errorf("detail %q", d)
		}
	})
}

// TestAutomationRunNeverQueuesTwice: a crash after queuing rolls the copy
// back with the step, a crash after checking it leaves the run waiting,
// and a run that lost its copy_id finds the copy it queued: one copy and
// one credit per run and step.
func TestAutomationRunNeverQueuesTwice(t *testing.T) {
	r := runningHarness(t, 10, sendWaitSend)
	ctx := context.Background()
	sam := r.automationSam(t)
	r.start(t, sam)

	r.copies.failQueue = 1
	if p := r.pass(t); p.Failed != 1 || p.CopiesQueued != 0 {
		t.Errorf("crashed pass %+v", p)
	}
	if c := r.copyRows(t, sam); len(c) != 0 || r.balance(t) != 10 {
		t.Errorf("after the crash: %v, balance %d", c, r.balance(t))
	}
	if got := r.steps(t, sam); len(got) != 0 {
		t.Errorf("steps %v", got)
	}
	r.now = r.now.Add(automations.RunRetryAfter)
	if p := r.pass(t); p.CopiesQueued != 1 || p.Failed != 0 {
		t.Errorf("retry %+v", p)
	}
	// Repeated passes, a woken run whose check crashes, and its retry.
	for range 3 {
		r.now = r.now.Add(time.Minute)
		r.pass(t)
	}
	r.send(t)
	r.copies.failCheck = 1
	r.now = r.now.Add(time.Second)
	if p := r.pass(t); p.Failed != 1 {
		t.Errorf("crashed check %+v", p)
	}
	if got := r.steps(t, sam); !slices.Equal(got, []string{"st_send01:-:-"}) {
		t.Errorf("after the crashed check: %v", got)
	}
	r.now = r.now.Add(automations.RunRetryAfter)
	r.pass(t)
	if got := r.steps(t, sam); !slices.Equal(got, []string{"st_send01:sent:-", "st_wait01:-:-"}) {
		t.Errorf("after the retry: %v", got)
	}

	// The second send step's copy is queued; the run then loses its
	// copy_id and comes due: it finds the copy, queues none.
	r.now = r.now.Add(48 * time.Hour)
	r.pass(t)
	if _, err := r.db.Exec(ctx, `UPDATE automation_runs SET copy_id = NULL, due_at = $2 WHERE automation_id = $1`,
		r.automation, r.now); err != nil {
		t.Fatal(err)
	}
	if p := r.pass(t); p.CopiesQueued != 0 || p.Failed != 0 {
		t.Errorf("lost copy_id %+v", p)
	}
	if s := r.run(t, sam); s.Copy == nil || s.Step != "st_send02" {
		t.Errorf("run %+v", s)
	}
	if c := r.copyRows(t, sam); c["sent"] != 1 || c["queued"] != 1 || r.balance(t) != 8 {
		t.Errorf("copies %v, balance %d", c, r.balance(t))
	}
	r.send(t)
	r.now = r.now.Add(time.Second)
	if p := r.pass(t); p.RunsCompleted != 1 {
		t.Errorf("last pass %+v", p)
	}
	if n := len(r.campaignsSent()); n != 2 {
		t.Errorf("%d copies sent", n)
	}
}

// automationSam is the harness's subscribed contact.
func (h *harness) automationSam(t *testing.T) string {
	t.Helper()
	var id string
	if err := h.db.QueryRow(context.Background(), `SELECT id FROM contacts WHERE account_id = $1 AND email = 'sam@patsbakery.com'`,
		h.acc).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}
