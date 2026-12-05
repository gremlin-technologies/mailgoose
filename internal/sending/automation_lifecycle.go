package sending

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/gremlin-technologies/mailgoose/internal/automations"
	"github.com/gremlin-technologies/mailgoose/internal/campaigns"
	"github.com/gremlin-technologies/mailgoose/internal/emailcheck"
	"github.com/gremlin-technologies/mailgoose/internal/emails"
	"github.com/gremlin-technologies/mailgoose/internal/mail"
)

// Turning automations on, publishing their changes, pausing and resuming
// them (MG-139, docs/automations.md "Turning it on, and changing it").
//
// Turning on (activate), publishing and resuming with changes check the
// automation the way a launch checks a campaign: its draft has no
// problems, every send step's email passes Prepare's checks, the email
// check and the link check (an unsafe link pauses the account, as at
// launch, MG-64), and the account may launch. Without a code they answer
// with a summary and a one-time code (*AutomationConfirmationRequired);
// with the code, in one transaction, the draft becomes a new numbered
// version, each send step's email is copied into its backing campaign
// (BackingCampaign), runs on steps the version removed end (step_removed)
// and the rest move to the new version where they are, and the
// automation's live_version points at it. Test mode doesn't stop any of
// this: a copy for an address that isn't a test address is skipped at send
// time.

// The actions that need a confirmation code.
const (
	// AutomationActivate turns a draft automation on.
	AutomationActivate = "activate"
	// AutomationPublish publishes an active or paused automation's changes.
	AutomationPublish = "publish"
	// AutomationResume resumes a paused automation, publishing its changes
	// when it has any.
	AutomationResume = "resume"
)

// AutomationEmail is one send step of an automation summary: the email it
// will send as it is now.
type AutomationEmail struct {
	StepID       string
	EmailID      string
	Name         string
	Subject      string
	EmailVersion int
	From         mail.Address
	ReplyTo      []mail.Address
	// SharedDomain is true when it goes from the shared sending domain
	// (MG-85), and Sender is then the verified address it was set to go
	// from.
	SharedDomain bool
	Sender       string
	Tracking     bool
	// Changed is true when the step was published before with this email
	// at another version, or with another email.
	Changed bool
}

// AutomationWarning is an email check warning on one send step's email.
type AutomationWarning struct {
	StepID string
	emailcheck.Issue
}

// AutomationSummary is what a person confirms before an automation is
// turned on, or its changes published.
type AutomationSummary struct {
	AutomationID string
	Name         string
	// Action is AutomationActivate, AutomationPublish or AutomationResume.
	Action  string
	Trigger *automations.Trigger
	// Steps counts the draft's steps, those on if/else paths included.
	Steps       int
	Emails      []AutomationEmail
	LongestPath automations.PathStats
	// DraftVersion is the draft summarized; LiveVersion the version live
	// now (nil before the automation is first turned on).
	DraftVersion int
	LiveVersion  *int
	// RemovedSteps are the live version's steps the draft doesn't have,
	// and RunsEnding how many active runs sit on them: publishing ends
	// those runs. RunsActive counts every active run.
	RemovedSteps []string
	RunsActive   int
	RunsEnding   int
	// TestMode is true when the account is in test mode (MG-80): only its
	// test addresses and its owner get the emails.
	TestMode bool
	Warnings []AutomationWarning
}

// AutomationConfirmationRequired is the answer without a code: the summary
// to show the person, and the code that goes ahead once they say yes.
type AutomationConfirmationRequired struct {
	Summary   *AutomationSummary
	Code      string
	ExpiresAt time.Time
}

func (e *AutomationConfirmationRequired) Error() string {
	return "turning the automation on or publishing it needs confirmation"
}

// AutomationPublished is what turning an automation on, publishing it or
// resuming it did.
type AutomationPublished struct {
	Automation *automations.Automation
	// Version is the version published now; nil when nothing was published
	// (a resume without changes, or a repeat of one already done).
	Version *int
	// RunsEnded counts the runs ended because the version published
	// removed their step.
	RunsEnded int64
}

// automationCheck is an automation checked: what its summary shows, and
// the versions of the emails checked, which its code is for.
type automationCheck struct {
	emails   []AutomationEmail
	versions map[string]int
	warnings []AutomationWarning
}

// automationPrepared is one send step's email, prepared or refused.
type automationPrepared struct {
	email    *emails.Email
	prepared *Prepared
	problems []Problem
	result   emailcheck.Result
}

