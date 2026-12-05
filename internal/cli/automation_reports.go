package cli

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
)

// Automation reports and runs (MG-142).

// automationRunCounts is the API's AutomationRunCounts.
type automationRunCounts struct {
	Started        int            `json:"started"`
	Active         int            `json:"active"`
	Completed      int            `json:"completed"`
	Exited         int            `json:"exited"`
	ExitedByReason map[string]int `json:"exited_by_reason"`
}

// automationStepReport is the API's AutomationStepReport.
type automationStepReport struct {
	StepID     string          `json:"step_id"`
	Type       string          `json:"type"`
	Reached    int             `json:"reached"`
	HereNow    int             `json:"here_now"`
	Yes        *int            `json:"yes"`
	No         *int            `json:"no"`
	CampaignID *string         `json:"campaign_id"`
	Report     *campaignReport `json:"report"`
}

// automationReport is the API's AutomationReport.
type automationReport struct {
	AutomationID string                 `json:"automation_id"`
	Status       string                 `json:"status"`
	LiveVersion  *int                   `json:"live_version"`
	AllTime      automationRunCounts    `json:"all_time"`
	Last30Days   automationRunCounts    `json:"last_30_days"`
	Steps        []automationStepReport `json:"steps"`
	AsOf         time.Time              `json:"as_of"`
}

