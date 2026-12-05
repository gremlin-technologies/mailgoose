package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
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
	var vErr *automations.VersionError
	var pe *automations.PlaceError
	var se *automations.StatusError
	switch {
	case err == nil:
		return false
	case errors.As(err, &vErr):
		WriteError(w, Conflict("version_conflict", "The automation's draft changed since that draft_version was read, so nothing changed.").
			WithHint("Get the automation again and redo the change on the current draft.").
			WithDetails(map[string]any{"current_draft_version": vErr.Current}))
	case errors.As(err, &pe):
		WriteError(w, Unprocessable("invalid_position", "That place can't be used: "+pe.Message+".").
			WithHint("Give after (a step's id) or path (trigger, or an if/else's id and :yes or :no). `mailgoose automation get <automation>` shows each step's id and path."))
	case errors.Is(err, automations.ErrStepNotFound):
		WriteError(w, NotFound("step_not_found", "This automation's draft has no step with that id.").
			WithHint("`mailgoose automation get <automation>` shows each step's id."))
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
	case errors.As(err, &se):
		WriteError(w, Conflict("automation_status", statusMessage(se)).
			WithHint(statusHint(se)).WithDetails(map[string]any{"status": se.Status}))
	case errors.Is(err, automations.ErrNoChanges):
		WriteError(w, Conflict("no_changes", "Nothing to publish: the draft is the live version, and no email changed since it was published.").
			WithHint("Change the draft first. `mailgoose automation get <automation>` shows it."))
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
	// HasUnpublishedChanges and SendSteps are MG-139's.
	HasUnpublishedChanges bool                     `json:"has_unpublished_changes"`
	SendSteps             []automationSendStepJSON `json:"send_steps"`
	Problems              []automationProblemJSON  `json:"problems"`
	ActivatedAt           *time.Time               `json:"activated_at"`
	LoopStoppedAt         *time.Time               `json:"loop_stopped_at"`
	CreatedAt             time.Time                `json:"created_at"`
	UpdatedAt             time.Time                `json:"updated_at"`
}

// automationSendStepJSON is the API's AutomationSendStep.
type automationSendStepJSON struct {
	StepID                   string `json:"step_id"`
	CampaignID               string `json:"campaign_id"`
	EmailID                  string `json:"email_id"`
	EmailVersion             int    `json:"email_version"`
	EmailChangedSincePublish bool   `json:"email_changed_since_publish"`
}

// automationListItem is apigen.AutomationListItem: an automation with its
// runs' summary (MG-144).
type automationListItem struct {
	automationJSON
	Summary automationRunSummaryJSON `json:"summary"`
}

// automationRunSummaryJSON is the API's AutomationSummary.
type automationRunSummaryJSON struct {
	StartedLast30Days int `json:"started_last_30_days"`
	Completed         int `json:"completed"`
}

type automationListJSON struct {
	Data       []automationListItem `json:"data"`
	NextCursor *string              `json:"next_cursor"`
}

func toAutomationJSON(a *automations.Automation) automationJSON {
	ps := a.Problems()
	out := automationJSON{ID: a.ID, Name: a.Name, Status: a.Status, PausedReason: a.PausedReason,
		Draft: a.Draft, DraftVersion: a.DraftVersion, Live: a.Live, LiveVersion: a.LiveVersion,
		HasUnpublishedChanges: a.HasUnpublishedChanges(), SendSteps: make([]automationSendStepJSON, len(a.Sends)),
		Problems: make([]automationProblemJSON, len(ps)), CreatedAt: a.CreatedAt.UTC(), UpdatedAt: a.UpdatedAt.UTC()}
	for i, p := range ps {
		out.Problems[i] = automationProblemJSON{StepID: p.StepID, Code: p.Code, Message: p.Message}
	}
	for i, p := range a.Sends {
		out.SendSteps[i] = automationSendStepJSON{StepID: p.StepID, CampaignID: p.CampaignID, EmailID: p.EmailID,
			EmailVersion: p.EmailVersion, EmailChangedSincePublish: p.EmailChanged()}
	}
	if a.ActivatedAt != nil {
		t := a.ActivatedAt.UTC()
		out.ActivatedAt = &t
	}
	if a.LoopStoppedAt != nil {
		t := a.LoopStoppedAt.UTC()
		out.LoopStoppedAt = &t
	}
	return out
}

// validStepID refuses a step id that can't be one, as a step not found.
func validStepID(w http.ResponseWriter, id string) bool {
	if !stepIDPattern.MatchString(id) {
		WriteError(w, NotFound("step_not_found", "This automation's draft has no step with that id.").
			WithHint("A step's id is st_ and six lowercase letters and digits. `mailgoose automation get <automation>` shows them."))
		return false
	}
	return true
}