// checkAutomation runs every check turning a on or publishing it needs:
// the draft's problems, each send step's email (Prepare's checks, the
// email check and, with links, the link fetch), and the account's. Every
// problem on a step has its step_id in Details.
func (s *Service) checkAutomation(ctx context.Context, accountID string, a *automations.Automation, links emailcheck.LinkChecker) (*automationCheck, []Problem, error) {
	var problems []Problem
	for _, p := range a.Problems() {
		problems = append(problems, Problem{Code: p.Code, Message: stepLead(p.StepID) + p.Message,
			Hint:    "Fix it in the automation's draft; `mailgoose automation get " + a.ID + "` lists what's left.",
			Details: map[string]any{"step_id": p.StepID}})
	}
	published := map[string]automations.PublishedSend{}
	for _, p := range a.Sends {
		published[p.StepID] = p
	}
	out := &automationCheck{versions: map[string]int{}}
	byEmail := map[string]*automationPrepared{}
	for _, st := range a.Draft.SendSteps() {
		if st.EmailID == nil {
			continue // a missing_email problem already
		}
		ep, ok := byEmail[*st.EmailID]
		if !ok {
			var err error
			if ep, err = s.prepareStepEmail(ctx, accountID, *st.EmailID, links); err != nil {
				return nil, nil, err
			}
			byEmail[*st.EmailID] = ep
		}
		if ep == nil {
			continue // not the account's: an email_deleted problem already
		}
		id := st.ID
		lead := fmt.Sprintf("Step %s's email %q: ", id, ep.email.Name)
		for _, p := range ep.problems {
			problems = append(problems, onStep(p, id, lead))
		}
		for _, issue := range ep.result.Errors {
			p := Problem{Code: CheckFailed, Message: issue.Message,
				Hint: "Run `mailgoose email check " + ep.email.ID + "` for the details, and fix it."}
			if issue.Code == emailcheck.UnsafeLink {
				p = unsafeProblem(issue)
			}
			problems = append(problems, onStep(p, id, lead))
		}
		for _, w := range ep.result.Warnings {
			out.warnings = append(out.warnings, AutomationWarning{StepID: id, Issue: w})
		}
		out.versions[ep.email.ID] = ep.email.Version
		if ep.prepared != nil {
			pub, was := published[id]
			out.emails = append(out.emails, AutomationEmail{StepID: id, EmailID: ep.email.ID, Name: ep.email.Name,
				Subject: ep.email.Document.Settings.Subject, EmailVersion: ep.email.Version,
				From: ep.prepared.From, ReplyTo: ep.prepared.ReplyTo, SharedDomain: ep.prepared.Shared, Sender: ep.prepared.Sender,
				Tracking: st.Tracking, Changed: was && (pub.EmailID != ep.email.ID || pub.EmailVersion != ep.email.Version)})
		}
	}
	ap, err := s.automationAccountProblems(ctx, accountID)
	if err != nil {
		return nil, nil, err
	}
	return out, append(problems, ap...), nil
}

// automationAccountProblems are the account's problems that stop an
// automation being turned on, as they stop a launch (accountProblems), and
// a free account over its contact limit.
func (s *Service) automationAccountProblems(ctx context.Context, accountID string) ([]Problem, error) {
	ap, err := accountProblems(ctx, s.DB, accountID)
	if err != nil {
		return nil, err
	}
	cl, err := contactLimitProblems(ctx, s.DB, accountID)
	if err != nil {
		return nil, err
	}
	return append(ap, cl...), nil
}

