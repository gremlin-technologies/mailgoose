package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// Step commands (MG-136) change one step of an automation's draft at a
// time, the way `email blocks` changes an email; export and import move
// the whole draft as a JSON file.

// automationStep is a step as the API shows it, for describing it.
type automationStep struct {
	ID        string  `json:"id"`
	Type      string  `json:"type"`
	EmailID   *string `json:"email_id"`
	Tracking  *bool   `json:"tracking"`
	Amount    *int    `json:"amount"`
	Unit      string  `json:"unit"`
	TagID     *string `json:"tag_id"`
	Condition *struct {
		Type    string  `json:"type"`
		TagID   *string `json:"tag_id"`
		FieldID *string `json:"field_id"`
		Value   *string `json:"value"`
		StepID  *string `json:"step_id"`
	} `json:"condition"`
	Yes []automationStep `json:"yes"`
	No  []automationStep `json:"no"`
}

// automationStepChange is the API's AutomationStepChange.
type automationStepChange struct {
	Step       json.RawMessage `json:"step"`
	Path       string          `json:"path"`
	Index      int             `json:"index"`
	Automation automation      `json:"automation"`
}

// automationStepRemoval is the API's AutomationStepRemoval.
type automationStepRemoval struct {
	Removed    []string   `json:"removed_step_ids"`
	Automation automation `json:"automation"`
}

// automationDefinitionExport is the API's AutomationDefinitionExport.
type automationDefinitionExport struct {
	AutomationID string          `json:"automation_id"`
	DraftVersion int             `json:"draft_version"`
	Definition   json.RawMessage `json:"definition"`
}

var (
	stepIDArgPattern   = regexp.MustCompile(`^st_[a-z0-9]{6}$`)
	stepPathArgPattern = regexp.MustCompile(`^(trigger|st_[a-z0-9]{6}:(yes|no))$`)
)

// automationStepTypes are the step types, for help and checks.
var automationStepTypes = []string{"send_email", "wait", "add_tag", "remove_tag", "branch"}

// automationConditions are an if/else's condition types.
var automationConditions = []string{"has_tag", "field_set", "field_empty", "field_equals", "opened", "clicked"}

func stepIDArg(arg string) (string, error) {
	if !stepIDArgPattern.MatchString(arg) {
		return "", usageError(fmt.Sprintf("%q isn't a step id.", arg), "A step id is like st_8k2m4q; `mailgoose automation get <automation>` shows them.")
	}
	return arg, nil
}

// pathName says which path a step is on, for people.
func pathName(path string) string {
	if id, side, ok := strings.Cut(path, ":"); ok {
		return fmt.Sprintf("the %s path of %s", side, id)
	}
	return "the trigger's path"
}

func (s automationStep) describe() string {
	orNone := func(p *string, what string) string {
		if p == nil {
			return "(no " + what + " yet)"
		}
		return *p
	}
	switch s.Type {
	case "send_email":
		out := "send email " + orNone(s.EmailID, "email")
		if s.Tracking != nil && !*s.Tracking {
			out += ", tracking off"
		}
		return out
	case "wait":
		if s.Amount == nil {
			return "wait (no length yet)"
		}
		unit := s.Unit
		if *s.Amount == 1 {
			unit = strings.TrimSuffix(unit, "s")
		}
		return fmt.Sprintf("wait %d %s", *s.Amount, unit)
	case "add_tag", "remove_tag":
		return strings.ReplaceAll(s.Type, "_", " ") + " " + orNone(s.TagID, "tag")
	case "branch":
		c := s.Condition
		if c == nil {
			return "if/else (no condition yet)"
		}
		switch c.Type {
		case "has_tag":
			return "if it has tag " + orNone(c.TagID, "tag")
		case "field_set":
			return "if field " + orNone(c.FieldID, "field") + " is set"
		case "field_empty":
			return "if field " + orNone(c.FieldID, "field") + " is empty"
		case "field_equals":
			v := "(no value yet)"
			if c.Value != nil {
				v = strconv.Quote(*c.Value)
			}
			return "if field " + orNone(c.FieldID, "field") + " equals " + v
		default:
			return "if it " + c.Type + " the email of " + orNone(c.StepID, "step")
		}
	}
	return s.Type
}

