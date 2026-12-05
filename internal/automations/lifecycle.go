package automations

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Turning an automation on, publishing it, pausing it and resuming it
// (MG-139) are the sending package's, since they check and snapshot the
// send steps' emails as a launch does. What only needs the automation's
// own rows is here: locking one, the published emails, discarding the
// draft's changes and deleting.

// Why an automation is paused (Automation.PausedReason). An automation the
// owner paused has no reason.
const (
	// PausedSuspended is an automation paused because its account was
	// suspended (MG-65). Unsuspending doesn't resume it; the owner does.
	PausedSuspended = "suspended"
)

// Why a run ended, for the ones this package and the sending package end.
// MG-140's runner ends runs for the other reasons.
const (
	// EndStepRemoved is a run whose step a newly published version no
	// longer has.
	EndStepRemoved = "step_removed"
	// EndAutomationDeleted is a run of an automation that was deleted.
	EndAutomationDeleted = "automation_deleted"
)

var (
	// ErrNoChanges is a publish with nothing to publish: the draft is the
	// live version, and no send step's email changed since it was
	// published.
	ErrNoChanges = errors.New("automations: nothing to publish")
)

// StatusError is an action the automation's status doesn't allow, such as
// publishing a draft or turning on an active automation. Status is the
// automation's status; Action the action refused.
type StatusError struct {
	Status string
	Action string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("automations: can't %s an automation that's %s", e.Action, e.Status)
}

// PublishedSend is a send step of the live version and the email its
// backing campaign holds (MG-138), as published.
type PublishedSend struct {
	StepID     string
	CampaignID string
	// EmailID and EmailVersion are the email and version the backing
	// campaign holds.
	EmailID      string
	EmailVersion int
	// CurrentVersion is the email's version now; nil when it no longer
	// exists.
	CurrentVersion *int
}

// EmailChanged says whether the email was edited (or deleted) since it was
// published, so what's sent is no longer the email as it is now.
func (p PublishedSend) EmailChanged() bool {
	return p.CurrentVersion == nil || *p.CurrentVersion != p.EmailVersion
}

// HasUnpublishedChanges says whether the draft differs from the live
// version. A draft that was never turned on has no live version, and so no
// unpublished changes: all of it is unpublished.
func (a *Automation) HasUnpublishedChanges() bool {
	if a.Live == nil {
		return false
	}
	return !SameDefinition(a.Draft, a.Live)
}

// EmailsChanged says whether any live send step's email changed since it
// was published.
func (a *Automation) EmailsChanged() bool {
	for _, p := range a.Sends {
		if p.EmailChanged() {
			return true
		}
	}
	return false
}

// SameDefinition says whether two definitions are the same document.
func SameDefinition(x, y *Definition) bool {
	bx, errX := json.Marshal(x)
	by, errY := json.Marshal(y)
	return errX == nil && errY == nil && bytes.Equal(bx, by)
}

