// Package automations keeps an account's automations (MG-135,
// docs/automations.md): a trigger and a short list of steps, kept as a
// definition document. An automation is edited as a draft; turning it on
// and publishing (later tickets) copy the draft into a numbered version
// that runs use.
package automations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/gremlin-technologies/mailgoose/internal/auth"
)

// The states an automation is in.
const (
	StatusDraft  = "draft"
	StatusActive = "active"
	StatusPaused = "paused"
)

const (
	// MaxNameLen is the most characters an automation's name may have.
	MaxNameLen = 100
	// FreeLimit and PaidLimit are the most automations, in any state, an
	// account on each plan may have. They're the same today, since every
	// feature is free; a higher paid limit can become an upgrade later.
	// Limit picks between them.
	FreeLimit = 20
	// PaidLimit is FreeLimit's counterpart for paid accounts.
	PaidLimit = 20
)

// Limit is the most automations an account on plan ("free" or "paid") may
// have.
func Limit(plan string) int {
	if plan == "free" {
		return FreeLimit
	}
	return PaidLimit
}

var (
	// ErrNotFound means no automation with that id in the account.
	ErrNotFound = errors.New("automations: not found")
	// ErrExists means the account has an automation with that name,
	// ignoring case.
	ErrExists = errors.New("automations: name taken")
	// ErrActive means the automation is on, so it can't be deleted until
	// it's paused.
	ErrActive = errors.New("automations: active")
)

// LimitError is an account with as many automations as its plan allows.
type LimitError struct {
	Limit int
	Count int
}

func (e *LimitError) Error() string {
	return fmt.Sprintf("automations: %d of %d automations", e.Count, e.Limit)
}

// RefError is a trigger naming a tag or form the account doesn't have.
// Code is unknown_tag or unknown_form; Field is where, such as
// trigger.tag_id.
type RefError struct {
	Code, Field, ID string
}

func (e *RefError) Error() string {
	return fmt.Sprintf("automations: %s %s: %s", e.Field, e.ID, e.Code)
}

// Automation is one of an account's automations.
type Automation struct {
	ID     string
	Name   string
	Status string
	// PausedReason says why a paused automation is paused; nil otherwise.
	PausedReason *string
	// Draft is the definition being edited.
	Draft *Definition
	// DraftVersion counts the draft's changes, for optimistic saves.
	DraftVersion int
	// Live is the published definition runs use, and LiveVersion its
	// number; both nil until the automation is first turned on.
	Live        *Definition
	LiveVersion *int
	// ActivatedAt is when it was first turned on; nil until then.
	ActivatedAt *time.Time
	// LoopStoppedAt is when the runner last stopped a loop between
	// automations on this one (MG-140); nil when it hasn't since the last
	// publish.
	LoopStoppedAt *time.Time
	CreatedAt     time.Time
	UpdatedAt     time.Time

	// Sends are the live version's send steps with the email each one's
	// backing campaign holds (MG-139); empty until it's turned on.
	Sends []PublishedSend

	// refs says which tags, fields, emails and forms the draft names are
	// the account's; the Service fills it in.
	refs *Refs
}

// Problems lists the draft's gaps (Definition.ProblemsWith), including
// tags, fields, emails and forms it names that the account doesn't have
// (any longer).
func (a *Automation) Problems() []Problem { return a.Draft.ProblemsWith(a.refs) }

// VersionError means a change named a draft_version that isn't the
// automation's current one: its draft changed since it was read.
type VersionError struct {
	Current int
}

func (e *VersionError) Error() string {
	return fmt.Sprintf("automations: draft version is %d", e.Current)
}

