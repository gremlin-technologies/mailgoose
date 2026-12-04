package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gremlin-technologies/mailgoose/internal/api/apigen"
	"github.com/gremlin-technologies/mailgoose/internal/auth"
	"github.com/gremlin-technologies/mailgoose/internal/automations"
)

// automationsCaller is requireCaller for the automation endpoints, which
// also need the automations service.
func (s *Server) automationsCaller(w http.ResponseWriter, r *http.Request) *Caller {
	c := s.requireCaller(w, r)
	if c != nil && s.Automations == nil {
		WriteError(w, &Error{Status: http.StatusServiceUnavailable, Code: "service_unavailable",
			Message: "Automations need a database, and none is configured."})
		return nil
	}
	return c
}

// automationError writes the response for an automations error, and
// reports whether there was one.
func (s *Server) automationError(w http.ResponseWriter, r *http.Request, err error) bool {
	var ve *auth.ValidationError
	var de *automations.DefinitionError
	var le *automations.LimitError
	var re *automations.RefError
	switch {
	case err == nil:
		return false
	case errors.As(err, &de):
		WriteError(w, Unprocessable("invalid_definition", "The automation isn't valid: "+de.Error()+".").
			WithHint("The AutomationDefinition schema in the API reference lists every trigger, step and condition and their fields.").
			WithDetails(map[string]any{"path": de.Path}))
	case errors.As(err, &ve):
		WriteError(w, Unprocessable(ve.Code, ve.Message))
	case errors.As(err, &re) && re.Code == "unknown_form":
		WriteError(w, Unprocessable(re.Code, "No signup form "+re.ID+" in this account.").
			WithHint("`mailgoose form list` shows the account's forms and their ids; leave the form out for any form.").
			WithDetails(map[string]any{"field": re.Field, "id": re.ID}))
	case errors.As(err, &re):
		WriteError(w, Unprocessable(re.Code, "No tag "+re.ID+" in this account.").
			WithHint("`mailgoose tags list` shows the account's tags and their ids.").
			WithDetails(map[string]any{"field": re.Field, "id": re.ID}))
	case errors.As(err, &le):
		WriteError(w, Conflict("automation_limit", fmt.Sprintf("An account can have at most %d automations, and this one has %d.", le.Limit, le.Count)).
			WithHint("Delete an automation you no longer use to add another. Drafts and paused automations count too.").
			WithDetails(map[string]any{"limit": le.Limit, "count": le.Count}))
	case errors.Is(err, automations.ErrExists):
		WriteError(w, Conflict("automation_exists", "This account already has an automation with that name.").
			WithHint("Automation names are unique ignoring case. `mailgoose automation list` shows them."))
	case errors.Is(err, automations.ErrActive):
		WriteError(w, Conflict("automation_active", "This automation is on, so it can't be deleted.").
			WithHint("Pause it first, so no contact is left part-way through a step."))
	case errors.Is(err, automations.ErrNotFound):
		WriteError(w, NotFound("not_found", "No automation with that id in this account.").
			WithHint("`mailgoose automation list` shows the account's automations."))
	default:
		s.Log.ErrorContext(r.Context(), "automation request failed", "err", err)
		WriteError(w, Internal())
	}
	return true
}

// automationProblemJSON is the API's AutomationProblem.
type automationProblemJSON struct {
	StepID  *string `json:"step_id"`
	Code    string  `json:"code"`
	Message string  `json:"message"`
}

// automationJSON is the API's Automation. The definitions marshal
// themselves.
type automationJSON struct {
	ID           string                  `json:"id"`
	Name         string                  `json:"name"`
	Status       string                  `json:"status"`
	PausedReason *string                 `json:"paused_reason"`
	Draft        *automations.Definition `json:"draft"`
	DraftVersion int                     `json:"draft_version"`
	Live         *automations.Definition `json:"live"`
	LiveVersion  *int                    `json:"live_version"`
	Problems     []automationProblemJSON `json:"problems"`
	ActivatedAt  *time.Time              `json:"activated_at"`
	CreatedAt    time.Time               `json:"created_at"`
	UpdatedAt    time.Time               `json:"updated_at"`
}

type automationListJSON struct {
	Data       []automationJSON `json:"data"`
	NextCursor *string          `json:"next_cursor"`
}

func toAutomationJSON(a *automations.Automation) automationJSON {
	ps := a.Problems()
	out := automationJSON{ID: a.ID, Name: a.Name, Status: a.Status, PausedReason: a.PausedReason,
		Draft: a.Draft, DraftVersion: a.DraftVersion, Live: a.Live, LiveVersion: a.LiveVersion,
		Problems: make([]automationProblemJSON, len(ps)), CreatedAt: a.CreatedAt.UTC(), UpdatedAt: a.UpdatedAt.UTC()}
	for i, p := range ps {
		out.Problems[i] = automationProblemJSON{StepID: p.StepID, Code: p.Code, Message: p.Message}
	}
	if a.ActivatedAt != nil {
		t := a.ActivatedAt.UTC()
		out.ActivatedAt = &t
	}
	return out
}

