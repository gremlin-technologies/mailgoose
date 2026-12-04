package sending

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/gremlin-technologies/mailgoose/internal/campaigns"
	"github.com/gremlin-technologies/mailgoose/internal/emails"
	"github.com/gremlin-technologies/mailgoose/internal/tracking"
)

// Automation copies through the send pipeline (MG-138).

// backed is a harness with an automation whose send step has a backing
// campaign made from h.email.
type backed struct {
	*harness
	automation string
	backing    string
}

// automationHarness is an established account (past its first month, as
// launchedHarness's) with an automation and a backing campaign for its
// send step, and credits to send with.
func automationHarness(t *testing.T, credits int) *backed {
	t.Helper()
	ctx := context.Background()
	h := newHarness(t)
	if _, err := h.db.Exec(ctx, `UPDATE accounts SET created_at = $2 WHERE id = $1`, h.acc, h.now.AddDate(0, -1, 0)); err != nil {
		t.Fatal(err)
	}
	h.buy(t, credits)
	h.svc.AssetsURL = baseURL
	b := &backed{harness: h}
	if err := h.db.QueryRow(ctx, `
		INSERT INTO automations (account_id, name, draft, created_at, updated_at)
		VALUES ($1, 'Welcome series', '{"trigger":null,"reentry":false,"steps":[]}', now(), now()) RETURNING id`,
		h.acc).Scan(&b.automation); err != nil {
		t.Fatal(err)
	}
	got := b.backingCampaign(t, "st_send01", true)
	if !got.Created {
		t.Fatalf("not created: %+v", got)
	}
	b.backing = got.CampaignID
	b.runs(t, 0, 500)
	return b
}

// runs adds the automation's runs from+1 to from+n (MG-139's table, which
// each copy's run_id points at), finished, with no contact.
func (b *backed) runs(t *testing.T, from int64, n int) {
	t.Helper()
	if _, err := b.db.Exec(context.Background(), `
		INSERT INTO automation_runs (id, account_id, automation_id, version, status, started_at, ended_at)
		SELECT $3 + i, $1, $2, 1, 'completed', now(), now() FROM generate_series(1, $4) i
		ON CONFLICT (id) DO NOTHING`, b.acc, b.automation, from, n); err != nil {
		t.Fatal(err)
	}
}

