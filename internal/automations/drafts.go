package automations

import (
	"bytes"
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"
)

// editDraft changes an automation's draft under a row lock, if
// draftVersion is still its draft_version (*VersionError otherwise). op
// gets the draft to change in place, and the step ids it must not give
// out: every id the automation has ever had (automations.step_ids) and
// those its draft and live version have. The new draft's ids are added to
// step_ids, so none is given out again. A change that leaves the draft as
// it was saves nothing and keeps the draft_version.
func (s *Service) editDraft(ctx context.Context, accountID, id string, draftVersion int,
	op func(tx pgx.Tx, cur *Automation, d *Definition, used []string) error) (*Automation, error) {
	if !uuidPattern.MatchString(id) {
		return nil, ErrNotFound
	}
	var a *Automation
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		cur, err := scan(tx.QueryRow(ctx, `SELECT `+columns+from+` WHERE a.account_id = $1 AND a.id = $2 FOR UPDATE OF a`, accountID, id))
		if err != nil {
			return err
		}
		if cur.DraftVersion != draftVersion {
			return &VersionError{Current: cur.DraftVersion}
		}
		var stepIDs []string
		if err := tx.QueryRow(ctx, `SELECT step_ids FROM automations WHERE id = $1`, id).Scan(&stepIDs); err != nil {
			return err
		}
		before, err := json.Marshal(cur.Draft)
		if err != nil {
			return err
		}
		used := append(append([]string{}, stepIDs...), cur.Draft.StepIDs()...)
		if cur.Live != nil {
			used = append(used, cur.Live.StepIDs()...)
		}
		// op works on a copy, so cur keeps the draft as it was.
		d, err := Parse(before)
		if err != nil {
			return err
		}
		if err := op(tx, cur, d, used); err != nil {
			return err
		}
		after, err := json.Marshal(d)
		if err != nil {
			return err
		}
		// A document that reads back differently isn't one to save.
		if _, err := Parse(after); err != nil {
			return err
		}
		if !bytes.Equal(before, after) {
			known := map[string]bool{}
			for _, sid := range stepIDs {
				known[sid] = true
			}
			for _, sid := range d.StepIDs() {
				if !known[sid] {
					known[sid] = true
					stepIDs = append(stepIDs, sid)
				}
			}
			if stepIDs == nil {
				stepIDs = []string{}
			}
			if _, err := tx.Exec(ctx, `UPDATE automations SET draft = $2, draft_version = draft_version + 1, step_ids = $3, updated_at = $4
				WHERE id = $1`, id, after, stepIDs, s.now()); err != nil {
				return err
			}
		}
		a, err = get(ctx, tx, accountID, id)
		return err
	})
	return a, err
}

// ChangeSteps runs op, one of the Definition's step operations bound to
// its arguments, on the automation's draft and saves the result, if
// draftVersion is still the draft's version (*VersionError otherwise). op
// gets the step ids it must not give out, for AddStep. On an active or
// paused automation it changes the draft, which reaches runs only once
// it's published.
func (s *Service) ChangeSteps(ctx context.Context, accountID, id string, draftVersion int,
	op func(d *Definition, used []string) error) (*Automation, error) {
	return s.editDraft(ctx, accountID, id, draftVersion, func(_ pgx.Tx, _ *Automation, d *Definition, used []string) error {
		return op(d, used)
	})
}

// ReplaceDraft replaces the automation's whole draft with d (from Parse),
// if draftVersion is still the draft's version. Steps d gives ids keep
// them; steps without one get new ids. An id the automation once had for a
// step that's in neither its draft nor its live version is refused (a
// *DefinitionError), since step ids are never reused. The trigger's tag or
// form must be the account's (*RefError), as for Update, unless it's the
// trigger the draft already has.
func (s *Service) ReplaceDraft(ctx context.Context, accountID, id string, draftVersion int, nd *Definition) (*Automation, error) {
	return s.editDraft(ctx, accountID, id, draftVersion, func(tx pgx.Tx, cur *Automation, d *Definition, used []string) error {
		keep := cur.Draft.StepIDs()
		if cur.Live != nil {
			keep = append(keep, cur.Live.StepIDs()...)
		}
		if err := nd.CheckIDs(used, keep); err != nil {
			return err
		}
		// A trigger kept as it was isn't checked again, so a draft whose
		// trigger tag was deleted since still round-trips.
		was, _ := json.Marshal(cur.Draft.Trigger)
		now, _ := json.Marshal(nd.Trigger)
		if !bytes.Equal(was, now) {
			if err := checkTrigger(ctx, tx, accountID, nd.Trigger); err != nil {
				return err
			}
		}
		*d = *nd
		if d.Steps == nil {
			d.Steps = []*Step{}
		}
		d.AssignIDs(used)
		return nil
	})
}
