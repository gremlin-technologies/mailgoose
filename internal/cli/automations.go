package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
)

// automationProblem is the API's AutomationProblem.
type automationProblem struct {
	StepID  *string `json:"step_id"`
	Code    string  `json:"code"`
	Message string  `json:"message"`
}

// automationTrigger is the API's AutomationTrigger.
type automationTrigger struct {
	Type   string  `json:"type"`
	TagID  *string `json:"tag_id"`
	FormID *string `json:"form_id"`
}

// automationDefinition is the API's AutomationDefinition. The trigger and
// steps are kept as the API sends them, so --json prints them whole.
type automationDefinition struct {
	Trigger json.RawMessage   `json:"trigger"`
	Reentry bool              `json:"reentry"`
	Steps   []json.RawMessage `json:"steps"`
}

// trigger reads the definition's trigger; nil when there's none yet.
func (d automationDefinition) trigger() *automationTrigger {
	var t *automationTrigger
	_ = json.Unmarshal(d.Trigger, &t)
	return t
}

// automation is the API's Automation.
type automation struct {
	ID           string                `json:"id"`
	Name         string                `json:"name"`
	Status       string                `json:"status"`
	PausedReason *string               `json:"paused_reason"`
	Draft        automationDefinition  `json:"draft"`
	DraftVersion int                   `json:"draft_version"`
	Live         *automationDefinition `json:"live"`
	LiveVersion  *int                  `json:"live_version"`
	Problems     []automationProblem   `json:"problems"`
	ActivatedAt  *time.Time            `json:"activated_at"`
	// LoopStoppedAt is when a loop between automations last stopped on
	// this one, since it was last published.
	LoopStoppedAt *time.Time `json:"loop_stopped_at"`
	// HasUnpublishedChanges says the draft differs from the live version.
	HasUnpublishedChanges bool `json:"has_unpublished_changes"`
	// SendSteps are the live version's send steps and their emails.
	SendSteps []automationSendStep `json:"send_steps"`
	CreatedAt time.Time            `json:"created_at"`
	UpdatedAt time.Time            `json:"updated_at"`
}

// automationSummary is the API's AutomationSummary (MG-144).
type automationSummary struct {
	StartedLast30Days int `json:"started_last_30_days"`
	Completed         int `json:"completed"`
}

// automationListItem is the API's AutomationListItem: an automation and
// its runs' summary.
type automationListItem struct {
	automation
	Summary automationSummary `json:"summary"`
}

type automationPage struct {
	Data       []automationListItem `json:"data"`
	NextCursor *string              `json:"next_cursor"`
}

// automationTriggers are the trigger types, for help and checks.
var automationTriggers = []string{"signed_up", "tag_added", "tag_removed"}

// automationID turns an automation's name or id into its id, looking the
// name up.
func (a *App) automationID(ctx context.Context, arg string) (string, error) {
	if domainIDPattern.MatchString(arg) {
		return arg, nil
	}
	var page automationPage
	if err := a.call(ctx, http.MethodGet, "/v1/automations?"+url.Values{"name": {arg}}.Encode(), nil, &page, true); err != nil {
		return "", err
	}
	if len(page.Data) == 0 {
		return "", &Error{Exit: ExitNotFound, Code: "not_found", Message: fmt.Sprintf("This account has no automation %q.", arg),
			Hint: "`mailgoose automation list` shows the automations, and `mailgoose automation create` makes one."}
	}
	return page.Data[0].ID, nil
}

// triggerFlags are a trigger's tag or form.
type triggerFlags struct {
	tag, form string
}

func (f *triggerFlags) register(cmd *cobra.Command) {
	cmd.Flags().StringVar(&f.tag, "tag", "", "the tag a tag_added or tag_removed trigger watches (name or id)")
	cmd.Flags().StringVar(&f.form, "form", "", "only signups through this form (id), for signed_up; any form without it")
}

