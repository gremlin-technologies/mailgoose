package automations

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Reports and runs (MG-142, docs/automations.md "Reports"): what an
// automation did, counted from automation_runs and automation_run_steps,
// and the runs themselves, listed, taken out one at a time, and listed on
// their contact's page. A send step's sending numbers are its backing
// campaign's report, which the API reads with the reports package's code.

// EndRemoved is a run whose contact was taken out of the automation by
// hand (DELETE /v1/automations/{id}/runs/{run}).
const EndRemoved = "removed"

// EndReasons are every reason a run can end early, in the order reports
// list them.
var EndReasons = []string{EndContactUnsubscribed, EndContactBounced, EndContactComplained, EndContactUnconfirmed,
	EndContactDeleted, EndRemoved, EndAutomationDeleted, EndStepRemoved, "waited_too_long"}

// ReportWindow is the report's recent window: the runs that started in it.
const ReportWindow = 30 * 24 * time.Hour

// RecentRuns is how long after it ended a run still shows on its
// contact's page.
const RecentRuns = 30 * 24 * time.Hour

var (
	// ErrRunNotFound means the automation has no run with that id.
	ErrRunNotFound = errors.New("automations: run not found")
)

// RunEndedError is taking out a run that has already ended, other than by
// being taken out.
type RunEndedError struct {
	Status    string
	EndReason *string
}

func (e *RunEndedError) Error() string {
	return fmt.Sprintf("automations: the run is %s", e.Status)
}

// RunCounts counts an automation's runs.
type RunCounts struct {
	// Started counts the runs; Active, Completed and Exited split them by
	// status, so they add up to Started.
	Started   int
	Active    int
	Completed int
	Exited    int
	// ExitedBy counts the exited runs by end reason, with every reason in
	// EndReasons present.
	ExitedBy map[string]int
}

func newRunCounts() RunCounts {
	c := RunCounts{ExitedBy: make(map[string]int, len(EndReasons))}
	for _, r := range EndReasons {
		c.ExitedBy[r] = 0
	}
	return c
}

func (c *RunCounts) add(status, reason string, n int) {
	c.Started += n
	switch status {
	case RunActive:
		c.Active += n
	case RunCompleted:
		c.Completed += n
	case RunExited:
		c.Exited += n
		c.ExitedBy[reason] += n
	}
}

// StepReport is one step of the live version, counted over every run of
// the automation, whichever version it was on (step ids are never
// reused).
type StepReport struct {
	StepID string
	Type   string
	// Reached counts the runs that got to the step: those that carried it
	// out (or are waiting on it), and those on it now but not yet started
	// on it.
	Reached int
	// HereNow counts the active runs on the step.
	HereNow int
	// Yes and No count an if/else's runs down each path; nil for any
	// other step.
	Yes, No *int
	// CampaignID is a send step's backing campaign, whose report has its
	// sending numbers; nil for any other step, and for a send step with
	// none.
	CampaignID *string
}

// Report is what an automation did.
type Report struct {
	AutomationID string
	Status       string
	LiveVersion  *int
	// AllTime counts every run; Recent the runs that started in the last
	// ReportWindow.
	AllTime RunCounts
	Recent  RunCounts
	// Steps are the live version's steps in path order (Walk order);
	// empty for a draft that was never turned on.
	Steps []StepReport
	AsOf  time.Time
}

