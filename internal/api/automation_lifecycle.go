package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/gremlin-technologies/mailgoose/internal/api/apigen"
	"github.com/gremlin-technologies/mailgoose/internal/automations"
	"github.com/gremlin-technologies/mailgoose/internal/emailcheck"
	"github.com/gremlin-technologies/mailgoose/internal/mail"
	"github.com/gremlin-technologies/mailgoose/internal/sending"
)

// Turning automations on, publishing, pausing, resuming and discarding
// changes (MG-139).

// lifecycleCaller is automationsCaller for the lifecycle endpoints, which
// also need the sending service; full asks for a full-scope credential, as
// turning an automation on, publishing and resuming do.
func (s *Server) lifecycleCaller(w http.ResponseWriter, r *http.Request, full bool) *Caller {
	var c *Caller
	if full {
		c = s.requireFull(w, r)
	} else {
		c = s.requireCaller(w, r)
	}
	if c != nil && (s.Automations == nil || s.Sending == nil) {
		WriteError(w, &Error{Status: http.StatusServiceUnavailable, Code: "service_unavailable",
			Message: "Automations need a database, and none is configured."})
		return nil
	}
	return c
}

// statusMessage is an automation_status error's message.
func statusMessage(e *automations.StatusError) string {
	return fmt.Sprintf("This automation is %s, so it can't %s.", e.Status, map[string]string{
		"turn on":                "be turned on",
		"resume":                 "be resumed",
		"publish":                "be published",
		"pause":                  "be paused",
		"discard the changes of": "have its changes discarded",
	}[e.Action])
}

// statusHint says what to do instead.
func statusHint(e *automations.StatusError) string {
	switch {
	case e.Status == automations.StatusDraft:
		return "A draft automation is turned on first (`mailgoose automation activate <automation>`); until then, its draft is all there is."
	case e.Action == "turn on" && e.Status == automations.StatusPaused:
		return "It was turned on before. Resume it with `mailgoose automation resume <automation>`, which publishes its changes."
	case e.Action == "turn on":
		return "It's on already. Publish its changes with `mailgoose automation publish <automation>`."
	}
	return "`mailgoose automation get <automation>` shows its status."
}

// confirmCode reads the optional confirm code of a request.
func confirmCode(w http.ResponseWriter, r *http.Request) (string, bool) {
	var req apigen.ConfirmAutomationRequest
	if r.ContentLength != 0 {
		if err := DecodeJSON(w, r, &req); err != nil {
			WriteError(w, err)
			return "", false
		}
	}
	if req.Confirm == nil {
		return "", true
	}
	return *req.Confirm, true
}

type automationPublishedJSON struct {
	Automation automationJSON `json:"automation"`
	Published  bool           `json:"published"`
	Version    *int           `json:"version"`
	RunsEnded  int64          `json:"runs_ended"`
}

// turnOn is activate, publish and resume.
func (s *Server) turnOn(w http.ResponseWriter, r *http.Request, id, action string) {
	c := s.lifecycleCaller(w, r, true)
	if c == nil || !validAutomationID(w, id) {
		return
	}
	code, ok := confirmCode(w, r)
	if !ok {
		return
	}
	do := map[string]func(context.Context, string, string, string, emailcheck.LinkChecker) (*sending.AutomationPublished, error){
		sending.AutomationActivate: s.Sending.ActivateAutomation,
		sending.AutomationPublish:  s.Sending.PublishAutomation,
		sending.AutomationResume:   s.Sending.ResumeAutomation,
	}[action]
	res, err := do(r.Context(), c.AccountID, id, code, s.Links)
	if s.lifecycleError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, automationPublishedJSON{Automation: toAutomationJSON(res.Automation),
		Published: res.Version != nil, Version: res.Version, RunsEnded: res.RunsEnded})
}

// ActivateAutomation is POST /v1/automations/{automation_id}/activate.
func (s *Server) ActivateAutomation(w http.ResponseWriter, r *http.Request, id string) {
	s.turnOn(w, r, id, sending.AutomationActivate)
}

// PublishAutomation is POST /v1/automations/{automation_id}/publish.
func (s *Server) PublishAutomation(w http.ResponseWriter, r *http.Request, id string) {
	s.turnOn(w, r, id, sending.AutomationPublish)
}

// ResumeAutomation is POST /v1/automations/{automation_id}/resume.
func (s *Server) ResumeAutomation(w http.ResponseWriter, r *http.Request, id string) {
	s.turnOn(w, r, id, sending.AutomationResume)
}

// PauseAutomation is POST /v1/automations/{automation_id}/pause.
func (s *Server) PauseAutomation(w http.ResponseWriter, r *http.Request, id string) {
	c := s.lifecycleCaller(w, r, false)
	if c == nil || !validAutomationID(w, id) {
		return
	}
	a, err := s.Sending.PauseAutomation(r.Context(), c.AccountID, id)
	if s.automationError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, toAutomationJSON(a))
}

// DiscardAutomationChanges is POST /v1/automations/{automation_id}/discard-changes.
func (s *Server) DiscardAutomationChanges(w http.ResponseWriter, r *http.Request, id string) {
	c := s.automationsCaller(w, r)
	if c == nil || !validAutomationID(w, id) {
		return
	}
	a, err := s.Automations.DiscardChanges(r.Context(), c.AccountID, id)
	if s.automationError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, toAutomationJSON(a))
}