// printSteps writes a path's steps as a numbered outline, an if/else's
// paths indented under it.
func printSteps(w io.Writer, indent string, raw []json.RawMessage) {
	steps := make([]automationStep, len(raw))
	for i, r := range raw {
		_ = json.Unmarshal(r, &steps[i])
	}
	printStepList(w, indent, steps)
}

func printStepList(w io.Writer, indent string, steps []automationStep) {
	if len(steps) == 0 {
		fmt.Fprintf(w, "%s(no steps)\n", indent)
		return
	}
	for i, s := range steps {
		fmt.Fprintf(w, "%s%d. %s  %s\n", indent, i+1, s.ID, s.describe())
		if s.Type == "branch" {
			fmt.Fprintf(w, "%s     yes (%s:yes):\n", indent, s.ID)
			printStepList(w, indent+"       ", s.Yes)
			fmt.Fprintf(w, "%s     no (%s:no):\n", indent, s.ID)
			printStepList(w, indent+"       ", s.No)
		}
	}
}

// findStep finds a step by id in a path's steps.
func findStep(raw []json.RawMessage, id string) (automationStep, bool) {
	var walk func([]automationStep) (automationStep, bool)
	walk = func(steps []automationStep) (automationStep, bool) {
		for _, s := range steps {
			if s.ID == id {
				return s, true
			}
			if f, ok := walk(s.Yes); ok {
				return f, true
			}
			if f, ok := walk(s.No); ok {
				return f, true
			}
		}
		return automationStep{}, false
	}
	steps := make([]automationStep, len(raw))
	for i, r := range raw {
		_ = json.Unmarshal(r, &steps[i])
	}
	return walk(steps)
}

// readAutomation looks the automation up by name or id and reads it.
func (a *App) readAutomation(ctx context.Context, arg string) (automation, error) {
	var au automation
	id, err := a.automationID(ctx, arg)
	if err != nil {
		return au, err
	}
	err = a.call(ctx, http.MethodGet, "/v1/automations/"+url.PathEscape(id), nil, &au, true)
	return au, err
}

// stepSettingFlags are a step's settings that have flags of their own.
type stepSettingFlags struct {
	data, email, unit, tag, condition, field, value, step string
	amount                                                int
	tracking                                              bool
}

func (f *stepSettingFlags) register(fs *pflag.FlagSet) {
	fs.StringVar(&f.data, "data", "", `the step's settings as a JSON object, like '{"amount": 2, "unit": "days"}'; flags override it`)
	fs.StringVar(&f.email, "email", "", "send_email: the email's id")
	fs.BoolVar(&f.tracking, "tracking", true, "send_email: open and click tracking (--tracking=false turns it off)")
	fs.IntVar(&f.amount, "amount", 0, "wait: how many units, 1 minute to 365 days in all")
	fs.StringVar(&f.unit, "unit", "", "wait: minutes, hours or days (days when left out)")
	fs.StringVar(&f.tag, "tag", "", "add_tag, remove_tag, or an if/else's has_tag condition: the tag (name or id)")
	fs.StringVar(&f.condition, "condition", "", "if/else: what it checks: "+strings.Join(automationConditions, ", "))
	fs.StringVar(&f.field, "field", "", "if/else: the contact field (key, name or id) of field_set, field_empty and field_equals")
	fs.StringVar(&f.value, "value", "", "if/else: the value field_equals compares with")
	fs.StringVar(&f.step, "step", "", "if/else: the earlier send step (id) whose email opened or clicked looks at")
}

