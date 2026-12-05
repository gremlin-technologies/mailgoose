package cli

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

// Turning automations on, publishing, pausing, resuming and discarding
// changes (MG-139).

// automationSendStep is the API's AutomationSendStep.
type automationSendStep struct {
	StepID                   string  `json:"step_id"`
	CampaignID               string  `json:"campaign_id"`
	EmailID                  *string `json:"email_id"`
	EmailVersion             *int    `json:"email_version"`
	EmailChangedSincePublish bool    `json:"email_changed_since_publish"`
}

// automationPublished is the API's AutomationPublished.
type automationPublished struct {
	Automation automation `json:"automation"`
	Published  bool       `json:"published"`
	Version    *int       `json:"version"`
	RunsEnded  int        `json:"runs_ended"`
}

// turnOnAction is one of activate, publish and resume.
type turnOnAction struct {
	op, use, short, long, example string
	// done is what's printed after it went ahead.
	done func(out automationPublished) string
}

var turnOnActions = []turnOnAction{
	{
		op: "activateAutomation", use: "activate", short: "Turn a draft automation on, after a summary and a confirmation code",
		long: `Turning an automation on takes two steps, so nothing goes out by accident.

Without --confirm, it checks the draft can go (every step complete, each send
step's email ready to send, the account allowed to send) and prints a
summary: the trigger, each email with its subject and From, the longest path
through the steps, and a confirmation code. It exits with code 5, and nothing
changes.

With --confirm and that code, it goes live: the draft becomes version 1, each
send step's email is fixed as it is now, and contacts start going through it
as the trigger happens. Later edits change only the draft, until they're
published. The code works for 15 minutes and allows 5 wrong tries.

An AI agent must show the summary to the person it works for and run the
command with --confirm only after they say yes in the chat.`,
		example: "  mailgoose automation activate welcome\n  mailgoose automation activate welcome --confirm K7QM-2PXD",
		done: func(out automationPublished) string {
			return fmt.Sprintf("Turned %q on (version %d).", out.Automation.Name, deref(out.Version))
		},
	},
	{
		op: "publishAutomation", use: "publish", short: "Publish the changes to a live automation, after a summary and a confirmation code",
		long: `Publishing puts the draft's changes, and its emails as they are now, live.
Like turning it on, it takes two steps: without --confirm it checks the
draft and prints a summary and a confirmation code (exit code 5); with
--confirm and the code it publishes a new version.

Contacts on a step the changes remove stop there; the summary says how many.
Every other contact keeps its place and the time its next step is due.
Publishing a paused automation keeps it paused.

An AI agent must show the summary to the person it works for and run the
command with --confirm only after they say yes in the chat.`,
		example: "  mailgoose automation publish welcome\n  mailgoose automation publish welcome --confirm K7QM-2PXD",
		done: func(out automationPublished) string {
			msg := fmt.Sprintf("Published version %d of %q.", deref(out.Version), out.Automation.Name)
			if out.RunsEnded > 0 {
				msg += fmt.Sprintf(" %d %s on removed steps stopped.", out.RunsEnded, plural(out.RunsEnded, "contact", "contacts"))
			}
			return msg
		},
	},
	{
		op: "resumeAutomation", use: "resume", short: "Resume a paused automation",
		long: `Resumes a paused automation: contacts carry on where they were, and copies
held while it was paused go out.

If the draft or one of its emails changed while it was paused, resuming
publishes those changes too, with the same two steps as publishing: without
--confirm it prints a summary and a confirmation code (exit code 5); with
--confirm and the code it publishes and resumes. With nothing changed, it
resumes straight away.

An AI agent must show any summary to the person it works for and run the
command with --confirm only after they say yes in the chat.`,
		example: "  mailgoose automation resume welcome\n  mailgoose automation resume welcome --confirm K7QM-2PXD",
		done: func(out automationPublished) string {
			if out.Version == nil {
				return fmt.Sprintf("Resumed %q.", out.Automation.Name)
			}
			return fmt.Sprintf("Published version %d of %q and resumed it.", *out.Version, out.Automation.Name)
		},
	},
}

