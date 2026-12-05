package automations

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/gremlin-technologies/mailgoose/internal/contacts"
)

// The runner (MG-140, docs/automations.md "How runs are carried out"): a
// worker loop that turns automation events into runs and moves runs
// through their steps. Each pass takes the unprocessed events first, then
// the runs that are due, up to PassLimit of each.
//
// An event starts a run in each active automation whose live trigger
// matches it, when the contact is subscribed, has no active run there, and
// never went through it before or the automation lets contacts go through
// more than once (reentry). A paused automation drops the event; an
// import's event starts nothing; an event more than MaxDepth deep starts
// nothing and marks the automations involved (loop_stopped_at). The event
// and the runs it starts share a transaction, so a crash repeats the event
// and the unique index on active runs stops a second run.
//
// A due run moves in its own transaction. Before each step it checks the
// contact (an unsubscribed, bounced, complained, unconfirmed or deleted
// contact ends the run), then records (run, step) in automation_run_steps
// before the step does anything: a row already there means the step ran
// (a wait whose time is up, or a retry), so the run only moves on. A step
// therefore runs at most once per run. A run follows the automation
// version it's on (automation_runs.version), which publishing moves
// forward; a paused automation's runs hold where they are, and run
// straight away once it's resumed if their time has come.

const (
	// MaxDepth is how deep automations may set each other off: an event
	// from a person, a form or an import is 0 deep, one from a step a run
	// at depth n took is n+1, and an event deeper than MaxDepth starts
	// nothing.
	MaxDepth = 3
	// PassLimit is the most events, and the most due runs, one pass takes.
	PassLimit = 500
	// RunEvery is how often the worker runs a pass when the last one
	// wasn't full.
	RunEvery = 2 * time.Second
	// RunRetryAfter is how long a run whose step failed waits before it's
	// tried again, so one failing run doesn't hold up the others.
	RunRetryAfter = time.Minute
)

// The states a run is in.
const (
	// RunActive is a run on its way through the steps.
	RunActive = "active"
	// RunCompleted is a run that reached the end of a path.
	RunCompleted = "completed"
	// RunExited is a run that ended early; its end_reason says why.
	RunExited = "exited"
)

// Why the runner ends a run before the end of its path.
const (
	// EndContactUnsubscribed is a run whose contact unsubscribed.
	EndContactUnsubscribed = "contact_unsubscribed"
	// EndContactBounced is a run whose contact bounced.
	EndContactBounced = "contact_bounced"
	// EndContactComplained is a run whose contact complained.
	EndContactComplained = "contact_complained"
	// EndContactUnconfirmed is a run whose contact was moved back to
	// unconfirmed.
	EndContactUnconfirmed = "contact_unconfirmed"
	// EndContactDeleted is a run whose contact was deleted.
	EndContactDeleted = "contact_deleted"
)

// The outcomes a step a run carried out records.
const (
	// OutcomeDone is a wait that's over, or a tag step.
	OutcomeDone = "done"
	// OutcomeYes is an if/else whose condition held.
	OutcomeYes = "yes"
	// OutcomeNo is an if/else whose condition didn't hold.
	OutcomeNo = "no"
	// OutcomeSkipped is a step that did nothing, such as a send step whose
	// copy wasn't sent; its reason says why (ReasonNoCredits and the rest).
	OutcomeSkipped = "skipped"
	// OutcomeSent is a send step whose copy went out (MG-141).
	OutcomeSent = "sent"
	// OutcomeFailed is a send step whose copy's last send attempt failed.
	OutcomeFailed = "failed"
)

// Pass is what one pass of the runner did.
type Pass struct {
	// Events counts the events processed.
	Events int
	// RunsStarted counts the runs those events started.
	RunsStarted int
	// StepsRun counts the steps runs carried out.
	StepsRun int
	// RunsCompleted counts the runs that reached the end of a path.
	RunsCompleted int
	// RunsExited counts the runs ended early (their contact can't get
	// mail any longer, or their step is gone).
	RunsExited int
	// LoopsStopped counts the events too deep to start anything.
	LoopsStopped int
	// CopiesQueued counts the copies send steps queued.
	CopiesQueued int
	// CopiesDone counts the runs woken because their copy was sent,
	// skipped or failed.
	CopiesDone int
	// Failed counts the events and runs that failed, to be tried again.
	Failed int
	// Full says a part of the pass took PassLimit items, so there may be
	// more waiting.
	Full bool
}