// settings gathers --data and the setting flags that were set, for a step
// of type kind, looking tag and field names up.
func (f *stepSettingFlags) settings(ctx context.Context, a *App, fs *pflag.FlagSet, kind string) (map[string]any, error) {
	out := map[string]any{}
	if f.data != "" {
		dec := json.NewDecoder(strings.NewReader(f.data))
		dec.UseNumber()
		if err := dec.Decode(&out); err != nil || out == nil || dec.More() {
			return nil, usageError("--data isn't a JSON object.", `Pass the step's settings, like --data '{"amount": 2}'.`)
		}
	}
	allowed := map[string][]string{
		"send_email": {"email", "tracking"},
		"wait":       {"amount", "unit"},
		"add_tag":    {"tag"},
		"remove_tag": {"tag"},
		"branch":     {"condition", "tag", "field", "value", "step"},
	}[kind]
	for _, name := range []string{"email", "tracking", "amount", "unit", "tag", "condition", "field", "value", "step"} {
		if fs.Changed(name) && !strings.Contains(" "+strings.Join(allowed, " ")+" ", " "+name+" ") {
			return nil, usageError(fmt.Sprintf("--%s doesn't go with a %s step.", name, kind), "`mailgoose automation step add --help` says which flags go with which step.")
		}
	}
	switch kind {
	case "send_email":
		if fs.Changed("email") {
			out["email_id"] = f.email
		}
		if fs.Changed("tracking") {
			out["tracking"] = f.tracking
		}
	case "wait":
		if fs.Changed("amount") {
			out["amount"] = f.amount
		}
		if fs.Changed("unit") {
			out["unit"] = f.unit
		}
	case "add_tag", "remove_tag":
		if fs.Changed("tag") {
			id, err := a.tagID(ctx, f.tag)
			if err != nil {
				return nil, err
			}
			out["tag_id"] = id
		}
	case "branch":
		if !fs.Changed("condition") {
			for _, name := range []string{"tag", "field", "value", "step"} {
				if fs.Changed(name) {
					return nil, usageError(fmt.Sprintf("--%s goes with --condition.", name), "An if/else's condition is set whole: pass --condition with its --tag, --field, --value or --step.")
				}
			}
			break
		}
		cond := map[string]any{"type": f.condition}
		want := map[string]string{"has_tag": "tag", "field_set": "field", "field_empty": "field", "field_equals": "field value",
			"opened": "step", "clicked": "step"}[f.condition]
		if want == "" {
			return nil, usageError(fmt.Sprintf("%q isn't a condition.", f.condition), "Use one of "+strings.Join(automationConditions, ", ")+".")
		}
		for _, name := range []string{"tag", "field", "value", "step"} {
			if fs.Changed(name) && !strings.Contains(" "+want+" ", " "+name+" ") {
				return nil, usageError(fmt.Sprintf("--%s doesn't go with a %s condition.", name, f.condition), "A "+f.condition+" condition takes --"+strings.ReplaceAll(want, " ", " and --")+".")
			}
		}
		if fs.Changed("tag") {
			id, err := a.tagID(ctx, f.tag)
			if err != nil {
				return nil, err
			}
			cond["tag_id"] = id
		}
		if fs.Changed("field") {
			id, err := a.fieldID(ctx, f.field)
			if err != nil {
				return nil, err
			}
			cond["field_id"] = id
		}
		if fs.Changed("value") {
			cond["value"] = f.value
		}
		if fs.Changed("step") {
			cond["step_id"] = f.step
		}
		out["condition"] = cond
	}
	return out, nil
}

// stepPlaceFlags are where add and move put a step.
type stepPlaceFlags struct {
	after, path string
}

func (p *stepPlaceFlags) register(fs *pflag.FlagSet, verb string) {
	fs.StringVar(&p.after, "after", "", verb+" right after this step (id), on its path")
	fs.StringVar(&p.path, "path", "", verb+" first on this path: trigger, or an if/else's id and :yes or :no, like st_8k2m4q:yes")
}

func (p *stepPlaceFlags) set(body map[string]any) error {
	if p.after != "" && p.path != "" {
		return usageError("Give --after or --path, not both.", "")
	}
	if p.after != "" {
		if _, err := stepIDArg(p.after); err != nil {
			return err
		}
		body["after"] = p.after
	}
	if p.path != "" {
		if !stepPathArgPattern.MatchString(p.path) {
			return usageError(fmt.Sprintf("--path %q isn't a path.", p.path), "Use trigger, or an if/else's id and :yes or :no, like st_8k2m4q:yes.")
		}
		body["path"] = p.path
	}
	return nil
}

// draftVersionOr is v when it was given, else the draft's version now.
func draftVersionOr(v int, au automation) int {
	if v != 0 {
		return v
	}
	return au.DraftVersion
}