func validAutomationID(w http.ResponseWriter, id string) bool {
	if !uuidPattern.MatchString(id) {
		WriteError(w, NotFound("not_found", "No automation with that id in this account.").
			WithHint("`mailgoose automation list` shows the account's automations."))
		return false
	}
	return true
}

// ListAutomations is GET /v1/automations.
func (s *Server) ListAutomations(w http.ResponseWriter, r *http.Request, params apigen.ListAutomationsParams) {
	c := s.automationsCaller(w, r)
	if c == nil {
		return
	}
	pr, err := ParsePageRequest(r)
	if err != nil {
		WriteError(w, err)
		return
	}
	var after *automations.Cursor
	if pr.After != "" {
		name, id, ok := strings.Cut(pr.After, "\x00")
		if !ok || !uuidPattern.MatchString(id) {
			WriteError(w, BadRequest("invalid_cursor", "That cursor isn't one this list gave out."))
			return
		}
		after = &automations.Cursor{Name: name, ID: id}
	}
	name := ""
	if params.Name != nil {
		name = *params.Name
	}
	as, err := s.Automations.List(r.Context(), c.AccountID, name, after, pr.Limit+1)
	if s.automationError(w, r, err) {
		return
	}
	page := NewPage(as, pr.Limit, func(a *automations.Automation) string { return a.Name + "\x00" + a.ID })
	out := automationListJSON{Data: make([]automationJSON, len(page.Data)), NextCursor: page.NextCursor}
	for i, a := range page.Data {
		out.Data[i] = toAutomationJSON(a)
	}
	writeJSON(w, http.StatusOK, out)
}

// CreateAutomation is POST /v1/automations.
func (s *Server) CreateAutomation(w http.ResponseWriter, r *http.Request) {
	c := s.automationsCaller(w, r)
	if c == nil {
		return
	}
	var req struct {
		Name    string          `json:"name"`
		Trigger json.RawMessage `json:"trigger"`
		Reentry json.RawMessage `json:"reentry"`
	}
	if err := DecodeJSON(w, r, &req); err != nil {
		WriteError(w, err)
		return
	}
	trigger, err := automations.ParseTrigger(req.Trigger, "trigger")
	if s.automationError(w, r, err) {
		return
	}
	reentry, err := automations.ParseReentry(req.Reentry, "reentry")
	if s.automationError(w, r, err) {
		return
	}
	a, err := s.Automations.Create(r.Context(), c.AccountID, req.Name, trigger, reentry)
	if s.automationError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusCreated, toAutomationJSON(a))
}

// GetAutomation is GET /v1/automations/{automation_id}.
func (s *Server) GetAutomation(w http.ResponseWriter, r *http.Request, id string) {
	c := s.automationsCaller(w, r)
	if c == nil || !validAutomationID(w, id) {
		return
	}
	a, err := s.Automations.Get(r.Context(), c.AccountID, id)
	if s.automationError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, toAutomationJSON(a))
}

// UpdateAutomation is PATCH /v1/automations/{automation_id}.
func (s *Server) UpdateAutomation(w http.ResponseWriter, r *http.Request, id string) {
	c := s.automationsCaller(w, r)
	if c == nil || !validAutomationID(w, id) {
		return
	}
	var req struct {
		Name    *string         `json:"name"`
		Trigger json.RawMessage `json:"trigger"`
		Reentry json.RawMessage `json:"reentry"`
	}
	if err := DecodeJSON(w, r, &req); err != nil {
		WriteError(w, err)
		return
	}
	u := automations.Update{Name: req.Name}
	if req.Trigger != nil {
		t, err := automations.ParseTrigger(req.Trigger, "trigger")
		if s.automationError(w, r, err) {
			return
		}
		u.SetTrigger, u.Trigger = true, t
	}
	if req.Reentry != nil {
		if string(req.Reentry) == "null" {
			s.automationError(w, r, &automations.DefinitionError{Path: "reentry", Message: "must be true or false"})
			return
		}
		b, err := automations.ParseReentry(req.Reentry, "reentry")
		if s.automationError(w, r, err) {
			return
		}
		u.Reentry = &b
	}
	if u.Name == nil && !u.SetTrigger && u.Reentry == nil {
		WriteError(w, BadRequest("empty_update", "Nothing to change.").
			WithHint("Send name, trigger or reentry."))
		return
	}
	a, err := s.Automations.Update(r.Context(), c.AccountID, id, u)
	if s.automationError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, toAutomationJSON(a))
}

// DeleteAutomation is DELETE /v1/automations/{automation_id}.
func (s *Server) DeleteAutomation(w http.ResponseWriter, r *http.Request, id string) {
	c := s.automationsCaller(w, r)
	if c == nil || !validAutomationID(w, id) {
		return
	}
	if s.automationError(w, r, s.Automations.Delete(r.Context(), c.AccountID, id)) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