// prepareStepEmail prepares one email for a send step and runs the email
// check on it. It's nil when the email isn't the account's.
func (s *Service) prepareStepEmail(ctx context.Context, accountID, emailID string, links emailcheck.LinkChecker) (*automationPrepared, error) {
	e, err := s.Emails.Get(ctx, accountID, emailID)
	if errors.Is(err, emails.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := &automationPrepared{email: e}
	p, err := s.prepareEmail(ctx, accountID, e)
	var nr *NotReadyError
	switch {
	case errors.As(err, &nr):
		out.problems = nr.Problems
		return out, nil
	case err != nil:
		return nil, err
	}
	out.prepared = p
	out.result = emailcheck.Check(ctx, emailcheck.Input{Doc: e.Document, PostalAddress: p.PostalAddress,
		FromEmail: p.From.Email, FromVerified: true, Safety: s.LinkSafety, FieldKeys: p.FieldKeys}, links)
	return out, nil
}

// stepLead starts a problem's message with the step it's on.
func stepLead(stepID *string) string {
	if stepID == nil {
		return "Trigger: "
	}
	return "Step " + *stepID + ": "
}

// onStep is p on a send step: its message led by the step and email, and
// the step's id in its details.
func onStep(p Problem, stepID, lead string) Problem {
	d := map[string]any{"step_id": stepID}
	for k, v := range p.Details {
		d[k] = v
	}
	p.Details = d
	p.Message = lead + p.Message
	return p
}

// ActivateAutomation turns a draft automation on, in two steps as a launch
// does. Without a code it checks everything and returns an
// *AutomationConfirmationRequired with the summary and a new code, or a
// *NotReadyError listing each problem on its step. With the code it checks
// again and, in one transaction, publishes the draft as version 1, makes
// each send step's backing campaign and sets the automation active. An
// automation that isn't a draft is an *automations.StatusError. links
// fetches the emails' links for the summary's check; nil skips that.
func (s *Service) ActivateAutomation(ctx context.Context, accountID, id, code string, links emailcheck.LinkChecker) (*AutomationPublished, error) {
	return s.turnOn(ctx, accountID, id, AutomationActivate, code, links)
}

// PublishAutomation publishes an active or paused automation's draft as a
// new version, after a summary and a code as ActivateAutomation does. Runs
// on steps the new version doesn't have end (step_removed); the rest keep
// their step and due time. It's automations.ErrNoChanges when the draft is
// the live version and no send step's email changed since it was
// published. A paused automation stays paused.
func (s *Service) PublishAutomation(ctx context.Context, accountID, id, code string, links emailcheck.LinkChecker) (*AutomationPublished, error) {
	return s.turnOn(ctx, accountID, id, AutomationPublish, code, links)
}

// ResumeAutomation turns a paused automation back on. With changes waiting
// (its draft differs from the live version, or a send step's email changed
// since it was published) it publishes them, after a summary and a code as
// PublishAutomation does. Without, it needs no code: it checks the draft
// and the account, and the automation and its backing campaigns go back to
// sending. An active automation is returned as it is.
func (s *Service) ResumeAutomation(ctx context.Context, accountID, id, code string, links emailcheck.LinkChecker) (*AutomationPublished, error) {
	return s.turnOn(ctx, accountID, id, AutomationResume, code, links)
}

func (s *Service) automations() *automations.Service {
	return &automations.Service{DB: s.DB, Now: s.Now}
}

// allowed checks that a's status allows action: nil when it does. done is
// true when the action has nothing to do (a resume of an active
// automation).
func allowed(a *automations.Automation, action string) (done bool, err error) {
	switch {
	case action == AutomationActivate && a.Status == automations.StatusDraft:
	case action == AutomationActivate:
		return false, &automations.StatusError{Status: a.Status, Action: "turn on"}
	case action == AutomationResume && a.Status == automations.StatusActive:
		return true, nil
	case action == AutomationResume && a.Status == automations.StatusPaused:
	case action == AutomationResume:
		return false, &automations.StatusError{Status: a.Status, Action: "resume"}
	case a.Status == automations.StatusDraft:
		return false, &automations.StatusError{Status: a.Status, Action: "publish"}
	case !a.HasUnpublishedChanges() && !a.EmailsChanged():
		return false, automations.ErrNoChanges
	}
	return false, nil
}

// pending says whether a has changes to publish.
func pending(a *automations.Automation) bool {
	return a.HasUnpublishedChanges() || a.EmailsChanged()
}

func (s *Service) turnOn(ctx context.Context, accountID, id, action, code string, links emailcheck.LinkChecker) (*AutomationPublished, error) {
	a, err := s.automations().Get(ctx, accountID, id)
	if err != nil {
		return nil, err
	}
	done, err := allowed(a, action)
	if err != nil {
		return nil, err
	}
	if done {
		return &AutomationPublished{Automation: a}, nil
	}
	if action == AutomationResume && !pending(a) {
		return s.resumeAsIs(ctx, accountID, id)
	}
	var out *AutomationPublished
	if code == "" {
		err = s.summarizeAutomation(ctx, accountID, a, action, links)
	} else {
		out, err = s.confirmAutomation(ctx, accountID, id, action, code)
	}
	var nr *NotReadyError
	if errors.As(err, &nr) {
		if unsafe := unsafeLinks(nr.Problems); len(unsafe) > 0 {
			s.pauseForUnsafe(ctx, accountID, a.ID, "automation", a.Name, unsafe)
		}
	}
	return out, err
}

// summarizeAutomation checks a and, when it can go ahead, issues a code.
func (s *Service) summarizeAutomation(ctx context.Context, accountID string, a *automations.Automation, action string, links emailcheck.LinkChecker) error {
	chk, problems, err := s.checkAutomation(ctx, accountID, a, links)
	if err != nil {
		return err
	}
	if len(problems) > 0 {
		return &NotReadyError{Problems: problems}
	}
	sum := &AutomationSummary{AutomationID: a.ID, Name: a.Name, Action: action, Trigger: a.Draft.Trigger,
		Emails: chk.emails, LongestPath: a.Draft.LongestPath(), DraftVersion: a.DraftVersion, LiveVersion: a.LiveVersion,
		RemovedSteps: automations.RemovedSteps(a.Live, a.Draft), Warnings: chk.warnings}
	a.Draft.Walk(func(*automations.Step) { sum.Steps++ })
	if sum.RunsActive, err = automations.CountRuns(ctx, s.DB, a.ID, nil); err != nil {
		return err
	}
	if sum.RunsEnding, err = automations.CountRuns(ctx, s.DB, a.ID, sum.RemovedSteps); err != nil {
		return err
	}
	var mode string
	if err := s.DB.QueryRow(ctx, `SELECT sending_mode FROM accounts WHERE id = $1`, accountID).Scan(&mode); err != nil {
		return err
	}
	sum.TestMode = mode == "test"

	code, err := newCode()
	if err != nil {
		return err
	}
	versions, err := json.Marshal(chk.versions)
	if err != nil {
		return err
	}
	expires := s.now().Add(CodeTTL)
	if _, err := s.DB.Exec(ctx, `
		INSERT INTO automation_confirm_codes (automation_id, account_id, action, code_hash, draft_version, emails, expires_at, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (automation_id) DO UPDATE SET action = $3, code_hash = $4, draft_version = $5, emails = $6,
			expires_at = $7, attempts = 0, created_at = $8`,
		a.ID, accountID, action, hashCode(a.ID, code), a.DraftVersion, versions, expires, s.now()); err != nil {
		return err
	}
	return &AutomationConfirmationRequired{Summary: sum, Code: code, ExpiresAt: expires}
}

// confirmAutomation goes ahead with a code.
func (s *Service) confirmAutomation(ctx context.Context, accountID, id, action, code string) (*AutomationPublished, error) {
	var out *AutomationPublished
	var codeErr *CodeError
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		a, err := automations.Lock(ctx, tx, accountID, id)
		if err != nil {
			return err
		}
		if _, err := allowed(a, action); err != nil {
			return err
		}
		var hash []byte
		var codeAction string
		var draftVersion, attempts int
		var versions map[string]int
		var expires time.Time
		err = tx.QueryRow(ctx, `
			SELECT action, code_hash, draft_version, emails, expires_at, attempts
			FROM automation_confirm_codes WHERE automation_id = $1 FOR UPDATE`, id).
			Scan(&codeAction, &hash, &draftVersion, &versions, &expires, &attempts)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return &CodeError{Reason: CodeMissing}
		case err != nil:
			return err
		case !expires.After(s.now()):
			return &CodeError{Reason: CodeExpired}
		case attempts >= MaxCodeAttempts:
			return &CodeError{Reason: CodeUsedUp}
		case subtle.ConstantTimeCompare(hash, hashCode(id, code)) != 1:
			// The wrong try counts, so it's kept: commit, then refuse.
			if _, err := tx.Exec(ctx, `UPDATE automation_confirm_codes SET attempts = attempts + 1 WHERE automation_id = $1`, id); err != nil {
				return err
			}
			codeErr = &CodeError{Reason: CodeWrong}
			return nil
		case codeAction != action || draftVersion != a.DraftVersion:
			return &CodeError{Reason: CodeOutdated}
		}
		chk, problems, err := s.checkAutomation(ctx, accountID, a, nil)
		if err != nil {
			return err
		}
		if len(problems) > 0 {
			return &NotReadyError{Problems: problems}
		}
		if len(chk.versions) != len(versions) {
			return &CodeError{Reason: CodeOutdated}
		}
		for emailID, v := range chk.versions {
			if versions[emailID] != v {
				return &CodeError{Reason: CodeOutdated}
			}
		}
		out, err = s.publish(ctx, tx, accountID, a, action)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `DELETE FROM automation_confirm_codes WHERE automation_id = $1`, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	if codeErr != nil {
		return nil, codeErr
	}
	return out, nil
}

