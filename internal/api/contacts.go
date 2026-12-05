package api

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gremlin-technologies/mailgoose/internal/api/apigen"
	"github.com/gremlin-technologies/mailgoose/internal/auth"
	"github.com/gremlin-technologies/mailgoose/internal/contacts"
)

// contactsCaller is requireCaller for the contact endpoints, which also need
// the contacts service.
func (s *Server) contactsCaller(w http.ResponseWriter, r *http.Request) *Caller {
	c := s.requireCaller(w, r)
	if c != nil && s.Contacts == nil {
		WriteError(w, &Error{Status: http.StatusServiceUnavailable, Code: "service_unavailable",
			Message: "Contacts need a database, and none is configured."})
		return nil
	}
	return c
}

// contactError writes the response for a contacts error, and reports
// whether there was one.
func (s *Server) contactError(w http.ResponseWriter, r *http.Request, err error) bool {
	var ve *auth.ValidationError
	var le *contacts.LimitError
	switch {
	case err == nil:
		return false
	case errors.As(err, &le) && le.Tester:
		WriteError(w, (&Error{Status: http.StatusPaymentRequired, Code: "contact_limit",
			Message: fmt.Sprintf("A tester account holds at most %d contacts that are subscribed or unconfirmed, and this one has %d.", le.Limit, le.Count),
			Hint:    "Delete or unsubscribe contacts you no longer mail. SES mailbox simulator addresses count as contacts too.",
		}).WithDetails(map[string]any{"limit": le.Limit, "count": le.Count}))
	case errors.As(err, &le):
		WriteError(w, (&Error{Status: http.StatusPaymentRequired, Code: "contact_limit",
			Message: fmt.Sprintf("A free account holds at most %d contacts that are subscribed or unconfirmed, and this one has %d.", le.Limit, le.Count),
			Hint:    "Delete or unsubscribe contacts you no longer mail, or buy credits: an account becomes paid on its first purchase, and paid accounts have no cap.",
		}).WithDetails(map[string]any{"limit": le.Limit, "count": le.Count}))
	case errors.As(err, &ve):
		WriteError(w, Unprocessable(ve.Code, ve.Message))
	case errors.Is(err, contacts.ErrExists):
		WriteError(w, Conflict("contact_exists", "This account already has a contact with that address.").
			WithHint("`mailgoose contacts get <email>` shows it."))
	case errors.Is(err, contacts.ErrSuppressed):
		WriteError(w, Unprocessable("contact_suppressed", "This contact unsubscribed, bounced or complained, so it can't be subscribed again here.").
			WithHint("The person can subscribe again through a signup form."))
	case errors.Is(err, contacts.ErrNotFound):
		WriteError(w, NotFound("not_found", "No contact with that id in this account.").
			WithHint("`mailgoose contacts list --email <address>` finds a contact by address."))
	default:
		s.Log.ErrorContext(r.Context(), "contact request failed", "err", err)
		WriteError(w, Internal())
	}
	return true
}

func contactJSON(c *contacts.Contact) apigen.Contact {
	return apigen.Contact{
		Id:              c.ID,
		Email:           c.Email,
		FirstName:       c.FirstName,
		LastName:        c.LastName,
		Status:          apigen.ContactStatus(c.Status),
		Source:          apigen.ContactSource(c.Source),
		Tags:            tagRefsJSON(c.Tags),
		Fields:          fieldValuesJSON(c.Fields),
		CreatedAt:       c.CreatedAt.UTC(),
		UpdatedAt:       c.UpdatedAt.UTC(),
		StatusChangedAt: c.StatusChangedAt.UTC(),
	}
}

// fieldValuesJSON is a contact's field values, never null.
func fieldValuesJSON(v map[string]string) map[string]string {
	if v == nil {
		return map[string]string{}
	}
	return v
}

// contactCursor joins a contact's keyset values into a cursor value.
func contactCursor(c *contacts.Contact) string {
	return c.CreatedAt.UTC().Format(time.RFC3339Nano) + "|" + c.ID
}

func parseContactCursor(v string) (*contacts.Cursor, bool) {
	ts, id, ok := strings.Cut(v, "|")
	if !ok || !uuidPattern.MatchString(id) {
		return nil, false
	}
	t, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		return nil, false
	}
	return &contacts.Cursor{CreatedAt: t, ID: id}, true
}