// Busy says whether the pass did anything worth logging.
func (p Pass) Busy() bool {
	return p.Events+p.RunsStarted+p.StepsRun+p.RunsCompleted+p.RunsExited+p.LoopsStopped+p.CopiesQueued+p.CopiesDone+p.Failed > 0
}

// Run runs a pass every poll until ctx ends, straight away again when a
// pass was full, logging each pass that did something at INFO.
func (s *Service) Run(ctx context.Context, log *slog.Logger, poll time.Duration) {
	for ctx.Err() == nil {
		p, err := s.RunPass(ctx, log)
		if err != nil && ctx.Err() == nil {
			log.ErrorContext(ctx, "automation pass stopped; it will be retried", "err", err)
		}
		if p.Busy() {
			log.InfoContext(ctx, "automation pass", "events", p.Events, "runs_started", p.RunsStarted,
				"steps_run", p.StepsRun, "runs_completed", p.RunsCompleted, "runs_exited", p.RunsExited,
				"loops_stopped", p.LoopsStopped, "copies_queued", p.CopiesQueued, "copies_done", p.CopiesDone, "failed", p.Failed)
		}
		if err == nil && p.Full {
			continue
		}
		select {
		case <-ctx.Done():
		case <-time.After(poll):
		}
	}
}

// RunPass runs one pass: the unprocessed events, then the runs whose
// copies are done are woken, then the due runs. An event or run that fails
// is logged and counted in Failed, and tried again later; an error means
// the pass itself couldn't go on.
func (s *Service) RunPass(ctx context.Context, log *slog.Logger) (Pass, error) {
	var p Pass
	plans := map[string]*plan{}
	if err := s.runEvents(ctx, log, plans, &p); err != nil {
		return p, err
	}
	woken, err := s.wakeRuns(ctx, s.now())
	if err != nil {
		return p, err
	}
	p.CopiesDone = woken
	err = s.runDue(ctx, log, plans, &p)
	return p, err
}

// event is an unprocessed automation_events row.
type event struct {
	id           int64
	accountID    string
	contactID    string
	typ          string
	tagID        *string
	formID       *string
	source       string
	depth        int
	automationID *string
}