// loadSends fills in each automation's Sends: the live version's send
// steps that have a backing campaign, with the email each holds and its
// version now, in the live version's path order.
func loadSends(ctx context.Context, db querier, as ...*Automation) error {
	var ids []string
	for _, a := range as {
		a.Sends = nil
		if a.Live != nil {
			ids = append(ids, a.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := db.Query(ctx, `
		SELECT s.automation_id::text, s.step_id, s.campaign_id::text, c.launch->>'email_id', (c.launch->>'email_version')::int, e.version
		FROM automation_send_steps s JOIN campaigns c ON c.id = s.campaign_id
		LEFT JOIN emails e ON e.id::text = c.launch->>'email_id' AND e.account_id = c.account_id
		WHERE s.automation_id::text = ANY($1) AND c.launch IS NOT NULL`, ids)
	if err != nil {
		return err
	}
	byStep := map[string]map[string]PublishedSend{}
	for rows.Next() {
		var aid string
		var p PublishedSend
		if err := rows.Scan(&aid, &p.StepID, &p.CampaignID, &p.EmailID, &p.EmailVersion, &p.CurrentVersion); err != nil {
			rows.Close()
			return err
		}
		if byStep[aid] == nil {
			byStep[aid] = map[string]PublishedSend{}
		}
		byStep[aid][p.StepID] = p
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, a := range as {
		if a.Live == nil {
			continue
		}
		a.Live.Walk(func(s *Step) {
			if p, ok := byStep[a.ID][s.ID]; ok && s.Type == StepSendEmail {
				a.Sends = append(a.Sends, p)
			}
		})
	}
	return nil
}

// Lock reads one of the account's automations inside tx and locks its row
// until tx ends, with what Problems and Sends need. Turning an automation
// on, publishing, pausing, resuming and deleting take this lock first.
func Lock(ctx context.Context, tx pgx.Tx, accountID, id string) (*Automation, error) {
	if !uuidPattern.MatchString(id) {
		return nil, ErrNotFound
	}
	a, err := scan(tx.QueryRow(ctx, `SELECT `+columns+from+` WHERE a.account_id = $1 AND a.id = $2 FOR UPDATE OF a`, accountID, id))
	if err != nil {
		return nil, err
	}
	if err := loadRefs(ctx, tx, accountID, a); err != nil {
		return nil, err
	}
	return a, nil
}

// Reload reads the automation again inside tx, after a change.
func Reload(ctx context.Context, tx pgx.Tx, accountID, id string) (*Automation, error) {
	return get(ctx, tx, accountID, id)
}

// DiscardChanges sets an active or paused automation's draft back to its
// live version, counting a new draft_version. A draft that is the live
// version already is left as it is. A draft automation, never turned on,
// has nothing to go back to (*StatusError).
func (s *Service) DiscardChanges(ctx context.Context, accountID, id string) (*Automation, error) {
	var a *Automation
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		cur, err := Lock(ctx, tx, accountID, id)
		if err != nil {
			return err
		}
		if cur.Live == nil {
			return &StatusError{Status: cur.Status, Action: "discard the changes of"}
		}
		if !SameDefinition(cur.Draft, cur.Live) {
			raw, err := json.Marshal(cur.Live)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE automations SET draft = $2, draft_version = draft_version + 1, updated_at = $3 WHERE id = $1`,
				id, raw, s.now()); err != nil {
				return err
			}
		}
		a, err = get(ctx, tx, accountID, id)
		return err
	})
	return a, err
}

// DeleteTx deletes a draft or paused automation inside tx: its active runs
// end (automation_deleted) and are kept, and the automation and its
// versions go. An active one is refused (ErrActive): pause it first, so no
// run is mid-step. Its backing campaigns are the caller's to end first
// (sending.EndBackingCampaigns), since they belong to the send pipeline.
func DeleteTx(ctx context.Context, tx pgx.Tx, accountID, id string, now time.Time) error {
	if !uuidPattern.MatchString(id) {
		return ErrNotFound
	}
	var status string
	err := tx.QueryRow(ctx, `SELECT status FROM automations WHERE account_id = $1 AND id = $2 FOR UPDATE`, accountID, id).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if status == StatusActive {
		return ErrActive
	}
	if _, err := EndRuns(ctx, tx, id, nil, EndAutomationDeleted, now); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `DELETE FROM automations WHERE id = $1`, id)
	return err
}

// EndRuns ends an automation's active runs inside tx, as exited with
// reason: those on the steps given, or every one when steps is nil. It
// returns how many it ended.
func EndRuns(ctx context.Context, tx pgx.Tx, automationID string, steps []string, reason string, now time.Time) (int64, error) {
	q := `UPDATE automation_runs SET status = 'exited', end_reason = $2, ended_at = $3, due_at = NULL
		WHERE automation_id::text = $1 AND status = 'active'`
	args := []any{automationID, reason, now}
	if steps != nil {
		if len(steps) == 0 {
			return 0, nil
		}
		q += ` AND step_id = ANY($4)`
		args = append(args, steps)
	}
	tag, err := tx.Exec(ctx, q, args...)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// CountRuns counts an automation's active runs: those on the steps given,
// or every one when steps is nil.
func CountRuns(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, automationID string, steps []string) (int, error) {
	if steps != nil && len(steps) == 0 {
		return 0, nil
	}
	q := `SELECT count(*) FROM automation_runs WHERE automation_id::text = $1 AND status = 'active'`
	args := []any{automationID}
	if steps != nil {
		q += ` AND step_id = ANY($2)`
		args = append(args, steps)
	}
	var n int
	err := db.QueryRow(ctx, q, args...).Scan(&n)
	return n, err
}

// RemovedSteps lists the ids of the steps old has that next doesn't, in
// old's path order: the steps publishing next in place of old removes.
func RemovedSteps(old, next *Definition) []string {
	out := []string{}
	if old == nil {
		return out
	}
	keep := map[string]bool{}
	for _, id := range next.StepIDs() {
		keep[id] = true
	}
	for _, id := range old.StepIDs() {
		if !keep[id] {
			out = append(out, id)
		}
	}
	return out
}

// SendSteps lists the definition's send steps in path order (Walk order).
func (d *Definition) SendSteps() []*Step {
	var out []*Step
	d.Walk(func(s *Step) {
		if s.Type == StepSendEmail {
			out = append(out, s)
		}
	})
	return out
}

// Wait is how long a wait step waits; zero for any other step, or a wait
// with no amount yet.
func (s *Step) Wait() time.Duration {
	if s.Type != StepWait || s.Amount == nil {
		return 0
	}
	unit, ok := unitLength[s.Unit]
	if !ok {
		unit = unitLength[UnitDays]
	}
	return time.Duration(*s.Amount) * unit
}

// PathStats is what one way through an automation, from the trigger to the
// end of a path, holds.
type PathStats struct {
	// Steps counts the steps on it, the if/else steps it passes included.
	Steps int
	// Emails counts its send steps.
	Emails int
	// Wait is how long its wait steps wait in all.
	Wait time.Duration
}

// LongestPath is the way through the automation that takes longest: the
// most waiting, then the most steps, then the most emails. An automation
// with no steps has a zero one.
func (d *Definition) LongestPath() PathStats {
	var best PathStats
	longer := func(x, y PathStats) bool {
		if x.Wait != y.Wait {
			return x.Wait > y.Wait
		}
		if x.Steps != y.Steps {
			return x.Steps > y.Steps
		}
		return x.Emails > y.Emails
	}
	var walk func(steps []*Step, at PathStats)
	walk = func(steps []*Step, at PathStats) {
		for _, s := range steps {
			at.Steps++
			at.Wait += s.Wait()
			if s.Type == StepSendEmail {
				at.Emails++
			}
			if s.Type == StepBranch {
				walk(s.Yes, at)
				walk(s.No, at)
				return
			}
		}
		if longer(at, best) {
			best = at
		}
	}
	walk(d.Steps, PathStats{})
	return best
}