// trigger builds the API's trigger of type kind from the flags, looking a
// tag's name up.
func (f *triggerFlags) trigger(ctx context.Context, a *App, kind string) (map[string]any, error) {
	t := map[string]any{"type": kind}
	switch kind {
	case "signed_up":
		if f.tag != "" {
			return nil, usageError("--tag goes with a tag_added or tag_removed trigger.", "A signed_up trigger takes --form, or nothing for any form.")
		}
		if f.form != "" {
			t["form_id"] = f.form
		}
	case "tag_added", "tag_removed":
		if f.form != "" {
			return nil, usageError("--form goes with a signed_up trigger.", "A "+kind+" trigger takes --tag.")
		}
		if f.tag == "" {
			return nil, needFlag("tag", "The tag the trigger watches")
		}
		id, err := a.tagID(ctx, f.tag)
		if err != nil {
			return nil, err
		}
		t["tag_id"] = id
	default:
		return nil, usageError(fmt.Sprintf("%q isn't a trigger.", kind), "Use one of "+strings.Join(automationTriggers, ", ")+".")
	}
	return t, nil
}

// describe is the trigger in words.
func (t *automationTrigger) describe() string {
	switch {
	case t == nil:
		return "no trigger yet"
	case t.Type == "signed_up" && t.FormID != nil:
		return "signs up through form " + *t.FormID
	case t.Type == "signed_up":
		return "signs up through any form"
	case t.TagID == nil:
		return strings.ReplaceAll(t.Type, "_", " ") + ", no tag yet"
	case t.Type == "tag_added":
		return "gains tag " + *t.TagID
	default:
		return "loses tag " + *t.TagID
	}
}

// stepCount is how many steps a path holds, counting its if/else paths.
func stepCount(steps []json.RawMessage) int {
	n := 0
	for _, raw := range steps {
		var s struct {
			Yes []json.RawMessage `json:"yes"`
			No  []json.RawMessage `json:"no"`
		}
		_ = json.Unmarshal(raw, &s)
		n += 1 + stepCount(s.Yes) + stepCount(s.No)
	}
	return n
}

func (a *App) printAutomation(au automation) {
	fmt.Fprintf(a.Stdout, "%s (%s)\n", au.Name, au.ID)
	status := au.Status
	if au.PausedReason != nil {
		status += " (" + *au.PausedReason + ")"
	}
	fmt.Fprintf(a.Stdout, "Status: %s\n", status)
	fmt.Fprintf(a.Stdout, "Trigger: a contact %s\n", au.Draft.trigger().describe())
	repeat := "once"
	if au.Draft.Reentry {
		repeat = "more than once"
	}
	fmt.Fprintf(a.Stdout, "Contacts go through it %s.\n", repeat)
	fmt.Fprintf(a.Stdout, "Steps: %d (draft version %d)\n", stepCount(au.Draft.Steps), au.DraftVersion)
	printSteps(a.Stdout, "  ", au.Draft.Steps)
	if au.LiveVersion != nil {
		fmt.Fprintf(a.Stdout, "Live: version %d\n", *au.LiveVersion)
		if au.HasUnpublishedChanges {
			fmt.Fprintln(a.Stdout, "The draft has changes that aren't published.")
		}
		for _, st := range au.SendSteps {
			if st.EmailChangedSincePublish {
				fmt.Fprintf(a.Stdout, "Step %s's email changed since it was published.\n", st.StepID)
			}
		}
	}
	if au.LoopStoppedAt != nil {
		fmt.Fprintf(a.Stdout, "Stopped a loop between automations on %s: tag steps set off automations more than 3 deep.\n",
			au.LoopStoppedAt.UTC().Format(time.RFC3339))
	}
	if len(au.Problems) > 0 {
		fmt.Fprintln(a.Stdout, "To fix before it can be turned on:")
		for _, p := range au.Problems {
			where := "trigger"
			if p.StepID != nil {
				where = "step " + *p.StepID
			}
			fmt.Fprintf(a.Stdout, "  %s: %s\n", where, p.Message)
		}
	}
}

