package sending

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/gremlin-technologies/mailgoose/internal/automations"
	"github.com/gremlin-technologies/mailgoose/internal/emailcheck"
	"github.com/gremlin-technologies/mailgoose/internal/mail"
	"github.com/gremlin-technologies/mailgoose/internal/tester"
)

// Testing an automation (MG-143, docs/automations.md "API and CLI"): each
// send step of the draft sends its email to one address now, in path order
// (each step, then its Yes path, then its No path), with no waits and no
// tags changed. The copies go through the campaign test send's path
// (sendTests): its recipients, its 50 a day counted per copy, a tester's
// credits, and "[Test] " before each subject. A send step that couldn't go
// out (no email, an email that isn't ready to send or fails its check) is
// skipped and listed with its problems; the rest still go.

// ErrNoSendSteps means the automation's draft has no send step, so a test
// has nothing to send.
var ErrNoSendSteps = errors.New("sending: the automation's draft has no send step")

// The statuses of a send step in an automation test.
const (
	// TestStepSent is a send step whose email went.
	TestStepSent = "sent"
	// TestStepSkipped is a send step that sent nothing, for its problems.
	TestStepSkipped = "skipped"
)

// AutomationTestStep is what an automation test did with one send step.
type AutomationTestStep struct {
	StepID string
	// EmailID is the step's email; nil when it has none.
	EmailID *string
	// Name and Subject are the email's; empty when it isn't the account's.
	Name    string
	Subject string
	// Status is TestStepSent or TestStepSkipped.
	Status string
	// From is who a sent copy went from; zero for a skipped step.
	From mail.Address
	// Problems say why a skipped step was skipped, the first one being its
	// reason; empty for a sent step.
	Problems []Problem
}

// AutomationTestResult is what an automation test did.
type AutomationTestResult struct {
	Automation *automations.Automation
	// To is the address every copy went to.
	To string
	// Steps are the draft's send steps in path order.
	Steps []AutomationTestStep
	// Sent and Skipped count the steps.
	Sent    int
	Skipped int
	// SentToday is the account's test messages in the last 24 hours, this
	// test's included.
	SentToday int
}

// TestAutomation sends each send step's email of the automation's draft to
// to, or to the account owner when to is empty, in path order, as the
// comment at the top of this file says. The address is checked as a campaign test's is
// (testRecipients); a refused one is a *RecipientError, *TestModeError,
// *SuppressedError or *InvalidError and nothing goes. A draft with no send
// step is ErrNoSendSteps. A test that would go over the day's tests is a
// *LimitError, and a tester short of credits a *tester.ShortError, before
// any copy goes; a copy the mail provider refused is a *SendError naming
// its step, the copies before it sent. It works on any automation, draft,
// active or paused, and changes nothing about it. baseURL is the app's
// public URL, for the test's unsubscribe link.
func (s *Service) TestAutomation(ctx context.Context, accountID, automationID, to, baseURL string) (*AutomationTestResult, error) {
	owner, err := s.ownerEmail(ctx, accountID)
	if err != nil {
		return nil, err
	}
	st, err := tester.Load(ctx, s.DB, accountID, s.now(), false)
	if err != nil {
		return nil, err
	}
	var list []string
	if strings.TrimSpace(to) != "" {
		list = []string{to}
	}
	recipients, err := s.testRecipients(ctx, accountID, owner, list, st != nil)
	if err != nil {
		return nil, err
	}
	addr := recipients[0]
	if st != nil && st.Ended {
		return nil, st.Check(0)
	}
	a, err := s.automations().Get(ctx, accountID, automationID)
	if err != nil {
		return nil, err
	}
	sends := a.Draft.SendSteps()
	if len(sends) == 0 {
		return nil, ErrNoSendSteps
	}

	// The draft's own problems on each step (no email, an email that
	// isn't the account's).
	stepProblems := map[string][]Problem{}
	for _, p := range a.Problems() {
		if p.StepID != nil {
			stepProblems[*p.StepID] = append(stepProblems[*p.StepID], Problem{Code: p.Code, Message: p.Message,
				Hint: "Fix it in the automation's draft; `mailgoose automation get " + a.ID + "` lists what's left."})
		}
	}
	res := &AutomationTestResult{Automation: a, To: addr, Steps: make([]AutomationTestStep, len(sends))}
	var copies []testCopy
	byEmail := map[string]*automationPrepared{}
	for i, step := range sends {
		out := AutomationTestStep{StepID: step.ID, EmailID: step.EmailID, Status: TestStepSkipped, Problems: stepProblems[step.ID]}
		var ep *automationPrepared
		if len(out.Problems) == 0 && step.EmailID != nil {
			var ok bool
			if ep, ok = byEmail[*step.EmailID]; !ok {
				if ep, err = s.prepareStepEmail(ctx, accountID, *step.EmailID, nil); err != nil {
					return nil, err
				}
				byEmail[*step.EmailID] = ep
			}
		}
		if ep != nil {
			out.Name, out.Subject = ep.email.Name, ep.email.Document.Settings.Subject
			out.Problems = append(out.Problems, ep.problems...)
			for _, issue := range ep.result.Errors {
				p := Problem{Code: CheckFailed, Message: issue.Message,
					Hint: "Run `mailgoose email check " + ep.email.ID + "` for the details, and fix it."}
				if issue.Code == emailcheck.UnsafeLink {
					p = unsafeProblem(issue)
				}
				out.Problems = append(out.Problems, p)
			}
		}
		if len(out.Problems) == 0 && ep != nil && ep.prepared != nil {
			out.Status, out.From = TestStepSent, ep.prepared.From
			copies = append(copies, testCopy{to: addr, prepared: ep.prepared, stepID: step.ID})
		}
		res.Steps[i] = out
	}
	res.Sent = len(copies)
	res.Skipped = len(sends) - len(copies)
	if len(copies) == 0 {
		// Nothing to send, so nothing counted: the day's count as it is.
		n, err := s.testsToday(ctx, accountID)
		if err != nil {
			return nil, err
		}
		res.SentToday = n
		return res, nil
	}
	unsubURL := strings.TrimRight(baseURL, "/") + TestUnsubscribePath
	if res.SentToday, err = s.sendTests(ctx, accountID, "", copies, unsubURL); err != nil {
		return nil, err
	}
	return res, nil
}

// testsToday counts the account's test messages in the last 24 hours, as
// reserveTests does.
func (s *Service) testsToday(ctx context.Context, accountID string) (int, error) {
	var n int
	err := s.DB.QueryRow(ctx, `SELECT count(*) FROM test_sends WHERE account_id = $1 AND sent_at > $2`,
		accountID, s.now().Add(-24*time.Hour)).Scan(&n)
	return n, err
}