// runEvents takes up to PassLimit unprocessed events, oldest first, and
// processes each in a savepoint of one transaction, so a failing event is
// left for the next pass and the others go ahead.
func (s *Service) runEvents(ctx context.Context, log *slog.Logger, plans map[string]*plan, p *Pass) error {
	now := s.now()
	var done Pass
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id, account_id::text, contact_id::text, type, tag_id::text, form_id::text, source, depth, automation_id::text
			FROM automation_events WHERE processed_at IS NULL ORDER BY id LIMIT $1 FOR UPDATE SKIP LOCKED`, PassLimit)
		if err != nil {
			return err
		}
		var events []event
		for rows.Next() {
			var e event
			if err := rows.Scan(&e.id, &e.accountID, &e.contactID, &e.typ, &e.tagID, &e.formID, &e.source, &e.depth,
				&e.automationID); err != nil {
				rows.Close()
				return err
			}
			events = append(events, e)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		done.Full = len(events) == PassLimit
		for _, e := range events {
			sp, err := tx.Begin(ctx)
			if err != nil {
				return err
			}
			started, stopped, err := s.startRuns(ctx, sp, e, plans, now)
			if err == nil {
				_, err = sp.Exec(ctx, `UPDATE automation_events SET processed_at = $2 WHERE id = $1`, e.id, now)
			}
			if err != nil {
				if rbErr := sp.Rollback(ctx); rbErr != nil {
					return rbErr
				}
				log.ErrorContext(ctx, "automation event failed; it will be retried", "event", e.id, "err", err)
				done.Failed++
				continue
			}
			if err := sp.Commit(ctx); err != nil {
				return err
			}
			done.Events++
			done.RunsStarted += started
			if stopped {
				done.LoopsStopped++
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	p.Events, p.RunsStarted, p.LoopsStopped, p.Failed = done.Events, done.RunsStarted, done.LoopsStopped, done.Failed
	p.Full = p.Full || done.Full
	return nil
}

// match is an active automation whose live trigger matches an event.
type match struct {
	id      string
	version int
}

// startRuns starts the runs event e calls for, in tx, and returns how many
// it started, and whether it was too deep and stopped a loop.
func (s *Service) startRuns(ctx context.Context, tx pgx.Tx, e event, plans map[string]*plan, now time.Time) (int, bool, error) {
	if e.source == string(contacts.FromImport) {
		return 0, false, nil
	}
	// Only active automations: a paused one drops the event.
	rows, err := tx.Query(ctx, `
		SELECT a.id::text, a.live_version
		FROM automations a JOIN automation_versions v ON v.automation_id = a.id AND v.version = a.live_version
		WHERE a.account_id = $1 AND a.status = 'active' AND v.definition->'trigger'->>'type' = $2::text
			AND CASE WHEN $2::text = 'signed_up'
				THEN v.definition->'trigger'->>'form_id' IS NULL OR lower(v.definition->'trigger'->>'form_id') = $3::text
				ELSE lower(v.definition->'trigger'->>'tag_id') = $4::text END
		ORDER BY a.id`, e.accountID, e.typ, e.formID, e.tagID)
	if err != nil {
		return 0, false, err
	}
	matches, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (match, error) {
		var m match
		err := row.Scan(&m.id, &m.version)
		return m, err
	})
	if err != nil || len(matches) == 0 {
		return 0, false, err
	}
	if e.depth > MaxDepth {
		// A loop between automations: mark the ones it would have started
		// and the one whose step made the event.
		ids := make([]string, 0, len(matches)+1)
		for _, m := range matches {
			ids = append(ids, m.id)
		}
		if e.automationID != nil {
			ids = append(ids, *e.automationID)
		}
		_, err := tx.Exec(ctx, `UPDATE automations SET loop_stopped_at = $3 WHERE account_id = $1 AND id::text = ANY($2)`,
			e.accountID, ids, now)
		return 0, true, err
	}
	var status string
	err = tx.QueryRow(ctx, `SELECT status FROM contacts WHERE id = $1 AND account_id = $2`, e.contactID, e.accountID).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && status != contacts.StatusSubscribed) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	started := 0
	for _, m := range matches {
		pl, err := loadPlan(ctx, tx, plans, m.id, m.version)
		if err != nil {
			return 0, false, err
		}
		var first *string
		if len(pl.def.Steps) > 0 {
			first = &pl.def.Steps[0].ID
		}
		// The unique index on active runs stops a second one; without
		// reentry, any earlier run stops a new one.
		tag, err := tx.Exec(ctx, `
			INSERT INTO automation_runs (account_id, automation_id, contact_id, version, step_id, due_at, depth, started_at)
			SELECT $1::uuid, $2::uuid, $3::uuid, $4::integer, $5::text, $6::timestamptz, $7::integer, $6::timestamptz
			WHERE $8::boolean OR NOT EXISTS (SELECT 1 FROM automation_runs WHERE automation_id = $2::uuid AND contact_id = $3::uuid)
			ON CONFLICT (automation_id, contact_id) WHERE status = 'active' DO NOTHING`,
			e.accountID, m.id, e.contactID, m.version, first, now, e.depth, pl.def.Reentry)
		if err != nil {
			return 0, false, err
		}
		started += int(tag.RowsAffected())
	}
	return started, false, nil
}

// runDue moves up to PassLimit due runs of active automations, each in its
// own transaction. A run that fails waits RunRetryAfter and is tried
// again.
func (s *Service) runDue(ctx context.Context, log *slog.Logger, plans map[string]*plan, p *Pass) error {
	for range PassLimit {
		claimed, err := s.runOne(ctx, log, plans, p)
		if err != nil {
			return err
		}
		if !claimed {
			return nil
		}
	}
	p.Full = true
	return nil
}

// run is a claimed automation_runs row.
type run struct {
	id           int64
	accountID    string
	automationID string
	contactID    *string
	version      int
	stepID       *string
	depth        int
	// copyID is the copy the run waits for at its send step (MG-141).
	copyID *int64
}

// result is what moving one run did.
type result struct {
	steps int
	ended string
	// copies counts the copies queued.
	copies int
	// creditsWait says the run found no credits for its copy, so the
	// owner may need telling once the transaction commits.
	creditsWait bool
}

// runOne claims the run due first and moves it as far as it goes. It
// reports whether there was one; an error is one the pass can't go on
// after.
func (s *Service) runOne(ctx context.Context, log *slog.Logger, plans map[string]*plan, p *Pass) (bool, error) {
	now := s.now()
	var r run
	var res result
	claimed := false
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			SELECT r.id, r.account_id::text, r.automation_id::text, r.contact_id::text, r.version, r.step_id, r.depth, r.copy_id
			FROM automation_runs r JOIN automations a ON a.id = r.automation_id
			WHERE r.status = 'active' AND r.due_at <= $1 AND a.status = 'active'
			ORDER BY r.due_at, r.id LIMIT 1 FOR UPDATE OF r SKIP LOCKED`, now).
			Scan(&r.id, &r.accountID, &r.automationID, &r.contactID, &r.version, &r.stepID, &r.depth, &r.copyID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		claimed = true
		res, err = s.advance(ctx, tx, &r, plans, now)
		return err
	})
	if err == nil {
		p.StepsRun += res.steps
		p.CopiesQueued += res.copies
		if res.creditsWait {
			s.noticeCredits(ctx, log, r.accountID, r.automationID, now)
		}
		switch res.ended {
		case "":
		case RunCompleted:
			p.RunsCompleted++
		default:
			p.RunsExited++
		}
		return claimed, nil
	}
	if !claimed || ctx.Err() != nil {
		return false, err
	}
	log.ErrorContext(ctx, "automation run failed; it will be retried", "run", r.id, "automation", r.automationID, "err", err)
	p.Failed++
	if _, err := s.DB.Exec(ctx, `UPDATE automation_runs SET due_at = $2 WHERE id = $1 AND status = 'active'`,
		r.id, now.Add(RunRetryAfter)); err != nil {
		return false, err
	}
	return true, nil
}