// publish makes a's draft its live version inside tx, a locked and checked.
func (s *Service) publish(ctx context.Context, tx pgx.Tx, accountID string, a *automations.Automation, action string) (*AutomationPublished, error) {
	now := s.now()
	var version int
	if err := tx.QueryRow(ctx, `SELECT coalesce(max(version), 0) + 1 FROM automation_versions WHERE automation_id = $1`, a.ID).
		Scan(&version); err != nil {
		return nil, err
	}
	def, err := json.Marshal(a.Draft)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO automation_versions (automation_id, version, definition, published_at) VALUES ($1, $2, $3, $4)`,
		a.ID, version, def, now); err != nil {
		return nil, err
	}
	status := automations.StatusActive
	if action == AutomationPublish && a.Status == automations.StatusPaused {
		status = automations.StatusPaused
	}
	// Each send step's email, as it is now, goes into its backing
	// campaign, made for it the first time.
	for _, st := range a.Draft.SendSteps() {
		e, err := s.Emails.Get(ctx, accountID, *st.EmailID)
		if err != nil {
			return nil, err
		}
		if _, err := s.BackingCampaign(ctx, tx, accountID, BackingStep{AutomationID: a.ID, StepID: st.ID,
			Name: a.Name + ": " + e.Name, EmailID: e.ID, Tracking: st.Tracking}); err != nil {
			return nil, err
		}
	}
	// A step the new version doesn't have ends its runs, and a send step's
	// backing campaign with it: its copies still queued are skipped.
	removed := automations.RemovedSteps(a.Live, a.Draft)
	ended, err := automations.EndRuns(ctx, tx, a.ID, removed, automations.EndStepRemoved, now)
	if err != nil {
		return nil, err
	}
	if _, err := endBackingSteps(ctx, tx, accountID, a.ID, removed,
		"skipped: its step was removed from the automation", now); err != nil {
		return nil, err
	}
	// The runs left carry on in the new version, where they are.
	if _, err := tx.Exec(ctx, `UPDATE automation_runs SET version = $2 WHERE automation_id = $1 AND status = 'active'`,
		a.ID, version); err != nil {
		return nil, err
	}
	if err := setBacking(ctx, tx, accountID, a.ID, backingStatus(status), now); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE automations SET status = $2, paused_reason = CASE WHEN $2 = 'paused' THEN paused_reason END,
			live_version = $3, activated_at = coalesce(activated_at, $4), loop_stopped_at = NULL, updated_at = $4
		WHERE id = $1`, a.ID, status, version, now); err != nil {
		return nil, err
	}
	got, err := automations.Reload(ctx, tx, accountID, a.ID)
	if err != nil {
		return nil, err
	}
	return &AutomationPublished{Automation: got, Version: &version, RunsEnded: ended}, nil
}

