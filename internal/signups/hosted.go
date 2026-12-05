package signups

import (
	"context"
	"errors"

	"github.com/gremlin-technologies/mailgoose/internal/forms"
)

// Page is what a form's hosted page shows (MG-155, docs/form-builder.md
// "Hosted page").
type Page struct {
	Form *forms.Form
	// AccountName is the account's name: the page's title when the form
	// sets none, and the "Signing up for emails from" line.
	AccountName string
	// Branded is true when the page shows "Made with mailgoose": a free
	// account's page, as a free account's emails carry "Sent by mailgoose"
	// (MG-119, sending.Branded), testers' included.
	Branded bool
	// Refused is why the form takes no signups now, as its post would
	// answer: ErrFormDraft or ErrFormClosed; nil when it takes them.
	Refused error
}

// Title is the page's title: the form's page title, or the account's name.
func (p *Page) Title() string {
	if p.Form.PageTitle != "" {
		return p.Form.PageTitle
	}
	return p.AccountName
}

// HostedPage returns what a form's hosted page shows. A form that doesn't
// exist, has its page switched off, or is an account's that isn't active
// is ErrFormNotFound.
func (s *Service) HostedPage(ctx context.Context, formID string) (*Page, error) {
	f, err := s.Forms.Public(ctx, formID)
	if errors.Is(err, forms.ErrNotFound) {
		return nil, ErrFormNotFound
	}
	if err != nil {
		return nil, err
	}
	if !f.Hosted {
		return nil, ErrFormNotFound
	}
	p := &Page{Form: f}
	if err := s.DB.QueryRow(ctx, `SELECT name, plan = 'free' OR tester_started_at IS NOT NULL FROM accounts WHERE id = $1`,
		f.AccountID).Scan(&p.AccountName, &p.Branded); err != nil {
		return nil, err
	}
	switch {
	case f.Draft:
		p.Refused = ErrFormDraft
	default:
		if err := s.accepting(ctx, f.AccountID); errors.Is(err, ErrFormClosed) {
			p.Refused = err
		} else if err != nil {
			return nil, err
		}
	}
	return p, nil
}
