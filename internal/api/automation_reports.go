package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gremlin-technologies/mailgoose/internal/api/apigen"
	"github.com/gremlin-technologies/mailgoose/internal/automations"
	"github.com/gremlin-technologies/mailgoose/internal/reports"
)

// Automation reports and runs (MG-142).

// automationRunCountsJSON is the API's AutomationRunCounts.
type automationRunCountsJSON struct {
	Started        int            `json:"started"`
	Active         int            `json:"active"`
	Completed      int            `json:"completed"`
	Exited         int            `json:"exited"`
	ExitedByReason map[string]int `json:"exited_by_reason"`
}

func toRunCountsJSON(c automations.RunCounts) automationRunCountsJSON {
	return automationRunCountsJSON{Started: c.Started, Active: c.Active, Completed: c.Completed, Exited: c.Exited,
		ExitedByReason: c.ExitedBy}
}

// automationStepReportJSON is the API's AutomationStepReport.
type automationStepReportJSON struct {
	StepID     string          `json:"step_id"`
	Type       string          `json:"type"`
	Reached    int             `json:"reached"`
	HereNow    int             `json:"here_now"`
	Yes        *int            `json:"yes"`
	No         *int            `json:"no"`
	CampaignID *string         `json:"campaign_id"`
	Report     *reports.Report `json:"report"`
}

// automationReportJSON is the API's AutomationReport.
type automationReportJSON struct {
	AutomationID string                     `json:"automation_id"`
	Status       string                     `json:"status"`
	LiveVersion  *int                       `json:"live_version"`
	AllTime      automationRunCountsJSON    `json:"all_time"`
	Last30Days   automationRunCountsJSON    `json:"last_30_days"`
	Steps        []automationStepReportJSON `json:"steps"`
	AsOf         time.Time                  `json:"as_of"`
}

// automationRunJSON is the API's AutomationRun.
type automationRunJSON struct {
	ID           int64      `json:"id"`
	AutomationID string     `json:"automation_id"`
	ContactID    *string    `json:"contact_id"`
	Email        *string    `json:"email"`
	Status       string     `json:"status"`
	StepID       *string    `json:"step_id"`
	StartedAt    time.Time  `json:"started_at"`
	EndedAt      *time.Time `json:"ended_at"`
	EndReason    *string    `json:"end_reason"`
}

func toRunJSON(r *automations.Run) automationRunJSON {
	out := automationRunJSON{ID: r.ID, AutomationID: r.AutomationID, ContactID: r.ContactID, Email: r.ContactEmail,
		Status: r.Status, StepID: r.StepID, StartedAt: r.StartedAt.UTC(), EndReason: r.EndReason}
	if r.EndedAt != nil {
		t := r.EndedAt.UTC()
		out.EndedAt = &t
	}
	return out
}

type automationRunListJSON struct {
	Data       []automationRunJSON `json:"data"`
	NextCursor *string             `json:"next_cursor"`
}

// runError writes the response for the run errors, and otherwise the
// automation errors; it reports whether there was one.
func (s *Server) runError(w http.ResponseWriter, r *http.Request, err error) bool {
	var re *automations.RunEndedError
	switch {
	case errors.Is(err, automations.ErrRunNotFound):
		WriteError(w, NotFound("run_not_found", "This automation has no run with that id.").
			WithHint("`mailgoose automation runs <automation>` lists its runs and their ids."))
	case errors.As(err, &re):
		WriteError(w, Conflict("run_ended", "This run has already ended ("+re.Status+"), so there's nothing to take the contact out of.").
			WithHint("Only an active run can be ended. `mailgoose automation runs <automation> --status active` lists them.").
			WithDetails(map[string]any{"status": re.Status, "end_reason": re.EndReason}))
	default:
		return s.automationError(w, r, err)
	}
	return true
}