// resumeAsIs resumes a paused automation with no changes to publish: no
// code, but the draft and the account are checked, as for a launch.
func (s *Service) resumeAsIs(ctx context.Context, accountID, id string) (*AutomationPublished, error) {
	var out *AutomationPublished
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		a, err := automations.Lock(ctx, tx, accountID, id)
		if err != nil {
			return err
		}
		if done, err := allowed(a, AutomationResume); err != nil || done {
			out = &AutomationPublished{Automation: a}
			return err
		}
		if pending(a) {
			// Changed since it was read: the summary and a code are needed.
			return &CodeError{Reason: CodeMissing}
		}
		var problems []Problem
		for _, p := range a.Problems() {
			problems = append(problems, Problem{Code: p.Code, Message: stepLead(p.StepID) + p.Message,
				Hint:    "Fix it in the automation's draft; `mailgoose automation get " + a.ID + "` lists what's left.",
				Details: map[string]any{"step_id": p.StepID}})
		}
		ap, err := s.automationAccountProblems(ctx, accountID)
		if err != nil {
			return err
		}
		if problems = append(problems, ap...); len(problems) > 0 {
			return &NotReadyError{Problems: problems}
		}
		now := s.now()
		if err := setBacking(ctx, tx, accountID, id, campaigns.StatusSending, now); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE automations SET status = 'active', paused_reason = NULL, updated_at = $2 WHERE id = $1`,
			id, now); err != nil {
			return err
		}
		got, err := automations.Reload(ctx, tx, accountID, id)
		out = &AutomationPublished{Automation: got}
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// PauseAutomation pauses an active automation: new runs stop starting and
// its backing campaigns are paused, so copies already queued wait (and are
// skipped after CopyMaxWait). A paused automation is returned as it is; a
// draft one is an *automations.StatusError.
func (s *Service) PauseAutomation(ctx context.Context, accountID, id string) (*automations.Automation, error) {
	var out *automations.Automation
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		a, err := automations.Lock(ctx, tx, accountID, id)
		if err != nil {
			return err
		}
		switch a.Status {
		case automations.StatusPaused:
			out = a
			return nil
		case automations.StatusDraft:
			return &automations.StatusError{Status: a.Status, Action: "pause"}
		}
		if err := pauseAutomation(ctx, tx, accountID, id, nil, s.now()); err != nil {
			return err
		}
		out, err = automations.Reload(ctx, tx, accountID, id)
		return err
	})
	return out, err
}

// pauseAutomation pauses one active automation and its backing campaigns
// inside tx, its row locked, with reason (nil for the owner's pause).
func pauseAutomation(ctx context.Context, tx pgx.Tx, accountID, id string, reason *string, now time.Time) error {
	if err := setBacking(ctx, tx, accountID, id, campaigns.StatusPaused, now); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE automations SET status = 'paused', paused_reason = $2, updated_at = $3 WHERE id = $1`,
		id, reason, now)
	return err
}