func (b *backed) backingCampaign(t *testing.T, step string, track bool) *Backing {
	t.Helper()
	ctx := context.Background()
	var out *Backing
	err := pgx.BeginFunc(ctx, b.db, func(tx pgx.Tx) error {
		var err error
		out, err = b.svc.BackingCampaign(ctx, tx, b.acc, BackingStep{AutomationID: b.automation, StepID: step,
			Name: "Welcome series: Bread", EmailID: b.email.ID, Tracking: track})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// contact adds a subscribed contact and returns its id.
func (b *backed) contact(t *testing.T, email string) string {
	t.Helper()
	var id string
	if err := b.db.QueryRow(context.Background(), `
		INSERT INTO contacts (account_id, email, first_name, status, source) VALUES ($1, $2, 'Reader', 'subscribed', 'api') RETURNING id`,
		b.acc, email).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func (b *backed) sam(t *testing.T) string {
	t.Helper()
	var id string
	if err := b.db.QueryRow(context.Background(), `SELECT id FROM contacts WHERE account_id = $1 AND email = 'sam@patsbakery.com'`,
		b.acc).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func (b *backed) queue(t *testing.T, run int64, contactID string) *QueuedCopy {
	t.Helper()
	q, err := b.tryQueue(run, contactID)
	if err != nil {
		t.Fatal(err)
	}
	return q
}

func (b *backed) tryQueue(run int64, contactID string) (*QueuedCopy, error) {
	ctx := context.Background()
	var out *QueuedCopy
	err := pgx.BeginFunc(ctx, b.db, func(tx pgx.Tx) error {
		var err error
		out, err = QueueCopy(ctx, tx, b.acc, b.backing, run, contactID, b.now)
		return err
	})
	return out, err
}

// copies is how many of the backing campaign's rows are in each status.
func (b *backed) copies(t *testing.T) map[string]int {
	t.Helper()
	rows, err := b.db.Query(context.Background(),
		`SELECT status, count(*) FROM campaign_recipients WHERE campaign_id = $1 GROUP BY status`, b.backing)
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

// queueRow is the backing campaign's send_queue row.
func (b *backed) queueRow(t *testing.T) (runAt time.Time, done bool) {
	t.Helper()
	if err := b.db.QueryRow(context.Background(), `SELECT run_at, done_at IS NOT NULL FROM send_queue WHERE campaign_id = $1`,
		b.backing).Scan(&runAt, &done); err != nil {
		t.Fatal(err)
	}
	return runAt, done
}

func (b *backed) backingStatus(t *testing.T) string {
	t.Helper()
	var s string
	if err := b.db.QueryRow(context.Background(), `SELECT status FROM campaigns WHERE id = $1`, b.backing).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

// send dispatches and sends every batch, returning how many batches.
func (b *backed) send(t *testing.T, p *Pipeline) int {
	t.Helper()
	q := &recorded{}
	dispatch(t, p, q)
	batches := q.take()
	for _, x := range batches {
		if err := p.HandleBatch(context.Background(), x, 1); err != nil {
			t.Fatal(err)
		}
	}
	return len(batches)
}

// TestBackingCampaignMadeAndRefreshed: a send step's backing campaign is
// made once, sending, launched with the email's copy and an idle queue row;
// making it again puts the email as it is now into the same campaign.
func TestBackingCampaignMadeAndRefreshed(t *testing.T) {
	b := automationHarness(t, 10)
	ctx := context.Background()
	var kind, status, name string
	var launched *time.Time
	var tracked bool
	if err := b.db.QueryRow(ctx, `SELECT kind, status, name, launched_at, tracking FROM campaigns WHERE id = $1`, b.backing).
		Scan(&kind, &status, &name, &launched, &tracked); err != nil {
		t.Fatal(err)
	}
	if kind != campaigns.KindAutomation || status != campaigns.StatusSending || name != "Welcome series: Bread" || launched == nil || !tracked {
		t.Errorf("backing campaign %s %s %q %v %v", kind, status, name, launched, tracked)
	}
	if runAt, done := b.queueRow(t); done || !runAt.Equal(b.now.Add(AutomationIdle)) {
		t.Errorf("queue row due %v, done %v: want idle", runAt, done)
	}

	// The email changes, and the step is published again with tracking off.
	e, err := b.svc.Emails.Update(ctx, b.acc, b.email.ID, b.email.Version, emails.Change{Settings: []byte(`{"subject":"Hot rolls"}`)})
	if err != nil {
		t.Fatal(err)
	}
	again := b.backingCampaign(t, "st_send01", false)
	if again.Created || again.CampaignID != b.backing || again.EmailVersion != e.Version {
		t.Errorf("again: %+v", again)
	}
	var cp launchCopy
	if err := b.db.QueryRow(ctx, `SELECT launch FROM campaigns WHERE id = $1`, b.backing).Scan(&cp); err != nil {
		t.Fatal(err)
	}
	if cp.EmailVersion != e.Version || cp.Tracking || cp.Template == nil {
		t.Errorf("launch copy %+v", cp)
	}
	// Another step gets its own.
	if other := b.backingCampaign(t, "st_send02", true); !other.Created || other.CampaignID == b.backing {
		t.Errorf("second step: %+v", other)
	}
	var steps int
	_ = b.db.QueryRow(ctx, `SELECT count(*) FROM automation_send_steps WHERE automation_id = $1`, b.automation).Scan(&steps)
	if steps != 2 {
		t.Errorf("%d send steps", steps)
	}

	// Another account's automation, and an email that's gone.
	err = pgx.BeginFunc(ctx, b.db, func(tx pgx.Tx) error {
		_, err := b.svc.BackingCampaign(ctx, tx, b.acc, BackingStep{AutomationID: "00000000-0000-0000-0000-000000000000",
			StepID: "st_x", Name: "X", EmailID: b.email.ID})
		return err
	})
	if !errors.Is(err, ErrNoAutomation) {
		t.Errorf("unknown automation: %v", err)
	}
	err = pgx.BeginFunc(ctx, b.db, func(tx pgx.Tx) error {
		_, err := b.svc.BackingCampaign(ctx, tx, b.acc, BackingStep{AutomationID: b.automation,
			StepID: "st_x", Name: "X", EmailID: "00000000-0000-0000-0000-000000000000"})
		return err
	})
	var nr *NotReadyError
	if !errors.As(err, &nr) || nr.Problems[0].Code != NoEmail {
		t.Errorf("missing email: %v", err)
	}
}

// TestAutomationCopySent: a copy queued on a backing campaign goes out
// through the dispatcher and workers as a campaign copy does, with merge
// tags, unsubscribe headers, tracking and the free plan's footer, and the
// campaign never finishes.
func TestAutomationCopySent(t *testing.T) {
	b := automationHarness(t, 10)
	p := b.pipeline(fastLimits)
	reader := b.contact(t, "reader@example.com")

	if q := b.queue(t, 1, b.sam(t)); q.Outcome != CopyQueued || q.ID == 0 || q.Status != "queued" {
		t.Fatalf("queued: %+v", q)
	}
	b.queue(t, 2, reader)
	if bal := b.balance(t); bal != 8 {
		t.Errorf("balance %d after two copies", bal)
	}
	if runAt, _ := b.queueRow(t); !runAt.Equal(b.now) {
		t.Errorf("queue row due %v, want now", runAt)
	}
	if n := b.send(t, p); n != 1 {
		t.Fatalf("%d batches", n)
	}
	sent := b.fake.Sent()
	if len(sent) != 2 {
		t.Fatalf("sent %d", len(sent))
	}
	var sam = sent[0].Message
	if sam.To.Email != "sam@patsbakery.com" {
		sam = sent[1].Message
	}
	headers := map[string]string{}
	for _, x := range sam.Headers {
		headers[x.Name] = x.Value
	}
	if sam.Subject != "Fresh bread, Sam" || sam.CampaignID != b.backing || sam.From.Email != "hello@patsbakery.com" ||
		!strings.HasPrefix(headers["List-Unsubscribe"], "<"+baseURL+"/u/") ||
		!strings.Contains(sam.HTML, `<img src="`+baseURL+tracking.OpenPrefix) ||
		!strings.Contains(sam.Text, "Sent by mailgoose") {
		t.Errorf("Sam's copy: %+v\n%s", sam, sam.HTML)
	}
	if c := b.copies(t); c["sent"] != 2 {
		t.Errorf("copies %v", c)
	}

	// Nothing left: the campaign stays sending and its queue row idles.
	b.now = b.now.Add(time.Minute)
	dispatch(t, p, &recorded{})
	if s := b.backingStatus(t); s != campaigns.StatusSending {
		t.Errorf("status %s after its copies went", s)
	}
	runAt, done := b.queueRow(t)
	if done || !runAt.Equal(b.now.Add(AutomationIdle)) {
		t.Errorf("queue row due %v, done %v: want idle", runAt, done)
	}
	// An idle campaign isn't looked at; a new copy brings it back.
	b.now = b.now.Add(10 * time.Minute)
	b.queue(t, 3, reader)
	if runAt, _ := b.queueRow(t); !runAt.Equal(b.now) {
		t.Errorf("queue row due %v after a new copy", runAt)
	}
	if n := b.send(t, p); n != 1 || len(b.fake.Sent()) != 3 {
		t.Errorf("%d batches, %d sent", n, len(b.fake.Sent()))
	}
	if s := b.backingStatus(t); s != campaigns.StatusSending {
		t.Errorf("status %s", s)
	}
	if bal := b.balance(t); bal != 7 {
		t.Errorf("balance %d: three copies spent", bal)
	}
}

// TestAutomationCopyOncePerRun: queuing the same run's copy twice makes one
// row and one debit; another run for the same contact gets its own copy.
func TestAutomationCopyOncePerRun(t *testing.T) {
	b := automationHarness(t, 10)
	sam := b.sam(t)
	first := b.queue(t, 7, sam)
	second := b.queue(t, 7, sam)
	if second.Outcome != CopyAlreadyQueued || second.ID != first.ID || second.Status != "queued" {
		t.Errorf("second: %+v, first %+v", second, first)
	}
	var reserves int
	_ = b.db.QueryRow(context.Background(), `SELECT count(*) FROM credit_transactions WHERE account_id = $1 AND type = 'reserve' AND ref = $2`,
		b.acc, creditsRef(b.backing)).Scan(&reserves)
	if c := b.copies(t); c["queued"] != 1 || reserves != 1 || b.balance(t) != 9 {
		t.Errorf("copies %v, %d reserves, balance %d", c, reserves, b.balance(t))
	}
	if third := b.queue(t, 8, sam); third.Outcome != CopyQueued || third.ID == first.ID {
		t.Errorf("another run: %+v", third)
	}

	// The campaign rows' own rule stays: one per contact.
	if _, err := b.db.Exec(context.Background(), `
		INSERT INTO campaign_recipients (account_id, campaign_id, contact_id) VALUES ($1, $2, $3), ($1, $2, $3)`,
		b.acc, b.campaign.ID, sam); err == nil {
		t.Error("a campaign took two rows for one contact")
	}
}

// TestAutomationCopyNoCredits: a short balance queues nothing and takes
// nothing; a tester out of tester credits likewise.
func TestAutomationCopyNoCredits(t *testing.T) {
	b := automationHarness(t, 1)
	sam := b.sam(t)
	reader := b.contact(t, "reader@example.com")
	b.queue(t, 1, sam)
	if q := b.queue(t, 2, reader); q.Outcome != CopyNoCredits || q.ID != 0 {
		t.Errorf("short: %+v", q)
	}
	if c := b.copies(t); c["queued"] != 1 || b.balance(t) != 0 {
		t.Errorf("copies %v, balance %d", c, b.balance(t))
	}

	b.buy(t, 10)
	b.makeTester(t, 1, b.now.AddDate(0, 0, 10))
	if q := b.queue(t, 2, reader); q.Outcome != CopyTesterLimit || q.ID != 0 {
		t.Errorf("tester out of credits: %+v", q)
	}
	b.makeTester(t, 2, b.now.AddDate(0, 0, 10))
	if q := b.queue(t, 2, reader); q.Outcome != CopyQueued {
		t.Errorf("tester with a credit left: %+v", q)
	}
	if st := b.testerStatus(t); st.Used != 2 {
		t.Errorf("tester used %d", st.Used)
	}

	// Errors: another account's contact, or a campaign that isn't backing.
	if _, err := b.tryQueue(3, "00000000-0000-0000-0000-000000000000"); !errors.Is(err, ErrCopyContact) {
		t.Errorf("unknown contact: %v", err)
	}
	ctx := context.Background()
	err := pgx.BeginFunc(ctx, b.db, func(tx pgx.Tx) error {
		_, err := QueueCopy(ctx, tx, b.acc, b.campaign.ID, 4, sam, b.now)
		return err
	})
	if !errors.Is(err, ErrNotBacking) {
		t.Errorf("a campaign: %v", err)
	}
}

// TestAutomationCopyHolds: the daily limit, a pause, an unsubscribe and
// test mode apply to automation copies as to campaign copies.
func TestAutomationCopyHolds(t *testing.T) {
	b := automationHarness(t, 20)
	ctx := context.Background()
	p := b.pipeline(fastLimits)
	sam := b.sam(t)
	r1, r2 := b.contact(t, "r1@example.com"), b.contact(t, "r2@example.com")

	// The account's own limit of 1 a day, which campaign copies share.
	if _, err := b.db.Exec(ctx, `UPDATE accounts SET daily_send_limit = 1 WHERE id = $1`, b.acc); err != nil {
		t.Fatal(err)
	}
	b.queue(t, 1, sam)
	b.queue(t, 2, r1)
	b.send(t, p)
	if c := b.copies(t); c["sent"] != 1 || c["queued"] != 1 {
		t.Errorf("past the daily limit: %v", c)
	}
	// Waiting copies keep the queue row due.
	if runAt, _ := b.queueRow(t); runAt.After(b.now) {
		t.Errorf("held copy idled the campaign: due %v", runAt)
	}

	// A paused account sends nothing more.
	if _, err := b.db.Exec(ctx, `UPDATE accounts SET daily_send_limit = NULL, sending_paused_at = $2 WHERE id = $1`, b.acc, b.now); err != nil {
		t.Fatal(err)
	}
	b.send(t, p)
	if c := b.copies(t); c["sent"] != 1 {
		t.Errorf("paused: %v", c)
	}
	if _, err := b.db.Exec(ctx, `UPDATE accounts SET sending_paused_at = NULL WHERE id = $1`, b.acc); err != nil {
		t.Fatal(err)
	}
	b.send(t, p)
	if c := b.copies(t); c["sent"] != 2 {
		t.Errorf("unpaused: %v", c)
	}

	// A contact that unsubscribes after its copy was queued is skipped,
	// with the credit back.
	b.queue(t, 3, r2)
	before := b.balance(t)
	if _, err := b.db.Exec(ctx, `UPDATE contacts SET status = 'unsubscribed' WHERE id = $1`, r2); err != nil {
		t.Fatal(err)
	}
	b.send(t, p)
	if c := b.copies(t); c["skipped"] != 1 || b.balance(t) != before+1 {
		t.Errorf("unsubscribed: %v, balance %d from %d", c, b.balance(t), before)
	}

	// Test mode: a copy for anyone but a test address is skipped.
	b.testMode(t)
	b.testAddress(t, "r1@example.com", true)
	b.fake.Reset()
	b.queue(t, 4, sam)
	b.queue(t, 5, r1)
	b.send(t, p)
	if got := perAddress(b.fake.Sent()); len(got) != 1 || got["r1@example.com"] != 1 {
		t.Errorf("test mode sent to %v", got)
	}
	if c := b.copies(t); c["skipped"] != 2 {
		t.Errorf("test mode: %v", c)
	}
}

// TestAutomationCopyWaitedTooLong: a copy still queued 7 days after it was
// queued is skipped with its credit back, whether the account is held or
// the backing campaign paused.
func TestAutomationCopyWaitedTooLong(t *testing.T) {
	b := automationHarness(t, 10)
	ctx := context.Background()
	p := b.pipeline(fastLimits)
	if _, err := b.db.Exec(ctx, `UPDATE accounts SET sending_paused_at = $2 WHERE id = $1`, b.acc, b.now); err != nil {
		t.Fatal(err)
	}
	first := b.queue(t, 1, b.sam(t))
	b.now = b.now.Add(CopyMaxWait - time.Minute)
	reader := b.contact(t, "reader@example.com")
	b.queue(t, 2, reader)
	dispatch(t, p, &recorded{})
	if c := b.copies(t); c["queued"] != 2 {
		t.Fatalf("before 7 days: %v", c)
	}
	b.now = b.now.Add(time.Minute)
	dispatch(t, p, &recorded{})
	var status, why string
	if err := b.db.QueryRow(ctx, `SELECT status, error FROM campaign_recipients WHERE id = $1`, first.ID).Scan(&status, &why); err != nil {
		t.Fatal(err)
	}
	if status != "skipped" || !strings.HasPrefix(why, WaitedTooLong+":") {
		t.Errorf("first copy %s %q", status, why)
	}
	if c := b.copies(t); c["queued"] != 1 || b.balance(t) != 9 {
		t.Errorf("after 7 days: %v, balance %d", c, b.balance(t))
	}

	// A paused backing campaign's copies run out of time too.
	if _, err := b.db.Exec(ctx, `UPDATE campaigns SET status = 'paused' WHERE id = $1`, b.backing); err != nil {
		t.Fatal(err)
	}
	b.now = b.now.Add(CopyMaxWait)
	dispatch(t, p, &recorded{})
	if c := b.copies(t); c["skipped"] != 2 || b.balance(t) != 10 {
		t.Errorf("paused: %v, balance %d", c, b.balance(t))
	}
	// With nothing left it idles.
	if runAt, _ := b.queueRow(t); !runAt.Equal(b.now.Add(AutomationIdle)) {
		t.Errorf("paused and empty: due %v", runAt)
	}
}

// TestBackingCampaignsLeftOut: backing campaigns aren't campaigns to the
// customer: not listed, not found, not launched, stopped or suspended, and
// never sliced; a new account's launched campaigns don't count them.
func TestBackingCampaignsLeftOut(t *testing.T) {
	b := automationHarness(t, 1000)
	ctx := context.Background()
	// A brand new account: its campaigns would be sliced.
	if _, err := b.db.Exec(ctx, `UPDATE accounts SET created_at = $2, plan = 'paid' WHERE id = $1`, b.acc, b.now); err != nil {
		t.Fatal(err)
	}
	list, err := b.svc.Campaigns.List(ctx, b.acc, "", nil, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != b.campaign.ID {
		t.Errorf("listed %d", len(list))
	}
	if sending, _ := b.svc.Campaigns.List(ctx, b.acc, campaigns.StatusSending, nil, 50); len(sending) != 0 {
		t.Errorf("%d sending listed", len(sending))
	}
	if _, err := b.svc.Campaigns.Get(ctx, b.acc, b.backing); !errors.Is(err, campaigns.ErrNotFound) {
		t.Errorf("get: %v", err)
	}
	if _, err := b.svc.Stop(ctx, b.acc, b.backing); !errors.Is(err, campaigns.ErrNotFound) {
		t.Errorf("stop: %v", err)
	}
	if _, err := b.svc.Launch(ctx, b.acc, b.backing, "", nil); !errors.Is(err, campaigns.ErrNotFound) {
		t.Errorf("launch: %v", err)
	}
	if err := b.svc.Campaigns.Delete(ctx, b.acc, b.backing); !errors.Is(err, campaigns.ErrNotFound) {
		t.Errorf("delete: %v", err)
	}

	// 300 copies from a new account go out whole: no slice.
	if _, err := b.db.Exec(ctx, `
		INSERT INTO contacts (account_id, email, status, source)
		SELECT $1, 'new' || i || '@example.com', 'subscribed', 'api' FROM generate_series(1, 300) i`, b.acc); err != nil {
		t.Fatal(err)
	}
	rows, err := b.db.Query(ctx, `SELECT id FROM contacts WHERE account_id = $1 AND email LIKE 'new%' ORDER BY email`, b.acc)
	if err != nil {
		t.Fatal(err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	for i, id := range ids {
		b.queue(t, int64(100+i), id)
	}
	b.send(t, b.pipeline(fastLimits))
	var inSlice int
	var state *string
	_ = b.db.QueryRow(ctx, `SELECT (SELECT count(*) FROM campaign_recipients WHERE campaign_id = $1 AND in_slice), slice_state
		FROM campaigns WHERE id = $1`, b.backing).Scan(&inSlice, &state)
	if c := b.copies(t); c["sent"] != 300 || inSlice != 0 || state != nil {
		t.Errorf("copies %v, %d in a slice, state %v", c, inSlice, state)
	}
	// The account's own campaign is still its first, so it's sliced.
	if _, err := b.db.Exec(ctx, `
		INSERT INTO contacts (account_id, email, status, source)
		SELECT $1, 'more' || i || '@example.com', 'subscribed', 'api' FROM generate_series(1, 300) i`, b.acc); err != nil {
		t.Fatal(err)
	}
	if _, err := b.test(); err != nil {
		t.Fatal(err)
	}
	if _, err := b.launch(b.summary(t).Code); err != nil {
		t.Fatal(err)
	}
	if sl, _ := b.slice(t); sl == nil {
		t.Error("the first campaign after automation copies wasn't sliced")
	}

	// Suspending cancels the campaign but leaves the backing campaign to
	// its hold.
	if _, err := b.suspend(t, Automatic, "test"); err != nil {
		t.Fatal(err)
	}
	if s := b.backingStatus(t); s != campaigns.StatusSending {
		t.Errorf("backing campaign %s after a suspension", s)
	}
	if s := b.status(t); s != campaigns.StatusCancelled {
		t.Errorf("campaign %s after a suspension", s)
	}
}

// TestEndBackingCampaigns: ending an automation's backing campaigns skips
// their queued copies with the credits back and cancels them, once.
func TestEndBackingCampaigns(t *testing.T) {
	b := automationHarness(t, 10)
	ctx := context.Background()
	b.queue(t, 1, b.sam(t))
	var ended []string
	err := pgx.BeginFunc(ctx, b.db, func(tx pgx.Tx) error {
		var err error
		ended, err = EndBackingCampaigns(ctx, tx, b.acc, b.automation, "not sent: the automation was deleted", b.now)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(ended) != 1 || ended[0] != b.backing || b.backingStatus(t) != campaigns.StatusCancelled || b.balance(t) != 10 {
		t.Errorf("ended %v, status %s, balance %d", ended, b.backingStatus(t), b.balance(t))
	}
	if _, done := b.queueRow(t); !done {
		t.Error("queue row not done")
	}
	if _, err := b.tryQueue(2, b.sam(t)); !errors.Is(err, ErrNotBacking) {
		t.Errorf("queue after the end: %v", err)
	}
	err = pgx.BeginFunc(ctx, b.db, func(tx pgx.Tx) error {
		var err error
		ended, err = EndBackingCampaigns(ctx, tx, b.acc, b.automation, "again", b.now)
		return err
	})
	if err != nil || len(ended) != 0 {
		t.Errorf("again: %v, %v", ended, err)
	}
}

// sentCopies adds n of the backing campaign's copies, sent at at, for runs
// from+1 to from+n.
func (b *backed) sentCopies(t *testing.T, from int64, n int, at time.Time) {
	t.Helper()
	b.runs(t, from, n)
	if _, err := b.db.Exec(context.Background(), `
		INSERT INTO campaign_recipients (account_id, campaign_id, run_id, status, sent_at, message_id, created_at)
		SELECT $1, $2, $3 + i, 'sent', $4, 'auto-' || ($3 + i), $4 FROM generate_series(1, $5) i`,
		b.acc, b.backing, from, at, n); err != nil {
		t.Fatal(err)
	}
}

// bounced adds hard bounces, at at, on the copies of runs from+1 to from+n.
func (b *backed) bounced(t *testing.T, from int64, n int, at time.Time) {
	t.Helper()
	if _, err := b.db.Exec(context.Background(), `
		INSERT INTO send_events (event_key, account_id, campaign_id, recipient_id, message_id, kind, type, subtype, occurred_at)
		SELECT 'bounce-' || r.id, r.account_id, r.campaign_id, r.id, r.message_id, 'campaign', 'bounce', 'permanent/general', $4
		FROM campaign_recipients r WHERE r.campaign_id = $1 AND r.run_id > $2 AND r.run_id <= $2 + $3`,
		b.backing, from, n, at); err != nil {
		t.Fatal(err)
	}
}

// TestBackingCampaignHealth: a backing campaign is judged on its last 30
// days of copies, with the 500-copy minimum, and pauses its account again
// only on copies sent since it last did.
func TestBackingCampaignHealth(t *testing.T) {
	b := automationHarness(t, 10)
	// 1,000 copies 40 days ago, 10% of them bounced then: outside the
	// window. A campaign would be judged on all of them.
	b.sentCopies(t, 0, 1000, b.now.AddDate(0, 0, -40))
	b.bounced(t, 0, 100, b.now.AddDate(0, 0, -40))
	// 499 copies yesterday with 20 bounced: too few to judge.
	b.sentCopies(t, 1000, 499, b.now.AddDate(0, 0, -1))
	b.bounced(t, 1000, 20, b.now.Add(-time.Hour))
	if h := b.checkOn(t, b.backing); h.Pause != nil || h.Throttle != nil {
		t.Fatalf("judged on old copies or too few: %+v", h)
	}
	// One more: 500 copies, 4% bounced, over the 3% limit.
	b.sentCopies(t, 1499, 1, b.now.AddDate(0, 0, -1))
	h := b.checkOn(t, b.backing)
	if h.Pause == nil || h.Pause.CampaignID != b.backing || h.Pause.Rates.Sent != 500 || h.Pause.Rates.HardBounces != 20 ||
		!strings.Contains(h.Pause.Reason, "Welcome series: Bread") {
		t.Fatalf("pause %+v", h.Pause)
	}

	// Lifted: the same copies don't pause it again, nor throttle it.
	b.now = b.now.Add(time.Hour)
	b.unpause(t, "admin@mailgoose.app", b.now)
	if h := b.checkOn(t, b.backing); h.Pause != nil || h.Throttle != nil {
		t.Fatalf("paused again on the same copies: %+v", h)
	}
	// New copies, bad again: it pauses again.
	b.now = b.now.Add(time.Hour)
	b.sentCopies(t, 2000, 500, b.now.Add(-time.Minute))
	b.bounced(t, 2000, 16, b.now)
	if h := b.checkOn(t, b.backing); h.Pause == nil || h.Pause.Rates.Sent != 500 || h.Pause.Rates.HardBounces != 16 {
		t.Fatalf("new evidence: %+v", h.Pause)
	}
	// What CampaignRates reports is its last 30 days.
	r, err := CampaignRates(context.Background(), b.db, b.backing, b.now)
	if err != nil || r.Sent != 1000 || r.HardBounces != 36 {
		t.Errorf("rates %+v, %v", r, err)
	}
}
