// Package signups takes signup form submissions (FRM-3 to FRM-6): it turns
// away bots, holds each form to a daily cap of new contacts (MG-92), adds
// or finds the contact, keeps a consent record (CMP-3),
// sends the double opt-in email and confirms it.
package signups

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/gremlin-technologies/mailgoose/internal/auth"
	"github.com/gremlin-technologies/mailgoose/internal/contacts"
	"github.com/gremlin-technologies/mailgoose/internal/domains"
	"github.com/gremlin-technologies/mailgoose/internal/forms"
	"github.com/gremlin-technologies/mailgoose/internal/mail"
	"github.com/gremlin-technologies/mailgoose/internal/senders"
	"github.com/gremlin-technologies/mailgoose/internal/testmode"
)

const (
	// MinElapsed is the least time a person takes to fill in a form. The
	// embed code's script reports how long the page was open; a post sooner
	// than this is a bot's, and is dropped.
	MinElapsed = 2 * time.Second
	// ConfirmTTL is how long a confirm link works.
	ConfirmTTL = 7 * 24 * time.Hour
	// ResendGap is the least time between two confirmation emails to one
	// contact, so a form can't be used to flood someone's inbox.
	ResendGap = time.Hour
	// ConfirmPrefix starts the path of a confirm link: ConfirmPrefix+token.
	ConfirmPrefix = "/confirm/"
	// tokenPrefix starts every confirm token, so its format can change.
	tokenPrefix = "c1"
	// SourceForm is a form signup's consent record's source when it came
	// through the embed code (or the API).
	SourceForm = "form"
	// SourceHosted is a form signup's consent record's source when it came
	// through the form's hosted page (MG-155).
	SourceHosted = "hosted"
)

var (
	// ErrFormNotFound means no form with that id, or one of an account that
	// isn't active.
	ErrFormNotFound = errors.New("form not found")
	// ErrBadStamp means a post without the form's own signed stamp: it
	// didn't come from the form's embed code.
	ErrBadStamp = errors.New("the form's code is incomplete")
	// ErrNotReady means a double opt-in form whose account has no From on a
	// verified sending domain, so no confirmation email can go.
	ErrNotReady = errors.New("the form can't send confirmation emails yet")
	// ErrFormClosed means a form whose account can't take signups now: it's
	// suspended (MG-65), or its sign-up review (MG-66) waits or was rejected
	// (MG-106) and it has full sending.
	ErrFormClosed = errors.New("the form isn't taking signups")
	// ErrFormDraft means a form a Mailchimp import made (MG-76) that its
	// owner hasn't saved yet.
	ErrFormDraft = errors.New("the form is a draft")
	// ErrTestMode means a signup from an address that isn't a confirmed
	// test address (or the owner's) of an account in test mode (MG-80).
	// Nothing is stored and no confirmation email goes.
	ErrTestMode = errors.New("the form is in test mode")
	// ErrBadToken means a confirm link that isn't one, or was cut short.
	ErrBadToken = errors.New("confirm link not valid")
	// ErrNotFound means a confirm link whose signup is gone: the contact
	// was deleted.
	ErrNotFound = errors.New("signup not found")
	// ErrExpired means a confirm link older than ConfirmTTL.
	ErrExpired = errors.New("confirm link expired")
)

// InvalidError is a submission with a field that's wrong or missing.
type InvalidError struct {
	Field   string
	Message string
}

func (e *InvalidError) Error() string { return e.Field + ": " + e.Message }

// SendError means the confirmation email couldn't be sent. The signup is
// kept; posting again sends it.
type SendError struct{ Err error }

func (e *SendError) Error() string { return "send the confirmation email: " + e.Err.Error() }
func (e *SendError) Unwrap() error { return e.Err }

// VerifiedFrom is what signups need from the domains service.
type VerifiedFrom interface {
	RequireVerifiedFrom(ctx context.Context, accountID, email string) error
}

