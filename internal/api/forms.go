package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/gremlin-technologies/mailgoose/internal/api/apigen"
	"github.com/gremlin-technologies/mailgoose/internal/forms"
	"github.com/gremlin-technologies/mailgoose/internal/linkrisk"
)

// formsCaller is requireCaller for the form endpoints, which also need the
// forms service.
func (s *Server) formsCaller(w http.ResponseWriter, r *http.Request) *Caller {
	c := s.requireCaller(w, r)
	if c != nil && s.Forms == nil {
		WriteError(w, &Error{Status: http.StatusServiceUnavailable, Code: "service_unavailable",
			Message: "Signup forms need a database, and none is configured."})
		return nil
	}
	return c
}

// formError writes the response for a forms error, and reports whether
// there was one.
func (s *Server) formError(w http.ResponseWriter, r *http.Request, err error) bool {
	var inv *forms.InvalidError
	var ref *forms.RefError
	var changed *forms.ChangedError
	var unsafe *forms.UnsafeLinkError
	switch {
	case err == nil:
		return false
	case errors.As(err, &unsafe):
		kinds := make([]string, 0, len(unsafe.Threats))
		for _, t := range unsafe.Threats {
			if d := linkrisk.Describe(t); !slices.Contains(kinds, d) {
				kinds = append(kinds, d)
			}
		}
		WriteError(w, Unprocessable("unsafe_link", fmt.Sprintf("The form can't be saved: the link %s in %s is on Google's list of %s sites.",
			unsafe.Link, unsafe.Field, strings.Join(kinds, " and "))).
			WithHint("Take the link out, or link to another page.").
			WithDetails(map[string]any{"field": unsafe.Field, "url": unsafe.Link}))
	case errors.As(err, &inv):
		msg := inv.Message
		if strings.HasPrefix(inv.Field, "blocks") {
			// A block's rule reads after its place: "blocks[3].options: a
			// dropdown has 1 to 50 options".
			msg = inv.Error()
		}
		WriteError(w, Unprocessable("invalid_form", "The form can't be saved: "+msg+".").
			WithHint("The Form schema in the API reference lists every block type and its fields.").
			WithDetails(map[string]any{"field": inv.Field}))
	case errors.As(err, &ref) && ref.Kind == "field":
		WriteError(w, Unprocessable("unknown_field", "The form can't be saved: "+ref.Field+" names "+ref.Ref+", which isn't one of this account's contact fields.").
			WithHint("`mailgoose fields list` shows the account's fields and their keys.").
			WithDetails(map[string]any{"field": ref.Field, "key": ref.Ref}))
	case errors.As(err, &ref):
		WriteError(w, Unprocessable("unknown_tag", "The form can't be saved: "+ref.Field+" isn't one of this account's tags.").
			WithHint("`mailgoose tags list` shows the account's tags.").
			WithDetails(map[string]any{"field": ref.Field}))
	case errors.As(err, &changed):
		WriteError(w, Conflict("form_changed", "The form was saved since that version was read, so nothing changed.").
			WithHint("Get the form again and make the change on its current version.").
			WithDetails(map[string]any{"current_version": changed.Current}))
	case errors.Is(err, forms.ErrUnknownTag):
		WriteError(w, Unprocessable("unknown_tag", "A tag id isn't one of this account's tags.").
			WithHint("`mailgoose tags list` shows the account's tags."))
	case errors.Is(err, forms.ErrNotFound):
		WriteError(w, NotFound("not_found", "No form with that id in this account.").
			WithHint("`mailgoose form list` shows the account's forms."))
	default:
		s.Log.ErrorContext(r.Context(), "form request failed", "err", err)
		WriteError(w, &Error{Status: http.StatusServiceUnavailable, Code: "service_unavailable",
			Message: "The database didn't answer.", Hint: "Try again in a minute."})
	}
	return true
}

func validFormID(w http.ResponseWriter, id string) bool {
	if !uuidPattern.MatchString(id) {
		WriteError(w, BadRequest("invalid_parameter", "form_id must be a form's id."))
		return false
	}
	return true
}

