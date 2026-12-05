package automations

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
)

// Send steps (MG-141, docs/automations.md "Copies go through the campaign
// send pipeline" and "When a copy can't go out").
//
// A send step queues the run's copy on the step's backing campaign through
// Service.Copies (sending.AutomationCopies in the worker, since the sending
// package imports this one), stores the copy's row on the run (copy_id)
// and holds the run at the step until the copy is sent, skipped or failed.
// Each pass wakes the runs whose copies are done (wakeRuns), so the next
// step follows straight away and two sends in a row go out in order; a
// waiting run is also looked at every CopyCheckEvery, in case. The step
// then records the copy's outcome (sent, skipped or failed, with a reason
// and a detail) and the run moves on.
//
// A copy queued once is never queued again for the run: the step is
// recorded before it queues (automation_run_steps), queuing and recording
// share the run's transaction, and the send pipeline keeps one copy per
// run and backing campaign.
//
// With no credits nothing is queued: the run waits at the step, tries
// again every CreditsRetryEvery, and after CreditsMaxWait from when it
// reached the step records skipped (no_credits) and moves on. The owner is
// told at most once every CreditsNoticeEvery per automation while its runs
// wait (Service.CreditsNotice).

const (
	// CreditsRetryEvery is how often a run waiting for credits at a send
	// step tries to queue its copy again.
	CreditsRetryEvery = time.Hour
	// CreditsMaxWait is how long after reaching a send step a run waits
	// for credits before the step is skipped (ReasonNoCredits).
	CreditsMaxWait = 7 * 24 * time.Hour
	// CreditsNoticeEvery is the least time between two notices to an
	// automation's owner that its runs are waiting for credits.
	CreditsNoticeEvery = 24 * time.Hour
	// CopyCheckEvery is how often a run waiting on its copy is looked at
	// when no pass has woken it. Every pass wakes the runs whose copies
	// are done, so this is only a backstop.
	CopyCheckEvery = time.Hour
)

// Why a send step's copy wasn't sent, in automation_run_steps.reason and
// Copy.Reason.
const (
	// ReasonNoCredits is a copy never queued because the account had no
	// credits for CreditsMaxWait; on an unfinished step, a run waiting for
	// credits.
	ReasonNoCredits = "no_credits"
	// ReasonTesterLimit is a copy not queued because the tester account
	// (MG-86) has used its tester credits.
	ReasonTesterLimit = "tester_limit"
	// ReasonWaitedTooLong is a copy the send pipeline skipped because it
	// waited more than 7 days to go out (MG-138).
	ReasonWaitedTooLong = "waited_too_long"
	// ReasonTestMode is a copy skipped because the account is in test mode
	// and the contact isn't one of its test addresses (MG-80).
	ReasonTestMode = "test_mode"
	// ReasonSuppressed is a copy skipped because its contact couldn't get
	// email when it was sent (unsubscribed, bounced, complained or deleted).
	ReasonSuppressed = "suppressed"
	// ReasonSendFailed is a copy whose last send attempt failed.
	ReasonSendFailed = "send_failed"
	// ReasonCancelled is a copy skipped for any other reason, such as its
	// backing campaign ending.
	ReasonCancelled = "cancelled"
	// ReasonNoCampaign is a send step with no backing campaign still in
	// use, so nothing could be queued.
	ReasonNoCampaign = "no_campaign"
)

// The states of a copy (campaign_recipients.status) the runner tells apart.
const (
	// CopySent is a copy that went out.
	CopySent = "sent"
	// CopySkipped is a copy the pipeline skipped.
	CopySkipped = "skipped"
	// CopyFailed is a copy whose last attempt failed.
	CopyFailed = "failed"
)

// Copy is a run's copy at a send step, as Copies says.
type Copy struct {
	// ID is the copy's campaign_recipients row; 0 when none was queued.
	ID int64
	// Status is queued, sending, sent, skipped or failed; empty when none
	// was queued.
	Status string
	// New is true when Queue queued it just now, taking its credit.
	New bool
	// Reason is why none was queued (ReasonNoCredits, ReasonTesterLimit,
	// ReasonNoCampaign), or why a skipped or failed copy didn't go out.
	Reason string
	// Detail says the same for a person.
	Detail string
}

// Copies is the runner's way into the send pipeline (the sending package's
// AutomationCopies).
type Copies interface {
	// Queue queues the run's copy for the contact on the backing campaign,
	// in tx, or answers the copy queued for the run before. Without
	// credits, or on a backing campaign no longer in use, it queues nothing
	// and says why in Reason.
	Queue(ctx context.Context, tx pgx.Tx, accountID, campaignID string, runID int64, contactID string, now time.Time) (Copy, error)
	// Check reads a copy, in tx.
	Check(ctx context.Context, tx pgx.Tx, copyID int64) (Copy, error)
}

// CreditsWait is an automation whose runs are waiting for credits, for the
// notice to its owner.
type CreditsWait struct {
	AccountID   string
	AccountName string
	// OwnerEmail is who's told; empty if the account has no user.
	OwnerEmail     string
	AutomationID   string
	AutomationName string
	// At is when a run found no credits.
	At time.Time
}

// stepResult is what carrying out a step, or checking on one, came to.
type stepResult struct {
	// outcome is the step's outcome; empty while it waits.
	outcome string
	// reason and detail are recorded with the outcome, or on the
	// unfinished step while it waits.
	reason, detail *string
	// wait is how long the run waits at the step before it's looked at
	// again.
	wait time.Duration
}