// automationRun is the API's AutomationRun.
type automationRun struct {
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

type automationRunPage struct {
	Data       []automationRun `json:"data"`
	NextCursor *string         `json:"next_cursor"`
}

// endReasons are the run end reasons in the order the report lists them.
var endReasons = []string{"contact_unsubscribed", "contact_bounced", "contact_complained", "contact_unconfirmed",
	"contact_deleted", "removed", "automation_deleted", "step_removed", "waited_too_long"}

// runStatuses are the statuses --status takes.
var runStatuses = []string{"active", "completed", "exited"}

func dashIfNil(p *string) string {
	if p == nil || *p == "" {
		return "-"
	}
	return *p
}

func (a *App) printAutomationReport(name string, rep automationReport) {
	fmt.Fprintf(a.Stdout, "%s (%s), %s", name, rep.AutomationID, rep.Status)
	if rep.LiveVersion != nil {
		fmt.Fprintf(a.Stdout, ", live version %d", *rep.LiveVersion)
	}
	fmt.Fprintln(a.Stdout, ".")
	tw := tabwriter.NewWriter(a.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "RUNS\tALL TIME\tSTARTED IN THE LAST 30 DAYS")
	row := func(label string, all, recent int) { fmt.Fprintf(tw, "%s\t%d\t%d\n", label, all, recent) }
	row("Started", rep.AllTime.Started, rep.Last30Days.Started)
	row("Active", rep.AllTime.Active, rep.Last30Days.Active)
	row("Completed", rep.AllTime.Completed, rep.Last30Days.Completed)
	row("Exited", rep.AllTime.Exited, rep.Last30Days.Exited)
	for _, r := range endReasons {
		if n := rep.AllTime.ExitedByReason[r]; n > 0 {
			row("  "+r, n, rep.Last30Days.ExitedByReason[r])
		}
	}
	_ = tw.Flush()
	if len(rep.Steps) == 0 {
		fmt.Fprintln(a.Stdout, "\nNo steps live yet: it hasn't been turned on.")
	} else {
		fmt.Fprintln(a.Stdout)
		tw = tabwriter.NewWriter(a.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "STEP\tTYPE\tREACHED\tHERE NOW\tRESULTS")
		for _, st := range rep.Steps {
			fmt.Fprintf(tw, "%s\t%s\t%d\t%d\t%s\n", st.StepID, st.Type, st.Reached, st.HereNow, stepResults(st))
		}
		_ = tw.Flush()
	}
	fmt.Fprintln(a.Stdout, "\nAs of "+rep.AsOf.In(a.loc()).Format(timeLayout)+".")
}

// stepResults is what a step's report adds in words: an if/else's paths,
// a send step's sending numbers.
func stepResults(st automationStepReport) string {
	switch {
	case st.Yes != nil && st.No != nil:
		return fmt.Sprintf("yes %d, no %d", *st.Yes, *st.No)
	case st.Report != nil:
		r := st.Report
		parts := []string{fmt.Sprintf("sent %d", r.Recipients), "delivered " + share(r.Delivered, r.Recipients)}
		if r.Opens != nil && r.Clicks != nil {
			parts = append(parts, "opened "+share(r.Opens.Unique, r.Delivered), "clicked "+share(r.Clicks.Unique, r.Delivered))
		}
		parts = append(parts, fmt.Sprintf("bounced %d", r.Bounced), fmt.Sprintf("unsubscribed %d", r.Unsubscribes),
			fmt.Sprintf("complaints %d", r.Complaints))
		return strings.Join(parts, ", ")
	case st.Type == "send_email":
		return "no email sent yet"
	}
	return ""
}

func (a *App) automationReportCmd() *cobra.Command {
	return callsAll([]string{"getAutomationReport", "getAutomation", "listAutomations"}, &cobra.Command{
		Use:   "report <automation>",
		Short: "Show what an automation did: runs, each step, and each email's numbers",
		Long: `Shows how many contacts started the automation (each one's way through it is
a run), how many are still in it, completed it or left it early and why,
over all time and for the runs started in the last 30 days. Then each live
step: how many runs reached it and how many are on it now, an if/else's yes
and no counts, and a send step's email numbers (sent, delivered, opened,
clicked, bounced, unsubscribed, complaints), as ` + "`mailgoose campaign report`" + `
counts them. --json gives the whole report, each send step's full campaign
report included.`,
		Example: "  mailgoose automation report welcome\n  mailgoose automation report welcome --json",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := a.automationID(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			var rep automationReport
			if err := a.call(cmd.Context(), http.MethodGet, "/v1/automations/"+url.PathEscape(id)+"/report", nil, &rep, true); err != nil {
				return err
			}
			if a.jsonOut {
				a.printJSON(rep)
				return nil
			}
			var au automation
			if err := a.call(cmd.Context(), http.MethodGet, "/v1/automations/"+url.PathEscape(id), nil, &au, true); err != nil {
				return err
			}
			a.accountZone(cmd.Context())
			a.printAutomationReport(au.Name, rep)
			return nil
		},
	})
}

func (a *App) automationRunsCmd() *cobra.Command {
	var status, cursor string
	var limit int
	cmd := callsAll([]string{"listAutomationRuns", "listAutomations"}, &cobra.Command{
		Use:   "runs <automation>",
		Short: "List the contacts going, or gone, through an automation",
		Long: `Lists the automation's runs, newest first: each contact's way through it,
with its status (active, completed, or exited early), the step it's on or
stopped at, when it started and ended, and why it exited. --status narrows
the list to active, completed or exited runs.

"automation runs remove" takes a contact out of the automation.`,
		Example: `  mailgoose automation runs welcome
  mailgoose automation runs welcome --status active --json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if status != "" && !slices.Contains(runStatuses, status) {
				return usageError(fmt.Sprintf("%q isn't a run status.", status), "Use one of "+strings.Join(runStatuses, ", ")+".")
			}
			id, err := a.automationID(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			q := url.Values{}
			if status != "" {
				q.Set("status", status)
			}
			if limit > 0 {
				q.Set("limit", strconv.Itoa(limit))
			}
			if cursor != "" {
				q.Set("cursor", cursor)
			}
			var page automationRunPage
			if err := a.call(cmd.Context(), http.MethodGet, withQuery("/v1/automations/"+url.PathEscape(id)+"/runs", q), nil, &page, true); err != nil {
				return err
			}
			if a.jsonOut {
				a.printJSON(page)
				return nil
			}
			if len(page.Data) == 0 {
				fmt.Fprintln(a.Stdout, "No runs.")
				return nil
			}
			a.accountZone(cmd.Context())
			tw := tabwriter.NewWriter(a.Stdout, 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "RUN\tCONTACT\tSTATUS\tSTEP\tSTARTED\tENDED\tWHY")
			for _, r := range page.Data {
				contact := dashIfNil(r.Email)
				if r.ContactID == nil {
					contact = "(deleted)"
				}
				ended := "-"
				if r.EndedAt != nil {
					ended = r.EndedAt.In(a.loc()).Format(timeLayout)
				}
				fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\t%s\t%s\n", r.ID, contact, r.Status, dashIfNil(r.StepID),
					r.StartedAt.In(a.loc()).Format(timeLayout), ended, dashIfNil(r.EndReason))
			}
			_ = tw.Flush()
			if page.NextCursor != nil {
				fmt.Fprintf(a.Stdout, "\nMore runs: mailgoose automation runs %s --cursor %s", args[0], *page.NextCursor)
				if status != "" {
					fmt.Fprintf(a.Stdout, " --status %s", status)
				}
				fmt.Fprintln(a.Stdout)
			}
			return nil
		},
	})
	cmd.Flags().StringVar(&status, "status", "", "only runs that are "+strings.Join(runStatuses, ", "))
	cmd.Flags().IntVar(&limit, "limit", 0, "runs per page (1 to 100, default 50)")
	cmd.Flags().StringVar(&cursor, "cursor", "", "next_cursor from the previous page")

	var yes bool
	remove := callsAll([]string{"removeAutomationRun", "listAutomations"}, &cobra.Command{
		Use:   "remove <automation> <run-id>",
		Short: "Take a contact out of an automation",
		Long: `Ends an active run at once: the contact takes no more of the automation's
steps. An email it was waiting to be sent that's still queued isn't sent,
and its credit comes back. This can't be undone; the contact goes through
the automation again only if it allows that and its trigger happens again.
"automation runs <automation> --status active" lists the runs and their ids,
and "contacts get" lists a contact's.`,
		Example: "  mailgoose automation runs remove welcome 1842 --yes",
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			runID, err := strconv.ParseInt(args[1], 10, 64)
			if err != nil || runID < 1 {
				return usageError(fmt.Sprintf("%q isn't a run id.", args[1]), "A run's id is a number; `mailgoose automation runs "+args[0]+"` lists them.")
			}
			if !yes {
				return needFlag("yes", "Confirmation (taking a contact out can't be undone)")
			}
			id, err := a.automationID(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			var r automationRun
			if err := a.call(cmd.Context(), http.MethodDelete, "/v1/automations/"+url.PathEscape(id)+"/runs/"+strconv.FormatInt(runID, 10),
				nil, &r, true); err != nil {
				return err
			}
			if a.jsonOut {
				a.printJSON(r)
				return nil
			}
			fmt.Fprintf(a.Stdout, "Took %s out of %q (run %d).\n", dashIfNil(r.Email), args[0], r.ID)
			return nil
		},
	})
	remove.Flags().BoolVar(&yes, "yes", false, "confirm taking the contact out")
	cmd.AddCommand(remove)
	return cmd
}