// advance carries out r's steps in tx until it waits or ends.
func (s *Service) advance(ctx context.Context, tx pgx.Tx, r *run, plans map[string]*plan, now time.Time) (result, error) {
	var res result
	pl, err := loadPlan(ctx, tx, plans, r.automationID, r.version)
	if err != nil {
		return res, err
	}
	for {
		if r.stepID == nil {
			res.ended = RunCompleted
			_, err := tx.Exec(ctx, `UPDATE automation_runs SET status = 'completed', step_id = NULL, due_at = NULL, copy_id = NULL,
				ended_at = $2 WHERE id = $1`, r.id, now)
			return res, err
		}
		reason, err := exitReason(ctx, tx, r)
		if err != nil {
			return res, err
		}
		pos, ok := pl.at[*r.stepID]
		if reason == "" && !ok {
			reason = EndStepRemoved
		}
		if reason != "" {
			// A run leaving a send step whose copy is done records how the
			// copy went first, so the step shows it.
			if ok && r.copyID != nil {
				if err := s.settleCopy(ctx, tx, r, *r.stepID, now); err != nil {
					return res, err
				}
			}
			res.ended = reason
			_, err := tx.Exec(ctx, `UPDATE automation_runs SET status = 'exited', end_reason = $2, due_at = NULL, copy_id = NULL,
				ended_at = $3 WHERE id = $1`, r.id, reason, now)
			return res, err
		}
		step := pos.path[pos.i]
		tag, err := tx.Exec(ctx, `INSERT INTO automation_run_steps (run_id, step_id, started_at) VALUES ($1, $2, $3)
			ON CONFLICT DO NOTHING`, r.id, step.ID, now)
		if err != nil {
			return res, err
		}
		var sr stepResult
		finished := false
		if tag.RowsAffected() == 0 {
			// It ran already: a wait whose time is up, a send step waiting
			// on its copy or for credits, or a retry.
			var outcome *string
			var reached time.Time
			if err := tx.QueryRow(ctx, `SELECT outcome, started_at FROM automation_run_steps WHERE run_id = $1 AND step_id = $2`,
				r.id, step.ID).Scan(&outcome, &reached); err != nil {
				return res, err
			}
			switch {
			case outcome != nil:
				// Finished: move on the way it went.
				sr.outcome, finished = *outcome, true
			case step.Type == StepSendEmail:
				if r.copyID != nil {
					sr, err = s.checkCopy(ctx, tx, r)
				} else {
					sr, err = s.sendStep(ctx, tx, r, step, reached, now, &res)
				}
				if err == nil {
					err = s.stepDone(r, step)
				}
				if err != nil {
					return res, err
				}
			default:
				sr.outcome = OutcomeDone
			}
		} else {
			res.steps++
			sr, err = s.carryOut(ctx, tx, r, step, now, &res)
			if err == nil {
				err = s.stepDone(r, step)
			}
			if err != nil {
				return res, err
			}
		}
		if sr.wait > 0 {
			// The step stays recorded but unfinished, and the run waits on
			// it: a wait, or a send step's copy or credits.
			if _, err := tx.Exec(ctx, `UPDATE automation_run_steps SET reason = $3, detail = $4 WHERE run_id = $1 AND step_id = $2`,
				r.id, step.ID, sr.reason, sr.detail); err != nil {
				return res, err
			}
			_, err := tx.Exec(ctx, `UPDATE automation_runs SET due_at = $2, copy_id = $3 WHERE id = $1`, r.id, now.Add(sr.wait), r.copyID)
			return res, err
		}
		if !finished {
			if _, err := tx.Exec(ctx, `UPDATE automation_run_steps SET finished_at = $3, outcome = $4, reason = $5, detail = $6
				WHERE run_id = $1 AND step_id = $2`, r.id, step.ID, now, sr.outcome, sr.reason, sr.detail); err != nil {
				return res, err
			}
		}
		r.stepID = pl.next(pos, sr.outcome)
		r.copyID = nil
		if _, err := tx.Exec(ctx, `UPDATE automation_runs SET step_id = $2, due_at = $3, copy_id = NULL WHERE id = $1`,
			r.id, r.stepID, now); err != nil {
			return res, err
		}
	}
}