// Service takes signups.
type Service struct {
	DB       *pgxpool.Pool
	Forms    *forms.Service
	Settings *auth.Service
	Domains  VerifiedFrom
	// Senders works out who confirmation emails go from (MG-85): the
	// account's From on a verified domain, or the shared sending domain for
	// a verified sender. Nil means a Resolver on Domains with shared sending
	// off.
	Senders *senders.Resolver
	Mail    mail.Sender
	// DailyCap is the most new contacts a form adds in any CapWindow
	// (MG-92): 0 means DefaultDailyCap, and a negative one no cap.
	DailyCap int
	// CapNotices tells the owner and the operators when a form reaches its
	// cap; nil only logs it.
	CapNotices *CapNotices
	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

func (s *Service) senders() *senders.Resolver {
	if s.Senders != nil {
		return s.Senders
	}
	return &senders.Resolver{DB: s.DB, Domains: s.Domains}
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// Submission is one post to a form's public endpoint.
type Submission struct {
	Email     string
	FirstName string
	LastName  string
	// Fields are the posted contact field values by key: field_<key> in
	// the post (MG-150). Keys the form doesn't show are ignored.
	Fields map[string]string
	// Tags are the ticked tag choices' tag ids.
	Tags []string
	// Consent is the consent tick box's value: forms.ConsentValue when
	// ticked.
	Consent string
	// Honeypot is the hidden field only bots fill in.
	Honeypot string
	// Stamp is the embed code's signed stamp.
	Stamp string
	// Elapsed is how long the page was open, when the embed script said;
	// nil without the script.
	Elapsed *time.Duration
	// IP is the poster's address, for the consent record.
	IP string
}

// Result is what a submission came to. The person sees the same answer
// whatever happened to their address, so a form can't be used to find out
// who's on a list.
type Result struct {
	Form *forms.Form
	// Dropped is true for a bot's post: nothing was done.
	Dropped bool
	// ConfirmSent is true when a confirmation email went out.
	ConfirmSent bool
	// Hosted is true for a post from the form's hosted page (MG-155): its
	// stamp says so.
	Hosted bool
}

// Submit takes a post to a form. baseURL is the app's public URL, for the
// confirm link.
func (s *Service) Submit(ctx context.Context, formID string, sub Submission, baseURL string) (*Result, error) {
	f, err := s.Forms.Public(ctx, formID)
	if errors.Is(err, forms.ErrNotFound) {
		return nil, ErrFormNotFound
	}
	if err != nil {
		return nil, err
	}
	if f.Draft {
		return nil, ErrFormDraft
	}
	if err := s.accepting(ctx, f.AccountID); err != nil {
		return nil, err
	}
	res := &Result{Form: f}
	// Bots are answered as if they'd signed up, so they learn nothing.
	if strings.TrimSpace(sub.Honeypot) != "" || (sub.Elapsed != nil && *sub.Elapsed < MinElapsed) {
		res.Dropped = true
		return res, nil
	}
	stamped, err := forms.ReadStamp(f.SigningKey, f.ID, strings.TrimSpace(sub.Stamp))
	if err != nil {
		return nil, ErrBadStamp
	}
	res.Hosted = stamped.Hosted
	source := SourceForm
	if stamped.Hosted {
		source = SourceHosted
	}
	in, err := fieldsOf(f, sub)
	if err != nil {
		return nil, err
	}
	// In test mode only test addresses sign up, so no confirmation email
	// goes to anyone else (MG-80).
	ok, err := testmode.Allows(ctx, s.DB, f.AccountID, in.Email)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrTestMode
	}

	// A double opt-in form can't take signups it can't confirm. A form
	// without it still sends a confirmation to an address that unsubscribed
	// before, when it can.
	from, err := s.from(ctx, f.AccountID)
	if err != nil {
		return nil, err
	}
	if f.DoubleOptIn && from == nil {
		return nil, ErrNotReady
	}

	now := s.now()
	in.Now = now
	in.FormID = f.ID
	var token string
	var su *contacts.SignUpResult
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		if err := s.checkCap(ctx, tx, f, now); err != nil {
			return err
		}
		var err error
		if su, err = contacts.SignUp(ctx, tx, f.AccountID, in); err != nil {
			return err
		}
		if su.Created {
			if err := s.countSignup(ctx, tx, f.ID, now); err != nil {
				return err
			}
		}
		var tokenHash []byte
		var expires *time.Time
		if su.NeedsConfirming && from != nil {
			var last *time.Time
			if err := tx.QueryRow(ctx, `SELECT max(confirm_sent_at) FROM consents WHERE contact_id = $1`,
				su.ContactID).Scan(&last); err != nil {
				return err
			}
			if last == nil || now.Sub(*last) >= ResendGap {
				if token, err = newToken(); err != nil {
					return err
				}
				tokenHash = hashToken(token)
				e := now.Add(ConfirmTTL)
				expires = &e
			}
		}
		wording, err := json.Marshal(wordingOf(f))
		if err != nil {
			return err
		}
		// The send is stamped here, before it goes out, so a second post
		// for the address (it waits on the contact's row lock) sees it and
		// sends nothing. A send that fails clears the stamp.
		var sentAt *time.Time
		if tokenHash != nil {
			sentAt = &now
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO consents (account_id, contact_id, form_id, source, ip, wording, created_at, confirm_token_hash, confirm_expires_at, confirm_sent_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
			f.AccountID, su.ContactID, f.ID, source, sub.IP, wording, now, tokenHash, expires, sentAt); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE forms SET signup_count = signup_count + 1,
			hosted_signup_count = hosted_signup_count + CASE WHEN $2 THEN 1 ELSE 0 END WHERE id = $1`, f.ID, stamped.Hosted)
		return err
	})
	var capped *CapError
	if errors.As(err, &capped) {
		s.capReached(ctx, f, capped, now)
	}
	if err != nil {
		return nil, err
	}
	if token == "" {
		return res, nil
	}

	msg := confirmMessage(f, from, in.Email, strings.TrimRight(baseURL, "/")+ConfirmPrefix+token)
	if _, err := s.Mail.Send(ctx, msg); err != nil {
		// Not sent, so a retry may send at once. The link stays valid, but
		// nobody has it.
		if _, cerr := s.DB.Exec(ctx, `UPDATE consents SET confirm_sent_at = NULL WHERE confirm_token_hash = $1`,
			hashToken(token)); cerr != nil {
			err = errors.Join(err, cerr)
		}
		return nil, &SendError{Err: err}
	}
	res.ConfirmSent = true
	return res, nil
}

// fieldsOf checks a submission against the form's blocks (MG-150,
// docs/form-builder.md "Submissions"): required fields, the consent box
// and required tag choices are filled in; a dropdown's value is one of its
// options, a tag one of the choices, a text value one line of up to
// contacts.MaxFieldValueLen characters. Names the form doesn't have are
// ignored, and hidden values are the form's, whatever the post says.
func fieldsOf(f *forms.Form, sub Submission) (contacts.SignUpInput, error) {
	var in contacts.SignUpInput
	email, err := contacts.NormalizeEmail(sub.Email)
	if err != nil {
		if strings.TrimSpace(sub.Email) == "" {
			return in, &InvalidError{Field: forms.FieldEmail, Message: "Please enter your email address."}
		}
		return in, &InvalidError{Field: forms.FieldEmail, Message: "That doesn't look like an email address. Please check it."}
	}
	in.Email = email
	posted := map[string]bool{}
	for _, id := range sub.Tags {
		if id = strings.ToLower(strings.TrimSpace(id)); id != "" {
			posted[id] = true
		}
	}
	offered := map[string]bool{}
	var firstQuestion string
	var ticked []string
	for _, b := range f.Blocks {
		switch b.Type {
		case forms.BlockFirstName, forms.BlockLastName:
			v := strings.TrimSpace(sub.FirstName)
			if b.Type == forms.BlockLastName {
				v = strings.TrimSpace(sub.LastName)
			}
			if v != "" {
				if b.Type == forms.BlockFirstName {
					in.FirstName = &v
				} else {
					in.LastName = &v
				}
			}
			if b.Required && v == "" {
				return in, &InvalidError{Field: b.Type, Message: "Please fill in " + strings.ToLower(b.Label) + "."}
			}
			if len([]rune(v)) > contacts.MaxNameLen || strings.ContainsAny(v, "\r\n") {
				return in, &InvalidError{Field: b.Type, Message: fmt.Sprintf("%s can be at most %d characters.", b.Label, contacts.MaxNameLen)}
			}
		case forms.BlockField:
			name := forms.FieldName(b.Key)
			v := strings.TrimSpace(sub.Fields[b.Key])
			if v == "" {
				if b.Required {
					verb := "fill in "
					if b.Input == forms.InputDropdown {
						verb = "choose "
					}
					return in, &InvalidError{Field: name, Message: "Please " + verb + strings.ToLower(b.Label) + "."}
				}
				continue
			}
			if b.Input == forms.InputDropdown {
				if !slices.Contains(b.Options, v) {
					return in, &InvalidError{Field: name, Message: fmt.Sprintf("Please choose one of the options for %s.", strings.ToLower(b.Label))}
				}
			} else if utf8.RuneCountInString(v) > contacts.MaxFieldValueLen || strings.ContainsAny(v, "\r\n") {
				return in, &InvalidError{Field: name, Message: fmt.Sprintf("%s can be at most %d characters, on one line.", b.Label, contacts.MaxFieldValueLen)}
			}
			setField(&in, b.Key, v)
		case forms.BlockTagChoices:
			if len(b.Choices) == 0 {
				continue // its tags were deleted, so the form doesn't show it
			}
			if firstQuestion == "" {
				firstQuestion = b.Question
			}
			n := 0
			for _, c := range b.Choices {
				offered[c.TagID] = true
				if posted[c.TagID] {
					ticked = append(ticked, c.TagID)
					n++
				}
			}
			if b.Required && n == 0 {
				return in, &InvalidError{Field: forms.TagsField,
					Message: fmt.Sprintf("Please tick at least one choice for %s.", strings.TrimRight(b.Question, " .:?…"))}
			}
		case forms.BlockConsent:
			if !consented(sub.Consent) {
				return in, &InvalidError{Field: forms.ConsentField, Message: "Please tick the box to agree before signing up."}
			}
		case forms.BlockHidden:
			setField(&in, b.Key, b.Value)
		}
	}
	// A tag the form doesn't offer is refused; a form with no tag choices
	// has no tags to post, so it ignores them.
	if firstQuestion != "" {
		for id := range posted {
			if !offered[id] {
				return in, &InvalidError{Field: forms.TagsField,
					Message: fmt.Sprintf("Please pick from the choices for %s.", strings.TrimRight(firstQuestion, " .:?…"))}
			}
		}
	}
	in.DoubleOptIn = f.DoubleOptIn
	for _, t := range f.Tags {
		in.TagIDs = append(in.TagIDs, t.ID)
	}
	for _, id := range ticked {
		if !slices.Contains(in.TagIDs, id) {
			in.TagIDs = append(in.TagIDs, id)
		}
	}
	return in, nil
}

func setField(in *contacts.SignUpInput, key, v string) {
	if in.Fields == nil {
		in.Fields = map[string]string{}
	}
	in.Fields[key] = v
}

// consented reports whether a post ticked the consent box: the box posts
// forms.ConsentValue; JSON may say true or on too.
func consented(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case forms.ConsentValue, "on", "true":
		return true
	}
	return false
}

// wording is what the form showed, kept with each consent record. Fields
// are the labels of the fields people fill in, in order (MG-150 adds the
// contact fields'), then the tag choices and the consent text.
type wording struct {
	FormName       string              `json:"form_name"`
	Fields         []string            `json:"fields"`
	TagChoices     []tagChoicesWording `json:"tag_choices,omitempty"`
	Consent        string              `json:"consent,omitempty"`
	ButtonText     string              `json:"button_text"`
	DoubleOptIn    bool                `json:"double_opt_in"`
	ConfirmSubject string              `json:"confirm_subject,omitempty"`
	ConfirmText    string              `json:"confirm_text,omitempty"`
}

// tagChoicesWording is one tag choices block as the form showed it.
type tagChoicesWording struct {
	Question string   `json:"question"`
	Choices  []string `json:"choices"`
	Required bool     `json:"required"`
}

func wordingOf(f *forms.Form) wording {
	w := wording{FormName: f.Name, ButtonText: f.ButtonText, DoubleOptIn: f.DoubleOptIn}
	for _, b := range f.Blocks {
		switch b.Type {
		case forms.BlockEmail, forms.BlockFirstName, forms.BlockLastName, forms.BlockField:
			w.Fields = append(w.Fields, b.Label)
		case forms.BlockTagChoices:
			if len(b.Choices) == 0 {
				continue
			}
			tc := tagChoicesWording{Question: b.Question, Required: b.Required}
			for _, c := range b.Choices {
				tc.Choices = append(tc.Choices, c.Label)
			}
			w.TagChoices = append(w.TagChoices, tc)
		case forms.BlockConsent:
			w.Consent = b.Text
		}
	}
	if f.DoubleOptIn {
		w.ConfirmSubject, w.ConfirmText = f.ConfirmSubject, f.ConfirmText
	}
	return w
}

// from is who the account's confirmation emails go from: its From on a
// verified sending domain, or, with shared sending on, the shared domain
// for a From that's a verified sender (MG-85). With no From set, shared
// sending on and no verified domain, that's the owner's sign-in address on
// the shared domain, as for a campaign (MG-108). Nil when it has none.
func (s *Service) from(ctx context.Context, accountID string) (*senders.Sender, error) {
	st, err := s.Settings.AccountSettings(ctx, accountID)
	if err != nil {
		return nil, err
	}
	addr := mail.Address{Name: st.Name}
	if st.FromEmail != nil {
		addr.Email = strings.TrimSpace(*st.FromEmail)
	}
	if st.FromName != nil && strings.TrimSpace(*st.FromName) != "" {
		addr.Name = strings.TrimSpace(*st.FromName)
	}
	sender, err := s.senders().Resolve(ctx, accountID, addr, "")
	if errors.Is(err, domains.ErrFromNotVerified) || errors.Is(err, senders.ErrNoFrom) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return sender, nil
}

// Problem is something that stops a form taking signups.
type Problem struct {
	Code    string
	Message string
	Hint    string
}

// Problems lists what stops a form taking signups, and what's wrong with
// its layout; none when there's nothing to fix. A layout problem
// (tag_choices_empty) doesn't stop signups.
func (s *Service) Problems(ctx context.Context, f *forms.Form) ([]Problem, error) {
	var out []Problem
	if f.Draft {
		out = append(out, Problem{Code: "draft",
			Message: "Signups are refused: your Mailchimp import made this form as a draft, so nothing went live by surprise.",
			Hint:    "Check its fields, tags and messages, then save it: in the web app, or with `mailgoose form update <form-id> --live`."})
	}
	from, err := s.fromProblem(ctx, f)
	if err != nil {
		return nil, err
	}
	if from != nil {
		out = append(out, *from)
	}
	capped, err := s.capProblem(ctx, f)
	if err != nil {
		return nil, err
	}
	if capped != nil {
		out = append(out, *capped)
	}
	for _, b := range f.Blocks {
		if b.Type == forms.BlockTagChoices && len(b.Choices) == 0 {
			out = append(out, Problem{Code: "tag_choices_empty",
				Message: fmt.Sprintf("The tag choices %q offer no tags: the tags they offered were deleted, so the form leaves them out.", b.Question),
				Hint:    "Give the block tags to offer, or take it off the form: change the blocks in `mailgoose form get <form-id> --json` and send them back with `mailgoose form update <form-id> --file`."})
			break
		}
	}
	return out, nil
}

// fromProblem is the problem of a double opt-in form that can't send its
// confirmation emails, or nil.
func (s *Service) fromProblem(ctx context.Context, f *forms.Form) (*Problem, error) {
	if !f.DoubleOptIn {
		return nil, nil
	}
	from, err := s.from(ctx, f.AccountID)
	if err != nil || from != nil {
		return nil, err
	}
	if s.senders().SharedOn() {
		return &Problem{Code: "no_verified_from",
			Message: "Signups are refused: the form uses double opt-in, and the account's From address is neither on a verified domain nor a verified sender address, so the confirmation email can't be sent.",
			Hint:    "Set the From to your own address with `mailgoose account update --from-email you@example.com` and verify it with `mailgoose sender-addresses add` (your sign-in address needs no link); or, better for deliverability, verify its domain with `mailgoose domain add <domain>`."}, nil
	}
	return &Problem{Code: "no_verified_from",
		Message: "Signups are refused: the form uses double opt-in, and the account has no From address on a verified sending domain to send the confirmation email from.",
		Hint:    "Verify a domain with `mailgoose domain add <domain>` and set the From with `mailgoose account update --from-email you@<domain>`."}, nil
}

var confirmHTML = template.Must(template.New("confirm").Parse(`<!doctype html>
<html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>{{.Subject}}</title></head>
<body style="margin:0;padding:24px;background:#faf5ef;font:16px/1.5 -apple-system,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;color:#473e3b">
<div style="max-width:520px;margin:0 auto;background:#ffffff;border:1px solid #ebddd2;border-radius:12px;padding:28px">
{{range .Paragraphs}}<p style="margin:0 0 16px">{{.}}</p>
{{end}}<p style="margin:24px 0"><a href="{{.URL}}" style="display:inline-block;background:#5562a3;color:#ffffff;text-decoration:none;font-weight:600;padding:12px 20px;border-radius:8px">Confirm my subscription</a></p>
<p style="margin:0;color:#6b5f5a;font-size:14px">Or open this link: {{.URL}}</p>
</div>
</body></html>
`))

// confirmMessage is the double opt-in email for a signup to f.
func confirmMessage(f *forms.Form, from *senders.Sender, to, url string) mail.Message {
	var paras []string
	for _, p := range strings.Split(strings.ReplaceAll(f.ConfirmText, "\r\n", "\n"), "\n") {
		if p = strings.TrimSpace(p); p != "" {
			paras = append(paras, p)
		}
	}
	var b strings.Builder
	_ = confirmHTML.Execute(&b, map[string]any{"Subject": f.ConfirmSubject, "Paragraphs": paras, "URL": url})
	text := strings.Join(paras, "\n\n") + "\n\nConfirm your subscription:\n" + url + "\n"
	return mail.Message{
		From:      from.From,
		ReplyTo:   from.ReplyTo,
		To:        mail.Address{Email: to},
		Subject:   f.ConfirmSubject,
		HTML:      b.String(),
		Text:      text,
		Kind:      mail.KindConfirm,
		AccountID: f.AccountID,
	}
}

// Pending is a signup a confirm link is for.
type Pending struct {
	AccountName string
	Email       string
	// Confirmed is true once the link has been used.
	Confirmed bool
}

// Lookup returns the signup a confirm link is for, without confirming it:
// mail scanners open links, so only the page's button confirms.
func (s *Service) Lookup(ctx context.Context, token string) (*Pending, error) {
	var p *Pending
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		var err error
		p, _, err = s.find(ctx, tx, token, false)
		return err
	})
	return p, err
}

// Confirm uses a confirm link: the contact becomes subscribed, the consent
// record notes when, and the form counts it. Using it again changes nothing.
func (s *Service) Confirm(ctx context.Context, token string) (*Pending, error) {
	var p *Pending
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		var c *consent
		var err error
		p, c, err = s.find(ctx, tx, token, true)
		if err != nil || p.Confirmed {
			return err
		}
		now := s.now()
		formID := ""
		if c.formID != nil {
			formID = *c.formID
		}
		status, err := contacts.Confirm(ctx, tx, c.accountID, c.contactID, formID, now)
		if err != nil {
			return err
		}
		// The consent records the click whatever happens. The form counts
		// it only when the contact ends up subscribed: a bounced or
		// complained address stays as it is.
		if _, err := tx.Exec(ctx, `UPDATE consents SET confirmed_at = $2 WHERE id = $1`, c.id, now); err != nil {
			return err
		}
		if c.formID != nil && status == contacts.StatusSubscribed {
			if _, err := tx.Exec(ctx, `UPDATE forms SET confirm_count = confirm_count + 1 WHERE id = $1`, *c.formID); err != nil {
				return err
			}
		}
		p.Confirmed = true
		return nil
	})
	if err != nil {
		return nil, err
	}
	return p, nil
}

type consent struct {
	id, accountID, contactID string
	formID                   *string
}

func (s *Service) find(ctx context.Context, tx pgx.Tx, token string, lock bool) (*Pending, *consent, error) {
	if !strings.HasPrefix(token, tokenPrefix) || len(token) != len(tokenPrefix)+43 {
		return nil, nil, ErrBadToken
	}
	q := `SELECT k.id, k.account_id, k.contact_id, k.form_id, k.confirm_expires_at, k.confirmed_at, c.email, a.name
		FROM consents k JOIN contacts c ON c.id = k.contact_id JOIN accounts a ON a.id = k.account_id
		WHERE k.confirm_token_hash = $1 AND a.status = 'active'`
	if lock {
		q += ` FOR UPDATE OF k`
	}
	var c consent
	var p Pending
	var expires, confirmed *time.Time
	err := tx.QueryRow(ctx, q, hashToken(token)).Scan(&c.id, &c.accountID, &c.contactID, &c.formID, &expires, &confirmed,
		&p.Email, &p.AccountName)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	p.Confirmed = confirmed != nil
	if !p.Confirmed && expires != nil && !s.now().Before(*expires) {
		return nil, nil, ErrExpired
	}
	return &p, &c, nil
}

func newToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return tokenPrefix + base64.RawURLEncoding.EncodeToString(b), nil
}

func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte("mailgoose-confirm\x00" + token))
	return sum[:]
}

func (s *Service) inTx(ctx context.Context, f func(pgx.Tx) error) error {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := f(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// accepting returns ErrFormClosed when the account can't take signups now.
// An account in test mode whose review waits or was rejected takes them,
// since only its test addresses can sign up (MG-80). A rejected review
// closes the form even once the suspension that came with it is lifted
// (MG-106); approving the sign-up opens it.
func (s *Service) accepting(ctx context.Context, accountID string) error {
	var closed bool
	if err := s.DB.QueryRow(ctx, `
		SELECT suspended_at IS NOT NULL OR (coalesce(review IN ('waiting', 'rejected'), false) AND sending_mode <> 'test')
		FROM accounts WHERE id = $1`,
		accountID).Scan(&closed); err != nil {
		return err
	}
	if closed {
		return ErrFormClosed
	}
	return nil
}