// Report counts what one of the account's automations did. Every count
// is read from indexes on the automation's runs (automation_id first) and
// each run's steps (run_id first).
func (s *Service) Report(ctx context.Context, accountID, id string) (*Report, error) {
	a, err := s.Get(ctx, accountID, id)
	if err != nil {
		return nil, err
	}
	now := s.now()
	rep := &Report{AutomationID: a.ID, Status: a.Status, LiveVersion: a.LiveVersion, AllTime: newRunCounts(),
		Recent: newRunCounts(), Steps: []StepReport{}, AsOf: now}

	rows, err := s.DB.Query(ctx, `
		SELECT status, coalesce(end_reason, ''), count(*), count(*) FILTER (WHERE started_at >= $3)
		FROM automation_runs WHERE automation_id = $1 AND account_id = $2
		GROUP BY 1, 2`, a.ID, accountID, now.Add(-ReportWindow))
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var status, reason string
		var all, recent int
		if err := rows.Scan(&status, &reason, &all, &recent); err != nil {
			rows.Close()
			return nil, err
		}
		rep.AllTime.add(status, reason, all)
		rep.Recent.add(status, reason, recent)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if a.Live == nil {
		return rep, nil
	}

	type stepCount struct{ reached, here, yes, no int }
	counts := map[string]*stepCount{}
	at := func(id string) *stepCount {
		if counts[id] == nil {
			counts[id] = &stepCount{}
		}
		return counts[id]
	}
	// The steps runs carried out or wait on.
	rows, err = s.DB.Query(ctx, `
		SELECT rs.step_id, count(*), count(*) FILTER (WHERE rs.outcome = 'yes'), count(*) FILTER (WHERE rs.outcome = 'no')
		FROM automation_runs r JOIN automation_run_steps rs ON rs.run_id = r.id
		WHERE r.automation_id = $1 AND r.account_id = $2
		GROUP BY rs.step_id`, a.ID, accountID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id string
		var n, yes, no int
		if err := rows.Scan(&id, &n, &yes, &no); err != nil {
			rows.Close()
			return nil, err
		}
		c := at(id)
		c.reached, c.yes, c.no = n, yes, no
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// The active runs on each step, and those not yet started on it (due
	// to move on to it), who have reached it all the same.
	rows, err = s.DB.Query(ctx, `
		SELECT r.step_id, count(*),
			count(*) FILTER (WHERE NOT EXISTS (SELECT 1 FROM automation_run_steps rs WHERE rs.run_id = r.id AND rs.step_id = r.step_id))
		FROM automation_runs r
		WHERE r.automation_id = $1 AND r.account_id = $2 AND r.status = 'active' AND r.step_id IS NOT NULL
		GROUP BY r.step_id`, a.ID, accountID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id string
		var here, notStarted int
		if err := rows.Scan(&id, &here, &notStarted); err != nil {
			rows.Close()
			return nil, err
		}
		c := at(id)
		c.here = here
		c.reached += notStarted
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	campaigns := map[string]string{}
	rows, err = s.DB.Query(ctx, `SELECT step_id, campaign_id::text FROM automation_send_steps WHERE automation_id = $1`, a.ID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var step, campaign string
		if err := rows.Scan(&step, &campaign); err != nil {
			rows.Close()
			return nil, err
		}
		campaigns[step] = campaign
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	a.Live.Walk(func(st *Step) {
		sr := StepReport{StepID: st.ID, Type: st.Type}
		c := at(st.ID)
		sr.Reached, sr.HereNow = c.reached, c.here
		switch st.Type {
		case StepBranch:
			yes, no := c.yes, c.no
			sr.Yes, sr.No = &yes, &no
		case StepSendEmail:
			if id, ok := campaigns[st.ID]; ok {
				sr.CampaignID = &id
			}
		}
		rep.Steps = append(rep.Steps, sr)
	})
	return rep, nil
}

// Summary is an automation's headline numbers on the automations list
// (MG-144): the report's last 30 days started and all time completed.
type Summary struct {
	// StartedRecent counts the runs that started in the last
	// ReportWindow, as Report's Recent.Started does.
	StartedRecent int
	// Completed counts every run that completed, as Report's
	// AllTime.Completed does.
	Completed int
}

// Summaries counts the headline numbers of the account's automations with
// the given ids, in one query. An automation with no runs, or that isn't
// the account's, is left out of the map (its numbers are zero).
func (s *Service) Summaries(ctx context.Context, accountID string, ids []string) (map[string]Summary, error) {
	out := make(map[string]Summary, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.DB.Query(ctx, `
		SELECT automation_id::text, count(*) FILTER (WHERE started_at >= $3), count(*) FILTER (WHERE status = 'completed')
		FROM automation_runs WHERE account_id = $1 AND automation_id = ANY($2::uuid[])
		GROUP BY 1`, accountID, ids, s.now().Add(-ReportWindow))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var sum Summary
		if err := rows.Scan(&id, &sum.StartedRecent, &sum.Completed); err != nil {
			return nil, err
		}
		out[id] = sum
	}
	return out, rows.Err()
}

// Run is one contact's way through an automation, as the runs list and
// the contact's page show it.
type Run struct {
	ID           int64
	AutomationID string
	// ContactID and ContactEmail are the contact's; nil once it's deleted.
	ContactID    *string
	ContactEmail *string
	Status       string
	// StepID is the step an active run is on, or an exited one stopped
	// at; nil for a completed run.
	StepID    *string
	StartedAt time.Time
	EndedAt   *time.Time
	EndReason *string
	// CopyID is the copy an active run waits for at a send step.
	CopyID *int64
}

const runColumns = `r.id, r.automation_id::text, r.contact_id::text, c.email, r.status, r.step_id, r.started_at, r.ended_at,
	r.end_reason, r.copy_id`

const runFrom = ` FROM automation_runs r LEFT JOIN contacts c ON c.id = r.contact_id`

func scanRun(row pgx.Row) (*Run, error) {
	var r Run
	err := row.Scan(&r.ID, &r.AutomationID, &r.ContactID, &r.ContactEmail, &r.Status, &r.StepID, &r.StartedAt, &r.EndedAt,
		&r.EndReason, &r.CopyID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrRunNotFound
	}
	return &r, err
}

// Runs lists up to limit of an automation's runs, newest first, those
// with status only when status isn't empty, after the run before when
// it's above zero (the list goes on with runs older than it).
func (s *Service) Runs(ctx context.Context, accountID, automationID, status string, before int64, limit int) ([]*Run, error) {
	if !uuidPattern.MatchString(automationID) {
		return nil, ErrNotFound
	}
	var exists bool
	if err := s.DB.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM automations WHERE account_id = $1 AND id = $2)`,
		accountID, automationID).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrNotFound
	}
	q := `SELECT ` + runColumns + runFrom + ` WHERE r.automation_id = $1 AND r.account_id = $2`
	args := []any{automationID, accountID}
	if status != "" {
		args = append(args, status)
		q += fmt.Sprintf(` AND r.status = $%d`, len(args))
	}
	if before > 0 {
		args = append(args, before)
		q += fmt.Sprintf(` AND r.id < $%d`, len(args))
	}
	args = append(args, limit)
	q += fmt.Sprintf(` ORDER BY r.id DESC LIMIT $%d`, len(args))
	rows, err := s.DB.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Run
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// LockRun reads one of an automation's runs inside tx and locks it until
// tx ends, waiting for the runner if it's moving the run. ErrNotFound is
// an automation the account doesn't have; ErrRunNotFound a run it
// doesn't have.
func LockRun(ctx context.Context, tx pgx.Tx, accountID, automationID string, runID int64) (*Run, error) {
	if !uuidPattern.MatchString(automationID) {
		return nil, ErrNotFound
	}
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM automations WHERE account_id = $1 AND id = $2)`,
		accountID, automationID).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrNotFound
	}
	return scanRun(tx.QueryRow(ctx, `SELECT `+runColumns+runFrom+`
		WHERE r.id = $1 AND r.automation_id = $2 AND r.account_id = $3 FOR UPDATE OF r`, runID, automationID, accountID))
}