// hostedURL is a form's own page under base (the app's public URL), or nil
// when the form has it switched off (MG-155).
func hostedURL(f *forms.Form, base string) *string {
	if !f.Hosted {
		return nil
	}
	u := base + forms.HostedPath(f.ID)
	return &u
}

// formJSON is a form as the API gives it; base is the app's public URL,
// for its hosted page.
func formJSON(f *forms.Form, base string) apigen.Form {
	out := apigen.Form{Id: f.ID, Name: f.Name, Width: f.Width, Version: f.Version, Blocks: make([]apigen.FormBlock, len(f.Blocks)),
		ButtonText: f.ButtonText, SuccessMessage: f.SuccessMessage,
		RedirectUrl: f.RedirectURL, DoubleOptIn: f.DoubleOptIn, ConfirmSubject: f.ConfirmSubject,
		ConfirmText: f.ConfirmText, Signups: f.Signups, Confirmations: f.Confirmations, Draft: f.Draft,
		Hosted: f.Hosted, HostedUrl: hostedURL(f, base), PageTitle: f.PageTitle, HostedSignups: f.HostedSignups,
		CreatedAt: f.CreatedAt.UTC(), UpdatedAt: f.UpdatedAt.UTC(),
		Fields: make([]apigen.FormField, len(f.Fields)), Tags: make([]apigen.TagRef, len(f.Tags))}
	for i, fl := range f.Fields {
		label, req := fl.Label, fl.Required
		out.Fields[i] = apigen.FormField{Name: apigen.FormFieldName(fl.Name), Label: &label, Required: &req}
	}
	for i, t := range f.Tags {
		out.Tags[i] = apigen.TagRef{Id: t.ID, Name: t.Name}
	}
	for i, b := range f.Blocks {
		raw, err := json.Marshal(b)
		if err != nil {
			panic(err) // every stored block has a known type
		}
		_ = out.Blocks[i].UnmarshalJSON(raw)
	}
	return out
}

// formBlocks turns the API's blocks into the raw JSON the service checks.
func formBlocks(in *[]apigen.FormBlock) *[]json.RawMessage {
	if in == nil {
		return nil
	}
	out := make([]json.RawMessage, len(*in))
	for i, b := range *in {
		raw, _ := b.MarshalJSON()
		out[i] = raw
	}
	return &out
}

// formFields turns the API's fields into the service's. Email is required
// unless the request says otherwise, which the service then refuses.
func formFields(in *[]apigen.FormField) *[]forms.Field {
	if in == nil {
		return nil
	}
	out := make([]forms.Field, len(*in))
	for i, fl := range *in {
		f := forms.Field{Name: string(fl.Name), Required: fl.Name == forms.FieldEmail}
		if fl.Label != nil {
			f.Label = *fl.Label
		}
		if fl.Required != nil {
			f.Required = *fl.Required
		}
		out[i] = f
	}
	return &out
}

func formCursor(f *forms.Form) string {
	return f.CreatedAt.UTC().Format(time.RFC3339Nano) + "|" + f.ID
}

// ListForms is GET /v1/forms.
func (s *Server) ListForms(w http.ResponseWriter, r *http.Request, _ apigen.ListFormsParams) {
	c := s.formsCaller(w, r)
	if c == nil {
		return
	}
	pr, err := ParsePageRequest(r)
	if err != nil {
		WriteError(w, err)
		return
	}
	var after *forms.Cursor
	if pr.After != "" {
		cur, ok := parseContactCursor(pr.After)
		if !ok {
			WriteError(w, BadRequest("invalid_cursor", "That cursor isn't one this list gave out."))
			return
		}
		after = &forms.Cursor{CreatedAt: cur.CreatedAt, ID: cur.ID}
	}
	fs, err := s.Forms.List(r.Context(), c.AccountID, after, pr.Limit+1)
	if s.formError(w, r, err) {
		return
	}
	page := NewPage(fs, pr.Limit, formCursor)
	out := apigen.FormList{Data: make([]apigen.Form, len(page.Data)), NextCursor: page.NextCursor}
	for i, f := range page.Data {
		out.Data[i] = formJSON(f, s.webURL(r))
	}
	writeJSON(w, http.StatusOK, out)
}

