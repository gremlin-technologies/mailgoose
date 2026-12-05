package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Automation reports and runs (MG-142).

var seededRuns sync.Map // *testing.T -> run id

func testDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	db, ok := testDBs.Load(t)
	if !ok {
		t.Fatal("no test database")
	}
	return db.(*pgxpool.Pool)
}

// seedAutomationRun gives the test's automation a contact with a run in
// status (on step, when it isn't ""), written in the database as the
// runner would, and keeps its id for runPath.
func seedAutomationRun(t *testing.T, status, step string) int64 {
	t.Helper()
	id, _ := addedAutomations.Load(t)
	var stepID *string
	if step != "" {
		stepID = &step
	}
	var runID int64
	if err := testDB(t).QueryRow(context.Background(), `
		WITH c AS (INSERT INTO contacts (account_id, email, status, source)
			SELECT account_id, 'run' || (SELECT count(*) FROM contacts) || '@example.com', 'subscribed', 'manual' FROM automations WHERE id = $1
			RETURNING id, account_id)
		INSERT INTO automation_runs (account_id, automation_id, contact_id, version, status, step_id, due_at, started_at, ended_at)
		SELECT c.account_id, $1, c.id, 1, $2, $3, CASE WHEN $2 = 'active' THEN now() + interval '1 day' END, now(),
			CASE WHEN $2 = 'active' THEN NULL ELSE now() END FROM c RETURNING id`, id, status, stepID).Scan(&runID); err != nil {
		t.Fatal(err)
	}
	seededRuns.Store(t, runID)
	t.Cleanup(func() { seededRuns.Delete(t) })
	return runID
}

// runningAutomation is activeAutomation with one active run.
func runningAutomation(t *testing.T, h http.Handler) {
	t.Helper()
	activeAutomation(t, h)
	seedAutomationRun(t, "active", "st_aaaaaa")
}

// completedRun is activeAutomation with one completed run.
func completedRun(t *testing.T, h http.Handler) {
	t.Helper()
	activeAutomation(t, h)
	seedAutomationRun(t, "completed", "")
}

// runPath is a request about the test's seeded run (run 1 when none).
func runPath(method string) func(*testing.T) *http.Request {
	return func(t *testing.T) *http.Request {
		run := int64(1)
		if v, ok := seededRuns.Load(t); ok {
			run = v.(int64)
		}
		return automationSubPath(method, "/runs/"+strconv.FormatInt(run, 10), "")(t)
	}
}