// settleCopy records the outcome of r's send step at stepID when its copy
// is done, and leaves the step as it is while the copy is on its way.
func (s *Service) settleCopy(ctx context.Context, tx pgx.Tx, r *run, stepID string, now time.Time) error {
	sr, err := s.checkCopy(ctx, tx, r)
	if err != nil || sr.outcome == "" {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE automation_run_steps SET finished_at = $3, outcome = $4, reason = $5, detail = $6
		WHERE run_id = $1 AND step_id = $2 AND outcome IS NULL`, r.id, stepID, now, sr.outcome, sr.reason, sr.detail)
	return err
}

// stepDone calls the test hook that fails a run after a step, before its
// transaction commits.
func (s *Service) stepDone(r *run, step *Step) error {
	if s.afterStep == nil {
		return nil
	}
	return s.afterStep(r.id, step.ID)
}

// exitReason says why r can't go on with its contact: "" when the contact
// is still subscribed.
func exitReason(ctx context.Context, tx pgx.Tx, r *run) (string, error) {
	if r.contactID == nil {
		return EndContactDeleted, nil
	}
	var status string
	err := tx.QueryRow(ctx, `SELECT status FROM contacts WHERE id = $1`, *r.contactID).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return EndContactDeleted, nil
	}
	if err != nil {
		return "", err
	}
	switch status {
	case contacts.StatusSubscribed:
		return "", nil
	case contacts.StatusUnsubscribed:
		return EndContactUnsubscribed, nil
	case contacts.StatusBounced:
		return EndContactBounced, nil
	case contacts.StatusComplained:
		return EndContactComplained, nil
	default:
		return EndContactUnconfirmed, nil
	}
}

// carryOut does one step for r: its outcome with a reason and a detail
// for a person, or how long the run waits at the step.
func (s *Service) carryOut(ctx context.Context, tx pgx.Tx, r *run, step *Step, now time.Time, res *result) (stepResult, error) {
	done := func(detail *string) (stepResult, error) { return stepResult{outcome: OutcomeDone, detail: detail}, nil }
	switch step.Type {
	case StepWait:
		if w := step.Wait(); w > 0 {
			return stepResult{wait: w}, nil
		}
		return done(nil)
	case StepAddTag, StepRemoveTag:
		if step.TagID == nil {
			return stepResult{outcome: OutcomeSkipped, detail: note("The step has no tag.")}, nil
		}
		add := step.Type == StepAddTag
		changed, err := contacts.SetTag(ctx, tx, r.accountID, *r.contactID, *step.TagID, add,
			contacts.Origin{Source: contacts.FromAutomation, Depth: r.depth + 1, AutomationID: r.automationID}, now)
		if err != nil {
			return stepResult{}, err
		}
		switch {
		case changed:
			return done(nil)
		case add:
			return done(note("The contact already had the tag, or the tag was deleted."))
		default:
			return done(note("The contact didn't have the tag, or the tag was deleted."))
		}
	case StepBranch:
		yes, err := evaluate(ctx, tx, r, step.Condition)
		if err != nil {
			return stepResult{}, err
		}
		if yes {
			return stepResult{outcome: OutcomeYes}, nil
		}
		return stepResult{outcome: OutcomeNo}, nil
	case StepSendEmail:
		return s.sendStep(ctx, tx, r, step, now, now, res)
	default:
		return stepResult{}, fmt.Errorf("automations: step %s has unknown type %q", step.ID, step.Type)
	}
}

// evaluate says whether an if/else's condition holds for r's contact. A
// condition naming a tag, field or step that's gone (or none yet) doesn't
// hold, except field_empty, which does.
func evaluate(ctx context.Context, tx pgx.Tx, r *run, c *Condition) (bool, error) {
	if c == nil {
		return false, nil
	}
	contactID := *r.contactID
	switch c.Type {
	case CondHasTag:
		if c.TagID == nil {
			return false, nil
		}
		var has bool
		err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM contact_tags WHERE contact_id = $1 AND tag_id = $2)`,
			contactID, *c.TagID).Scan(&has)
		return has, err
	case CondFieldSet, CondFieldEmpty, CondFieldEquals:
		var value *string
		if c.FieldID != nil {
			err := tx.QueryRow(ctx, `
				SELECT c.fields->>f.key FROM contacts c JOIN contact_fields f ON f.account_id = c.account_id AND f.id = $3
				WHERE c.id = $2 AND c.account_id = $1`, r.accountID, contactID, *c.FieldID).Scan(&value)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return false, err
			}
		}
		v := ""
		if value != nil {
			v = strings.TrimSpace(*value)
		}
		switch c.Type {
		case CondFieldSet:
			return c.FieldID != nil && v != "", nil
		case CondFieldEmpty:
			return v == "", nil
		default:
			return c.FieldID != nil && c.Value != nil && strings.EqualFold(v, strings.TrimSpace(*c.Value)), nil
		}
	case CondOpened, CondClicked:
		if c.StepID == nil {
			return false, nil
		}
		typ := "open"
		if c.Type == CondClicked {
			typ = "click"
		}
		// The run's copy of that step's email, on its backing campaign,
		// opened or clicked (tracked opens and clicks only).
		var did bool
		err := tx.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM automation_send_steps s
				JOIN campaign_recipients cr ON cr.campaign_id = s.campaign_id AND cr.run_id = $2
				JOIN engagement_events e ON e.recipient_id = cr.id AND e.type = $4
				WHERE s.automation_id = $1 AND s.step_id = $3)`, r.automationID, r.id, *c.StepID, typ).Scan(&did)
		return did, err
	default:
		return false, fmt.Errorf("automations: unknown condition %q", c.Type)
	}
}

// plan is one automation version's definition, with where each step is.
type plan struct {
	def *Definition
	at  map[string]position
}

// position is where a step is: its path and its place on it.
type position struct {
	path []*Step
	i    int
}

// loadPlan reads an automation version's definition, once per pass:
// versions never change.
func loadPlan(ctx context.Context, tx pgx.Tx, plans map[string]*plan, automationID string, version int) (*plan, error) {
	key := fmt.Sprintf("%s/%d", automationID, version)
	if pl, ok := plans[key]; ok {
		return pl, nil
	}
	var raw []byte
	if err := tx.QueryRow(ctx, `SELECT definition FROM automation_versions WHERE automation_id = $1 AND version = $2`,
		automationID, version).Scan(&raw); err != nil {
		return nil, fmt.Errorf("automations: reading %s version %d: %w", automationID, version, err)
	}
	def, err := Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("automations: reading %s version %d: %w", automationID, version, err)
	}
	pl := newPlan(def)
	plans[key] = pl
	return pl, nil
}

func newPlan(def *Definition) *plan {
	pl := &plan{def: def, at: map[string]position{}}
	var walk func([]*Step)
	walk = func(path []*Step) {
		for i, s := range path {
			pl.at[s.ID] = position{path: path, i: i}
			walk(s.Yes)
			walk(s.No)
		}
	}
	walk(def.Steps)
	return pl
}

// next is the step after the one at pos, which ended with outcome: an
// if/else goes to the first step of its Yes or No path, any other step to
// the one after it on its path. nil is the end of the path.
func (pl *plan) next(pos position, outcome string) *string {
	s := pos.path[pos.i]
	var path []*Step
	i := 0
	if s.Type == StepBranch {
		path = s.No
		if outcome == OutcomeYes {
			path = s.Yes
		}
	} else {
		path, i = pos.path, pos.i+1
	}
	if i >= len(path) {
		return nil
	}
	return &path[i].ID
}