// CreateForm is POST /v1/forms.
func (s *Server) CreateForm(w http.ResponseWriter, r *http.Request) {
	c := s.formsCaller(w, r)
	if c == nil {
		return
	}
	var req apigen.CreateFormRequest
	if err := DecodeJSON(w, r, &req); err != nil {
		WriteError(w, err)
		return
	}
	f, err := s.Forms.Create(r.Context(), c.AccountID, forms.Changes{
		Name: &req.Name, Blocks: formBlocks(req.Blocks), Width: req.Width, Fields: formFields(req.Fields), TagIDs: req.TagIds, ButtonText: req.ButtonText,
		SuccessMessage: req.SuccessMessage, RedirectURL: req.RedirectUrl, DoubleOptIn: req.DoubleOptIn,
		ConfirmSubject: req.ConfirmSubject, ConfirmText: req.ConfirmText, Hosted: req.Hosted, PageTitle: req.PageTitle,
	})
	if s.formError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusCreated, formJSON(f, s.webURL(r)))
}

// GetForm is GET /v1/forms/{form_id}.
func (s *Server) GetForm(w http.ResponseWriter, r *http.Request, id string) {
	c := s.formsCaller(w, r)
	if c == nil || !validFormID(w, id) {
		return
	}
	f, err := s.Forms.Get(r.Context(), c.AccountID, id)
	if s.formError(w, r, err) {
		return
	}
	out := formJSON(f, s.webURL(r))
	problems := []apigen.FormProblem{}
	if s.Signups != nil {
		ps, err := s.Signups.Problems(r.Context(), f)
		if err != nil {
			s.Log.ErrorContext(r.Context(), "check a form's problems", "err", err)
			WriteError(w, Internal())
			return
		}
		for _, p := range ps {
			problems = append(problems, apigen.FormProblem{Code: p.Code, Message: p.Message, Hint: p.Hint})
		}
	}
	out.Problems = &problems
	writeJSON(w, http.StatusOK, out)
}

// UpdateForm is PATCH /v1/forms/{form_id}.
func (s *Server) UpdateForm(w http.ResponseWriter, r *http.Request, id string) {
	c := s.formsCaller(w, r)
	if c == nil || !validFormID(w, id) {
		return
	}
	var req apigen.UpdateFormRequest
	if err := DecodeJSON(w, r, &req); err != nil {
		WriteError(w, err)
		return
	}
	f, err := s.Forms.Update(r.Context(), c.AccountID, id, forms.Changes{
		Name: req.Name, Blocks: formBlocks(req.Blocks), Width: req.Width, Version: req.Version, Fields: formFields(req.Fields), TagIDs: req.TagIds, ButtonText: req.ButtonText,
		SuccessMessage: req.SuccessMessage, RedirectURL: req.RedirectUrl, DoubleOptIn: req.DoubleOptIn,
		ConfirmSubject: req.ConfirmSubject, ConfirmText: req.ConfirmText, Hosted: req.Hosted, PageTitle: req.PageTitle,
	})
	if s.formError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, formJSON(f, s.webURL(r)))
}

// DeleteForm is DELETE /v1/forms/{form_id}.
func (s *Server) DeleteForm(w http.ResponseWriter, r *http.Request, id string) {
	c := s.formsCaller(w, r)
	if c == nil || !validFormID(w, id) {
		return
	}
	if s.formError(w, r, s.Forms.Delete(r.Context(), c.AccountID, id)) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// GetFormEmbed is GET /v1/forms/{form_id}/embed.
func (s *Server) GetFormEmbed(w http.ResponseWriter, r *http.Request, id string) {
	c := s.formsCaller(w, r)
	if c == nil || !validFormID(w, id) {
		return
	}
	f, err := s.Forms.Get(r.Context(), c.AccountID, id)
	if s.formError(w, r, err) {
		return
	}
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	e := forms.MakeEmbed(f, s.webURL(r), now())
	writeJSON(w, http.StatusOK, apigen.FormEmbed{ActionUrl: e.ActionURL, Html: e.HTML, Script: e.Script, HostedUrl: hostedURL(f, s.webURL(r))})
}