// ListContacts is GET /v1/contacts.
func (s *Server) ListContacts(w http.ResponseWriter, r *http.Request, params apigen.ListContactsParams) {
	c := s.contactsCaller(w, r)
	if c == nil {
		return
	}
	pr, err := ParsePageRequest(r)
	if err != nil {
		WriteError(w, err)
		return
	}
	var after *contacts.Cursor
	if pr.After != "" {
		var ok bool
		if after, ok = parseContactCursor(pr.After); !ok {
			WriteError(w, BadRequest("invalid_cursor", "That cursor isn't one this list gave out."))
			return
		}
	}
	f, ok := contactFilter(w, contactFilterParams{
		Email: params.Email, Name: params.Name, Statuses: params.Status, TagIDs: params.TagId,
		Opened: params.Opened, NotOpened: params.NotOpened, Clicked: params.Clicked, NotClicked: params.NotClicked,
		NeverOpened: params.NeverOpened, NeverClicked: params.NeverClicked,
		OpenedWithinDays: params.OpenedWithinDays, ClickedWithinDays: params.ClickedWithinDays,
	})
	if !ok || !s.checkContactFilter(w, r, c.AccountID, f) {
		return
	}
	cs, err := s.Contacts.List(r.Context(), c.AccountID, f, after, pr.Limit+1)
	if s.contactError(w, r, err) {
		return
	}
	page := NewPage(cs, pr.Limit, contactCursor)
	out := apigen.ContactList{Data: make([]apigen.Contact, len(page.Data)), NextCursor: page.NextCursor}
	for i, ct := range page.Data {
		out.Data[i] = contactJSON(ct)
	}
	writeJSON(w, http.StatusOK, out)
}

// CreateContact is POST /v1/contacts.
func (s *Server) CreateContact(w http.ResponseWriter, r *http.Request) {
	c := s.contactsCaller(w, r)
	if c == nil {
		return
	}
	var req apigen.CreateContactRequest
	if err := DecodeJSON(w, r, &req); err != nil {
		WriteError(w, err)
		return
	}
	in := contacts.CreateInput{Email: req.Email, FirstName: req.FirstName, LastName: req.LastName}
	if req.Fields != nil {
		in.Fields = *req.Fields
	}
	if req.Status != nil {
		in.Status = string(*req.Status)
	}
	if req.Source != nil {
		// Forms and imports set their own sources.
		if *req.Source != apigen.CreateContactRequestSource(contacts.SourceAPI) && *req.Source != apigen.CreateContactRequestSource(contacts.SourceManual) {
			WriteError(w, Unprocessable("invalid_source", "source must be api or manual."))
			return
		}
		in.Source = string(*req.Source)
	}
	ct, err := s.Contacts.Create(r.Context(), c.AccountID, in)
	if s.contactError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusCreated, contactJSON(ct))
}

func validContactID(w http.ResponseWriter, id string) bool {
	if !uuidPattern.MatchString(id) {
		WriteError(w, BadRequest("invalid_parameter", "contact_id must be a contact's id."))
		return false
	}
	return true
}

// GetContact is GET /v1/contacts/{contact_id}.
func (s *Server) GetContact(w http.ResponseWriter, r *http.Request, id string) {
	c := s.contactsCaller(w, r)
	if c == nil || !validContactID(w, id) {
		return
	}
	ct, err := s.Contacts.Get(r.Context(), c.AccountID, id)
	if s.contactError(w, r, err) {
		return
	}
	out := contactJSON(ct)
	// The automations it's in (MG-142), on its own page only.
	as, err := s.contactAutomationsJSON(r, c.AccountID, ct.ID)
	if s.contactError(w, r, err) {
		return
	}
	out.Automations = &as
	writeJSON(w, http.StatusOK, out)
}

// updateContactBody is apigen.UpdateContactRequest with null kept apart
// from absent.
type updateContactBody struct {
	Email     nullable `json:"email"`
	FirstName nullable `json:"first_name"`
	LastName  nullable `json:"last_name"`
	Status    nullable `json:"status"`
	// Fields are field values by key; a null or empty value clears one.
	Fields map[string]*string `json:"fields"`
}

// UpdateContact is PATCH /v1/contacts/{contact_id}.
func (s *Server) UpdateContact(w http.ResponseWriter, r *http.Request, id string) {
	c := s.contactsCaller(w, r)
	if c == nil || !validContactID(w, id) {
		return
	}
	var req updateContactBody
	if err := DecodeJSON(w, r, &req); err != nil {
		WriteError(w, err)
		return
	}
	u := contacts.UpdateInput{Email: req.Email.field(), FirstName: req.FirstName.field(), LastName: req.LastName.field(), Status: req.Status.field(),
		Fields: req.Fields, Source: eventSource(c)}
	if !u.Email.Set && !u.FirstName.Set && !u.LastName.Set && !u.Status.Set && len(u.Fields) == 0 {
		WriteError(w, BadRequest("empty_update", "The request changes nothing.").
			WithHint("Send at least one of email, first_name, last_name, status or fields."))
		return
	}
	ct, err := s.Contacts.Update(r.Context(), c.AccountID, id, u)
	if s.contactError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, contactJSON(ct))
}

// DeleteContact is DELETE /v1/contacts/{contact_id}.
func (s *Server) DeleteContact(w http.ResponseWriter, r *http.Request, id string, params apigen.DeleteContactParams) {
	c := s.contactsCaller(w, r)
	if c == nil || !validContactID(w, id) {
		return
	}
	del := s.Contacts.Delete
	if params.Erase != nil && *params.Erase {
		del = s.Contacts.Erase
	}
	if s.contactError(w, r, del(r.Context(), c.AccountID, id)) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
