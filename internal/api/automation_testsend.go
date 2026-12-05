package api

import (
	"errors"
	"net/http"

	"github.com/gremlin-technologies/mailgoose/internal/api/apigen"
	"github.com/gremlin-technologies/mailgoose/internal/sending"
)

// Testing an automation (MG-143).

type automationTestProblemJSON = map[string]any

type automationTestStepJSON struct {
	StepID   string                      `json:"step_id"`
	EmailID  *string                     `json:"email_id"`
	Name     string                      `json:"name"`
	Subject  string                      `json:"subject"`
	Status   string                      `json:"status"`
	Reason   *string                     `json:"reason"`
	From     *apigen.MailAddress         `json:"from"`
	Problems []automationTestProblemJSON `json:"problems"`
}

type automationTestJSON struct {
	AutomationID string                   `json:"automation_id"`
	To           string                   `json:"to"`
	Sent         int                      `json:"sent"`
	Skipped      int                      `json:"skipped"`
	Steps        []automationTestStepJSON `json:"steps"`
	SentToday    int                      `json:"sent_today"`
	DailyLimit   int                      `json:"daily_limit"`
}

// TestAutomation is POST /v1/automations/{automation_id}/test. A
// draft-scope key may test, as it may test a campaign: the copies go only
// to the owner and the addresses a test may reach.
func (s *Server) TestAutomation(w http.ResponseWriter, r *http.Request, id string) {
	c := s.lifecycleCaller(w, r, false)
	if c == nil || !validAutomationID(w, id) {
		return
	}
	var req apigen.TestAutomationRequest
	if r.ContentLength != 0 {
		if err := DecodeJSON(w, r, &req); err != nil {
			WriteError(w, err)
			return
		}
	}
	var to string
	if req.To != nil {
		to = *req.To
	}
	res, err := s.Sending.TestAutomation(r.Context(), c.AccountID, id, to, s.webURL(r))
	if errors.Is(err, sending.ErrNoSendSteps) {
		WriteError(w, Unprocessable("no_send_steps", "This automation's draft has no step that sends an email, so there's nothing to test.").
			WithHint("Add a send step with `mailgoose automation step add <automation> send_email --email <email>`, then test it."))
		return
	}
	if s.testSendError(w, r, err, "The automation's emails can't be sent yet.", s.automationError) {
		return
	}
	out := automationTestJSON{AutomationID: res.Automation.ID, To: res.To, Sent: res.Sent, Skipped: res.Skipped,
		Steps: make([]automationTestStepJSON, len(res.Steps)), SentToday: res.SentToday, DailyLimit: sending.TestsPerDay}
	for i, st := range res.Steps {
		j := automationTestStepJSON{StepID: st.StepID, EmailID: st.EmailID, Name: st.Name, Subject: st.Subject,
			Status: st.Status, Problems: make([]automationTestProblemJSON, len(st.Problems))}
		for k, p := range st.Problems {
			m := automationTestProblemJSON{"code": p.Code, "message": p.Message, "hint": p.Hint}
			for dk, dv := range p.Details {
				m[dk] = dv
			}
			j.Problems[k] = m
		}
		if len(st.Problems) > 0 {
			j.Reason = &st.Problems[0].Code
		}
		if st.Status == sending.TestStepSent {
			j.From = &apigen.MailAddress{Name: st.From.Name, Email: st.From.Email}
		}
		out.Steps[i] = j
	}
	writeJSON(w, http.StatusOK, out)
}
