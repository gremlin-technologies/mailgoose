package sending

import (
	"context"
	"errors"
	"fmt"
	"html"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/gremlin-technologies/mailgoose/internal/automations"
	"github.com/gremlin-technologies/mailgoose/internal/mail"
)

// Send steps in automation runs (MG-141): the automations runner queues
// and checks its copies through AutomationCopies, since this package
// imports automations and not the other way round, and tells owners that
// an automation is waiting for credits through Notices.WaitingForCredits.

// testModeSkipped is the error of a copy the pipeline skipped because the
// account is in test mode and the address isn't one of its test addresses
// (MG-80).
const testModeSkipped = "skipped: the account is in test mode and this isn't one of its test addresses"

// AutomationCopies is automations.Copies over QueueCopy and the copies'
// campaign_recipients rows: the worker's runner uses it.
type AutomationCopies struct{}

var _ automations.Copies = AutomationCopies{}

// Queue queues a run's copy with QueueCopy and says what came of it. A
// copy queued for the run before is read as it is now.
func (AutomationCopies) Queue(ctx context.Context, tx pgx.Tx, accountID, campaignID string, runID int64, contactID string,
	now time.Time) (automations.Copy, error) {
	q, err := QueueCopy(ctx, tx, accountID, campaignID, runID, contactID, now)
	if errors.Is(err, ErrNotBacking) {
		return automations.Copy{Reason: automations.ReasonNoCampaign,
			Detail: "Not sent: the step's email is no longer being sent."}, nil
	}
	if err != nil {
		return automations.Copy{}, err
	}
	switch q.Outcome {
	case CopyQueued:
		return automations.Copy{ID: q.ID, Status: q.Status, New: true}, nil
	case CopyAlreadyQueued:
		return AutomationCopies{}.Check(ctx, tx, q.ID)
	case CopyNoCredits:
		return automations.Copy{Reason: automations.ReasonNoCredits, Detail: "Not sent: the account has no credits."}, nil
	case CopyTesterLimit:
		return automations.Copy{Reason: automations.ReasonTesterLimit,
			Detail: "Not sent: the tester account has used all its tester credits."}, nil
	default:
		return automations.Copy{}, fmt.Errorf("sending: queuing a copy came to %q", q.Outcome)
	}
}

// Check reads a copy: its status and, for one skipped or failed, why.
func (AutomationCopies) Check(ctx context.Context, tx pgx.Tx, copyID int64) (automations.Copy, error) {
	c := automations.Copy{ID: copyID}
	var cause *string
	if err := tx.QueryRow(ctx, `SELECT status, error FROM campaign_recipients WHERE id = $1`, copyID).Scan(&c.Status, &cause); err != nil {
		return c, err
	}
	why := ""
	if cause != nil {
		why = strings.TrimSpace(*cause)
	}
	switch c.Status {
	case automations.CopyFailed:
		c.Reason, c.Detail = automations.ReasonSendFailed, "Not sent: the last attempt to send it failed."
		if why != "" {
			c.Detail = "Not sent: the last attempt to send it failed (" + why + ")."
		}
	case automations.CopySkipped:
		switch {
		case strings.HasPrefix(why, WaitedTooLong):
			c.Reason, c.Detail = automations.ReasonWaitedTooLong, "Not sent: it waited more than 7 days to go out."
		case why == testModeSkipped:
			c.Reason, c.Detail = automations.ReasonTestMode,
				"Not sent: the account is in test mode and the contact isn't one of its test addresses."
		case why == "":
			// The pipeline skips a copy with no error when its contact is
			// gone or can't receive email.
			c.Reason, c.Detail = automations.ReasonSuppressed,
				"Not sent: the contact can't get email (unsubscribed, bounced, complained or deleted)."
		default:
			c.Reason, c.Detail = automations.ReasonCancelled, "Not sent: "+why
		}
	}
	return c, nil
}

// WaitingForCredits tells an automation's owner that its runs are waiting
// for credits to send its emails (MG-141). The runner calls it at most once
// a day per automation. It never fails: an email that can't be sent is
// logged.
func (n *Notices) WaitingForCredits(ctx context.Context, w automations.CreditsWait) {
	if w.OwnerEmail == "" || n.Mail == nil {
		return
	}
	text := fmt.Sprintf(`Your automation %q has emails waiting to go out, but your account has no credits left. Each email an automation sends takes one credit.

The automation tries again every hour, and sends them as soon as there are credits. An email still waiting 7 days after it was due is skipped, and the contact moves on to the automation's next step.

To keep it sending, add credits on the Billing page. Free accounts also get new credits each month.

Questions? Reply to this email.
`, w.AutomationName)
	_, err := n.Mail.Send(context.WithoutCancel(ctx), mail.Message{
		From:      n.From,
		To:        mail.Address{Email: w.OwnerEmail},
		Subject:   fmt.Sprintf("%s is waiting for credits", w.AutomationName),
		Text:      text,
		HTML:      "<!doctype html><html><body><pre style=\"white-space:pre-wrap;font-family:inherit\">" + html.EscapeString(text) + "</pre></body></html>",
		Kind:      mail.KindSystem,
		AccountID: w.AccountID,
	})
	if err != nil {
		n.log().ErrorContext(ctx, "send the waiting for credits notice", "err", err, "account_id", w.AccountID,
			"automation", w.AutomationID)
	}
}