func deref(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

// automationLifecycleCmds are activate, publish, resume, pause and
// discard-changes.
func (a *App) automationLifecycleCmds() []*cobra.Command {
	var cmds []*cobra.Command
	for _, act := range turnOnActions {
		var confirm string
		c := callsAll([]string{act.op, "listAutomations"}, &cobra.Command{
			Use:     act.use + " <automation>",
			Short:   act.short,
			Long:    act.long,
			Example: act.example,
			Args:    cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				id, err := a.automationID(cmd.Context(), args[0])
				if err != nil {
					return err
				}
				var body any
				if cmd.Flags().Changed("confirm") {
					body = map[string]any{"confirm": confirm}
				}
				var out automationPublished
				if err := a.call(cmd.Context(), http.MethodPost, "/v1/automations/"+url.PathEscape(id)+"/"+act.use, body, &out, true); err != nil {
					return a.turnOnError(act.use, err)
				}
				if a.jsonOut {
					a.printJSON(out)
					return nil
				}
				fmt.Fprintln(a.Stdout, act.done(out))
				return nil
			},
		})
		c.Flags().StringVar(&confirm, "confirm", "", "the confirmation code from the summary, once the person said yes")
		cmds = append(cmds, c)
	}

	pause := callsAll([]string{"pauseAutomation", "listAutomations"}, &cobra.Command{
		Use:   "pause <automation>",
		Short: "Pause an active automation",
		Long: `Pauses an active automation: no contact starts it or moves on, and its
emails hold until it's resumed. Contacts keep their place. A paused
automation can be edited, published, resumed or deleted.`,
		Example: "  mailgoose automation pause welcome",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			au, err := a.automationAction(cmd, args[0], "pause")
			if err != nil {
				return err
			}
			if a.jsonOut {
				a.printJSON(au)
				return nil
			}
			fmt.Fprintf(a.Stdout, "Paused %q. Resume it with: mailgoose automation resume %s\n", au.Name, au.ID)
			return nil
		},
	})

	discard := callsAll([]string{"discardAutomationChanges", "listAutomations"}, &cobra.Command{
		Use:   "discard-changes <automation>",
		Short: "Put a live automation's draft back to its live version",
		Long: `Throws away the draft's unpublished changes, so the draft matches the live
version again. Nothing that's live changes. A draft that was never turned on
has no live version to go back to.`,
		Example: "  mailgoose automation discard-changes welcome",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			au, err := a.automationAction(cmd, args[0], "discard-changes")
			if err != nil {
				return err
			}
			if a.jsonOut {
				a.printJSON(au)
				return nil
			}
			fmt.Fprintf(a.Stdout, "The draft of %q matches its live version %d again.\n", au.Name, deref(au.LiveVersion))
			return nil
		},
	})
	return append(cmds, pause, discard)
}

// automationAction posts to one of the automation's action paths and
// returns the automation.
func (a *App) automationAction(cmd *cobra.Command, arg, action string) (automation, error) {
	var au automation
	id, err := a.automationID(cmd.Context(), arg)
	if err != nil {
		return au, err
	}
	err = a.call(cmd.Context(), http.MethodPost, "/v1/automations/"+url.PathEscape(id)+"/"+action, nil, &au, true)
	return au, err
}