// Service keeps automations.
type Service struct {
	DB  *pgxpool.Pool
	Now func() time.Time

	// Copies queues and checks the copies send steps send (MG-141); the
	// worker sets sending.AutomationCopies. A run reaching a send step
	// without it fails and is retried.
	Copies Copies
	// CreditsNotice tells an automation's owner its runs are waiting for
	// credits (sending.Notices.WaitingForCredits); nil tells nobody.
	CreditsNotice func(ctx context.Context, w CreditsWait)

	// afterStep, when set, is called after each step the runner carries
	// out, before its transaction commits; an error fails the run there.
	// Tests use it to stand for a crash mid-step.
	afterStep func(runID int64, stepID string) error
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func normalizeName(raw string) (string, error) {
	n := strings.TrimSpace(raw)
	if n == "" || utf8.RuneCountInString(n) > MaxNameLen || strings.ContainsAny(n, "\r\n") {
		return "", &auth.ValidationError{Code: "invalid_automation_name", Field: "name",
			Message: fmt.Sprintf("An automation's name is 1 to %d characters on one line.", MaxNameLen)}
	}
	return n, nil
}

const columns = `a.id, a.name, a.status, a.paused_reason, a.draft, a.draft_version, a.live_version, v.definition,
	a.activated_at, a.loop_stopped_at, a.created_at, a.updated_at`

const from = ` FROM automations a LEFT JOIN automation_versions v ON v.automation_id = a.id AND v.version = a.live_version`

func scan(row pgx.Row) (*Automation, error) {
	var a Automation
	var draft, live []byte
	err := row.Scan(&a.ID, &a.Name, &a.Status, &a.PausedReason, &draft, &a.DraftVersion, &a.LiveVersion, &live,
		&a.ActivatedAt, &a.LoopStoppedAt, &a.CreatedAt, &a.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if a.Draft, err = Parse(draft); err != nil {
		return nil, fmt.Errorf("automations: reading %s's draft: %w", a.ID, err)
	}
	if live != nil {
		if a.Live, err = Parse(live); err != nil {
			return nil, fmt.Errorf("automations: reading %s's live version: %w", a.ID, err)
		}
	}
	return &a, nil
}

// querier is a pool or a transaction.
type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// loadRefs works out, for each automation, which of the tags, fields,
// emails and forms its draft names are the account's, looking each kind up
// once for all of them.
func loadRefs(ctx context.Context, db querier, accountID string, as ...*Automation) error {
	var tags, fields, emails, forms []string
	for _, a := range as {
		t, f, e, fo := a.Draft.References()
		tags, fields, emails, forms = append(tags, t...), append(fields, f...), append(emails, e...), append(forms, fo...)
	}
	have := func(table string, ids []string) (map[string]bool, error) {
		out := map[string]bool{}
		if len(ids) == 0 {
			return out, nil
		}
		rows, err := db.Query(ctx, `SELECT id::text FROM `+table+` WHERE account_id = $1 AND id::text = ANY($2)`, accountID, ids)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return nil, err
			}
			out[id] = true
		}
		return out, rows.Err()
	}
	refs := &Refs{}
	var err error
	if refs.Tags, err = have("tags", tags); err != nil {
		return err
	}
	if refs.Fields, err = have("contact_fields", fields); err != nil {
		return err
	}
	if refs.Emails, err = have("emails", emails); err != nil {
		return err
	}
	if refs.Forms, err = have("forms", forms); err != nil {
		return err
	}
	for _, a := range as {
		a.refs = refs
	}
	return loadSends(ctx, db, as...)
}

// get reads one automation with its refs.
func get(ctx context.Context, db querier, accountID, id string) (*Automation, error) {
	a, err := scan(db.QueryRow(ctx, `SELECT `+columns+from+` WHERE a.account_id = $1 AND a.id = $2`, accountID, id))
	if err != nil {
		return nil, err
	}
	return a, loadRefs(ctx, db, accountID, a)
}

// checkTrigger checks that the tag or form a trigger names is one of the
// account's.
func checkTrigger(ctx context.Context, db querier, accountID string, t *Trigger) error {
	if t == nil {
		return nil
	}
	check := func(table, code, field string, id *string) error {
		if id == nil {
			return nil
		}
		var ok bool
		if err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM `+table+` WHERE account_id = $1 AND id = $2)`, accountID, *id).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return &RefError{Code: code, Field: field, ID: *id}
		}
		return nil
	}
	if err := check("tags", "unknown_tag", "trigger.tag_id", t.TagID); err != nil {
		return err
	}
	return check("forms", "unknown_form", "trigger.form_id", t.FormID)
}

// Create makes a draft automation with the trigger given (nil for none
// yet) and no steps. An account has at most its plan's Limit automations
// (*LimitError past it).
func (s *Service) Create(ctx context.Context, accountID, name string, trigger *Trigger, reentry bool) (*Automation, error) {
	name, err := normalizeName(name)
	if err != nil {
		return nil, err
	}
	d := New(trigger)
	d.Reentry = reentry
	raw, err := json.Marshal(d)
	if err != nil {
		return nil, err
	}
	var a *Automation
	err = pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		// Locking the account row keeps two creates from both taking the
		// last place.
		var plan string
		if err := tx.QueryRow(ctx, `SELECT plan FROM accounts WHERE id = $1 FOR UPDATE`, accountID).Scan(&plan); err != nil {
			return fmt.Errorf("read plan: %w", err)
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM automations WHERE account_id = $1`, accountID).Scan(&n); err != nil {
			return err
		}
		if limit := Limit(plan); n >= limit {
			return &LimitError{Limit: limit, Count: n}
		}
		if err := checkTrigger(ctx, tx, accountID, trigger); err != nil {
			return err
		}
		var id string
		err := tx.QueryRow(ctx, `INSERT INTO automations (account_id, name, draft, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $4) RETURNING id`, accountID, name, raw, s.now()).Scan(&id)
		if isUniqueViolation(err) {
			return ErrExists
		}
		if err != nil {
			return err
		}
		a, err = get(ctx, tx, accountID, id)
		return err
	})
	return a, err
}