// lifecycleError writes the answer for an error from turning an automation
// on, publishing or resuming it, and reports whether there was one.
func (s *Server) lifecycleError(w http.ResponseWriter, r *http.Request, err error) bool {
	var confirm *sending.AutomationConfirmationRequired
	var notReady *sending.NotReadyError
	var codeErr *sending.CodeError
	switch {
	case err == nil:
		return false
	case errors.As(err, &confirm):
		sum := confirm.Summary
		lead := map[string]string{sending.AutomationActivate: "Turning on", sending.AutomationPublish: "Publishing the changes to",
			sending.AutomationResume: "Resuming"}[sum.Action]
		msg := fmt.Sprintf("Nothing changed. %s %q sends %d %s to each contact that %s",
			lead, sum.Name, len(sum.Emails), plural(len(sum.Emails), "email", "emails"), triggerWords(sum.Trigger))
		if sum.RunsEnding > 0 {
			msg += fmt.Sprintf(", and ends %d %s on removed steps", sum.RunsEnding, plural(sum.RunsEnding, "run", "runs"))
		}
		WriteError(w, Conflict("confirmation_required", msg+".").
			WithHint("Show this summary to the person. Only if they say yes, send the request again with `confirm` set to the code. It works for 15 minutes.").
			WithDetails(map[string]any{
				"summary":    automationSummaryJSON(sum),
				"code":       confirm.Code,
				"expires_at": confirm.ExpiresAt.UTC().Format(time.RFC3339),
			}))
	case errors.As(err, &notReady):
		WriteError(w, notReadyError("The automation can't be turned on or published yet.", notReady))
	case errors.As(err, &codeErr):
		WriteError(w, Unprocessable("invalid_confirmation", "Nothing changed: "+codeError(codeErr)+".").
			WithHint("Send the request again without `confirm` for a new summary and code, and show it to the person.").
			WithDetails(codeDetails(codeErr)))
	default:
		s.automationError(w, r, err)
	}
	return true
}

// codeError is a CodeError's text about an automation rather than a
// campaign.
func codeError(e *sending.CodeError) string {
	if e.Reason == sending.CodeOutdated {
		return "the automation or one of its emails changed after the confirmation code was issued"
	}
	if e.Reason == sending.CodeMissing {
		return "there's no confirmation code for this automation"
	}
	return e.Error()
}

// triggerWords is a trigger in words, for the summary's message.
func triggerWords(t *automations.Trigger) string {
	switch {
	case t == nil:
		return "matches its trigger"
	case t.Type == automations.TriggerSignedUp && t.FormID != nil:
		return "signs up through form " + *t.FormID
	case t.Type == automations.TriggerSignedUp:
		return "signs up through any form"
	case t.Type == automations.TriggerTagAdded && t.TagID != nil:
		return "gains tag " + *t.TagID
	case t.TagID != nil:
		return "loses tag " + *t.TagID
	}
	return "matches its trigger"
}

func automationSummaryJSON(sum *sending.AutomationSummary) map[string]any {
	addr := func(a mail.Address) map[string]any {
		return map[string]any{"name": a.Name, "email": a.Email}
	}
	es := make([]map[string]any, len(sum.Emails))
	for i, e := range sum.Emails {
		replyTo := make([]map[string]any, len(e.ReplyTo))
		for j, a := range e.ReplyTo {
			replyTo[j] = addr(a)
		}
		var sender any
		if e.SharedDomain {
			sender = e.Sender
		}
		es[i] = map[string]any{"step_id": e.StepID, "email_id": e.EmailID, "name": e.Name, "subject": e.Subject,
			"email_version": e.EmailVersion, "from": addr(e.From), "reply_to": replyTo, "shared_domain": e.SharedDomain,
			"sender": sender, "tracking": e.Tracking, "changed": e.Changed}
	}
	warnings := make([]map[string]any, len(sum.Warnings))
	for i, w := range sum.Warnings {
		warnings[i] = map[string]any{"step_id": w.StepID, "code": w.Code, "message": w.Message}
		if w.Path != "" {
			warnings[i]["path"] = w.Path
		}
		if w.Line != 0 {
			warnings[i]["line"] = w.Line
		}
		if w.URL != "" {
			warnings[i]["url"] = w.URL
		}
	}
	removed := sum.RemovedSteps
	if removed == nil {
		removed = []string{}
	}
	return map[string]any{
		"automation_id": sum.AutomationID,
		"name":          sum.Name,
		"action":        sum.Action,
		"trigger":       sum.Trigger,
		"steps":         sum.Steps,
		"emails":        es,
		"longest_path": map[string]any{"steps": sum.LongestPath.Steps, "emails": sum.LongestPath.Emails,
			"wait_minutes": int(sum.LongestPath.Wait / time.Minute)},
		"draft_version": sum.DraftVersion,
		"live_version":  sum.LiveVersion,
		"removed_steps": removed,
		"runs_active":   sum.RunsActive,
		"runs_ending":   sum.RunsEnding,
		"test_mode":     sum.TestMode,
		"warnings":      warnings,
	}
}
