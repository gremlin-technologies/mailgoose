package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gremlin-technologies/mailgoose/internal/automations"
	"github.com/gremlin-technologies/mailgoose/internal/mail"
	"github.com/gremlin-technologies/mailgoose/internal/sending"
	"github.com/gremlin-technologies/mailgoose/internal/unsubscribe"
)

// The agent guide's worked example (MG-148), end to end: the "Welcome
// series" built step by step through the API the CLI calls, tested,
// turned on with the person's code, then a contact tagged and the clock
// moved on, with the worker's runner and send pipeline doing the rest.

// batchQueue keeps the dispatcher's batches for the test to send.
type batchQueue struct {
	mu      sync.Mutex
	batches []sending.Batch
}

func (q *batchQueue) Enqueue(_ context.Context, b []sending.Batch) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.batches = append(q.batches, b...)
	return nil
}

func (q *batchQueue) take() []sending.Batch {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := q.batches
	q.batches = nil
	return out
}

// e2eClient calls the API with the test's key and decodes the answers.
type e2eClient struct {
	t *testing.T
	h http.Handler
}

// call sends body (JSON, or nothing when "") to path and decodes the
// answer into out, failing the test unless the status is want.
func (c e2eClient) call(method, path, body string, want int, out any) {
	c.t.Helper()
	req := request(method, path)
	if body != "" {
		req = jsonRequest(method, path, body)
	}
	rec := do(c.t, c.h, bearer(req)(c.t))
	if rec.Code != want {
		c.t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body)
	}
	if out != nil {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			c.t.Fatalf("%s %s: %v in %s", method, path, err, rec.Body)
		}
	}
}

// id posts body to path and returns the new thing's id.
func (c e2eClient) id(path, body string) string {
	c.t.Helper()
	var out struct {
		ID string `json:"id"`
	}
	c.call(http.MethodPost, path, body, http.StatusCreated, &out)
	return out.ID
}

// addStep adds a step to the automation's draft as it is now, and
// returns the step's id.
func (c e2eClient) addStep(automation, place, step string) string {
	c.t.Helper()
	var au struct {
		DraftVersion int `json:"draft_version"`
	}
	c.call(http.MethodGet, "/v1/automations/"+automation, "", http.StatusOK, &au)
	body := `{"draft_version":` + strconv.Itoa(au.DraftVersion) + place + `,"step":` + step + `}`
	var out struct {
		Step struct {
			ID string `json:"id"`
		} `json:"step"`
	}
	c.call(http.MethodPost, "/v1/automations/"+automation+"/steps", body, http.StatusCreated, &out)
	return out.Step.ID
}