// Get returns one of the account's automations.
func (s *Service) Get(ctx context.Context, accountID, id string) (*Automation, error) {
	if !uuidPattern.MatchString(id) {
		return nil, ErrNotFound
	}
	return get(ctx, s.DB, accountID, id)
}

// Cursor is the keyset position after an automation in List order.
type Cursor struct {
	Name string
	ID   string
}

// List returns up to limit of the account's automations by name, after
// the cursor when one is given. A name, when given, picks the automation
// with that name, ignoring case.
func (s *Service) List(ctx context.Context, accountID, name string, after *Cursor, limit int) ([]*Automation, error) {
	q := `SELECT ` + columns + from + ` WHERE a.account_id = $1`
	args := []any{accountID}
	if n := strings.TrimSpace(name); n != "" {
		args = append(args, n)
		q += fmt.Sprintf(` AND lower(a.name) = lower($%d)`, len(args))
	}
	if after != nil {
		args = append(args, after.Name, after.ID)
		q += fmt.Sprintf(` AND (lower(a.name), a.id) > (lower($%d), $%d::uuid)`, len(args)-1, len(args))
	}
	args = append(args, limit)
	q += fmt.Sprintf(` ORDER BY lower(a.name), a.id LIMIT $%d`, len(args))
	rows, err := s.DB.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Automation
	for rows.Next() {
		a, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, loadRefs(ctx, s.DB, accountID, out...)
}

// Update is a change to an automation. Nil fields stay as they are.
type Update struct {
	Name *string
	// SetTrigger replaces the draft's trigger with Trigger, which may be
	// nil to clear it.
	SetTrigger bool
	Trigger    *Trigger
	Reentry    *bool
}

// Update renames an automation, or changes its draft's trigger or reentry
// setting. A change to the draft counts a new draft version; a rename
// doesn't, since the name isn't part of the definition. On an active or
// paused automation the change is to its draft, and reaches runs only once
// it's published.
func (s *Service) Update(ctx context.Context, accountID, id string, u Update) (*Automation, error) {
	if !uuidPattern.MatchString(id) {
		return nil, ErrNotFound
	}
	var name *string
	if u.Name != nil {
		n, err := normalizeName(*u.Name)
		if err != nil {
			return nil, err
		}
		name = &n
	}
	var a *Automation
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		cur, err := scan(tx.QueryRow(ctx, `SELECT `+columns+from+` WHERE a.account_id = $1 AND a.id = $2 FOR UPDATE OF a`, accountID, id))
		if err != nil {
			return err
		}
		var draft []byte
		if u.SetTrigger || u.Reentry != nil {
			d := cur.Draft
			if u.SetTrigger {
				if err := checkTrigger(ctx, tx, accountID, u.Trigger); err != nil {
					return err
				}
				d.Trigger = u.Trigger
			}
			if u.Reentry != nil {
				d.Reentry = *u.Reentry
			}
			if draft, err = json.Marshal(d); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `
			UPDATE automations SET name = coalesce($3, name), draft = coalesce($4, draft),
				draft_version = draft_version + CASE WHEN $4::jsonb IS NULL THEN 0 ELSE 1 END, updated_at = $5
			WHERE account_id = $1 AND id = $2`, accountID, id, name, draft, s.now())
		if isUniqueViolation(err) {
			return ErrExists
		}
		if err != nil {
			return err
		}
		a, err = get(ctx, tx, accountID, id)
		return err
	})
	return a, err
}

// Delete deletes a draft or paused automation and its versions, and ends
// its runs (DeleteTx). An active one is refused (ErrActive): pause it
// first, so no run is mid-step. An automation that was ever turned on has
// backing campaigns to end too, so the API deletes through the sending
// package (Service.DeleteAutomation), which does both.
func (s *Service) Delete(ctx context.Context, accountID, id string) error {
	if !uuidPattern.MatchString(id) {
		return ErrNotFound
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		return DeleteTx(ctx, tx, accountID, id, s.now())
	})
}