// turnOnError prints the summary of an automation that needs confirming,
// and lists the problems of one that can't go live.
func (a *App) turnOnError(action string, err error) error {
	var e *Error
	if !errors.As(err, &e) {
		return err
	}
	if e.Code != "confirmation_required" {
		return listSendProblems(err, "The automation can't go live yet, so nothing changed.")
	}
	code, _ := e.Details["code"].(string)
	sum, _ := e.Details["summary"].(map[string]any)
	if a.jsonOut || sum == nil || code == "" {
		return e
	}
	str := func(m map[string]any, k string) string { v, _ := m[k].(string); return v }
	num := func(m map[string]any, k string) int { v, _ := m[k].(float64); return int(v) }
	addr := func(v any) string {
		m, _ := v.(map[string]any)
		if n := str(m, "name"); n != "" {
			return fmt.Sprintf("%s <%s>", n, str(m, "email"))
		}
		return str(m, "email")
	}
	var trig *automationTrigger
	if m, _ := sum["trigger"].(map[string]any); m != nil {
		trig = &automationTrigger{Type: str(m, "type")}
		if v, ok := m["tag_id"].(string); ok {
			trig.TagID = &v
		}
		if v, ok := m["form_id"].(string); ok {
			trig.FormID = &v
		}
	}
	tw := tabwriter.NewWriter(a.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintf(tw, "Automation:\t%s\n", str(sum, "name"))
	fmt.Fprintf(tw, "Starts when:\ta contact %s\n", trig.describe())
	fmt.Fprintf(tw, "Steps:\t%d\n", num(sum, "steps"))
	if lp, _ := sum["longest_path"].(map[string]any); lp != nil {
		fmt.Fprintf(tw, "Longest path:\t%d %s, %d %s, %s of waiting\n", num(lp, "steps"), plural(num(lp, "steps"), "step", "steps"),
			num(lp, "emails"), plural(num(lp, "emails"), "email", "emails"), minutesWords(num(lp, "wait_minutes")))
	}
	_ = tw.Flush()
	emails, _ := sum["emails"].([]any)
	fmt.Fprintf(a.Stdout, "%d %s:\n", len(emails), plural(len(emails), "email", "emails"))
	for _, raw := range emails {
		m, _ := raw.(map[string]any)
		changed := ""
		if c, _ := m["changed"].(bool); c {
			changed = " (changed since published)"
		}
		fmt.Fprintf(a.Stdout, "  step %s: %q, subject %q, from %s%s\n", str(m, "step_id"), str(m, "name"),
			str(m, "subject"), addr(m["from"]), changed)
	}
	if removed, _ := sum["removed_steps"].([]any); len(removed) > 0 {
		list := make([]string, len(removed))
		for i, r := range removed {
			list[i], _ = r.(string)
		}
		n := num(sum, "runs_ending")
		fmt.Fprintf(a.Stdout, "Removed steps: %s; %d %s on them %s there.\n", strings.Join(list, ", "),
			n, plural(n, "contact", "contacts"), plural(n, "stops", "stop"))
	}
	if tm, _ := sum["test_mode"].(bool); tm {
		fmt.Fprintln(a.Stdout, "The account is in test mode: only its test addresses get these emails.")
	}
	if ws, _ := sum["warnings"].([]any); len(ws) > 0 {
		fmt.Fprintf(a.Stdout, "%d %s:\n", len(ws), plural(len(ws), "warning", "warnings"))
		for _, w := range ws {
			m, _ := w.(map[string]any)
			fmt.Fprintf(a.Stdout, "  - step %s: %s\n", str(m, "step_id"), str(m, "message"))
		}
	}
	fmt.Fprintf(a.Stdout, "Confirmation code: %s\n", code)
	return &Error{Exit: ExitNeedsConfirmation, Code: e.Code, Details: e.Details,
		Message: "Nothing changed. The summary above needs confirming.",
		Hint: "Show the summary to the person. Only if they say yes, run `mailgoose automation " + action + " " + str(sum, "automation_id") +
			" --confirm " + code + "`. The code works for 15 minutes."}
}

// minutesWords is a wait in minutes in words.
func minutesWords(m int) string {
	switch {
	case m == 0:
		return "no time"
	case m%(24*60) == 0:
		d := m / (24 * 60)
		return fmt.Sprintf("%d %s", d, plural(d, "day", "days"))
	case m%60 == 0:
		return fmt.Sprintf("%d %s", m/60, plural(m/60, "hour", "hours"))
	}
	return fmt.Sprintf("%d %s", m, plural(m, "minute", "minutes"))
}