// printStepChange says what a step change did.
func (a *App) printStepChange(ch automationStepChange, verb string) {
	if a.jsonOut {
		a.printJSON(ch)
		return
	}
	var s automationStep
	_ = json.Unmarshal(ch.Step, &s)
	fmt.Fprintf(a.Stdout, "%s %s (%s), step %d on %s. The draft is at version %d.\n", verb, s.ID, s.describe(), ch.Index+1, pathName(ch.Path), ch.Automation.DraftVersion)
	a.printStepProblems(ch.Automation, s.ID)
}

// printStepProblems lists the problems on a step, and how many others the
// automation has.
func (a *App) printStepProblems(au automation, stepID string) {
	others := 0
	for _, p := range au.Problems {
		if p.StepID != nil && *p.StepID == stepID {
			fmt.Fprintf(a.Stdout, "  To fix: %s\n", p.Message)
		} else {
			others++
		}
	}
	if others > 0 {
		fmt.Fprintf(a.Stdout, "%d other things to fix before it can be turned on; `mailgoose automation get %s` lists them.\n", others, au.ID)
	}
}

func (a *App) automationStepCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "step",
		Aliases: []string{"steps"},
		Short:   "Add, change, move and remove an automation's steps",
		Long: `Changes one step of an automation's draft at a time. Steps are named by id
(like st_8k2m4q), which stays the same through edits and moves and is
never given to another step; "mailgoose automation get" shows each step's
id and path.

Step types: send_email (--email, --tracking), wait (--amount, --unit),
add_tag and remove_tag (--tag), and branch, an if/else (--condition with
its --tag, --field, --value or --step). Any setting can also go in --data
as JSON. A step may be left incomplete; "automation get" lists what's
left to fill.

A place is --after a step (on that step's path), or --path for first on
a path: trigger for the trigger's path, or an if/else's id and :yes or
:no. With no place, a new step goes last on the trigger's path. An
if/else is always the last step of its path, so it goes only at the end
of one, and nothing goes after it. A step moves only along its own path.

Each change applies to the draft as it is now, unless --draft-version
names the version you read; then it fails with version_conflict if the
draft changed since.`,
	}

	var addSettings stepSettingFlags
	var addPlace stepPlaceFlags
	var addVersion int
	add := callsAll([]string{"addAutomationStep", "getAutomation", "listAutomations", "listTags", "listContactFields"}, &cobra.Command{
		Use:   "add <automation> <type>",
		Short: "Add a step",
		Example: `  mailgoose automation step add welcome send_email --email 3f1c...
  mailgoose automation step add welcome wait --amount 2 --unit days
  mailgoose automation step add welcome branch --condition opened --step st_8k2m4q
  mailgoose automation step add welcome add_tag --tag engaged --path st_c7n1ba:yes
  mailgoose automation step add welcome send_email --path st_c7n1ba:no --json
  mailgoose automation step add welcome wait --amount 1 --after st_8k2m4q`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			kind := args[1]
			if !strings.Contains(" "+strings.Join(automationStepTypes, " ")+" ", " "+kind+" ") {
				return usageError(fmt.Sprintf("%q isn't a step type.", kind), "Use one of "+strings.Join(automationStepTypes, ", ")+".")
			}
			step, err := addSettings.settings(cmd.Context(), a, cmd.Flags(), kind)
			if err != nil {
				return err
			}
			step["type"] = kind
			body := map[string]any{"step": step}
			if err := addPlace.set(body); err != nil {
				return err
			}
			au, err := a.readAutomation(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			body["draft_version"] = draftVersionOr(addVersion, au)
			var out automationStepChange
			if err := a.call(cmd.Context(), http.MethodPost, "/v1/automations/"+url.PathEscape(au.ID)+"/steps", body, &out, true); err != nil {
				return err
			}
			a.printStepChange(out, "Added")
			return nil
		},
	})
	addSettings.register(add.Flags())
	addPlace.register(add.Flags(), "add it")
	add.Flags().IntVar(&addVersion, "draft-version", 0, "the draft version you read; the change fails if the draft changed since")

	var updateSettings stepSettingFlags
	var updateVersion int
	update := callsAll([]string{"updateAutomationStep", "getAutomation", "listAutomations", "listTags", "listContactFields"}, &cobra.Command{
		Use:   "update <automation> <step>",
		Short: "Change a step's settings",
		Long: `Sets the settings given with flags or --data, and leaves the rest. A step's
type can't change; add a new step and remove the old one instead. An
if/else's condition is set whole (--condition with its --tag, --field,
--value or --step). --data '{"email_id": null}' clears a setting.`,
		Example: `  mailgoose automation step update welcome st_p3x9wd --amount 3
  mailgoose automation step update welcome st_8k2m4q --email 3f1c... --tracking=false
  mailgoose automation step update welcome st_c7n1ba --condition field_equals --field plan --value gold`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			stepID, err := stepIDArg(args[1])
			if err != nil {
				return err
			}
			au, err := a.readAutomation(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			cur, ok := findStep(au.Draft.Steps, stepID)
			if !ok {
				return &Error{Exit: ExitNotFound, Code: "step_not_found", Message: fmt.Sprintf("%s has no step %s.", au.Name, stepID),
					Hint: "`mailgoose automation get " + au.ID + "` shows each step's id."}
			}
			fields, err := updateSettings.settings(cmd.Context(), a, cmd.Flags(), cur.Type)
			if err != nil {
				return err
			}
			if len(fields) == 0 {
				return usageError("Nothing to change.", "Pass a setting flag such as --amount, or --data; `mailgoose automation step update --help` lists them.")
			}
			body := map[string]any{"fields": fields, "draft_version": draftVersionOr(updateVersion, au)}
			var out automationStepChange
			if err := a.call(cmd.Context(), http.MethodPatch, "/v1/automations/"+url.PathEscape(au.ID)+"/steps/"+stepID, body, &out, true); err != nil {
				return err
			}
			a.printStepChange(out, "Updated")
			return nil
		},
	})
	updateSettings.register(update.Flags())
	update.Flags().IntVar(&updateVersion, "draft-version", 0, "the draft version you read; the change fails if the draft changed since")

	var movePlace stepPlaceFlags
	var moveVersion int
	move := callsAll([]string{"moveAutomationStep", "getAutomation", "listAutomations"}, &cobra.Command{
		Use:   "move <automation> <step>",
		Short: "Move a step along its path",
		Long: `Moves a step, and an if/else's paths with it, --after another step on the
same path, or first on it (--path, the step's own path). A step can't move
to another path: remove it and add it there. An if/else stays the last
step of its path.`,
		Example: `  mailgoose automation step move welcome st_p3x9wd --after st_8k2m4q
  mailgoose automation step move welcome st_p3x9wd --path trigger
  mailgoose automation step move welcome st_r5t2hz --path st_c7n1ba:yes`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			stepID, err := stepIDArg(args[1])
			if err != nil {
				return err
			}
			body := map[string]any{}
			if err := movePlace.set(body); err != nil {
				return err
			}
			if len(body) == 0 {
				return usageError("Move it where?", "Pass --after a step on its path, or --path for first on it.")
			}
			au, err := a.readAutomation(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			body["draft_version"] = draftVersionOr(moveVersion, au)
			var out automationStepChange
			if err := a.call(cmd.Context(), http.MethodPost, "/v1/automations/"+url.PathEscape(au.ID)+"/steps/"+stepID+"/move", body, &out, true); err != nil {
				return err
			}
			a.printStepChange(out, "Moved")
			return nil
		},
	})
	movePlace.register(move.Flags(), "move it")
	move.Flags().IntVar(&moveVersion, "draft-version", 0, "the draft version you read; the change fails if the draft changed since")

	var removeVersion int
	remove := callsAll([]string{"removeAutomationStep", "getAutomation", "listAutomations"}, &cobra.Command{
		Use:     "remove <automation> <step>",
		Aliases: []string{"rm"},
		Short:   "Remove a step, and an if/else's paths with it",
		Long: `Removes the step from the draft. An if/else takes every step on its yes and
no paths with it. Removed steps' ids are never given out again.`,
		Example: `  mailgoose automation step remove welcome st_p3x9wd
  mailgoose automation step remove welcome st_c7n1ba --json`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			stepID, err := stepIDArg(args[1])
			if err != nil {
				return err
			}
			au, err := a.readAutomation(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			v := draftVersionOr(removeVersion, au)
			var out automationStepRemoval
			if err := a.call(cmd.Context(), http.MethodDelete, "/v1/automations/"+url.PathEscape(au.ID)+"/steps/"+stepID+"?draft_version="+strconv.Itoa(v), nil, &out, true); err != nil {
				return err
			}
			if a.jsonOut {
				a.printJSON(out)
				return nil
			}
			msg := "Removed " + stepID
			if n := len(out.Removed) - 1; n == 1 {
				msg += " and the step on its paths"
			} else if n > 1 {
				msg += fmt.Sprintf(" and the %d steps on its paths", n)
			}
			fmt.Fprintf(a.Stdout, "%s. The draft is at version %d.\n", msg, out.Automation.DraftVersion)
			return nil
		},
	})
	remove.Flags().IntVar(&removeVersion, "draft-version", 0, "the draft version you read; the change fails if the draft changed since")

	cmd.AddCommand(add, update, move, remove)
	return cmd
}