// GetAutomationReport is GET /v1/automations/{automation_id}/report. A
// send step's numbers are its backing campaign's report, read with the
// reports package's code, as getCampaignReport reads them.
func (s *Server) GetAutomationReport(w http.ResponseWriter, r *http.Request, id string) {
	c := s.automationsCaller(w, r)
	if c == nil || !validAutomationID(w, id) || !s.reportsReady(w) {
		return
	}
	rep, err := s.Automations.Report(r.Context(), c.AccountID, id)
	if s.automationError(w, r, err) {
		return
	}
	out := automationReportJSON{AutomationID: rep.AutomationID, Status: rep.Status, LiveVersion: rep.LiveVersion,
		AllTime: toRunCountsJSON(rep.AllTime), Last30Days: toRunCountsJSON(rep.Recent),
		Steps: make([]automationStepReportJSON, len(rep.Steps)), AsOf: rep.AsOf.UTC()}
	for i, st := range rep.Steps {
		js := automationStepReportJSON{StepID: st.StepID, Type: st.Type, Reached: st.Reached, HereNow: st.HereNow,
			Yes: st.Yes, No: st.No, CampaignID: st.CampaignID}
		if st.CampaignID != nil {
			cr, err := s.Reports.Campaign(r.Context(), c.AccountID, *st.CampaignID)
			if err != nil {
				s.Log.ErrorContext(r.Context(), "automation report: read a send step's campaign report", "err", err,
					"automation", id, "step", st.StepID)
				WriteError(w, Internal())
				return
			}
			js.Report = cr
		}
		out.Steps[i] = js
	}
	writeJSON(w, http.StatusOK, out)
}

// ListAutomationRuns is GET /v1/automations/{automation_id}/runs: newest
// first, the cursor being the last run's id.
func (s *Server) ListAutomationRuns(w http.ResponseWriter, r *http.Request, id string, params apigen.ListAutomationRunsParams) {
	c := s.automationsCaller(w, r)
	if c == nil || !validAutomationID(w, id) {
		return
	}
	pr, err := ParsePageRequest(r)
	if err != nil {
		WriteError(w, err)
		return
	}
	var before int64
	if pr.After != "" {
		n, err := strconv.ParseInt(pr.After, 10, 64)
		if err != nil || n < 1 {
			WriteError(w, BadRequest("invalid_cursor", "That cursor isn't one this list gave out."))
			return
		}
		before = n
	}
	status := ""
	if params.Status != nil {
		status = string(*params.Status)
		switch status {
		case automations.RunActive, automations.RunCompleted, automations.RunExited:
		default:
			WriteError(w, BadRequest("invalid_parameter", "status is active, completed or exited.").
				WithHint("Leave status out to list every run."))
			return
		}
	}
	runs, err := s.Automations.Runs(r.Context(), c.AccountID, id, status, before, pr.Limit+1)
	if s.automationError(w, r, err) {
		return
	}
	page := NewPage(runs, pr.Limit, func(run *automations.Run) string { return strconv.FormatInt(run.ID, 10) })
	out := automationRunListJSON{Data: make([]automationRunJSON, len(page.Data)), NextCursor: page.NextCursor}
	for i, run := range page.Data {
		out.Data[i] = toRunJSON(run)
	}
	writeJSON(w, http.StatusOK, out)
}

// RemoveAutomationRun is DELETE /v1/automations/{automation_id}/runs/{run_id}.
// It changes what an active automation does, so it needs a full-scope
// credential, as turning an automation on does.
func (s *Server) RemoveAutomationRun(w http.ResponseWriter, r *http.Request, id string, runID int64) {
	c := s.lifecycleCaller(w, r, true)
	if c == nil || !validAutomationID(w, id) {
		return
	}
	if runID < 1 {
		s.runError(w, r, automations.ErrRunNotFound)
		return
	}
	run, err := s.Sending.RemoveAutomationRun(r.Context(), c.AccountID, id, runID)
	if s.runError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, toRunJSON(run))
}

// contactAutomationsJSON is the API's ContactAutomation list for a
// contact's page; empty without the automations service.
func (s *Server) contactAutomationsJSON(r *http.Request, accountID, contactID string) ([]apigen.ContactAutomation, error) {
	out := []apigen.ContactAutomation{}
	if s.Automations == nil {
		return out, nil
	}
	runs, err := s.Automations.ContactRuns(r.Context(), accountID, contactID)
	if err != nil {
		return nil, err
	}
	for _, cr := range runs {
		ca := apigen.ContactAutomation{Id: cr.AutomationID, Name: cr.AutomationName, RunId: cr.ID,
			Status: apigen.AutomationRunStatus(cr.Status), StepId: cr.StepID, StartedAt: cr.StartedAt.UTC()}
		if cr.EndedAt != nil {
			t := cr.EndedAt.UTC()
			ca.EndedAt = &t
		}
		if cr.EndReason != nil {
			reason := apigen.AutomationEndReason(*cr.EndReason)
			ca.EndReason = &reason
		}
		out = append(out, ca)
	}
	return out, nil
}
