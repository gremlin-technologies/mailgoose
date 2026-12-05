package automations

import (
	"context"
	"errors"
	"maps"
	"slices"
	"testing"
	"time"
)

// Reports and runs (MG-142).

// reportDoc sends an email (st_send01), then goes down Yes (add the tag,
// st_tagyes) or No (wait a day, st_wait01) on whether the contact has
// the tag (st_brnch1).
const reportDoc = `{"trigger":{"type":"tag_added","tag_id":"TAG_T"},"reentry":true,"steps":[
	{"id":"st_send01","type":"send_email"},
	{"id":"st_brnch1","type":"branch","condition":{"type":"has_tag","tag_id":"TAG_T"},
		"yes":[{"id":"st_tagyes","type":"add_tag","tag_id":"TAG_T"}],
		"no":[{"id":"st_wait01","type":"wait","amount":1,"unit":"days"}]}]}`

// seedRun inserts a run of automation a for the contact: status, the
// step it's on (or ""), started and ended so long before the harness's
// clock (ended < 0 for none), and its end reason (or "").
func (h *runnerHarness) seedRun(t *testing.T, a, contactID, status, step string, started, ended time.Duration, reason string) int64 {
	t.Helper()
	var stepID, endReason *string
	if step != "" {
		stepID = &step
	}
	if reason != "" {
		endReason = &reason
	}
	var endedAt *time.Time
	if ended >= 0 {
		e := h.clock.Add(-ended)
		endedAt = &e
	}
	var id int64
	if err := h.svc.DB.QueryRow(context.Background(), `
		INSERT INTO automation_runs (account_id, automation_id, contact_id, version, status, step_id, due_at, started_at, ended_at, end_reason)
		VALUES ($1, $2, $3, 1, $4, $5, CASE WHEN $4 = 'active' THEN $6::timestamptz END, $6, $7, $8) RETURNING id`,
		h.acc, a, contactID, status, stepID, h.clock.Add(-started), endedAt, endReason).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// seedStep records that a run carried out a step, with outcome ("" for
// unfinished).
func (h *runnerHarness) seedStep(t *testing.T, run int64, step, outcome string) {
	t.Helper()
	var out *string
	var finished *time.Time
	if outcome != "" {
		out, finished = &outcome, &h.clock
	}
	if _, err := h.svc.DB.Exec(context.Background(), `INSERT INTO automation_run_steps (run_id, step_id, started_at, finished_at, outcome)
		VALUES ($1, $2, $3, $4, $5)`, run, step, h.clock, finished, out); err != nil {
		t.Fatal(err)
	}
}

// backingFor gives automation a's send step a backing campaign.
func (h *runnerHarness) backingFor(t *testing.T, a, step string) string {
	t.Helper()
	var campaign string
	if err := h.svc.DB.QueryRow(context.Background(), `
		WITH c AS (INSERT INTO campaigns (account_id, name, all_contacts, status, launched_at, kind)
			VALUES ($1, 'Backing', false, 'sending', now(), 'automation') RETURNING id),
		s AS (INSERT INTO automation_send_steps (automation_id, step_id, campaign_id) SELECT $2, $3, id FROM c)
		SELECT id::text FROM c`, h.acc, a, step).Scan(&campaign); err != nil {
		t.Fatal(err)
	}
	return campaign
}

func exitedBy(pairs map[string]int) map[string]int {
	out := map[string]int{}
	for _, r := range EndReasons {
		out[r] = pairs[r]
	}
	return out
}

func TestReportCounts(t *testing.T) {
	h := newRunnerHarness(t)
	tag := h.tag(t, h.acc, "trial")
	a := h.automation(t, "Welcome", reportDoc, map[string]string{"TAG_T": tag})
	other := h.automation(t, "Other", reportDoc, map[string]string{"TAG_T": tag})
	campaign := h.backingFor(t, a, "st_send01")
	day := 24 * time.Hour

	// Waiting on the No path's wait, started 2 days ago.
	r1 := h.seedRun(t, a, h.contact(t, "subscribed"), RunActive, "st_wait01", 2*day, -1, "")
	h.seedStep(t, r1, "st_send01", OutcomeSent)
	h.seedStep(t, r1, "st_brnch1", OutcomeNo)
	h.seedStep(t, r1, "st_wait01", "")
	// Completed down the Yes path.
	r2 := h.seedRun(t, a, h.contact(t, "subscribed"), RunCompleted, "", 3*day, 2*day, "")
	h.seedStep(t, r2, "st_send01", OutcomeSent)
	h.seedStep(t, r2, "st_brnch1", OutcomeYes)
	h.seedStep(t, r2, "st_tagyes", OutcomeDone)
	// Unsubscribed, 40 days ago.
	r3 := h.seedRun(t, a, h.contact(t, "subscribed"), RunExited, "st_brnch1", 40*day, 39*day, EndContactUnsubscribed)
	h.seedStep(t, r3, "st_send01", OutcomeSent)
	// Taken out at the send step, 45 days ago.
	r4 := h.seedRun(t, a, h.contact(t, "subscribed"), RunExited, "st_send01", 45*day, 44*day, EndRemoved)
	h.seedStep(t, r4, "st_send01", OutcomeSkipped)
	// Just started: due at the send step, not carried out yet.
	h.seedRun(t, a, h.contact(t, "subscribed"), RunActive, "st_send01", 0, -1, "")
	// Another automation's run counts nowhere here.
	r6 := h.seedRun(t, other, h.contact(t, "subscribed"), RunActive, "st_wait01", day, -1, "")
	h.seedStep(t, r6, "st_send01", OutcomeSent)

	rep, err := h.svc.Report(context.Background(), h.acc, a)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Status != StatusActive || rep.LiveVersion == nil || *rep.LiveVersion != 1 || !rep.AsOf.Equal(h.clock) {
		t.Errorf("report: %+v", rep)
	}
	wantAll := RunCounts{Started: 5, Active: 2, Completed: 1, Exited: 2,
		ExitedBy: exitedBy(map[string]int{EndContactUnsubscribed: 1, EndRemoved: 1})}
	checkCounts(t, "all time", rep.AllTime, wantAll)
	checkCounts(t, "last 30 days", rep.Recent, RunCounts{Started: 3, Active: 2, Completed: 1, ExitedBy: exitedBy(nil)})

	yes, no := 1, 1
	want := []StepReport{
		{StepID: "st_send01", Type: StepSendEmail, Reached: 5, HereNow: 1, CampaignID: &campaign},
		{StepID: "st_brnch1", Type: StepBranch, Reached: 2, Yes: &yes, No: &no},
		{StepID: "st_tagyes", Type: StepAddTag, Reached: 1},
		{StepID: "st_wait01", Type: StepWait, Reached: 1, HereNow: 1},
	}
	if len(rep.Steps) != len(want) {
		t.Fatalf("steps: %+v", rep.Steps)
	}
	for i, w := range want {
		g := rep.Steps[i]
		if g.StepID != w.StepID || g.Type != w.Type || g.Reached != w.Reached || g.HereNow != w.HereNow ||
			!sameInt(g.Yes, w.Yes) || !sameInt(g.No, w.No) || !sameString(g.CampaignID, w.CampaignID) {
			t.Errorf("step %d = %+v, want %+v", i, g, w)
		}
	}

	// A draft never turned on: zeros, no steps.
	d, err := h.svc.Create(context.Background(), h.acc, "Draft", nil, false)
	if err != nil {
		t.Fatal(err)
	}

	// The list's summaries (MG-144) are the report's last 30 days started
	// and all time completed, for every automation asked for in one go;
	// one with no runs, or another account's, is left out.
	sums, err := h.svc.Summaries(context.Background(), h.acc, []string{a, other, d.ID})
	if err != nil {
		t.Fatal(err)
	}
	wantSums := map[string]Summary{a: {StartedRecent: 3, Completed: 1}, other: {StartedRecent: 1}}
	if !maps.Equal(sums, wantSums) {
		t.Errorf("summaries = %v, want %v", sums, wantSums)
	}
	if sums, err := h.svc.Summaries(context.Background(), h.acc2, []string{a}); err != nil || len(sums) != 0 {
		t.Errorf("other account's summaries = %v, %v", sums, err)
	}
	if sums, err := h.svc.Summaries(context.Background(), h.acc, nil); err != nil || len(sums) != 0 {
		t.Errorf("no ids: %v, %v", sums, err)
	}
	rep, err = h.svc.Report(context.Background(), h.acc, d.ID)
	if err != nil || rep.AllTime.Started != 0 || len(rep.Steps) != 0 || rep.LiveVersion != nil {
		t.Errorf("draft report: %+v %v", rep, err)
	}
	// Another account's automation isn't found.
	if _, err := h.svc.Report(context.Background(), h.acc2, a); !errors.Is(err, ErrNotFound) {
		t.Errorf("other account: %v", err)
	}
}

func checkCounts(t *testing.T, label string, got, want RunCounts) {
	t.Helper()
	if got.Started != want.Started || got.Active != want.Active || got.Completed != want.Completed || got.Exited != want.Exited {
		t.Errorf("%s: started %d active %d completed %d exited %d, want %d %d %d %d", label, got.Started, got.Active,
			got.Completed, got.Exited, want.Started, want.Active, want.Completed, want.Exited)
	}
	if !maps.Equal(got.ExitedBy, want.ExitedBy) {
		t.Errorf("%s: exited by %v, want %v", label, got.ExitedBy, want.ExitedBy)
	}
}

func sameInt(a, b *int) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

func sameString(a, b *string) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

// TestReportTenThousandRuns: the report over 10,000 runs (and 30,000
// steps, beside another automation's 2,000 runs) counts each right, and
// answers in well under a second.
func TestReportTenThousandRuns(t *testing.T) {
	if testing.Short() {
		t.Skip("seeds 10,000 runs")
	}
	h := newRunnerHarness(t)
	tag := h.tag(t, h.acc, "trial")
	a := h.automation(t, "Welcome", reportDoc, map[string]string{"TAG_T": tag})
	other := h.automation(t, "Other", reportDoc, map[string]string{"TAG_T": tag})
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := h.svc.DB.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO contacts (account_id, email, status, source)
		SELECT $1, 'p' || g || '@example.com', 'subscribed', 'manual' FROM generate_series(1, 10000) g`, h.acc)
	// By the contact's number mod 4: 0 active on the wait (the No path),
	// 1 completed down Yes, 2 exited unsubscribed at the if/else, 3
	// completed down Yes 60 days ago.
	exec(`INSERT INTO automation_runs (account_id, automation_id, contact_id, version, status, step_id, due_at, started_at, ended_at, end_reason)
		SELECT $1, $2, c.id, 1,
			(ARRAY['active', 'completed', 'exited', 'completed'])[n % 4 + 1],
			(ARRAY['st_wait01', NULL, 'st_brnch1', NULL])[n % 4 + 1],
			CASE WHEN n % 4 = 0 THEN $3::timestamptz END,
			CASE WHEN n % 4 = 3 THEN $3::timestamptz - interval '60 days' ELSE $3::timestamptz - interval '1 day' END,
			CASE WHEN n % 4 = 0 THEN NULL WHEN n % 4 = 3 THEN $3::timestamptz - interval '59 days' ELSE $3::timestamptz END,
			CASE WHEN n % 4 = 2 THEN 'contact_unsubscribed' END
		FROM (SELECT id, row_number() OVER (ORDER BY email) AS n FROM contacts WHERE account_id = $1) c`, h.acc, a, h.clock)
	exec(`INSERT INTO automation_run_steps (run_id, step_id, started_at, finished_at, outcome)
		SELECT r.id, s.step, $2, CASE WHEN s.outcome IS NOT NULL THEN $2::timestamptz END, s.outcome
		FROM automation_runs r CROSS JOIN LATERAL (VALUES
			('st_send01', 'sent'),
			('st_brnch1', CASE WHEN r.status = 'exited' THEN NULL WHEN r.status = 'active' THEN 'no' ELSE 'yes' END),
			(CASE WHEN r.status = 'active' THEN 'st_wait01' ELSE 'st_tagyes' END, CASE WHEN r.status = 'active' THEN NULL ELSE 'done' END)
		) s(step, outcome)
		WHERE r.automation_id = $1 AND (r.status <> 'exited' OR s.step = 'st_send01')`, a, h.clock)
	exec(`INSERT INTO automation_runs (account_id, automation_id, contact_id, version, status, started_at, ended_at)
		SELECT $1, $2, id, 1, 'completed', $3, $3 FROM contacts WHERE account_id = $1 ORDER BY email LIMIT 2000`, h.acc, other, h.clock)
	exec(`ANALYZE automation_runs, automation_run_steps`)

	var rep *Report
	best := time.Hour
	for range 3 {
		start := time.Now()
		r, err := h.svc.Report(ctx, h.acc, a)
		if err != nil {
			t.Fatal(err)
		}
		best = min(best, time.Since(start))
		rep = r
	}
	t.Logf("report over 10,000 runs: %v (best of 3)", best)

	checkCounts(t, "all time", rep.AllTime, RunCounts{Started: 10000, Active: 2500, Completed: 5000, Exited: 2500,
		ExitedBy: exitedBy(map[string]int{EndContactUnsubscribed: 2500})})
	checkCounts(t, "last 30 days", rep.Recent, RunCounts{Started: 7500, Active: 2500, Completed: 2500, Exited: 2500,
		ExitedBy: exitedBy(map[string]int{EndContactUnsubscribed: 2500})})
	got := map[string][4]int{}
	for _, s := range rep.Steps {
		yes, no := 0, 0
		if s.Yes != nil {
			yes, no = *s.Yes, *s.No
		}
		got[s.StepID] = [4]int{s.Reached, s.HereNow, yes, no}
	}
	want := map[string][4]int{
		"st_send01": {10000, 0, 0, 0},
		"st_brnch1": {7500, 0, 5000, 2500},
		"st_tagyes": {5000, 0, 0, 0},
		"st_wait01": {2500, 2500, 0, 0},
	}
	if !maps.Equal(got, want) {
		t.Errorf("steps = %v, want %v", got, want)
	}
	// Generous enough for a busy CI runner; the race detector slows the Go
	// side, not Postgres, but gets a looser bound all the same.
	limit := 300 * time.Millisecond
	if raceDetector {
		limit = 3 * time.Second
	}
	if best > limit {
		t.Errorf("the report took %v, want under %v", best, limit)
	}
}

func TestRunsList(t *testing.T) {
	h := newRunnerHarness(t)
	tag := h.tag(t, h.acc, "trial")
	a := h.automation(t, "Welcome", reportDoc, map[string]string{"TAG_T": tag})
	day := 24 * time.Hour
	gone := h.contact(t, "subscribed")
	var ids []int64
	for i := range 5 {
		ids = append(ids, h.seedRun(t, a, h.contact(t, "subscribed"), RunActive, "st_wait01", time.Duration(5-i)*day, -1, ""))
	}
	done := h.seedRun(t, a, gone, RunCompleted, "", day, 0, "")
	if _, err := h.svc.DB.Exec(context.Background(), `DELETE FROM contacts WHERE id = $1`, gone); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// Newest first, two at a time.
	var seen []int64
	var before int64
	for {
		page, err := h.svc.Runs(ctx, h.acc, a, "", before, 3)
		if err != nil {
			t.Fatal(err)
		}
		n := min(len(page), 2)
		for _, r := range page[:n] {
			seen = append(seen, r.ID)
		}
		if len(page) <= 2 {
			break
		}
		before = page[1].ID
	}
	want := append(slices.Clone(ids), done)
	slices.Reverse(want)
	if !slices.Equal(seen, want) {
		t.Errorf("pages = %v, want %v", seen, want)
	}

	completed, err := h.svc.Runs(ctx, h.acc, a, RunCompleted, 0, 10)
	if err != nil || len(completed) != 1 {
		t.Fatalf("completed: %v %v", completed, err)
	}
	if r := completed[0]; r.ID != done || r.ContactID != nil || r.ContactEmail != nil || r.StepID != nil || r.EndedAt == nil {
		t.Errorf("completed run of a deleted contact: %+v", r)
	}
	active, err := h.svc.Runs(ctx, h.acc, a, RunActive, 0, 10)
	if err != nil || len(active) != 5 || active[0].ContactEmail == nil || *active[0].StepID != "st_wait01" {
		t.Errorf("active: %v %v", active, err)
	}
	if _, err := h.svc.Runs(ctx, h.acc2, a, "", 0, 10); !errors.Is(err, ErrNotFound) {
		t.Errorf("other account: %v", err)
	}
}

func TestContactRuns(t *testing.T) {
	h := newRunnerHarness(t)
	tag := h.tag(t, h.acc, "trial")
	a := h.automation(t, "Welcome", reportDoc, map[string]string{"TAG_T": tag})
	b := h.automation(t, "Anniversary", reportDoc, map[string]string{"TAG_T": tag})
	old := h.automation(t, "Old news", reportDoc, map[string]string{"TAG_T": tag})
	c := h.contact(t, "subscribed")
	day := 24 * time.Hour

	// Welcome: an earlier completed run, then the active one, its newest.
	h.seedRun(t, a, c, RunCompleted, "", 10*day, 9*day, "")
	active := h.seedRun(t, a, c, RunActive, "st_wait01", day, -1, "")
	// Anniversary: exited 20 days ago, still recent.
	recent := h.seedRun(t, b, c, RunExited, "st_brnch1", 25*day, 20*day, EndRemoved)
	// Old news: ended 40 days ago, no longer listed.
	h.seedRun(t, old, c, RunCompleted, "", 45*day, 40*day, "")
	// Another contact's run isn't this one's.
	h.seedRun(t, a, h.contact(t, "subscribed"), RunActive, "st_send01", 0, -1, "")

	runs, err := h.svc.ContactRuns(context.Background(), h.acc, c)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 2 {
		t.Fatalf("runs: %+v", runs)
	}
	if r := runs[0]; r.AutomationName != "Anniversary" || r.ID != recent || r.Status != RunExited || *r.EndReason != EndRemoved {
		t.Errorf("first: %+v", r)
	}
	if r := runs[1]; r.AutomationName != "Welcome" || r.AutomationID != a || r.ID != active || r.Status != RunActive || *r.StepID != "st_wait01" {
		t.Errorf("second: %+v", r)
	}
	// A deleted automation's runs are left out.
	if _, err := h.svc.DB.Exec(context.Background(), `DELETE FROM automations WHERE id = $1`, b); err != nil {
		t.Fatal(err)
	}
	if runs, err := h.svc.ContactRuns(context.Background(), h.acc, c); err != nil || len(runs) != 1 || runs[0].AutomationID != a {
		t.Errorf("after deleting one: %+v %v", runs, err)
	}
}