var stepIDPattern = regexp.MustCompile(`^st_[a-z0-9]{6}$`)

// needDraftVersion refuses a request without the draft_version it read.
func needDraftVersion(w http.ResponseWriter, v *int) bool {
	if v == nil || *v < 1 {
		WriteError(w, BadRequest("invalid_parameter", "draft_version is required: the automation's draft_version when you read it.").
			WithHint("Get the automation first; its `draft_version` goes here."))
		return false
	}
	return true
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
	// Each automation's run summary, for the whole page in one query
	// (MG-144), as the campaigns list does its reports' (MG-111).
	ids := make([]string, len(page.Data))
	for i, a := range page.Data {
		ids[i] = a.ID
	}
	sums, err := s.Automations.Summaries(r.Context(), c.AccountID, ids)
	if s.automationError(w, r, err) {
		return
	}
	out := automationListJSON{Data: make([]automationListItem, len(page.Data)), NextCursor: page.NextCursor}
	for i, a := range page.Data {
		sum := sums[a.ID]
		out.Data[i] = automationListItem{automationJSON: toAutomationJSON(a),
			Summary: automationRunSummaryJSON{StartedLast30Days: sum.StartedRecent, Completed: sum.Completed}}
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
	// Through the sending package, which ends the automation's backing
	// campaigns too (MG-139).
	del := s.Automations.Delete
	if s.Sending != nil {
		del = s.Sending.DeleteAutomation
	}
	if s.automationError(w, r, del(r.Context(), c.AccountID, id)) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// automationDefinitionJSON is the API's AutomationDefinitionExport.
type automationDefinitionJSON struct {
	AutomationID string                  `json:"automation_id"`
	DraftVersion int                     `json:"draft_version"`
	Definition   *automations.Definition `json:"definition"`
}

// GetAutomationDefinition is GET /v1/automations/{automation_id}/definition.
func (s *Server) GetAutomationDefinition(w http.ResponseWriter, r *http.Request, id string) {
	c := s.automationsCaller(w, r)
	if c == nil || !validAutomationID(w, id) {
		return
	}
	a, err := s.Automations.Get(r.Context(), c.AccountID, id)
	if s.automationError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, automationDefinitionJSON{AutomationID: a.ID, DraftVersion: a.DraftVersion, Definition: a.Draft})
}

// ReplaceAutomationDefinition is PUT /v1/automations/{automation_id}/definition.
func (s *Server) ReplaceAutomationDefinition(w http.ResponseWriter, r *http.Request, id string) {
	c := s.automationsCaller(w, r)
	if c == nil || !validAutomationID(w, id) {
		return
	}
	var req struct {
		DraftVersion *int            `json:"draft_version"`
		Definition   json.RawMessage `json:"definition"`
	}
	if err := DecodeJSON(w, r, &req); err != nil {
		WriteError(w, err)
		return
	}
	if !needDraftVersion(w, req.DraftVersion) {
		return
	}
	if len(req.Definition) == 0 || string(req.Definition) == "null" {
		WriteError(w, BadRequest("invalid_parameter", "definition is required: the whole definition document.").
			WithHint("Send the `definition` getAutomationDefinition returns, changed as you need."))
		return
	}
	d, err := automations.Parse(req.Definition)
	if s.automationError(w, r, err) {
		return
	}
	a, err := s.Automations.ReplaceDraft(r.Context(), c.AccountID, id, *req.DraftVersion, d)
	if s.automationError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, toAutomationJSON(a))
}

// automationStepChangeJSON is the API's AutomationStepChange.
type automationStepChangeJSON struct {
	Step       *automations.Step `json:"step"`
	Path       string            `json:"path"`
	Index      int               `json:"index"`
	Automation automationJSON    `json:"automation"`
}

// stepChanged writes a step change's answer: the step where it is now in
// the draft as saved, and the automation.
func (s *Server) stepChanged(w http.ResponseWriter, r *http.Request, status int, a *automations.Automation, stepID string) {
	step, ok := a.Draft.Find(stepID)
	if !ok {
		s.automationError(w, r, automations.ErrStepNotFound)
		return
	}
	path, index, _ := a.Draft.Locate(stepID)
	writeJSON(w, status, automationStepChangeJSON{Step: step, Path: path, Index: index, Automation: toAutomationJSON(a)})
}

// stepPlace is the place fields that addAutomationStep and
// moveAutomationStep share.
type stepPlace struct {
	After *string `json:"after"`
	Path  *string `json:"path"`
}