// TestAutomationWelcomeSeriesEndToEnd builds the guide's welcome series
// (send, wait 2 days, if opened: yes sends a second email, no a
// reminder), tests it, turns it on with the code, tags a subscribed
// contact and moves the clock on: the welcome goes out, then after the
// wait the reminder (nothing was opened), each with the contact's name
// and company filled in, and the run completes.
func TestAutomationWelcomeSeriesEndToEnd(t *testing.T) {
	srv := authServer(t)
	h := srv.Handler()
	fullKey(func(*testing.T) *Server { return srv })(t)
	db := testDB(t)
	ctx := context.Background()
	c := e2eClient{t: t, h: h}
	v, _ := outboxes.Load(t)
	outbox := v.(*mail.Fake)

	// An account that can send: a From on a verified domain (set in the
	// database, since verifying takes DNS), a postal address and credits.
	var account string
	if err := db.QueryRow(ctx, `SELECT account_id FROM users WHERE email = 'key@example.com'`).Scan(&account); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`UPDATE accounts SET from_name = 'Pat''s Bakery', from_email = 'hello@patsbakery.com', postal_address = '12 Main St' WHERE id = $1`,
		`INSERT INTO domains (account_id, name, mail_from, created_at, check_until, status) VALUES ($1, 'patsbakery.com', 'bounce', now(), now(), 'verified')`,
		`INSERT INTO credit_transactions (account_id, type, amount, expires_at) VALUES ($1, 'purchase', 100, now() + interval '1 year')`,
	} {
		if _, err := db.Exec(ctx, q, account); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}

	// The guide's set-up: the tag, a contact field, a subscribed contact
	// and the three emails, each with merge tags.
	c.call(http.MethodPost, "/v1/tags", `{"name":"new-customer"}`, http.StatusCreated, nil)
	var tags struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	c.call(http.MethodGet, "/v1/tags?name=new-customer", "", http.StatusOK, &tags)
	if len(tags.Data) != 1 {
		t.Fatalf("tags %+v", tags)
	}
	tag := tags.Data[0].ID
	c.call(http.MethodPost, "/v1/contact-fields", `{"name":"Company"}`, http.StatusCreated, nil)
	sam := c.id("/v1/contacts", `{"email":"sam@patsbakery.com","first_name":"Sam","fields":{"company":"Acme Bakery"}}`)
	email := func(name, subject, text string) string {
		return c.id("/v1/emails", `{"name":"`+name+`","document":{"settings":{"subject":"`+subject+`"},"blocks":[
			{"type":"text","text":"`+text+`"}]}}`)
	}
	welcome := email("Welcome", "Welcome, {{first_name|friend}}",
		"Hi {{first_name|there}}, thanks for choosing us for {{company|your team}}.")
	tips := email("Getting started", "Three tips for {{company|your team}}", "Here are three tips, {{first_name|there}}.")
	reminder := email("Did you miss this?", "Did you miss this, {{first_name|friend}}?",
		"In case our welcome got buried, {{first_name|there}}: we're glad {{company|your team}} is here.")

	// Build it a step at a time.
	automation := c.id("/v1/automations", `{"name":"Welcome series","trigger":{"type":"tag_added","tag_id":"`+tag+`"}}`)
	send01 := c.addStep(automation, "", `{"type":"send_email","email_id":"`+welcome+`"}`)
	wait := c.addStep(automation, "", `{"type":"wait","amount":2,"unit":"days"}`)
	branch := c.addStep(automation, "", `{"type":"branch","condition":{"type":"opened","step_id":"`+send01+`"}}`)
	yes := c.addStep(automation, `,"path":"`+branch+`:yes"`, `{"type":"send_email","email_id":"`+tips+`"}`)
	no := c.addStep(automation, `,"path":"`+branch+`:no"`, `{"type":"send_email","email_id":"`+reminder+`"}`)
	var au struct {
		Problems []json.RawMessage `json:"problems"`
	}
	c.call(http.MethodGet, "/v1/automations/"+automation, "", http.StatusOK, &au)
	if len(au.Problems) != 0 {
		t.Fatalf("problems %s", au.Problems)
	}

	// Test it: each email once to the owner, in path order, nothing else.
	var tested struct {
		Sent  int `json:"sent"`
		Steps []struct {
			StepID string `json:"step_id"`
			Status string `json:"status"`
		} `json:"steps"`
	}
	c.call(http.MethodPost, "/v1/automations/"+automation+"/test", "", http.StatusOK, &tested)
	if tested.Sent != 3 || len(tested.Steps) != 3 || tested.Steps[0].StepID != send01 || tested.Steps[1].StepID != yes ||
		tested.Steps[2].StepID != no {
		t.Fatalf("test %+v", tested)
	}
	var subjects []string
	for _, s := range outbox.Sent() {
		subjects = append(subjects, s.Message.Subject)
	}
	if want := []string{"[Test] Welcome, friend", "[Test] Three tips for your team", "[Test] Did you miss this, friend?"}; !slices.Equal(subjects, want) {
		t.Errorf("test subjects %q, want %q", subjects, want)
	}
	outbox.Reset()

	// Turn it on: the summary and code first, then the code.
	rec := do(t, h, bearer(jsonRequest(http.MethodPost, "/v1/automations/"+automation+"/activate", ""))(t))
	if rec.Code != http.StatusConflict {
		t.Fatalf("summary: %d %s", rec.Code, rec.Body)
	}
	code := launchCode(t, rec)
	var summary struct {
		Error struct {
			Details struct {
				Summary struct {
					Emails      []json.RawMessage `json:"emails"`
					LongestPath struct {
						Steps, Emails int
						WaitMinutes   int `json:"wait_minutes"`
					} `json:"longest_path"`
				} `json:"summary"`
			} `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &summary); err != nil {
		t.Fatal(err)
	}
	if sum := summary.Error.Details.Summary; len(sum.Emails) != 3 || sum.LongestPath.Steps != 4 || sum.LongestPath.Emails != 2 ||
		sum.LongestPath.WaitMinutes != 2*24*60 {
		t.Errorf("summary %s", rec.Body)
	}
	var on struct {
		Automation struct {
			Status string `json:"status"`
		} `json:"automation"`
	}
	c.call(http.MethodPost, "/v1/automations/"+automation+"/activate", `{"confirm":"`+code+`"}`, http.StatusOK, &on)
	if on.Automation.Status != "active" {
		t.Fatalf("turned on %+v", on)
	}

	balance := func() int64 {
		t.Helper()
		sum, err := srv.Credits.Summary(ctx, account)
		if err != nil {
			t.Fatal(err)
		}
		return sum.Balance
	}
	before := balance()

	// The worker's runner and send pipeline, on the test's clock.
	now := time.Now().UTC()
	clock := func() time.Time { return now }
	runner := &automations.Service{DB: db, Now: clock, Copies: sending.AutomationCopies{}}
	pipeline := &sending.Pipeline{DB: db, Mail: outbox, Unsubscribe: &unsubscribe.Service{DB: db},
		BaseURL: "https://app.mailgoose.test/", Limits: testLimits, Now: clock}
	queue := &batchQueue{}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	pass := func() automations.Pass {
		t.Helper()
		p, err := runner.RunPass(ctx, quiet)
		if err != nil {
			t.Fatal(err)
		}
		if p.Failed != 0 {
			t.Fatalf("pass %+v", p)
		}
		return p
	}
	sendQueued := func() {
		t.Helper()
		if err := pipeline.Dispatch(ctx, queue); err != nil {
			t.Fatal(err)
		}
		for _, b := range queue.take() {
			if err := pipeline.HandleBatch(ctx, b, 1); err != nil {
				t.Fatal(err)
			}
		}
	}
	copies := func() []mail.Message {
		var out []mail.Message
		for _, s := range outbox.Sent() {
			if s.Message.Kind == mail.KindCampaign {
				out = append(out, s.Message)
			}
		}
		return out
	}

	// Tag the contact, as `tags add` does: the run starts and the welcome
	// goes out.
	c.call(http.MethodPost, "/v1/tags/"+tag+"/contacts", `{"contact_ids":["`+sam+`"]}`, http.StatusOK, nil)
	if p := pass(); p.RunsStarted != 1 || p.CopiesQueued != 1 {
		t.Fatalf("first pass %+v", p)
	}
	sendQueued()
	got := copies()
	if len(got) != 1 {
		t.Fatalf("%d copies after the tag", len(got))
	}
	first := got[0]
	if first.To.Email != "sam@patsbakery.com" || first.Subject != "Welcome, Sam" ||
		!strings.Contains(first.Text, "Hi Sam, thanks for choosing us for Acme Bakery.") ||
		!strings.Contains(first.HTML, "Acme Bakery") || !strings.Contains(first.Text, "12 Main St") {
		t.Errorf("welcome copy: subject %q, to %s\n%s", first.Subject, first.To.Email, first.Text)
	}
	now = now.Add(time.Second)
	if p := pass(); p.CopiesDone != 1 {
		t.Errorf("after the welcome %+v", p)
	}

	// Nothing more during the wait.
	now = now.Add(47 * time.Hour)
	pass()
	sendQueued()
	if n := len(copies()); n != 1 {
		t.Fatalf("%d copies before the wait is over", n)
	}

	// After 2 days: not opened, so the No path's reminder.
	now = now.Add(time.Hour + time.Second)
	if p := pass(); p.CopiesQueued != 1 {
		t.Errorf("after the wait %+v", p)
	}
	sendQueued()
	got = copies()
	if len(got) != 2 {
		t.Fatalf("%d copies after the wait", len(got))
	}
	second := got[1]
	if second.To.Email != "sam@patsbakery.com" || second.Subject != "Did you miss this, Sam?" ||
		!strings.Contains(second.Text, "In case our welcome got buried, Sam: we're glad Acme Bakery is here.") {
		t.Errorf("reminder copy: subject %q\n%s", second.Subject, second.Text)
	}
	now = now.Add(time.Second)
	if p := pass(); p.RunsCompleted != 1 {
		t.Errorf("last pass %+v", p)
	}

	// The report and the runs list say so.
	var report struct {
		AllTime struct {
			Started, Active, Completed int
		} `json:"all_time"`
		Steps []struct {
			StepID  string `json:"step_id"`
			Reached int    `json:"reached"`
			Yes     *int   `json:"yes"`
			No      *int   `json:"no"`
		} `json:"steps"`
	}
	c.call(http.MethodGet, "/v1/automations/"+automation+"/report", "", http.StatusOK, &report)
	if report.AllTime.Started != 1 || report.AllTime.Active != 0 || report.AllTime.Completed != 1 {
		t.Errorf("report %+v", report.AllTime)
	}
	reached := map[string]int{}
	for _, s := range report.Steps {
		reached[s.StepID] = s.Reached
		if s.StepID == branch && (s.Yes == nil || *s.Yes != 0 || s.No == nil || *s.No != 1) {
			t.Errorf("if/else %+v", s)
		}
	}
	if want := map[string]int{send01: 1, wait: 1, branch: 1, yes: 0, no: 1}; !maps.Equal(reached, want) {
		t.Errorf("reached %v, want %v", reached, want)
	}
	var runs struct {
		Data []struct {
			Status    string  `json:"status"`
			EndReason *string `json:"end_reason"`
		} `json:"data"`
	}
	c.call(http.MethodGet, "/v1/automations/"+automation+"/runs", "", http.StatusOK, &runs)
	if len(runs.Data) != 1 || runs.Data[0].Status != automations.RunCompleted {
		t.Errorf("runs %+v", runs)
	}
	if b := balance(); b != before-2 {
		t.Errorf("balance %d after two copies, from %d", b, before)
	}
}