func (a *App) automationCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "automation",
		Aliases: []string{"automations"},
		Short:   "Build automations: a trigger and a few steps",
		Long: `An automation is a trigger and a short list of steps. When the trigger
happens to a subscribed contact (it signs up through a form, or gains or
loses a tag), the contact goes through the steps: send an email, wait, add
or remove a tag, or go down one of two paths depending on the contact.

An automation is a draft until it's turned on, and a draft may be
incomplete: "automation get" lists what's left to fill, step by step.
"automation activate" turns it on, after a summary the person confirms with
a code. Once it's on, edits change only its draft, and its emails are fixed
as they were, until "automation publish" puts the changes live. An
account has up to 20 automations, drafts included. An automation's name or
id works wherever an automation is asked for.`,
	}

	var limit int
	var cursor string
	list := calls("listAutomations", &cobra.Command{
		Use:     "list",
		Short:   "List automations",
		Example: "  mailgoose automation list\n  mailgoose automation list --json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			q := url.Values{}
			if limit > 0 {
				q.Set("limit", strconv.Itoa(limit))
			}
			if cursor != "" {
				q.Set("cursor", cursor)
			}
			var page automationPage
			if err := a.call(cmd.Context(), http.MethodGet, withQuery("/v1/automations", q), nil, &page, true); err != nil {
				return err
			}
			if a.jsonOut {
				a.printJSON(page)
				return nil
			}
			if len(page.Data) == 0 {
				fmt.Fprintln(a.Stdout, "No automations. Make one with `mailgoose automation create <name> --trigger tag_added --tag <tag>`.")
				return nil
			}
			tw := tabwriter.NewWriter(a.Stdout, 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "ID\tNAME\tSTATUS\tTRIGGER\tSTEPS\tTO FIX\tSTARTED (30 DAYS)\tCOMPLETED")
			for _, au := range page.Data {
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%d\t%d\t%d\t%d\n", au.ID, au.Name, au.Status, au.Draft.trigger().describe(),
					stepCount(au.Draft.Steps), len(au.Problems), au.Summary.StartedLast30Days, au.Summary.Completed)
			}
			_ = tw.Flush()
			if page.NextCursor != nil {
				fmt.Fprintf(a.Stdout, "\nMore automations: mailgoose automation list --cursor %s\n", *page.NextCursor)
			}
			return nil
		},
	})
	list.Flags().IntVar(&limit, "limit", 0, "automations per page (1 to 100, default 50)")
	list.Flags().StringVar(&cursor, "cursor", "", "next_cursor from the previous page")

	get := callsAll([]string{"getAutomation", "listAutomations"}, &cobra.Command{
		Use:   "get <automation>",
		Short: "Show an automation's draft, live version and what's left to fill",
		Long: `Shows the automation's status, trigger and steps, and each problem to fix
before it can be turned on. --json prints the whole draft and live
definition documents.`,
		Example: "  mailgoose automation get welcome\n  mailgoose automation get welcome --json",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := a.automationID(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			var au automation
			if err := a.call(cmd.Context(), http.MethodGet, "/v1/automations/"+url.PathEscape(id), nil, &au, true); err != nil {
				return err
			}
			if a.jsonOut {
				a.printJSON(au)
				return nil
			}
			a.printAutomation(au)
			return nil
		},
	})

	var createTrigger string
	var createFlags triggerFlags
	var createReentry bool
	create := callsAll([]string{"createAutomation", "listTags"}, &cobra.Command{
		Use:   "create <name>",
		Short: "Make a draft automation",
		Long: `Makes a draft automation with its trigger and no steps yet. Nothing runs
until it's turned on.

Triggers: signed_up (a contact becomes subscribed through a signup form;
--form for one form, any form without it), tag_added and tag_removed (a
contact gains or loses the --tag). With --reentry a contact can go through
it again once its earlier run has ended; by default, only once.`,
		Example: `  mailgoose automation create "Welcome series" --trigger signed_up
  mailgoose automation create "VIP onboarding" --trigger tag_added --tag vip
  mailgoose automation create "Win back" --trigger tag_removed --tag customer --reentry --json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if createTrigger == "" {
				return needFlag("trigger", "The trigger ("+strings.Join(automationTriggers, ", ")+")")
			}
			t, err := createFlags.trigger(cmd.Context(), a, createTrigger)
			if err != nil {
				return err
			}
			var au automation
			if err := a.call(cmd.Context(), http.MethodPost, "/v1/automations",
				map[string]any{"name": args[0], "trigger": t, "reentry": createReentry}, &au, true); err != nil {
				return err
			}
			if a.jsonOut {
				a.printJSON(au)
				return nil
			}
			fmt.Fprintf(a.Stdout, "Created the draft automation %q (%s). See it: mailgoose automation get %s\n", au.Name, au.ID, au.ID)
			return nil
		},
	})
	create.Flags().StringVar(&createTrigger, "trigger", "", "what starts it: "+strings.Join(automationTriggers, ", "))
	createFlags.register(create)
	create.Flags().BoolVar(&createReentry, "reentry", false, "let a contact go through it more than once")

	rename := callsAll([]string{"updateAutomation", "listAutomations"}, &cobra.Command{
		Use:     "rename <automation> <new-name>",
		Short:   "Rename an automation",
		Example: `  mailgoose automation rename welcome "Welcome series"`,
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			au, err := a.patchAutomation(cmd.Context(), args[0], map[string]any{"name": args[1]})
			if err != nil {
				return err
			}
			if a.jsonOut {
				a.printJSON(au)
				return nil
			}
			fmt.Fprintf(a.Stdout, "Renamed %q to %q.\n", args[0], au.Name)
			return nil
		},
	})

	var reentry bool
	update := callsAll([]string{"updateAutomation", "listAutomations"}, &cobra.Command{
		Use:   "update <automation>",
		Short: "Change an automation's settings",
		Long: `Changes whether a contact can go through the automation more than once:
--reentry to allow it, --reentry=false to go back to once. On an active
automation the change is to its draft, and reaches contacts once it's
published.`,
		Example: "  mailgoose automation update welcome --reentry\n  mailgoose automation update welcome --reentry=false",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmd.Flags().Changed("reentry") {
				return usageError("Say what to change.", "Pass --reentry or --reentry=false.")
			}
			au, err := a.patchAutomation(cmd.Context(), args[0], map[string]any{"reentry": reentry})
			if err != nil {
				return err
			}
			if a.jsonOut {
				a.printJSON(au)
				return nil
			}
			fmt.Fprintln(a.Stdout, "Updated.")
			a.printAutomation(au)
			return nil
		},
	})
	update.Flags().BoolVar(&reentry, "reentry", false, "let a contact go through it more than once")

	var triggerFlagsSet triggerFlags
	trigger := callsAll([]string{"updateAutomation", "listAutomations", "listTags"}, &cobra.Command{
		Use:   "trigger <automation> <signed_up|tag_added|tag_removed>",
		Short: "Set what starts an automation",
		Long: `Sets the automation's trigger: signed_up (a contact becomes subscribed
through a signup form; --form for one form, any form without it), or
tag_added and tag_removed (a contact gains or loses the --tag). On an
active automation the change is to its draft, and counts only for events
after it's published.`,
		Example: `  mailgoose automation trigger welcome signed_up
  mailgoose automation trigger welcome signed_up --form <form-id>
  mailgoose automation trigger onboarding tag_added --tag vip`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			t, err := triggerFlagsSet.trigger(cmd.Context(), a, args[1])
			if err != nil {
				return err
			}
			au, err := a.patchAutomation(cmd.Context(), args[0], map[string]any{"trigger": t})
			if err != nil {
				return err
			}
			if a.jsonOut {
				a.printJSON(au)
				return nil
			}
			fmt.Fprintf(a.Stdout, "%s now starts when a contact %s.\n", au.Name, au.Draft.trigger().describe())
			return nil
		},
	})
	triggerFlagsSet.register(trigger)

	var yes bool
	del := callsAll([]string{"deleteAutomation", "listAutomations"}, &cobra.Command{
		Use:   "delete <automation>",
		Short: "Delete a draft or paused automation",
		Long: `Deletes the automation and its published versions, which can't be undone.
An active automation can't be deleted: pause it first.`,
		Example: "  mailgoose automation delete welcome --yes",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !yes {
				return needFlag("yes", "Confirmation (deleting can't be undone)")
			}
			id, err := a.automationID(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if err := a.call(cmd.Context(), http.MethodDelete, "/v1/automations/"+url.PathEscape(id), nil, nil, true); err != nil {
				return err
			}
			if a.jsonOut {
				a.printJSON(map[string]any{"deleted": true, "id": id})
				return nil
			}
			fmt.Fprintf(a.Stdout, "Deleted automation %q.\n", args[0])
			return nil
		},
	})
	del.Flags().BoolVar(&yes, "yes", false, "confirm the delete")

	cmd.AddCommand(list, get, create, rename, update, trigger, a.automationStepCmd(), a.automationExportCmd(), a.automationImportCmd(), del)
	cmd.AddCommand(a.automationLifecycleCmds()...)
	cmd.AddCommand(a.automationTestCmd(), a.automationReportCmd(), a.automationRunsCmd())
	return cmd
}

// patchAutomation looks the automation up and sends body as its PATCH.
func (a *App) patchAutomation(ctx context.Context, arg string, body map[string]any) (automation, error) {
	var au automation
	id, err := a.automationID(ctx, arg)
	if err != nil {
		return au, err
	}
	err = a.call(ctx, http.MethodPatch, "/v1/automations/"+url.PathEscape(id), body, &au, true)
	return au, err
}
