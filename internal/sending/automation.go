package sending

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/gremlin-technologies/mailgoose/internal/campaigns"
	"github.com/gremlin-technologies/mailgoose/internal/credits"
	"github.com/gremlin-technologies/mailgoose/internal/emails"
	"github.com/gremlin-technologies/mailgoose/internal/mail"
	"github.com/gremlin-technologies/mailgoose/internal/tester"
)

// Automation copies (MG-138, docs/automations.md "Copies go through the
// campaign send pipeline").
//
// Each send step of a published automation has a backing campaign: a
// campaigns row of kind 'automation' holding the step's copy of its email
// in launch, as a launched campaign holds its email, with a send_queue row.
// A copy for a run is a campaign_recipients row on it with the run's id,
// queued by QueueCopy, which takes its credit and has the dispatcher look
// at the campaign on its next tick. From there the copy is a campaign copy
// like any other: the account's daily limit and ramp, the free plan's and
// the platform's daily caps, the send rate, every hold (accountHalted),
// suppression and CanReceive at the claim, test mode, the footer,
// unsubscribe links, merge tags, tracking, and SES events and the health
// checks on them.
//
// What differs:
//
//   - A backing campaign never finishes. With nothing left on its way, the
//     dispatcher moves its queue row's run_at AutomationIdle ahead instead
//     of ending it, and QueueCopy brings it back to now.
//   - A copy still queued CopyMaxWait after it was queued is skipped with
//     its credit back (WaitedTooLong), so nobody gets a welcome email weeks
//     late. That holds while the backing campaign is paused too.
//   - First-send slicing (MG-62) never applies, and the per-campaign pause
//     and throttle checks look at the last 30 days of copies (checkCampaign).
//   - The campaigns package, and so every campaign endpoint, list, count,
//     launch, schedule, cancel and stop, only sees kind 'campaign'. Reports
//     (the reports package) read a backing campaign by its id.

// Automation copy settings.
const (
	// CopyMaxWait is how long an automation copy may stay queued before
	// the dispatcher skips it (WaitedTooLong).
	CopyMaxWait = 7 * 24 * time.Hour
	// AutomationIdle is how far ahead the dispatcher moves a backing
	// campaign's queue row when nothing of it is on its way. QueueCopy
	// brings the row back to now, so this only sets how often an idle one
	// is looked at.
	AutomationIdle = time.Hour
	// WaitedTooLong starts the error of a copy skipped because it waited
	// more than CopyMaxWait to go out, so the runner (MG-140) can tell it
	// from other skips.
	WaitedTooLong = "waited_too_long"
)

// What QueueCopy did, in QueuedCopy.Outcome.
const (
	// CopyQueued is a copy queued now, with its credit taken.
	CopyQueued = "queued"
	// CopyAlreadyQueued is a run whose copy was queued before: nothing was
	// queued or taken again. Status says where that copy is.
	CopyAlreadyQueued = "already_queued"
	// CopyNoCredits is a copy not queued because the account's balance is
	// short. Nothing was written.
	CopyNoCredits = "no_credits"
	// CopyTesterLimit is a copy not queued because the tester account
	// (MG-86) has no tester credits left. Nothing was written.
	CopyTesterLimit = "tester_limit"
)

var (
	// ErrNotBacking is a campaign that isn't one of the account's backing
	// campaigns still sending copies: not of kind 'automation', another
	// account's, or ended (EndBackingCampaigns).
	ErrNotBacking = errors.New("sending: not a backing campaign of the account that's still in use")
	// ErrCopyContact is a contact that isn't one of the account's.
	ErrCopyContact = errors.New("sending: the contact isn't one of the account's")
	// ErrNoAutomation is an automation that isn't one of the account's.
	ErrNoAutomation = errors.New("sending: the automation isn't one of the account's")
)

