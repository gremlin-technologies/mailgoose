package automations

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestLongestPath(t *testing.T) {
	cases := []struct {
		name, doc string
		want      PathStats
	}{
		{"no steps", `{}`, PathStats{}},
		{"a line", `{"steps":[{"id":"st_aaaaaa","type":"send_email"},{"id":"st_bbbbbb","type":"wait","amount":3,"unit":"hours"},
			{"id":"st_cccccc","type":"send_email"}]}`, PathStats{Steps: 3, Emails: 2, Wait: 3 * time.Hour}},
		// The no path waits longer, though the yes path has more steps.
		{"most waiting wins", `{"steps":[{"id":"st_aaaaaa","type":"branch",
			"yes":[{"id":"st_bbbbbb","type":"send_email"},{"id":"st_cccccc","type":"send_email"},{"id":"st_dddddd","type":"add_tag"}],
			"no":[{"id":"st_eeeeee","type":"wait","amount":1,"unit":"days"}]}]}`, PathStats{Steps: 2, Wait: 24 * time.Hour}},
		{"then most steps", `{"steps":[{"id":"st_aaaaaa","type":"branch",
			"yes":[{"id":"st_bbbbbb","type":"add_tag"},{"id":"st_cccccc","type":"add_tag"}],
			"no":[{"id":"st_dddddd","type":"send_email"}]}]}`, PathStats{Steps: 3}},
		{"an empty path counts", `{"steps":[{"id":"st_aaaaaa","type":"wait","amount":2,"unit":"minutes"},
			{"id":"st_bbbbbb","type":"branch","yes":[],"no":[]}]}`, PathStats{Steps: 2, Wait: 2 * time.Minute}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := mustParse(t, c.doc).LongestPath(); got != c.want {
				t.Errorf("got %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestRemovedSteps(t *testing.T) {
	old := mustParse(t, `{"steps":[{"id":"st_aaaaaa","type":"send_email"},{"id":"st_bbbbbb","type":"branch",
		"yes":[{"id":"st_cccccc","type":"send_email"}],"no":[{"id":"st_dddddd","type":"wait"}]}]}`)
	next := mustParse(t, `{"steps":[{"id":"st_dddddd","type":"wait"},{"id":"st_eeeeee","type":"send_email"}]}`)
	if got := RemovedSteps(old, next); !slices.Equal(got, []string{"st_aaaaaa", "st_bbbbbb", "st_cccccc"}) {
		t.Errorf("removed %v", got)
	}
	if got := RemovedSteps(nil, next); got == nil || len(got) != 0 {
		t.Errorf("from nothing: %#v", got)
	}
	if got := RemovedSteps(old, old); len(got) != 0 {
		t.Errorf("unchanged: %v", got)
	}
}

// liveAutomation makes an automation and publishes its draft as version 1,
// as turning it on does.
func (h *harness) liveAutomation(t *testing.T) *Automation {
	t.Helper()
	ctx := context.Background()
	a, err := h.svc.Create(ctx, h.acc, "Welcome", &Trigger{Type: TriggerSignedUp}, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.DB.Exec(ctx, `
		WITH v AS (INSERT INTO automation_versions (automation_id, version, definition, published_at) SELECT id, 1, draft, now() FROM automations WHERE id = $1)
		UPDATE automations SET status = 'active', live_version = 1, activated_at = now() WHERE id = $1`, a.ID); err != nil {
		t.Fatal(err)
	}
	a, err = h.svc.Get(ctx, h.acc, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestDiscardChanges(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()

	// A draft has nothing to go back to.
	d, err := h.svc.Create(ctx, h.acc, "Draft", &Trigger{Type: TriggerSignedUp}, false)
	if err != nil {
		t.Fatal(err)
	}
	var se *StatusError
	if _, err := h.svc.DiscardChanges(ctx, h.acc, d.ID); !errors.As(err, &se) || se.Status != StatusDraft {
		t.Errorf("draft: %v", err)
	}
	if _, err := h.svc.DiscardChanges(ctx, h.acc2, d.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("another account's: %v", err)
	}

	a := h.liveAutomation(t)
	if a.HasUnpublishedChanges() {
		t.Error("just published, yet changed")
	}
	// Nothing to discard leaves the draft_version alone.
	got, err := h.svc.DiscardChanges(ctx, h.acc, a.ID)
	if err != nil || got.DraftVersion != a.DraftVersion {
		t.Errorf("nothing to discard: %+v %v", got, err)
	}
	yes := true
	a, err = h.svc.Update(ctx, h.acc, a.ID, Update{Reentry: &yes})
	if err != nil || !a.HasUnpublishedChanges() {
		t.Fatalf("changed: %+v %v", a, err)
	}
	got, err = h.svc.DiscardChanges(ctx, h.acc, a.ID)
	if err != nil || got.Draft.Reentry || got.HasUnpublishedChanges() || got.DraftVersion != a.DraftVersion+1 {
		t.Errorf("discarded: %+v %v", got, err)
	}
}

func TestEndAndCountRuns(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	a := h.liveAutomation(t)
	if _, err := h.svc.DB.Exec(ctx, `
		INSERT INTO automation_runs (account_id, automation_id, version, status, step_id, started_at, ended_at)
		SELECT $1, $2, 1, x.status, x.step, now(), x.ended
		FROM (VALUES ('active', 'st_aaaaaa', NULL::timestamptz), ('active', 'st_aaaaaa', NULL), ('active', 'st_bbbbbb', NULL),
			('completed', 'st_aaaaaa', now())) x(status, step, ended)`, h.acc, a.ID); err != nil {
		t.Fatal(err)
	}
	count := func(steps []string) int {
		t.Helper()
		n, err := CountRuns(ctx, h.svc.DB, a.ID, steps)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if all, on, none := count(nil), count([]string{"st_aaaaaa"}), count([]string{}); all != 3 || on != 2 || none != 0 {
		t.Errorf("counted %d, %d, %d", all, on, none)
	}
	now := time.Date(2026, 12, 4, 13, 0, 0, 0, time.UTC)
	var ended int64
	err := pgx.BeginFunc(ctx, h.svc.DB, func(tx pgx.Tx) error {
		var err error
		ended, err = EndRuns(ctx, tx, a.ID, []string{"st_aaaaaa"}, EndStepRemoved, now)
		return err
	})
	if err != nil || ended != 2 {
		t.Fatalf("ended %d %v", ended, err)
	}
	if n := count(nil); n != 1 {
		t.Errorf("%d still active", n)
	}
	var exited int
	if err := h.svc.DB.QueryRow(ctx, `SELECT count(*) FROM automation_runs WHERE automation_id = $1 AND status = 'exited'
		AND end_reason = 'step_removed' AND ended_at = $2`, a.ID, now).Scan(&exited); err != nil || exited != 2 {
		t.Errorf("exited %d %v", exited, err)
	}
}