func (a *App) automationExportCmd() *cobra.Command {
	return callsAll([]string{"getAutomationDefinition", "listAutomations"}, &cobra.Command{
		Use:   "export <automation>",
		Short: "Print an automation's draft as a JSON definition",
		Long: `Prints the draft's whole definition document: its trigger, reentry setting
and steps, with their ids. "mailgoose automation import --file" takes it
back unchanged. With --json it prints the API's answer, the definition
with the automation's id and draft_version.`,
		Example: `  mailgoose automation export welcome > welcome.json
  mailgoose automation export welcome --json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := a.automationID(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			var out automationDefinitionExport
			if err := a.call(cmd.Context(), http.MethodGet, "/v1/automations/"+url.PathEscape(id)+"/definition", nil, &out, true); err != nil {
				return err
			}
			if a.jsonOut {
				a.printJSON(out)
				return nil
			}
			var buf bytes.Buffer
			if err := json.Indent(&buf, out.Definition, "", "  "); err != nil {
				return err
			}
			fmt.Fprintln(a.Stdout, buf.String())
			return nil
		},
	})
}

func (a *App) automationImportCmd() *cobra.Command {
	var file string
	var version int
	cmd := callsAll([]string{"replaceAutomationDefinition", "getAutomation", "listAutomations"}, &cobra.Command{
		Use:   "import <automation> --file <automation.json>",
		Short: "Replace an automation's draft with a JSON definition",
		Long: `Replaces the automation's whole draft with the definition in --file (- reads
standard input): what "automation export" prints, its --json output, or
"automation get --json" (its draft is used). Steps keep the ids they
bring, and steps without one get new ids. An id this automation once had
for a step it no longer has is refused, since step ids are never reused.
A definition that's the same as the draft changes nothing. On an active
automation this replaces its draft, which reaches contacts once it's
published.`,
		Example: `  mailgoose automation export welcome > welcome.json
  mailgoose automation import welcome --file welcome.json
  mailgoose automation export welcome | mailgoose automation import "Welcome copy" --file -`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if file == "" {
				return needFlag("file", "The definition file")
			}
			raw, err := a.readJSONFile(file, "Pass a definition, or the output of `mailgoose automation export <automation>`.")
			if err != nil {
				return err
			}
			def := raw
			var wrapped map[string]json.RawMessage
			if json.Unmarshal(raw, &wrapped) == nil {
				for _, k := range []string{"definition", "draft"} {
					if d, ok := wrapped[k]; ok {
						def = d
						break
					}
				}
			}
			au, err := a.readAutomation(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			body := map[string]any{"definition": json.RawMessage(def), "draft_version": draftVersionOr(version, au)}
			var out automation
			if err := a.call(cmd.Context(), http.MethodPut, "/v1/automations/"+url.PathEscape(au.ID)+"/definition", body, &out, true); err != nil {
				return err
			}
			if a.jsonOut {
				a.printJSON(out)
				return nil
			}
			if out.DraftVersion == au.DraftVersion {
				fmt.Fprintf(a.Stdout, "%s's draft is already that definition; nothing changed.\n", out.Name)
				return nil
			}
			fmt.Fprintf(a.Stdout, "Imported the definition into %s.\n", out.Name)
			a.printAutomation(out)
			return nil
		},
	})
	cmd.Flags().StringVar(&file, "file", "", "the JSON definition, or - for standard input (required)")
	cmd.Flags().IntVar(&version, "draft-version", 0, "the draft version you read; the import fails if the draft changed since")
	return cmd
}
