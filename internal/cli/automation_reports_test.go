package cli

import (
	"bytes"
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// MG-142: an automation's report, its runs and taking a contact out,
// through the real API, and the automations on a contact's page.
func TestAutomationReportCommands(t *testing.T) {
	h := liveAPI(t)
	must := func(args ...string) string {
		t.Helper()
		if code := h.run(args...); code != ExitOK {
			t.Fatalf("%v: exit %d %s", args, code, h.errOut)
		}
		return h.out.String()
	}
	must("tags", "create", "vip")
	must("automation", "create", "Welcome", "--trigger", "tag_added", "--tag", "vip", "--json")
	aid := h.jsonOut(t)["id"].(string)
	v, _ := liveDBs.Load(t)
	db := v.(*pgxpool.Pool)
	ctx := context.Background()
	// Turned on in the database: wait a day, then an if/else on the tag.
	if _, err := db.Exec(ctx, `
		WITH d AS (SELECT jsonb_set(draft, '{steps}', '[{"id":"st_wait01","type":"wait","amount":1,"unit":"days"},
			{"id":"st_brnch1","type":"branch","condition":{"type":"has_tag","tag_id":null},"yes":[],"no":[]}]') AS def
			FROM automations WHERE id = $1),
		v AS (INSERT INTO automation_versions (automation_id, version, definition, published_at) SELECT $1, 1, def, now() FROM d)
		UPDATE automations SET draft = (SELECT def FROM d), status = 'active', live_version = 1, activated_at = now() WHERE id = $1`, aid); err != nil {
		t.Fatal(err)
	}
	// Pat is waiting; Lee went down No.
	runs := map[string]int64{}
	for _, c := range []struct{ email, status, step string }{{"pat@example.com", "active", "st_wait01"}, {"lee@example.com", "completed", ""}} {
		var step *string
		if c.step != "" {
			step = &c.step
		}
		var id int64
		if err := db.QueryRow(ctx, `
			WITH c AS (INSERT INTO contacts (account_id, email, status, source) SELECT account_id, $2, 'subscribed', 'manual'
				FROM automations WHERE id = $1 RETURNING id, account_id)
			INSERT INTO automation_runs (account_id, automation_id, contact_id, version, status, step_id, due_at, started_at, ended_at)
			SELECT account_id, $1, id, 1, $3, $4, CASE WHEN $3 = 'active' THEN now() + interval '1 day' END, now(),
				CASE WHEN $3 = 'active' THEN NULL ELSE now() END FROM c RETURNING id`, aid, c.email, c.status, step).Scan(&id); err != nil {
			t.Fatal(err)
		}
		runs[c.email] = id
	}
	if _, err := db.Exec(ctx, `INSERT INTO automation_run_steps (run_id, step_id, started_at, finished_at, outcome) VALUES
		($1, 'st_wait01', now(), NULL, NULL), ($2, 'st_wait01', now(), now(), 'done'), ($2, 'st_brnch1', now(), now(), 'no')`,
		runs["pat@example.com"], runs["lee@example.com"]); err != nil {
		t.Fatal(err)
	}

	out := must("automation", "report", "Welcome")
	for _, want := range []string{"Welcome (" + aid + "), active, live version 1.", "Started    2", "Active     1", "Completed  1",
		"st_wait01  wait", "st_brnch1  branch", "yes 0, no 1"} {
		if !strings.Contains(out, want) {
			t.Errorf("report lacks %q:\n%s", want, out)
		}
	}
	must("automation", "report", "Welcome", "--json")
	if r := h.jsonOut(t); r["all_time"].(map[string]any)["started"] != 2.0 || len(r["steps"].([]any)) != 2 {
		t.Errorf("report --json: %v", r)
	}

	out = must("automation", "runs", "Welcome")
	if !strings.Contains(out, "pat@example.com") || !strings.Contains(out, "lee@example.com") || !strings.Contains(out, "st_wait01") {
		t.Errorf("runs:\n%s", out)
	}
	must("automation", "runs", "Welcome", "--status", "active", "--json")
	if data := h.jsonOut(t)["data"].([]any); len(data) != 1 || data[0].(map[string]any)["email"] != "pat@example.com" {
		t.Errorf("runs --status active --json: %v", data)
	}
	if code := h.run("automation", "runs", "Welcome", "--status", "done"); code != ExitUsage {
		t.Errorf("bad status: exit %d", code)
	}

	// Pat's page lists the automation.
	if out := must("contacts", "get", "pat@example.com"); !strings.Contains(out, "Automations") ||
		!strings.Contains(out, "Welcome (active, on step st_wait01; run "+strconv.FormatInt(runs["pat@example.com"], 10)+")") {
		t.Errorf("contacts get:\n%s", out)
	}
	must("contacts", "get", "pat@example.com", "--json")
	if as, _ := h.jsonOut(t)["automations"].([]any); len(as) != 1 || as[0].(map[string]any)["id"] != aid {
		t.Errorf("contacts get --json: %v", as)
	}

	// Taking Pat out.
	pat := strconv.FormatInt(runs["pat@example.com"], 10)
	if code := h.run("automation", "runs", "remove", "Welcome", pat); code != ExitUsage {
		t.Errorf("remove without --yes: exit %d", code)
	}
	if code := h.run("automation", "runs", "remove", "Welcome", "first", "--yes"); code != ExitUsage {
		t.Errorf("remove a bad id: exit %d", code)
	}
	if out := must("automation", "runs", "remove", "Welcome", pat, "--yes"); out != "Took pat@example.com out of \"Welcome\" (run "+pat+").\n" {
		t.Errorf("remove: %q", out)
	}
	must("automation", "runs", "remove", "Welcome", pat, "--yes", "--json")
	if r := h.jsonOut(t); r["status"] != "exited" || r["end_reason"] != "removed" {
		t.Errorf("remove --json: %v", r)
	}
	if code := h.run("automation", "runs", "remove", "Welcome", strconv.FormatInt(runs["lee@example.com"], 10), "--yes"); code == ExitOK ||
		!strings.Contains(h.errOut.String(), "already ended") {
		t.Errorf("remove a completed run: exit %d %s", code, h.errOut)
	}
	must("automation", "runs", "Welcome", "--status", "active", "--json")
	if data := h.jsonOut(t)["data"].([]any); len(data) != 0 {
		t.Errorf("active after removing: %v", data)
	}
}

// TestPrintAutomationReport: a send step shows its email's numbers, and
// each reason runs exited for.
func TestPrintAutomationReport(t *testing.T) {
	var out bytes.Buffer
	a := &App{Stdout: &out}
	camp := "c1"
	rep := automationReport{AutomationID: "a1", Status: "paused",
		AllTime:    automationRunCounts{Started: 10, Completed: 7, Exited: 3, ExitedByReason: map[string]int{"removed": 1, "contact_bounced": 2}},
		Last30Days: automationRunCounts{Started: 4, Completed: 3, Exited: 1, ExitedByReason: map[string]int{"removed": 1}},
		Steps: []automationStepReport{
			{StepID: "st_send01", Type: "send_email", Reached: 10, CampaignID: &camp, Report: &campaignReport{Recipients: 9, Delivered: 8, Bounced: 2,
				Unsubscribes: 1, Opens: &struct {
					Unique int `json:"unique"`
				}{4}, Clicks: &struct {
					Unique int `json:"unique"`
					Total  int `json:"total"`
				}{2, 3}}},
			{StepID: "st_send02", Type: "send_email"},
		},
		AsOf: time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)}
	a.printAutomationReport("Welcome", rep)
	for _, want := range []string{"Welcome (a1), paused.", "contact_bounced  2         0", "removed          1         1",
		"sent 9, delivered 8 (88.9%), opened 4 (50.0%), clicked 2 (25.0%), bounced 2, unsubscribed 1, complaints 0",
		"st_send02  send_email  0        0         no email sent yet"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("lacks %q:\n%s", want, out.String())
		}
	}
}