// TestAutomationReportAndRuns: the report's numbers match seeded runs and
// copies, the runs list and remove work, and the contact's page lists its
// automations.
func TestAutomationReportAndRuns(t *testing.T) {
	s := fullKey(authServer)(t)
	h := s.Handler()
	liveAutomation(t, h)
	db := testDB(t)
	ctx := context.Background()
	aid, _ := addedAutomations.Load(t)
	var account, send01, send02 string
	if err := db.QueryRow(ctx, `
		SELECT a.account_id::text,
			(SELECT campaign_id::text FROM automation_send_steps WHERE automation_id = a.id AND step_id = 'st_send01'),
			(SELECT campaign_id::text FROM automation_send_steps WHERE automation_id = a.id AND step_id = 'st_send02')
		FROM automations a WHERE a.id = $1`, aid).Scan(&account, &send01, &send02); err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	// Five contacts, each with a run: 1 and 2 waiting after the first
	// email, 3 completed, 4 unsubscribed (40 days ago), 5 just started.
	contacts := make([]string, 5)
	runs := make([]int64, 5)
	for i := range contacts {
		if err := db.QueryRow(ctx, `INSERT INTO contacts (account_id, email, status, source) VALUES ($1, $2, 'subscribed', 'manual') RETURNING id`,
			account, "r"+strconv.Itoa(i+1)+"@example.com").Scan(&contacts[i]); err != nil {
			t.Fatal(err)
		}
	}
	type seed struct {
		status, step, reason string
		daysAgo              int
	}
	for i, sd := range []seed{{"active", "st_wait01", "", 1}, {"active", "st_wait01", "", 1}, {"completed", "", "", 3},
		{"exited", "st_wait01", "contact_unsubscribed", 40}, {"active", "st_send01", "", 0}} {
		var step, reason *string
		if sd.step != "" {
			step = &sd.step
		}
		if sd.reason != "" {
			reason = &sd.reason
		}
		if err := db.QueryRow(ctx, `
			INSERT INTO automation_runs (account_id, automation_id, contact_id, version, status, step_id, due_at, started_at, ended_at, end_reason)
			VALUES ($1, $2, $3, 1, $4, $5, CASE WHEN $4 = 'active' THEN now() + interval '1 day' END,
				now() - make_interval(days => $6), CASE WHEN $4 = 'active' THEN NULL ELSE now() END, $7) RETURNING id`,
			account, aid, contacts[i], sd.status, step, sd.daysAgo, reason).Scan(&runs[i]); err != nil {
			t.Fatal(err)
		}
	}
	// Steps: runs 1 to 4 sent the first email, 1, 2 and 3 waited, 3 sent
	// the second.
	for i, steps := range [][]string{{"st_send01:sent", "st_wait01:"}, {"st_send01:sent", "st_wait01:"},
		{"st_send01:sent", "st_wait01:done", "st_send02:sent"}, {"st_send01:sent"}} {
		for _, st := range steps {
			step, outcome := st[:9], st[10:]
			exec(`INSERT INTO automation_run_steps (run_id, step_id, started_at, finished_at, outcome)
				VALUES ($1, $2, now(), CASE WHEN $3 <> '' THEN now() END, nullif($3, ''))`, runs[i], step, outcome)
		}
	}
	// Copies: runs 1 to 4 on the first email, run 3 on the second. Run 1's
	// was delivered, opened and clicked; run 2's delivered and opened;
	// run 3's delivered and complained of; run 4's bounced, and it
	// unsubscribed.
	copyOf := map[int]int64{}
	for i := range 4 {
		var id int64
		if err := db.QueryRow(ctx, `INSERT INTO campaign_recipients (account_id, campaign_id, contact_id, run_id, status)
			VALUES ($1, $2, $3, $4, 'sent') RETURNING id`, account, send01, contacts[i], runs[i]).Scan(&id); err != nil {
			t.Fatal(err)
		}
		copyOf[i] = id
	}
	exec(`INSERT INTO campaign_recipients (account_id, campaign_id, contact_id, run_id, status) VALUES ($1, $2, $3, $4, 'sent')`,
		account, send02, contacts[2], runs[2])
	event := func(i int, typ, subtype string) {
		exec(`INSERT INTO send_events (event_key, account_id, campaign_id, recipient_id, message_id, kind, type, subtype, occurred_at)
			VALUES ($1, $2, $3, $4, 'm', 'campaign', $5, nullif($6, ''), now())`,
			typ+strconv.FormatInt(copyOf[i], 10), account, send01, copyOf[i], typ, subtype)
	}
	engage := func(i int, typ string) {
		exec(`INSERT INTO engagement_events (account_id, campaign_id, recipient_id, type, link, url)
			VALUES ($1, $2, $3, $4, CASE WHEN $4 = 'click' THEN 1 END, CASE WHEN $4 = 'click' THEN 'https://example.com/' END)`,
			account, send01, copyOf[i], typ)
	}
	event(0, "delivery", "")
	event(1, "delivery", "")
	event(2, "delivery", "")
	event(2, "complaint", "abuse")
	event(3, "bounce", "permanent/General")
	engage(0, "open")
	engage(0, "click")
	engage(1, "open")
	exec(`INSERT INTO unsubscribes (account_id, contact_id, campaign_id, source) VALUES ($1, $2, $3, 'link')`, account, contacts[3], send01)

	rec := do(t, h, bearer(automationSubPath(http.MethodGet, "/report", ""))(t))
	if rec.Code != http.StatusOK {
		t.Fatalf("report: %d %s", rec.Code, rec.Body)
	}
	var rep struct {
		Status     string         `json:"status"`
		All        map[string]any `json:"all_time"`
		Last30Days map[string]any `json:"last_30_days"`
		Steps      []struct {
			StepID  string `json:"step_id"`
			Reached int    `json:"reached"`
			HereNow int    `json:"here_now"`
			Report  *struct {
				Recipients   int `json:"recipients"`
				Delivered    int `json:"delivered"`
				Bounced      int `json:"bounced"`
				Complaints   int `json:"complaints"`
				Unsubscribes int `json:"unsubscribes"`
				Opens        struct {
					Unique int `json:"unique"`
				} `json:"opens"`
				Clicks struct {
					Unique int `json:"unique"`
				} `json:"clicks"`
			} `json:"report"`
		} `json:"steps"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &rep); err != nil {
		t.Fatal(err)
	}
	num := func(m map[string]any, k string) float64 { v, _ := m[k].(float64); return v }
	for k, want := range map[string]float64{"started": 5, "active": 3, "completed": 1, "exited": 1} {
		if got := num(rep.All, k); got != want {
			t.Errorf("all_time.%s = %v, want %v", k, got, want)
		}
	}
	if by, _ := rep.All["exited_by_reason"].(map[string]any); num(by, "contact_unsubscribed") != 1 || num(by, "removed") != 0 {
		t.Errorf("exited_by_reason: %v", by)
	}
	for k, want := range map[string]float64{"started": 4, "active": 3, "completed": 1, "exited": 0} {
		if got := num(rep.Last30Days, k); got != want {
			t.Errorf("last_30_days.%s = %v, want %v", k, got, want)
		}
	}
	if len(rep.Steps) != 3 {
		t.Fatalf("steps: %s", rec.Body)
	}
	if s := rep.Steps[0]; s.StepID != "st_send01" || s.Reached != 5 || s.HereNow != 1 || s.Report == nil {
		t.Errorf("st_send01: %+v", s)
	} else {
		r := s.Report
		for name, got := range map[string][2]int{"sent": {r.Recipients, 4}, "delivered": {r.Delivered, 3}, "opened": {r.Opens.Unique, 2},
			"clicked": {r.Clicks.Unique, 1}, "bounced": {r.Bounced, 1}, "unsubscribed": {r.Unsubscribes, 1}, "complained": {r.Complaints, 1}} {
			if got[0] != got[1] {
				t.Errorf("st_send01 %s = %d, want %d", name, got[0], got[1])
			}
		}
	}
	if s := rep.Steps[1]; s.StepID != "st_wait01" || s.Reached != 3 || s.HereNow != 2 || s.Report != nil {
		t.Errorf("st_wait01: %+v", s)
	}
	if s := rep.Steps[2]; s.StepID != "st_send02" || s.Reached != 1 || s.HereNow != 0 || s.Report == nil || s.Report.Recipients != 1 {
		t.Errorf("st_send02: %+v", s)
	}

	// The list carries the same headline numbers (MG-144).
	rec = do(t, h, bearer(request(http.MethodGet, "/v1/automations"))(t))
	var list struct {
		Data []struct {
			ID      string `json:"id"`
			Summary *struct {
				StartedLast30Days int `json:"started_last_30_days"`
				Completed         int `json:"completed"`
			} `json:"summary"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || rec.Code != http.StatusOK || len(list.Data) != 1 {
		t.Fatalf("list: %d %s", rec.Code, rec.Body)
	}
	if a := list.Data[0]; a.ID != aid || a.Summary == nil || a.Summary.StartedLast30Days != 4 || a.Summary.Completed != 1 {
		t.Errorf("list summary: %s", rec.Body)
	}

	// The runs, newest first, two to a page, and filtered.
	var page struct {
		Data []struct {
			ID     int64   `json:"id"`
			Email  *string `json:"email"`
			Status string  `json:"status"`
			StepID *string `json:"step_id"`
		} `json:"data"`
		NextCursor *string `json:"next_cursor"`
	}
	get := func(path string) {
		t.Helper()
		rec := do(t, h, bearer(automationSubPath(http.MethodGet, path, ""))(t))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
		}
		page.Data, page.NextCursor = nil, nil
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
	}
	get("/runs?limit=2")
	if len(page.Data) != 2 || page.Data[0].ID != runs[4] || page.Data[1].ID != runs[3] || page.NextCursor == nil {
		t.Fatalf("first page: %+v", page)
	}
	get("/runs?limit=2&cursor=" + *page.NextCursor)
	if len(page.Data) != 2 || page.Data[0].ID != runs[2] || *page.Data[0].Email != "r3@example.com" {
		t.Errorf("second page: %+v", page)
	}
	get("/runs?status=active")
	if len(page.Data) != 3 || page.NextCursor != nil {
		t.Errorf("active: %+v", page)
	}

	// Take run 1 out; it ends at once.
	rec = do(t, h, bearer(automationSubPath(http.MethodDelete, "/runs/"+strconv.FormatInt(runs[0], 10), ""))(t))
	if rec.Code != http.StatusOK {
		t.Fatalf("remove: %d %s", rec.Code, rec.Body)
	}
	var removed struct {
		Status    string  `json:"status"`
		EndReason *string `json:"end_reason"`
		EndedAt   *string `json:"ended_at"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &removed); err != nil || removed.Status != "exited" || removed.EndReason == nil ||
		*removed.EndReason != "removed" || removed.EndedAt == nil {
		t.Errorf("removed: %s", rec.Body)
	}
	get("/runs?status=active")
	if len(page.Data) != 2 {
		t.Errorf("active after removing: %+v", page)
	}
	if rec := do(t, h, bearer(automationSubPath(http.MethodDelete, "/runs/"+strconv.FormatInt(runs[2], 10), ""))(t)); rec.Code != http.StatusConflict {
		t.Errorf("remove a completed run: %d %s", rec.Code, rec.Body)
	}

	// The contact's page lists the automation and its run.
	rec = do(t, h, bearer(request(http.MethodGet, "/v1/contacts/"+contacts[1]))(t))
	var ct struct {
		Automations []struct {
			ID     string  `json:"id"`
			Name   string  `json:"name"`
			RunID  int64   `json:"run_id"`
			Status string  `json:"status"`
			StepID *string `json:"step_id"`
		} `json:"automations"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &ct); err != nil || rec.Code != http.StatusOK || len(ct.Automations) != 1 {
		t.Fatalf("contact: %d %s", rec.Code, rec.Body)
	}
	if a := ct.Automations[0]; a.ID != aid || a.Name != "Welcome" || a.RunID != runs[1] || a.Status != "active" || *a.StepID != "st_wait01" {
		t.Errorf("contact's automation: %+v", a)
	}
	// One unsubscribed 40 days ago, its run ended now: still listed.
	rec = do(t, h, bearer(request(http.MethodGet, "/v1/contacts/"+contacts[3]))(t))
	if err := json.Unmarshal(rec.Body.Bytes(), &ct); err != nil || len(ct.Automations) != 1 || ct.Automations[0].Status != "exited" {
		t.Errorf("exited contact: %s", rec.Body)
	}
}

// TestAutomationRunsDraftKey: a draft-scope key reads the report and the
// runs, but can't take a contact out.
func TestAutomationRunsDraftKey(t *testing.T) {
	s := draftKey(authServer)(t)
	h := s.Handler()
	runningAutomation(t, h)
	for _, path := range []string{"/report", "/runs"} {
		if rec := do(t, h, bearer(automationSubPath(http.MethodGet, path, ""))(t)); rec.Code != http.StatusOK {
			t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, bearer(runPath(http.MethodDelete))(t))
	if rec.Code != http.StatusForbidden {
		t.Errorf("remove: %d %s", rec.Code, rec.Body)
	}
}