// pauseAutomationsForSuspension pauses every active automation of the
// account inside Suspend's transaction (MG-65): paused_reason suspended,
// and their backing campaigns paused. It returns their ids. Unsuspending
// leaves them paused; the owner resumes them.
func pauseAutomationsForSuspension(ctx context.Context, tx pgx.Tx, accountID string, now time.Time) ([]string, error) {
	rows, err := tx.Query(ctx, `SELECT id::text FROM automations WHERE account_id = $1 AND status = 'active' ORDER BY id FOR UPDATE`, accountID)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	reason := automations.PausedSuspended
	for _, id := range ids {
		if err := pauseAutomation(ctx, tx, accountID, id, &reason, now); err != nil {
			return nil, err
		}
	}
	return ids, nil
}

// backingStatus is the status an automation's backing campaigns have while
// it's in status.
func backingStatus(status string) string {
	if status == automations.StatusActive {
		return campaigns.StatusSending
	}
	return campaigns.StatusPaused
}

// setBacking moves an automation's live backing campaigns (sending or
// paused; never an ended one) to status inside tx, locking each one's
// queue row and then the campaign, as the dispatcher and Stop take them.
// Resumed ones are due on the dispatcher's next tick.
func setBacking(ctx context.Context, tx pgx.Tx, accountID, automationID, status string, now time.Time) error {
	rows, err := tx.Query(ctx, `
		SELECT s.campaign_id::text FROM automation_send_steps s JOIN campaigns c ON c.id = s.campaign_id
		WHERE s.automation_id::text = $1 AND c.account_id = $2 AND c.status IN ('sending', 'paused') AND c.status <> $3
		ORDER BY s.campaign_id`, automationID, accountID, status)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM send_queue WHERE campaign_id = $1 FOR UPDATE`, id); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `
			UPDATE campaigns SET status = $2, status_changed_at = $3, updated_at = $3
			WHERE id = $1 AND kind = 'automation' AND status IN ('sending', 'paused')`, id, status, now)
		if err != nil {
			return err
		}
		if tag.RowsAffected() > 0 && status == campaigns.StatusSending {
			if _, err := tx.Exec(ctx, `UPDATE send_queue SET run_at = least(run_at, $2) WHERE campaign_id = $1 AND done_at IS NULL`,
				id, now); err != nil {
				return err
			}
		}
	}
	return nil
}

// DeleteAutomation deletes a draft or paused automation: its backing
// campaigns end (EndBackingCampaigns: queued copies skipped, credits back),
// its active runs end (automation_deleted) and it goes with its versions.
// An active one is automations.ErrActive.
func (s *Service) DeleteAutomation(ctx context.Context, accountID, id string) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		a, err := automations.Lock(ctx, tx, accountID, id)
		if err != nil {
			return err
		}
		if a.Status == automations.StatusActive {
			return automations.ErrActive
		}
		now := s.now()
		if _, err := EndBackingCampaigns(ctx, tx, accountID, id, "skipped: the automation was deleted", now); err != nil {
			return err
		}
		return automations.DeleteTx(ctx, tx, accountID, id, now)
	})
}
