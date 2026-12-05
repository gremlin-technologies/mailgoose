package contacts

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Automation events (MG-137, docs/automations.md "Who changes a tag"). Every
// change to contact_tags goes through writeTags, which records an event for
// each contact that gained or lost a tag in the same statement as the
// change, so a trigger is never lost and never fires for a change that
// rolled back. A test (TestEveryTagWriteRecordsEvents) fails when any other
// code writes contact_tags.
//
// Events are written only for subscribed contacts (an unconfirmed contact's
// tags count when it confirms, and a run never starts for anyone else), and
// only when one of the account's active automations has a live trigger that
// matches: the same type, and the same tag, or for signed_up any form or the
// same form.

// The types of automation event, one per trigger type.
const (
	// EventSignedUp is a contact becoming subscribed through a signup form.
	EventSignedUp = "signed_up"
	// EventTagAdded is a contact gaining a tag it didn't have.
	EventTagAdded = "tag_added"
	// EventTagRemoved is a contact losing a tag.
	EventTagRemoved = "tag_removed"
)

// EventSource says who made a change that records automation events.
type EventSource string

// The sources of automation events.
const (
	// FromApp is a change made in the web app.
	FromApp EventSource = "app"
	// FromAPI is a change made through the API with a key or a CLI token.
	FromAPI EventSource = "api"
	// FromForm is a signup through a form.
	FromForm EventSource = "form"
	// FromConfirm is a contact confirming a form signup.
	FromConfirm EventSource = "confirm"
	// FromAutomation is an automation's add tag or remove tag step.
	FromAutomation EventSource = "automation"
	// FromImport is a CSV, paste or Mailchimp import. Its events are kept
	// for the record but start nothing.
	FromImport EventSource = "import"
)

// Origin says where a change came from, for the automation events it
// records.
type Origin struct {
	Source EventSource
	// Depth is 0 for a change from a person, a form or an import; an
	// automation's step passes its run's depth plus one.
	Depth int
	// FormID is the form behind a signup or confirmation, or empty.
	FormID string
	// AutomationID is the automation whose step made the change, or empty,
	// so a loop between automations can be shown on both ends (MG-140).
	AutomationID string
}

// AutomationEventRetention is how long a processed automation event is
// kept before the pruner deletes it.
const AutomationEventRetention = 7 * 24 * time.Hour

// eventParams are the placeholders, in one statement, of the values every
// event insert needs.
type eventParams struct {
	account, now, source, depth, form, automation string
}

// withEventParams appends the account and o's values to args and returns
// their placeholders.
func withEventParams(args []any, accountID string, o Origin, now time.Time) ([]any, eventParams, error) {
	switch o.Source {
	case FromApp, FromAPI, FromForm, FromConfirm, FromAutomation, FromImport:
	default:
		return nil, eventParams{}, fmt.Errorf("contacts: unknown event source %q", o.Source)
	}
	if o.Depth < 0 {
		return nil, eventParams{}, fmt.Errorf("contacts: negative event depth %d", o.Depth)
	}
	var form, automation any
	if o.FormID != "" {
		form = o.FormID
	}
	if o.AutomationID != "" {
		automation = o.AutomationID
	}
	n := len(args)
	p := eventParams{
		account:    fmt.Sprintf("$%d::uuid", n+1),
		now:        fmt.Sprintf("$%d::timestamptz", n+2),
		source:     fmt.Sprintf("$%d::text", n+3),
		depth:      fmt.Sprintf("$%d::integer", n+4),
		form:       fmt.Sprintf("$%d::uuid", n+5),
		automation: fmt.Sprintf("$%d::uuid", n+6),
	}
	return append(args, accountID, now, string(o.Source), o.Depth, form, automation), p, nil
}

// liveTriggers is a CTE of the account's active automations' live
// triggers: their type, tag and form ids as text (null when none). It's
// materialized, so it's read once per statement.
func liveTriggers(p eventParams) string {
	return `live AS MATERIALIZED (
		SELECT v.definition->'trigger'->>'type' AS type,
			lower(v.definition->'trigger'->>'tag_id') AS tag_id,
			lower(v.definition->'trigger'->>'form_id') AS form_id
		FROM automations a JOIN automation_versions v ON v.automation_id = a.id AND v.version = a.live_version
		WHERE a.account_id = ` + p.account + ` AND a.status = 'active')`
}