func (p stepPlace) place() automations.Place {
	var at automations.Place
	if p.After != nil {
		at.After = *p.After
	}
	if p.Path != nil {
		at.Path = *p.Path
	}
	return at
}

// AddAutomationStep is POST /v1/automations/{automation_id}/steps.
func (s *Server) AddAutomationStep(w http.ResponseWriter, r *http.Request, id string) {
	c := s.automationsCaller(w, r)
	if c == nil || !validAutomationID(w, id) {
		return
	}
	var req struct {
		DraftVersion *int            `json:"draft_version"`
		Step         json.RawMessage `json:"step"`
		stepPlace
	}
	if err := DecodeJSON(w, r, &req); err != nil {
		WriteError(w, err)
		return
	}
	if !needDraftVersion(w, req.DraftVersion) {
		return
	}
	if len(req.Step) == 0 || string(req.Step) == "null" {
		WriteError(w, BadRequest("invalid_parameter", "step is required: the new step, with at least its type.").
			WithHint(`For example {"type": "wait", "amount": 2, "unit": "days"}.`))
		return
	}
	var stepID string
	a, err := s.Automations.ChangeSteps(r.Context(), c.AccountID, id, *req.DraftVersion, func(d *automations.Definition, used []string) error {
		st, err := d.AddStep(req.Step, req.place(), used)
		if err == nil {
			stepID = st.ID
		}
		return err
	})
	if s.automationError(w, r, err) {
		return
	}
	s.stepChanged(w, r, http.StatusCreated, a, stepID)
}

// UpdateAutomationStep is PATCH /v1/automations/{automation_id}/steps/{step_id}.
func (s *Server) UpdateAutomationStep(w http.ResponseWriter, r *http.Request, id, stepID string) {
	c := s.automationsCaller(w, r)
	if c == nil || !validAutomationID(w, id) || !validStepID(w, stepID) {
		return
	}
	var req struct {
		DraftVersion *int            `json:"draft_version"`
		Fields       json.RawMessage `json:"fields"`
	}
	if err := DecodeJSON(w, r, &req); err != nil {
		WriteError(w, err)
		return
	}
	if !needDraftVersion(w, req.DraftVersion) {
		return
	}
	if len(req.Fields) == 0 || string(req.Fields) == "null" {
		WriteError(w, BadRequest("invalid_parameter", "fields is required: the step's settings to set.").
			WithHint(`For example {"amount": 3, "unit": "days"}.`))
		return
	}
	a, err := s.Automations.ChangeSteps(r.Context(), c.AccountID, id, *req.DraftVersion, func(d *automations.Definition, _ []string) error {
		_, err := d.UpdateStep(stepID, req.Fields)
		return err
	})
	if s.automationError(w, r, err) {
		return
	}
	s.stepChanged(w, r, http.StatusOK, a, stepID)
}

// MoveAutomationStep is POST /v1/automations/{automation_id}/steps/{step_id}/move.
func (s *Server) MoveAutomationStep(w http.ResponseWriter, r *http.Request, id, stepID string) {
	c := s.automationsCaller(w, r)
	if c == nil || !validAutomationID(w, id) || !validStepID(w, stepID) {
		return
	}
	var req struct {
		DraftVersion *int `json:"draft_version"`
		stepPlace
	}
	if err := DecodeJSON(w, r, &req); err != nil {
		WriteError(w, err)
		return
	}
	if !needDraftVersion(w, req.DraftVersion) {
		return
	}
	a, err := s.Automations.ChangeSteps(r.Context(), c.AccountID, id, *req.DraftVersion, func(d *automations.Definition, _ []string) error {
		return d.MoveStep(stepID, req.place())
	})
	if s.automationError(w, r, err) {
		return
	}
	s.stepChanged(w, r, http.StatusOK, a, stepID)
}

// RemoveAutomationStep is DELETE /v1/automations/{automation_id}/steps/{step_id}.
func (s *Server) RemoveAutomationStep(w http.ResponseWriter, r *http.Request, id, stepID string, params apigen.RemoveAutomationStepParams) {
	c := s.automationsCaller(w, r)
	if c == nil || !validAutomationID(w, id) || !validStepID(w, stepID) || !needDraftVersion(w, &params.DraftVersion) {
		return
	}
	var removed []string
	a, err := s.Automations.ChangeSteps(r.Context(), c.AccountID, id, params.DraftVersion, func(d *automations.Definition, _ []string) error {
		var err error
		removed, err = d.RemoveStep(stepID)
		return err
	})
	if s.automationError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Removed    []string       `json:"removed_step_ids"`
		Automation automationJSON `json:"automation"`
	}{removed, toAutomationJSON(a)})
}
