package sending

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/gremlin-technologies/mailgoose/internal/automations"
)

// TestRemoveAutomationRun (MG-142): taking a contact out while its copy
// is queued ends the run at once, skips the copy with its credit back and
// records the send step; once its copy is sent and it waits, the wait is
// left unfinished; a run taken out before is answered as it is, and one
// that ended otherwise is refused.
func TestRemoveAutomationRun(t *testing.T) {
	r := runningHarness(t, 10, sendWaitSend)
	ctx := context.Background()
	sam := r.automationSam(t)
	r.start(t, sam)
	if p := r.pass(t); p.CopiesQueued != 1 {
		t.Fatalf("pass %+v", p)
	}
	if b := r.balance(t); b != 9 {
		t.Fatalf("balance %d with the copy queued", b)
	}
	var runID int64
	if err := r.db.QueryRow(ctx, `SELECT id FROM automation_runs WHERE automation_id = $1 AND contact_id = $2`, r.automation, sam).
		Scan(&runID); err != nil {
		t.Fatal(err)
	}

	r.now = r.now.Add(time.Minute)
	run, err := r.svc.RemoveAutomationRun(ctx, r.acc, r.automation, runID)
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != automations.RunExited || run.EndReason == nil || *run.EndReason != automations.EndRemoved ||
		run.EndedAt == nil || !run.EndedAt.Equal(r.now) || run.CopyID != nil || run.StepID == nil || *run.StepID != "st_send01" {
		t.Errorf("removed run %+v", run)
	}
	if c := r.copyRows(t, sam); c["skipped"] != 1 || len(c) != 1 {
		t.Errorf("copies %v", c)
	}
	if b := r.balance(t); b != 10 {
		t.Errorf("balance %d, want the copy's credit back", b)
	}
	if got := r.steps(t, sam); !slices.Equal(got, []string{"st_send01:skipped:cancelled"}) {
		t.Errorf("steps %v", got)
	}
	// The runner leaves it, and the dispatcher sends nothing.
	r.now = r.now.Add(time.Hour)
	if p := r.pass(t); p.Busy() {
		t.Errorf("pass after removing %+v", p)
	}
	r.send(t)
	if got := r.campaignsSent(); len(got) != 0 {
		t.Errorf("sent %v", got)
	}

	// Again: answered as it is.
	again, err := r.svc.RemoveAutomationRun(ctx, r.acc, r.automation, runID)
	if err != nil || again.EndedAt == nil || !again.EndedAt.Equal(*run.EndedAt) {
		t.Errorf("again: %+v %v", again, err)
	}

	// A completed run can't be taken out.
	if _, err := r.db.Exec(ctx, `UPDATE automation_runs SET status = 'completed', end_reason = NULL, step_id = NULL WHERE id = $1`, runID); err != nil {
		t.Fatal(err)
	}
	var ended *automations.RunEndedError
	if _, err := r.svc.RemoveAutomationRun(ctx, r.acc, r.automation, runID); !errors.As(err, &ended) || ended.Status != automations.RunCompleted {
		t.Errorf("completed: %v", err)
	}
	if _, err := r.svc.RemoveAutomationRun(ctx, r.acc, r.automation, runID+1000); !errors.Is(err, automations.ErrRunNotFound) {
		t.Errorf("unknown run: %v", err)
	}
	if _, err := r.svc.RemoveAutomationRun(ctx, r.acc, "00000000-0000-4000-8000-000000000000", runID); !errors.Is(err, automations.ErrNotFound) {
		t.Errorf("unknown automation: %v", err)
	}
}

// TestRemoveAutomationRunWaiting: a run taken out while it waits, its copy
// sent, keeps its send step as sent and its wait unfinished, and nothing
// more is sent.
func TestRemoveAutomationRunWaiting(t *testing.T) {
	r := runningHarness(t, 10, sendWaitSend)
	ctx := context.Background()
	sam := r.automationSam(t)
	r.start(t, sam)
	r.pass(t)
	r.send(t)
	r.now = r.now.Add(time.Second)
	r.pass(t)
	if got := r.steps(t, sam); !slices.Equal(got, []string{"st_send01:sent:-", "st_wait01:-:-"}) {
		t.Fatalf("waiting: %v", got)
	}
	var runID int64
	if err := r.db.QueryRow(ctx, `SELECT id FROM automation_runs WHERE automation_id = $1 AND contact_id = $2`, r.automation, sam).
		Scan(&runID); err != nil {
		t.Fatal(err)
	}
	run, err := r.svc.RemoveAutomationRun(ctx, r.acc, r.automation, runID)
	if err != nil || run.Status != automations.RunExited || *run.StepID != "st_wait01" {
		t.Fatalf("removed: %+v %v", run, err)
	}
	r.now = r.now.Add(72 * time.Hour)
	if p := r.pass(t); p.Busy() {
		t.Errorf("pass after the wait %+v", p)
	}
	if got := r.steps(t, sam); !slices.Equal(got, []string{"st_send01:sent:-", "st_wait01:-:-"}) {
		t.Errorf("steps %v", got)
	}
	if c := r.copyRows(t, sam); c["sent"] != 1 || len(c) != 1 {
		t.Errorf("copies %v", c)
	}
}
