package sending

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/gremlin-technologies/mailgoose/internal/automations"
	"github.com/gremlin-technologies/mailgoose/internal/credits"
)

// RemovedCopyNote is the error of a copy skipped because its run was taken
// out of the automation before it went (MG-142).
const RemovedCopyNote = "skipped: the contact was taken out of the automation"

// RemoveAutomationRun takes a contact out of an automation (MG-142): its
// active run ends at once, exited with automations.EndRemoved. A copy the
// run is waiting for that's still queued is skipped and its credit given
// back, as publishing skips the copies of a removed step; one already
// being sent goes out, and isn't waited for. Taking out a run that was
// taken out before answers it as it is; one that ended otherwise is an
// *automations.RunEndedError.
func (s *Service) RemoveAutomationRun(ctx context.Context, accountID, automationID string, runID int64) (*automations.Run, error) {
	var out *automations.Run
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		r, err := automations.LockRun(ctx, tx, accountID, automationID, runID)
		if err != nil {
			return err
		}
		if r.Status != automations.RunActive {
			if r.EndReason != nil && *r.EndReason == automations.EndRemoved {
				out = r
				return nil
			}
			return &automations.RunEndedError{Status: r.Status, EndReason: r.EndReason}
		}
		now := s.now()
		var c *automations.Copy
		if r.CopyID != nil {
			if err := skipRunCopy(ctx, tx, accountID, *r.CopyID, now); err != nil {
				return err
			}
			cp, err := AutomationCopies{}.Check(ctx, tx, *r.CopyID)
			if err != nil {
				return err
			}
			c = &cp
		}
		out, err = automations.RemoveRun(ctx, tx, r, c, now)
		return err
	})
	return out, err
}

// skipRunCopy skips one automation copy that's still queued and gives its
// credit back, inside tx, taking its campaign's queue row first, in the
// order the dispatcher takes them. A copy no longer queued is left alone.
func skipRunCopy(ctx context.Context, tx pgx.Tx, accountID string, copyID int64, now time.Time) error {
	var campaignID string
	err := tx.QueryRow(ctx, `SELECT campaign_id::text FROM campaign_recipients WHERE id = $1 AND account_id = $2`,
		copyID, accountID).Scan(&campaignID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `SELECT 1 FROM send_queue WHERE campaign_id = $1 FOR UPDATE`, campaignID); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `UPDATE campaign_recipients SET status = 'skipped', error = $2 WHERE id = $1 AND status = 'queued'`,
		copyID, RemovedCopyNote)
	if err != nil {
		return err
	}
	if tag.RowsAffected() > 0 {
		_, err = credits.Release(ctx, tx, accountID, creditsRef(campaignID), 1, now)
	}
	return err
}
