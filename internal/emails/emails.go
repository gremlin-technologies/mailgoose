package emails

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	// ErrNotFound means no email with that id in the account.
	ErrNotFound = errors.New("email not found")
	// ErrInvalidName means a name that's empty or over 200 characters.
	ErrInvalidName = errors.New("invalid email name")
	// ErrInvalidKind means a kind other than blocks or html.
	ErrInvalidKind = errors.New("invalid email kind")
)

// VersionError means an update named a version that isn't the email's
// current one: someone saved it since it was read.
type VersionError struct {
	Current int
}

func (e *VersionError) Error() string {
	return fmt.Sprintf("email version is %d", e.Current)
}

// AutomationRef names an automation that uses an email.
type AutomationRef struct {
	ID   string
	Name string
}

// InUseError means an email can't be deleted because the draft or live
// version of automations sends it (MG-136): their send steps would be left
// with nothing to send.
type InUseError struct {
	Automations []AutomationRef
}

func (e *InUseError) Error() string {
	return fmt.Sprintf("email is used by %d automations", len(e.Automations))
}

// MaxNameChars is the longest email name.
const MaxNameChars = 200

// Email is one of an account's emails.
type Email struct {
	ID        string
	AccountID string
	Name      string
	Kind      string
	Version   int
	Document  *Document
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Cursor is the keyset position of the last email on a page.
type Cursor struct {
	CreatedAt time.Time
	ID        string
}

// Service stores emails.
type Service struct {
	DB *pgxpool.Pool
}

const columns = `id, account_id, name, kind, version, document, created_at, updated_at`

func scan(row pgx.Row) (*Email, error) {
	var e Email
	var raw []byte
	err := row.Scan(&e.ID, &e.AccountID, &e.Name, &e.Kind, &e.Version, &raw, &e.CreatedAt, &e.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if e.Document, err = ParseDocument(e.Kind, raw); err != nil {
		return nil, fmt.Errorf("stored document of email %s: %w", e.ID, err)
	}
	return &e, nil
}

func cleanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > MaxNameChars || strings.ContainsAny(name, "\r\n") {
		return "", ErrInvalidName
	}
	return name, nil
}

// Create adds an email. A nil doc starts it with NewDocument(kind); a doc
// must be one ParseDocument made for the same kind.
func (s *Service) Create(ctx context.Context, accountID, name, kind string, doc *Document) (*Email, error) {
	name, err := cleanName(name)
	if err != nil {
		return nil, err
	}
	if kind != KindBlocks && kind != KindHTML {
		return nil, ErrInvalidKind
	}
	if doc == nil {
		doc = NewDocument(kind)
	} else if doc.Kind() != kind {
		return nil, ErrInvalidKind
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	return scan(s.DB.QueryRow(ctx, `
		INSERT INTO emails (account_id, name, kind, document) VALUES ($1, $2, $3, $4)
		RETURNING `+columns, accountID, name, kind, raw))
}

// Get returns one email.
func (s *Service) Get(ctx context.Context, accountID, id string) (*Email, error) {
	return scan(s.DB.QueryRow(ctx, `SELECT `+columns+` FROM emails WHERE account_id = $1 AND id = $2`, accountID, id))
}

// List returns up to limit of the account's emails, newest first, after
// the cursor (nil for the first page).
func (s *Service) List(ctx context.Context, accountID string, after *Cursor, limit int) ([]*Email, error) {
	q := `SELECT ` + columns + ` FROM emails WHERE account_id = $1`
	args := []any{accountID}
	if after != nil {
		args = append(args, after.CreatedAt, after.ID)
		q += ` AND (created_at, id) < ($2, $3::uuid)`
	}
	args = append(args, limit)
	q += fmt.Sprintf(` ORDER BY created_at DESC, id DESC LIMIT $%d`, len(args))
	rows, err := s.DB.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Email
	for rows.Next() {
		e, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// Change is an update to an email's name or settings. Settings is raw JSON
// for some or all of the settings; fields it leaves out keep their values.
type Change struct {
	Name     *string
	Settings json.RawMessage
}

// Update renames an email or changes its settings, if version is still the
// current one.
func (s *Service) Update(ctx context.Context, accountID, id string, version int, c Change) (*Email, error) {
	var name string
	if c.Name != nil {
		var err error
		if name, err = cleanName(*c.Name); err != nil {
			return nil, err
		}
	}
	return s.save(ctx, accountID, id, version, func(e *Email) error {
		if c.Name != nil {
			e.Name = name
		}
		if c.Settings != nil {
			settings, err := ParseSettings(e.Document.Settings, c.Settings)
			if err != nil {
				return err
			}
			e.Document.Settings = settings
		}
		return nil
	})
}

// Replace swaps an email's whole document, if version is still the current
// one. The document must be one ParseDocument made for the email's kind.
func (s *Service) Replace(ctx context.Context, accountID, id string, version int, doc *Document) (*Email, error) {
	return s.save(ctx, accountID, id, version, func(e *Email) error {
		if doc.Kind() != e.Kind {
			return ErrInvalidKind
		}
		e.Document = doc
		return nil
	})
}

// save loads an email under a row lock, checks version, applies change and
// stores the result as the next version. MG-20's block operations use it
// too.
func (s *Service) save(ctx context.Context, accountID, id string, version int, change func(*Email) error) (*Email, error) {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	e, err := scan(tx.QueryRow(ctx, `SELECT `+columns+` FROM emails WHERE account_id = $1 AND id = $2 FOR UPDATE`, accountID, id))
	if err != nil {
		return nil, err
	}
	if e.Version != version {
		return nil, &VersionError{Current: e.Version}
	}
	if err := change(e); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(e.Document)
	if err != nil {
		return nil, err
	}
	e, err = scan(tx.QueryRow(ctx, `
		UPDATE emails SET name = $3, document = $4, version = version + 1, updated_at = now()
		WHERE account_id = $1 AND id = $2
		RETURNING `+columns, accountID, id, e.Name, raw))
	if err != nil {
		return nil, err
	}
	return e, tx.Commit(ctx)
}

// ChangeBlocks saves the document op makes from the email's, if version is
// still the email's version. op is one of AddBlock, UpdateBlock, MoveBlock
// or RemoveBlock, bound to its arguments.
func (s *Service) ChangeBlocks(ctx context.Context, accountID, id string, version int, op func(*Document) (*Document, error)) (*Email, error) {
	return s.save(ctx, accountID, id, version, func(e *Email) error {
		d, err := op(e.Document)
		if err != nil {
			return err
		}
		e.Document = d
		return nil
	})
}

// Duplicate copies an email under a new name ("Copy of" the old one when
// name is ""). Block ids stay the same: they're unique within a document.
func (s *Service) Duplicate(ctx context.Context, accountID, id, name string) (*Email, error) {
	e, err := s.Get(ctx, accountID, id)
	if err != nil {
		return nil, err
	}
	if name == "" {
		name = "Copy of " + e.Name
		if r := []rune(name); len(r) > MaxNameChars {
			name = string(r[:MaxNameChars])
		}
	}
	return s.Create(ctx, accountID, name, e.Kind, e.Document)
}

// Delete removes an email. One that the draft or live version of an
// automation sends is refused (*InUseError).
func (s *Service) Delete(ctx context.Context, accountID, id string) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var found bool
		err := tx.QueryRow(ctx, `SELECT true FROM emails WHERE account_id = $1 AND id = $2 FOR UPDATE`, accountID, id).Scan(&found)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		used, err := automationsUsing(ctx, tx, accountID, id)
		if err != nil {
			return err
		}
		if len(used) > 0 {
			return &InUseError{Automations: used}
		}
		_, err = tx.Exec(ctx, `DELETE FROM emails WHERE id = $1`, id)
		return err
	})
}

// Automations lists the automations whose draft or live version sends the
// email, by name.
func (s *Service) Automations(ctx context.Context, accountID, id string) ([]AutomationRef, error) {
	return automationsUsing(ctx, s.DB, accountID, id)
}

// queryer is a pool or a transaction.
type queryer interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func automationsUsing(ctx context.Context, db queryer, accountID, id string) ([]AutomationRef, error) {
	rows, err := db.Query(ctx, `
		SELECT a.id, a.name FROM automations a
		LEFT JOIN automation_versions v ON v.automation_id = a.id AND v.version = a.live_version
		WHERE a.account_id = $1 AND (
			jsonb_path_exists(a.draft, '$.**.email_id ? (@ == $id)', jsonb_build_object('id', $2::uuid::text))
			OR jsonb_path_exists(coalesce(v.definition, '{}'), '$.**.email_id ? (@ == $id)', jsonb_build_object('id', $2::uuid::text)))
		ORDER BY lower(a.name), a.id`, accountID, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AutomationRef{}
	for rows.Next() {
		var ref AutomationRef
		if err := rows.Scan(&ref.ID, &ref.Name); err != nil {
			return nil, err
		}
		out = append(out, ref)
	}
	return out, rows.Err()
}