func note(msg string) *string { return &msg }

// sendStep queues r's copy for a send step it reached at reached, or
// queues it again after waiting for credits: the copy's outcome when it's
// already done, a wait for it, or a wait for credits.
func (s *Service) sendStep(ctx context.Context, tx pgx.Tx, r *run, step *Step, reached, now time.Time, res *result) (stepResult, error) {
	if s.Copies == nil {
		return stepResult{}, errors.New("automations: no way to send copies (Service.Copies is nil)")
	}
	if now.Sub(reached) >= CreditsMaxWait {
		// Only a run that waited for credits gets here.
		return stepResult{outcome: OutcomeSkipped, reason: note(ReasonNoCredits),
			detail: note("Not sent: the account had no credits for 7 days.")}, nil
	}
	var campaignID string
	err := tx.QueryRow(ctx, `SELECT campaign_id::text FROM automation_send_steps WHERE automation_id = $1 AND step_id = $2`,
		r.automationID, step.ID).Scan(&campaignID)
	if errors.Is(err, pgx.ErrNoRows) {
		return stepResult{outcome: OutcomeSkipped, reason: note(ReasonNoCampaign),
			detail: note("Not sent: the step has no email to send.")}, nil
	}
	if err != nil {
		return stepResult{}, err
	}
	c, err := s.Copies.Queue(ctx, tx, r.accountID, campaignID, r.id, *r.contactID, now)
	if err != nil {
		return stepResult{}, err
	}
	if c.ID == 0 {
		if c.Reason != ReasonNoCredits {
			return stepResult{outcome: OutcomeSkipped, reason: note(c.Reason), detail: note(c.Detail)}, nil
		}
		res.creditsWait = true
		return stepResult{reason: note(ReasonNoCredits), detail: note("Waiting for credits to send the email."),
			wait: min(CreditsRetryEvery, reached.Add(CreditsMaxWait).Sub(now))}, nil
	}
	if c.New {
		res.copies++
	}
	r.copyID = &c.ID
	return copyResult(c), nil
}

// checkCopy is a run waiting on its copy at a send step: the copy's
// outcome once it's done, or another wait.
func (s *Service) checkCopy(ctx context.Context, tx pgx.Tx, r *run) (stepResult, error) {
	if s.Copies == nil {
		return stepResult{}, errors.New("automations: no way to check copies (Service.Copies is nil)")
	}
	c, err := s.Copies.Check(ctx, tx, *r.copyID)
	if err != nil {
		return stepResult{}, fmt.Errorf("automations: checking run %d's copy %d: %w", r.id, *r.copyID, err)
	}
	return copyResult(c), nil
}

// copyResult is a send step's result for its copy: its outcome when the
// copy is done, a wait while it's on its way.
func copyResult(c Copy) stepResult {
	var reason, detail *string
	if c.Reason != "" {
		reason = note(c.Reason)
	}
	if c.Detail != "" {
		detail = note(c.Detail)
	}
	switch c.Status {
	case CopySent:
		return stepResult{outcome: OutcomeSent}
	case CopySkipped:
		return stepResult{outcome: OutcomeSkipped, reason: reason, detail: detail}
	case CopyFailed:
		return stepResult{outcome: OutcomeFailed, reason: reason, detail: detail}
	default:
		return stepResult{wait: CopyCheckEvery}
	}
}

// wakeRuns makes the active runs whose copies are done due now, so each
// moves on in this pass; it returns how many.
func (s *Service) wakeRuns(ctx context.Context, now time.Time) (int, error) {
	tag, err := s.DB.Exec(ctx, `
		UPDATE automation_runs r SET due_at = $1
		FROM campaign_recipients c
		WHERE r.status = 'active' AND r.copy_id IS NOT NULL AND c.id = r.copy_id AND r.due_at > $1
			AND c.status IN ('sent', 'skipped', 'failed')`, now)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

// noticeCredits tells the owner that an automation's runs are waiting for
// credits, once in CreditsNoticeEvery per automation: the automation is
// stamped first, so two workers never both send. It runs after the run's
// transaction commits, and never fails: what can't be done is logged.
func (s *Service) noticeCredits(ctx context.Context, log *slog.Logger, accountID, automationID string, now time.Time) {
	ctx = context.WithoutCancel(ctx)
	w := CreditsWait{AccountID: accountID, AutomationID: automationID, At: now}
	err := s.DB.QueryRow(ctx, `
		UPDATE automations x SET credits_noticed_at = $3
		FROM accounts a
		WHERE x.id = $2 AND x.account_id = $1 AND a.id = x.account_id
			AND (x.credits_noticed_at IS NULL OR x.credits_noticed_at <= $4)
		RETURNING x.name, a.name,
			coalesce((SELECT u.email FROM users u WHERE u.account_id = a.id ORDER BY u.created_at LIMIT 1), '')`,
		accountID, automationID, now, now.Add(-CreditsNoticeEvery)).Scan(&w.AutomationName, &w.AccountName, &w.OwnerEmail)
	if errors.Is(err, pgx.ErrNoRows) {
		return
	}
	if err != nil {
		log.ErrorContext(ctx, "stamp an automation's credits notice", "err", err, "automation", automationID)
		return
	}
	log.InfoContext(ctx, "automation runs are waiting for credits", "account_id", accountID, "automation", automationID)
	if s.CreditsNotice != nil {
		s.CreditsNotice(ctx, w)
	}
}