// eventInsert records an event of type typ for each (contact_id, tag_id)
// row of the CTE named from whose contact is subscribed, when a live
// trigger matches it. The first EXISTS doesn't depend on the row, so with
// no matching automation the rows aren't read at all.
func eventInsert(typ, from string, p eventParams) string {
	match := `lt.tag_id = ch.tag_id::text`
	if typ == EventSignedUp {
		match = `(lt.form_id IS NULL OR lt.form_id = ` + p.form + `::text)`
	}
	return `INSERT INTO automation_events (account_id, contact_id, type, tag_id, form_id, source, depth, automation_id, created_at)
		SELECT ` + p.account + `, ch.contact_id, '` + typ + `', ch.tag_id, ` + p.form + `, ` + p.source + `, ` + p.depth + `, ` + p.automation + `, ` + p.now + `
		FROM ` + from + ` ch JOIN contacts c ON c.id = ch.contact_id AND c.status = 'subscribed'
		WHERE EXISTS (SELECT 1 FROM live WHERE live.type = '` + typ + `')
			AND EXISTS (SELECT 1 FROM live lt WHERE lt.type = '` + typ + `' AND ` + match + `)
		ORDER BY ch.contact_id, ch.tag_id`
}

// writeTags adds (add true) or removes the contact_tags rows that pairs
// yields, and records a tag_added or tag_removed event for each one that
// changed, all in one statement in tx. pairs is a query of (contact id, tag
// id) uuid rows using args, whose placeholders come first; the caller makes
// sure its contacts and tags are the account's. It returns how many rows
// pairs yielded and how many changed. This is the only code that writes
// contact_tags, apart from deleting a tag (which fires nothing).
func writeTags(ctx context.Context, tx pgx.Tx, accountID string, add bool, pairs string, args []any, o Origin, now time.Time) (matched, changed int, err error) {
	args, p, err := withEventParams(args, accountID, o, now)
	if err != nil {
		return 0, 0, err
	}
	typ := EventTagRemoved
	change := `DELETE FROM contact_tags ct USING pairs p
		WHERE ct.contact_id = p.contact_id AND ct.tag_id = p.tag_id
		RETURNING ct.contact_id, ct.tag_id`
	if add {
		typ = EventTagAdded
		change = `INSERT INTO contact_tags (contact_id, tag_id, created_at)
		SELECT p.contact_id, p.tag_id, ` + p.now + ` FROM pairs p
		ON CONFLICT DO NOTHING RETURNING contact_id, tag_id`
	}
	q := `WITH ` + liveTriggers(p) + `,
		pairs (contact_id, tag_id) AS (` + pairs + `),
		changed AS (` + change + `),
		events AS (` + eventInsert(typ, "changed", p) + `)
		SELECT (SELECT count(*) FROM pairs), (SELECT count(*) FROM changed)`
	err = tx.QueryRow(ctx, q, args...).Scan(&matched, &changed)
	return matched, changed, err
}

// recordEvents records events of type typ for the (contact id, tag id) rows
// that rows yields, without changing any tags, as writeTags does for the
// rows it changes. rows uses args, whose placeholders come first.
func recordEvents(ctx context.Context, tx pgx.Tx, accountID, typ, rows string, args []any, o Origin, now time.Time) error {
	args, p, err := withEventParams(args, accountID, o, now)
	if err != nil {
		return err
	}
	q := `WITH ` + liveTriggers(p) + `,
		rows (contact_id, tag_id) AS (` + rows + `)
		` + eventInsert(typ, "rows", p)
	_, err = tx.Exec(ctx, q, args...)
	return err
}

// recordSignedUp records a signed_up event for a contact that has just
// become subscribed through a form (o.FormID).
func recordSignedUp(ctx context.Context, tx pgx.Tx, accountID, contactID string, o Origin, now time.Time) error {
	return recordEvents(ctx, tx, accountID, EventSignedUp, `SELECT $1::uuid, NULL::uuid`, []any{contactID}, o, now)
}

// recordHeldTags records a tag_added event for each tag a contact that has
// just become subscribed has, so tags it gained while unconfirmed count
// now (docs/automations.md, Triggers).
func recordHeldTags(ctx context.Context, tx pgx.Tx, accountID, contactID string, o Origin, now time.Time) error {
	return recordEvents(ctx, tx, accountID, EventTagAdded,
		`SELECT contact_id, tag_id FROM contact_tags WHERE contact_id = $1::uuid`, []any{contactID}, o, now)
}

// SetTag puts a tag on (add true) or takes it off one of the account's
// contacts in tx, and records the tag_added or tag_removed event the change
// fires, with o's source and depth. It reports whether the contact changed:
// false when it already had the tag (or didn't), or when the contact or the
// tag isn't the account's. An automation's add tag and remove tag steps
// call it with FromAutomation, their run's depth plus one and their
// automation's id.
func SetTag(ctx context.Context, tx pgx.Tx, accountID, contactID, tagID string, add bool, o Origin, now time.Time) (bool, error) {
	if !uuidPattern.MatchString(contactID) || !uuidPattern.MatchString(tagID) {
		return false, nil
	}
	_, changed, err := writeTags(ctx, tx, accountID, add, `
		SELECT c.id, t.id FROM contacts c JOIN tags t ON t.account_id = c.account_id
		WHERE c.account_id = $1 AND c.id = $2 AND t.id = $3`,
		[]any{accountID, strings.ToLower(contactID), strings.ToLower(tagID)}, o, now)
	return changed > 0, err
}