// QueuedCopy is what QueueCopy did.
type QueuedCopy struct {
	// Outcome is CopyQueued, CopyAlreadyQueued, CopyNoCredits or
	// CopyTesterLimit.
	Outcome string
	// ID is the copy's campaign_recipients row; 0 when none was queued.
	ID int64
	// Status is the copy's status (queued, sending, sent, skipped or
	// failed); empty when none was queued.
	Status string
}

// QueueCopy queues one automation copy, inside tx: the run's copy for the
// contact on the step's backing campaign. It writes the copy's
// campaign_recipients row, takes one credit for it (credits.Debit, a
// reserve under the campaign's credit reference, as a launch reserves its
// recipients'), and moves the campaign's send_queue row to now so the
// dispatcher picks the copy up on its next tick.
//
// It's idempotent on (campaign, run): a run whose copy was queued before
// gets CopyAlreadyQueued with that copy, and nothing more is taken. When
// the balance is short it reports CopyNoCredits, and a tester account out
// of tester credits CopyTesterLimit, writing nothing. Holds (a pause, a
// suspension, an ended tester period, the contact limit) don't stop a copy
// being queued: it waits in the pipeline as a campaign copy does, until
// CopyMaxWait.
//
// The queue row is locked first, as the dispatcher locks it, so queuing
// and dispatching the same campaign take their turns.
func QueueCopy(ctx context.Context, tx pgx.Tx, accountID, campaignID string, runID int64, contactID string, now time.Time) (*QueuedCopy, error) {
	var queueID int64
	err := tx.QueryRow(ctx, `
		SELECT q.id FROM send_queue q JOIN campaigns c ON c.id = q.campaign_id
		WHERE q.campaign_id::text = $1 AND c.account_id = $2 AND c.kind = 'automation' AND q.done_at IS NULL
		FOR UPDATE OF q`, campaignID, accountID).Scan(&queueID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotBacking
	}
	if err != nil {
		return nil, err
	}
	out := &QueuedCopy{}
	err = tx.QueryRow(ctx, `SELECT id, status FROM campaign_recipients WHERE campaign_id = $1 AND run_id = $2`,
		campaignID, runID).Scan(&out.ID, &out.Status)
	if err == nil {
		out.Outcome = CopyAlreadyQueued
		return out, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	var email string
	err = tx.QueryRow(ctx, `SELECT email FROM contacts WHERE id::text = $1 AND account_id = $2`, contactID, accountID).Scan(&email)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrCopyContact
	}
	if err != nil {
		return nil, err
	}
	simulated := mail.IsSimulator(email)
	// A tester's copies use tester credits as its campaign copies do; an
	// ended tester's copy is queued and held, as its campaigns' are.
	st, err := tester.Load(ctx, tx, accountID, now, true)
	if err != nil {
		return nil, err
	}
	if st != nil && !st.Ended && !simulated && st.Left < 1 {
		return &QueuedCopy{Outcome: CopyTesterLimit}, nil
	}
	if _, err := credits.Debit(ctx, tx, accountID, credits.TypeReserve, 1, creditsRef(campaignID), now); errors.Is(err, credits.ErrInsufficientCredits) {
		return &QueuedCopy{Outcome: CopyNoCredits}, nil
	} else if err != nil {
		return nil, err
	}
	if err := tx.QueryRow(ctx, `
		INSERT INTO campaign_recipients (account_id, campaign_id, contact_id, run_id, simulated, created_at)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`,
		accountID, campaignID, contactID, runID, simulated, now).Scan(&out.ID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE send_queue SET run_at = least(run_at, $2) WHERE id = $1`, queueID, now); err != nil {
		return nil, err
	}
	out.Outcome, out.Status = CopyQueued, "queued"
	return out, nil
}

// skipWaitedTooLong skips a backing campaign's copies queued CopyMaxWait or
// more ago and gives their credits back, inside the dispatcher's
// transaction. A copy already in a batch is skipped too: its claim then
// finds it no longer queued and leaves it.
func (p *Pipeline) skipWaitedTooLong(ctx context.Context, tx pgx.Tx, accountID, campaignID string, now time.Time) error {
	tag, err := tx.Exec(ctx, `
		UPDATE campaign_recipients SET status = 'skipped', error = $3
		WHERE campaign_id = $1 AND status = 'queued' AND created_at <= $2`,
		campaignID, now.Add(-CopyMaxWait), WaitedTooLong+": not sent, as it waited more than 7 days to go out")
	if err != nil {
		return err
	}
	if n := tag.RowsAffected(); n > 0 {
		if _, err := credits.Release(ctx, tx, accountID, creditsRef(campaignID), n, now); err != nil {
			return err
		}
		p.log().InfoContext(ctx, "automation copies waited too long and were skipped", "campaign_id", campaignID, "copies", n)
	}
	return nil
}

// idle moves a backing campaign's queue row AutomationIdle ahead when none
// of its copies is queued or being sent, inside the dispatcher's
// transaction, so an idle one isn't looked at on every tick. One with
// copies waiting (held, out of daily room, or in a batch) stays due, as a
// campaign's row does.
func (p *Pipeline) idle(ctx context.Context, tx pgx.Tx, rowID int64, campaignID string, now time.Time) error {
	_, err := tx.Exec(ctx, `
		UPDATE send_queue SET run_at = $3 WHERE id = $1
			AND NOT EXISTS (SELECT 1 FROM campaign_recipients WHERE campaign_id = $2 AND status IN ('queued', 'sending'))`,
		rowID, campaignID, now.Add(AutomationIdle))
	return err
}

// BackingStep is an automation send step to make or refresh a backing
// campaign for.
type BackingStep struct {
	AutomationID string
	StepID       string
	// Name is the backing campaign's name, which pause and throttle
	// notices quote, such as "Welcome series: Welcome".
	Name     string
	EmailID  string
	Tracking bool
}

// Backing is a send step's backing campaign.
type Backing struct {
	CampaignID string
	// Created is true when it was made now, false when the step had one
	// and its copy of the email was replaced.
	Created bool
	// EmailVersion is the version of the email it now holds.
	EmailVersion int
}

// BackingCampaign makes the backing campaign of an automation's send step,
// inside tx, or, when the step has one, puts the email as it is now into
// it, so that turning an automation on and publishing it (MG-139) fix each
// step's email as a launch does. The email is compiled as Prepare compiles
// a campaign's, and a *NotReadyError lists what stops that (no_email when
// it's gone); the email check and the link check are the caller's, as a
// launch runs them. The automation must be the account's
// (ErrNoAutomation).
//
// A new backing campaign is sending, launched now, with an idle queue row;
// one the step had keeps its status, so pausing and resuming it are the
// caller's (status paused or sending). Its name, email and tracking are
// set every time.
func (s *Service) BackingCampaign(ctx context.Context, tx pgx.Tx, accountID string, step BackingStep) (*Backing, error) {
	name := strings.TrimSpace(step.Name)
	if name == "" || step.StepID == "" {
		return nil, errors.New("sending: a backing campaign needs a name and a step")
	}
	var one int
	err := tx.QueryRow(ctx, `SELECT 1 FROM automations WHERE id::text = $1 AND account_id = $2`, step.AutomationID, accountID).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNoAutomation
	}
	if err != nil {
		return nil, err
	}
	e, err := s.Emails.Get(ctx, accountID, step.EmailID)
	if errors.Is(err, emails.ErrNotFound) {
		return nil, &NotReadyError{Problems: []Problem{{Code: NoEmail, Message: "This step's email no longer exists.",
			Hint: "Pick another email for the step with `mailgoose automation step update " + step.AutomationID + " " + step.StepID + " --email <email-id>`."}}}
	}
	if err != nil {
		return nil, err
	}
	p, err := s.prepareEmail(ctx, accountID, e)
	if err != nil {
		return nil, err
	}
	cp, err := json.Marshal(launchCopy{EmailID: e.ID, EmailVersion: e.Version, From: p.From, ReplyTo: p.ReplyTo,
		PostalAddress: p.PostalAddress, Template: p.Template, Tracking: step.Tracking})
	if err != nil {
		return nil, err
	}
	now := s.now()
	b := &Backing{EmailVersion: e.Version}
	err = tx.QueryRow(ctx, `
		SELECT campaign_id FROM automation_send_steps WHERE automation_id::text = $1 AND step_id = $2 FOR UPDATE`,
		step.AutomationID, step.StepID).Scan(&b.CampaignID)
	switch {
	case err == nil:
		_, err = tx.Exec(ctx, `
			UPDATE campaigns SET name = $3, email_id = $4, tracking = $5, launch = $6, updated_at = $7
			WHERE account_id = $1 AND id = $2 AND kind = 'automation'`,
			accountID, b.CampaignID, name, e.ID, step.Tracking, cp, now)
		return b, err
	case !errors.Is(err, pgx.ErrNoRows):
		return nil, err
	}
	b.Created = true
	if err := tx.QueryRow(ctx, `
		INSERT INTO campaigns (account_id, name, email_id, all_contacts, tracking, status, kind, launched_at, launch,
			status_changed_at, created_at, updated_at)
		VALUES ($1, $2, $3, false, $4, $5, $6, $7, $8, $7, $7, $7) RETURNING id`,
		accountID, name, e.ID, step.Tracking, campaigns.StatusSending, campaigns.KindAutomation, now, cp).Scan(&b.CampaignID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO send_queue (account_id, campaign_id, run_at, created_at) VALUES ($1, $2, $3, $4)`,
		accountID, b.CampaignID, now.Add(AutomationIdle), now); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO automation_send_steps (automation_id, step_id, campaign_id) VALUES ($1, $2, $3)`,
		step.AutomationID, step.StepID, b.CampaignID); err != nil {
		return nil, err
	}
	return b, nil
}

// EndBackingCampaigns ends every backing campaign of an automation, inside
// tx: its queued copies are skipped with note and their credits given back,
// the campaign is cancelled and its queue row finished, as Stop does for a
// campaign. Deleting an automation (MG-139) calls it first, since the
// automation's send steps go with it. It returns the campaigns it ended;
// one ended already is left alone.
func EndBackingCampaigns(ctx context.Context, tx pgx.Tx, accountID, automationID, note string, now time.Time) ([]string, error) {
	return endBackingSteps(ctx, tx, accountID, automationID, nil, note, now)
}

// endBackingSteps is EndBackingCampaigns for the backing campaigns of the
// send steps given, or of every one when steps is nil: publishing a
// version without a send step ends that step's backing campaign (MG-139).
func endBackingSteps(ctx context.Context, tx pgx.Tx, accountID, automationID string, steps []string, note string, now time.Time) ([]string, error) {
	if steps != nil && len(steps) == 0 {
		return nil, nil
	}
	q := `SELECT s.campaign_id::text FROM automation_send_steps s JOIN campaigns c ON c.id = s.campaign_id
		WHERE s.automation_id::text = $1 AND c.account_id = $2`
	args := []any{automationID, accountID}
	if steps != nil {
		q += ` AND s.step_id = ANY($3)`
		args = append(args, steps)
	}
	rows, err := tx.Query(ctx, q+` ORDER BY s.campaign_id`, args...)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	var ended []string
	for _, id := range ids {
		// The queue row, then the campaign, in the order the dispatcher
		// and Stop take them.
		var done bool
		err := tx.QueryRow(ctx, `SELECT done_at IS NOT NULL FROM send_queue WHERE campaign_id = $1 FOR UPDATE`, id).Scan(&done)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		var status string
		if err := tx.QueryRow(ctx, `SELECT status FROM campaigns WHERE id = $1 FOR UPDATE`, id).Scan(&status); err != nil {
			return nil, err
		}
		if done || status == campaigns.StatusCancelled {
			continue
		}
		if err := cancelLaunched(ctx, tx, accountID, id, note, now); err != nil {
			return nil, err
		}
		ended = append(ended, id)
	}
	return ended, nil
}
