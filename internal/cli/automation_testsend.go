package cli

import (
	"fmt"
	"net/http"
	"net/url"

	"github.com/spf13/cobra"
)

// Testing an automation (MG-143).

// automationTestProblem is one problem of a skipped step.
type automationTestProblem struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Hint    string `json:"hint"`
	URL     string `json:"url,omitempty"`
}

// automationTestStep is the API's AutomationTestStep.
type automationTestStep struct {
	StepID   string                  `json:"step_id"`
	EmailID  *string                 `json:"email_id"`
	Name     string                  `json:"name"`
	Subject  string                  `json:"subject"`
	Status   string                  `json:"status"`
	Reason   *string                 `json:"reason"`
	From     *mailAddr               `json:"from"`
	Problems []automationTestProblem `json:"problems"`
}

// automationTestResult is the API's AutomationTestResult.
type automationTestResult struct {
	AutomationID string               `json:"automation_id"`
	To           string               `json:"to"`
	Sent         int                  `json:"sent"`
	Skipped      int                  `json:"skipped"`
	Steps        []automationTestStep `json:"steps"`
	SentToday    int                  `json:"sent_today"`
	DailyLimit   int                  `json:"daily_limit"`
}

func (a *App) automationTestCmd() *cobra.Command {
	var to string
	cmd := callsAll([]string{"testAutomation", "listAutomations"}, &cobra.Command{
		Use:   "test <automation>",
		Short: "Send each of an automation's emails to yourself, before turning it on",
		Long: `Sends one copy of each send step's email in the automation's draft, in the
order a contact meets them (an if/else's yes path before its no path), now:
no waits, and no tags added or removed. Nothing about the automation or any
contact changes, whether it's a draft, on or paused.

Each copy is a test, as ` + "`mailgoose campaign test`" + ` sends one: "[Test] " before
the subject, no credits used, and each copy counts toward the 50 test emails
an account can send in any 24 hours. It goes to you (the account owner), or
with --to to one address a campaign test may go to: one on a verified sending
domain of the account, or, in test mode, a confirmed test address.

A send step whose email can't go yet (no email chosen, or an email that isn't
ready to send or fails its check) is skipped and listed with what to fix;
the other steps' emails still go.`,
		Example: "  mailgoose automation test welcome\n  mailgoose automation test welcome --to sam@yourbakery.com",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := a.automationID(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			var body any
			if to != "" {
				body = map[string]any{"to": to}
			}
			var out automationTestResult
			if err := a.call(cmd.Context(), http.MethodPost, "/v1/automations/"+url.PathEscape(id)+"/test", body, &out, true); err != nil {
				return err
			}
			if a.jsonOut {
				a.printJSON(out)
				return nil
			}
			a.printAutomationTest(out)
			return nil
		},
	})
	cmd.Flags().StringVar(&to, "to", "", "send to this address instead of yours")
	return cmd
}

func (a *App) printAutomationTest(out automationTestResult) {
	if out.Sent == 0 {
		fmt.Fprintln(a.Stdout, "Nothing was sent: every send step was skipped.")
	} else {
		fmt.Fprintf(a.Stdout, "Sent %d test %s to %s", out.Sent, plural(out.Sent, "email", "emails"), out.To)
		if out.Skipped > 0 {
			fmt.Fprintf(a.Stdout, "; %d send %s skipped", out.Skipped, plural(out.Skipped, "step was", "steps were"))
		}
		fmt.Fprintln(a.Stdout, ".")
	}
	for _, s := range out.Steps {
		if s.Status == "sent" {
			fmt.Fprintf(a.Stdout, "  step %s: sent %q, subject %q\n", s.StepID, s.Name, s.Subject)
			continue
		}
		fmt.Fprintf(a.Stdout, "  step %s: skipped\n", s.StepID)
		for _, p := range s.Problems {
			fmt.Fprintf(a.Stdout, "    - %s\n", p.Message)
			if p.Hint != "" {
				fmt.Fprintf(a.Stdout, "      %s\n", p.Hint)
			}
		}
	}
	fmt.Fprintf(a.Stdout, "%d of %d test emails used in the last 24 hours.\n", out.SentToday, out.DailyLimit)
}