// RemoveRun ends r, an active run locked with LockRun, at once, as exited
// with EndRemoved. When it was waiting on a copy at a send step, c is that
// copy as it is now (the caller has skipped it if it was still queued):
// a copy that's done is recorded on the step, as when a run leaves a send
// step for any other reason; one already being sent leaves the step
// unfinished. It returns the run as it is now.
func RemoveRun(ctx context.Context, tx pgx.Tx, r *Run, c *Copy, now time.Time) (*Run, error) {
	if r.StepID != nil && c != nil {
		if sr := copyResult(*c); sr.outcome != "" {
			if _, err := tx.Exec(ctx, `UPDATE automation_run_steps SET finished_at = $3, outcome = $4, reason = $5, detail = $6
				WHERE run_id = $1 AND step_id = $2 AND outcome IS NULL`, r.ID, *r.StepID, now, sr.outcome, sr.reason, sr.detail); err != nil {
				return nil, err
			}
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE automation_runs SET status = 'exited', end_reason = $2, due_at = NULL, copy_id = NULL,
		ended_at = $3 WHERE id = $1`, r.ID, EndRemoved, now); err != nil {
		return nil, err
	}
	return scanRun(tx.QueryRow(ctx, `SELECT `+runColumns+runFrom+` WHERE r.id = $1`, r.ID))
}

// ContactRun is an automation a contact is in, or was in lately: its
// newest run there.
type ContactRun struct {
	AutomationName string
	Run
}

// ContactRuns lists the automations a contact of the account is in or
// was in lately: for each, its newest run, when that run is active or
// ended in the last RecentRuns. Runs of deleted automations are left out.
// They're in the automations' name order.
func (s *Service) ContactRuns(ctx context.Context, accountID, contactID string) ([]ContactRun, error) {
	now := s.now()
	rows, err := s.DB.Query(ctx, `
		SELECT a.name, `+runColumns+`
		FROM (SELECT DISTINCT ON (automation_id) * FROM automation_runs
			WHERE contact_id = $2 AND account_id = $1
			ORDER BY automation_id, id DESC) r
		JOIN automations a ON a.id = r.automation_id
		LEFT JOIN contacts c ON c.id = r.contact_id
		WHERE r.status = 'active' OR r.ended_at >= $3
		ORDER BY lower(a.name), a.id`, accountID, contactID, now.Add(-RecentRuns))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ContactRun{}
	for rows.Next() {
		var cr ContactRun
		if err := rows.Scan(&cr.AutomationName, &cr.ID, &cr.AutomationID, &cr.ContactID, &cr.ContactEmail,
			&cr.Status, &cr.StepID, &cr.StartedAt, &cr.EndedAt, &cr.EndReason, &cr.CopyID); err != nil {
			return nil, err
		}
		out = append(out, cr)
	}
	return out, rows.Err()
}
