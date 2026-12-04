package automations

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

const (
	tagID   = "6e5d4c3b-2a1f-4e0d-9c8b-7a6f5e4d3c2b"
	emailID = "0a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d"
	fieldID = "11111111-2222-4333-8444-555555555555"
	formID  = "99999999-8888-4777-8666-555555555555"
)

// The spec's example document (docs/automations.md, The definition
// document), with real-looking ids.
var specExample = `{
  "trigger": { "type": "tag_added", "tag_id": "` + tagID + `" },
  "reentry": false,
  "steps": [
    { "id": "st_8k2m4q", "type": "send_email", "email_id": "` + emailID + `", "tracking": true },
    { "id": "st_p3x9wd", "type": "wait", "amount": 2, "unit": "days" },
    { "id": "st_c7n1ba", "type": "branch",
      "condition": { "type": "opened", "step_id": "st_8k2m4q" },
      "yes": [ { "id": "st_r5t2hz", "type": "add_tag", "tag_id": "` + tagID + `" } ],
      "no":  [ { "id": "st_v6y8je", "type": "send_email", "email_id": "` + emailID + `", "tracking": true } ] }
  ]
}`

func mustParse(t *testing.T, doc string) *Definition {
	t.Helper()
	d, err := Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return d
}

func TestParseSpecExampleRoundTrips(t *testing.T) {
	d := mustParse(t, specExample)
	if d.Trigger.Type != TriggerTagAdded || *d.Trigger.TagID != tagID || len(d.Steps) != 3 {
		t.Fatalf("parsed %+v", d)
	}
	br := d.Steps[2]
	if br.Condition.Type != CondOpened || *br.Condition.StepID != "st_8k2m4q" || len(br.Yes) != 1 || len(br.No) != 1 {
		t.Errorf("branch %+v", br)
	}
	if p := d.Problems(); len(p) != 0 {
		t.Errorf("complete document has problems: %+v", p)
	}
	out, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	var a, b any
	_ = json.Unmarshal([]byte(specExample), &a)
	_ = json.Unmarshal(out, &b)
	if fmt.Sprint(a) != fmt.Sprint(b) {
		t.Errorf("round trip changed the document:\n%s\n%s", specExample, out)
	}
	if got := strings.Join(d.StepIDs(), ","); got != "st_8k2m4q,st_p3x9wd,st_c7n1ba,st_r5t2hz,st_v6y8je" {
		t.Errorf("StepIDs = %s", got)
	}
}

// Defaults and nulls: settings not chosen yet come back as null, tracking
// defaults to on and a wait to days, and a branch always shows both paths.
func TestMarshalShowsEveryField(t *testing.T) {
	d := mustParse(t, `{"steps":[{"id":"st_aaaaaa","type":"send_email"},{"id":"st_bbbbbb","type":"wait"},
		{"id":"st_cccccc","type":"remove_tag"},{"id":"st_dddddd","type":"branch"}]}`)
	out, _ := json.Marshal(d)
	want := `{"trigger":null,"reentry":false,"steps":[` +
		`{"id":"st_aaaaaa","type":"send_email","email_id":null,"tracking":true},` +
		`{"id":"st_bbbbbb","type":"wait","amount":null,"unit":"days"},` +
		`{"id":"st_cccccc","type":"remove_tag","tag_id":null},` +
		`{"id":"st_dddddd","type":"branch","condition":null,"yes":[],"no":[]}]}`
	if string(out) != want {
		t.Errorf("got  %s\nwant %s", out, want)
	}
	for _, c := range []struct{ in, want string }{
		{`{"type":"has_tag"}`, `{"type":"has_tag","tag_id":null}`},
		{`{"type":"field_set","field_id":"` + fieldID + `"}`, `{"type":"field_set","field_id":"` + fieldID + `"}`},
		{`{"type":"field_empty"}`, `{"type":"field_empty","field_id":null}`},
		{`{"type":"field_equals","value":"  Pro  "}`, `{"type":"field_equals","field_id":null,"value":"Pro"}`},
		{`{"type":"clicked"}`, `{"type":"clicked","step_id":null}`},
	} {
		c2, err := parseCondition(json.RawMessage(c.in), "condition")
		if err != nil {
			t.Fatalf("%s: %v", c.in, err)
		}
		if out, _ := json.Marshal(c2); string(out) != c.want {
			t.Errorf("%s: got %s, want %s", c.in, out, c.want)
		}
	}
	for _, c := range []struct{ in, want string }{
		{`{"type":"signed_up"}`, `{"type":"signed_up","form_id":null}`},
		{`{"type":"signed_up","form_id":"` + strings.ToUpper(formID) + `"}`, `{"type":"signed_up","form_id":"` + formID + `"}`},
		{`{"type":"tag_removed"}`, `{"type":"tag_removed","tag_id":null}`},
	} {
		tr, err := ParseTrigger(json.RawMessage(c.in), "trigger")
		if err != nil {
			t.Fatalf("%s: %v", c.in, err)
		}
		if out, _ := json.Marshal(tr); string(out) != c.want {
			t.Errorf("%s: got %s, want %s", c.in, out, c.want)
		}
	}
	if tr, err := ParseTrigger(json.RawMessage(`null`), "trigger"); tr != nil || err != nil {
		t.Errorf("null trigger: %v %v", tr, err)
	}
}

// nest is a branch nested n deep, each holding the next on its yes path.
func nest(n int) string {
	s := `[]`
	for range n {
		s = `[{"type":"branch","condition":{"type":"has_tag"},"yes":` + s + `}]`
	}
	return s
}

// many is n wait steps.
func many(n int) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = `{"type":"wait","amount":1}`
	}
	return "[" + strings.Join(parts, ",") + "]"
}

// Every way a document can be malformed is refused with a path.
func TestParseRefusesMalformed(t *testing.T) {
	cases := []struct {
		name, doc, path, msg string
	}{
		{"not an object", `[]`, "", "JSON object"},
		{"unknown top-level field", `{"steps":[],"name":"x"}`, "name", "isn't a field"},
		{"reentry not a bool", `{"reentry":"yes"}`, "reentry", "true or false"},
		{"trigger not an object", `{"trigger":"tag_added"}`, "trigger", "trigger object"},
		{"trigger without a type", `{"trigger":{}}`, "trigger.type", "is required"},
		{"unknown trigger", `{"trigger":{"type":"opened"}}`, "trigger.type", "isn't a trigger"},
		{"tag on a signup trigger", `{"trigger":{"type":"signed_up","tag_id":"` + tagID + `"}}`, "trigger.tag_id", "isn't a field a signed_up trigger has"},
		{"form on a tag trigger", `{"trigger":{"type":"tag_added","form_id":"` + formID + `"}}`, "trigger.form_id", "isn't a field"},
		{"bad tag id", `{"trigger":{"type":"tag_added","tag_id":"vip"}}`, "trigger.tag_id", "uuid"},
		{"steps not an array", `{"steps":{}}`, "steps", "array of steps"},
		{"step not an object", `{"steps":[1]}`, "steps[0]", "step object"},
		{"step without a type", `{"steps":[{}]}`, "steps[0].type", "is required"},
		{"unknown step", `{"steps":[{"type":"webhook"}]}`, "steps[0].type", "isn't a step"},
		{"field of another step type", `{"steps":[{"type":"wait","email_id":"` + emailID + `"}]}`, "steps[0].email_id", "isn't a field a wait step has"},
		{"bad step id", `{"steps":[{"id":"b_1","type":"wait"}]}`, "steps[0].id", "step id"},
		{"repeated step id", `{"steps":[{"id":"st_aaaaaa","type":"wait"},{"id":"st_aaaaaa","type":"wait"}]}`, "steps[1].id", "already the id of steps[0]"},
		{"tracking not a bool", `{"steps":[{"type":"send_email","tracking":null}]}`, "steps[0].tracking", "true or false"},
		{"unknown unit", `{"steps":[{"type":"wait","amount":2,"unit":"weeks"}]}`, "steps[0].unit", "minutes, hours or days"},
		{"fractional wait", `{"steps":[{"type":"wait","amount":1.5}]}`, "steps[0].amount", "whole number"},
		{"zero wait", `{"steps":[{"type":"wait","amount":0,"unit":"minutes"}]}`, "steps[0].amount", "1 minute to 365 days"},
		{"negative wait", `{"steps":[{"type":"wait","amount":-1}]}`, "steps[0].amount", "1 minute to 365 days"},
		{"wait over a year in days", `{"steps":[{"type":"wait","amount":366,"unit":"days"}]}`, "steps[0].amount", "1 minute to 365 days"},
		{"wait over a year in hours", `{"steps":[{"type":"wait","amount":8761,"unit":"hours"}]}`, "steps[0].amount", "1 minute to 365 days"},
		{"wait over a year in minutes", `{"steps":[{"type":"wait","amount":525601,"unit":"minutes"}]}`, "steps[0].amount", "1 minute to 365 days"},
		{"branch not last", `{"steps":[{"type":"branch"},{"type":"wait"}]}`, "steps[0]", "last step of its path"},
		{"branch not last on a path", `{"steps":[{"type":"branch","no":[{"type":"branch"},{"type":"wait"}]}]}`, "steps[0].no[0]", "last step of its path"},
		{"yes not an array", `{"steps":[{"type":"branch","yes":{}}]}`, "steps[0].yes", "array of steps"},
		{"unknown condition", `{"steps":[{"type":"branch","condition":{"type":"not_has_tag"}}]}`, "steps[0].condition.type", "isn't a condition"},
		{"condition field of another type", `{"steps":[{"type":"branch","condition":{"type":"has_tag","field_id":"` + fieldID + `"}}]}`, "steps[0].condition.field_id", "isn't a field a has_tag condition has"},
		{"value on field_set", `{"steps":[{"type":"branch","condition":{"type":"field_set","value":"x"}}]}`, "steps[0].condition.value", "isn't a field"},
		{"value over 500", `{"steps":[{"type":"branch","condition":{"type":"field_equals","value":"` + strings.Repeat("x", 501) + `"}}]}`, "steps[0].condition.value", "at most 500"},
		{"value on two lines", `{"steps":[{"type":"branch","condition":{"type":"field_equals","value":"a\nb"}}]}`, "steps[0].condition.value", "one line"},
		{"bad condition step", `{"steps":[{"type":"branch","condition":{"type":"opened","step_id":"` + emailID + `"}}]}`, "steps[0].condition.step_id", "step id"},
		{"if/else six deep", `{"steps":` + nest(6) + `}`, "steps[0].yes[0].yes[0].yes[0].yes[0].yes[0]", "at most 5 deep"},
		{"51 steps", `{"steps":` + many(51) + `}`, "steps", "at most 50"},
		{"51 steps counting paths", `{"steps":[{"type":"branch","yes":` + many(25) + `,"no":` + many(25) + `}]}`, "steps", "at most 50"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Parse([]byte(c.doc))
			var de *DefinitionError
			if !errors.As(err, &de) {
				t.Fatalf("err = %v, want a *DefinitionError", err)
			}
			if de.Path != c.path || !strings.Contains(de.Message, c.msg) {
				t.Errorf("got %q: %q; want %q: ...%s...", de.Path, de.Message, c.path, c.msg)
			}
		})
	}
}

// The limits themselves are allowed.
func TestParseAllowsLimits(t *testing.T) {
	for name, doc := range map[string]string{
		"if/else five deep": `{"steps":` + nest(5) + `}`,
		"50 steps":          `{"steps":` + many(50) + `}`,
		"1 minute":          `{"steps":[{"type":"wait","amount":1,"unit":"minutes"}]}`,
		"365 days":          `{"steps":[{"type":"wait","amount":365,"unit":"days"}]}`,
		"8760 hours":        `{"steps":[{"type":"wait","amount":8760,"unit":"hours"}]}`,
		"525600 minutes":    `{"steps":[{"type":"wait","amount":525600,"unit":"minutes"}]}`,
		"branch last":       `{"steps":[{"type":"wait","amount":1},{"type":"branch"}]}`,
		"empty":             `{}`,
	} {
		if _, err := Parse([]byte(doc)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func problemCodes(ps []Problem) string {
	var out []string
	for _, p := range ps {
		id := "trigger"
		if p.StepID != nil {
			id = *p.StepID
		}
		out = append(out, id+":"+p.Code)
		if p.Message == "" {
			out = append(out, "(no message)")
		}
	}
	return strings.Join(out, " ")
}

// An incomplete draft parses, and each gap is a problem on its step.
func TestProblems(t *testing.T) {
	cases := []struct {
		name, doc, want string
	}{
		{"empty", `{}`, "trigger:no_trigger"},
		{"tag trigger without a tag", `{"trigger":{"type":"tag_removed"}}`, "trigger:missing_tag"},
		{"any form", `{"trigger":{"type":"signed_up"}}`, ""},
		{"every step's gap", `{"trigger":{"type":"signed_up"},"steps":[
			{"id":"st_aaaaaa","type":"send_email"},
			{"id":"st_bbbbbb","type":"wait"},
			{"id":"st_cccccc","type":"add_tag"},
			{"id":"st_dddddd","type":"remove_tag"},
			{"id":"st_eeeeee","type":"branch",
				"yes":[{"id":"st_ffffff","type":"branch","condition":{"type":"has_tag"},
					"yes":[{"id":"st_gggggg","type":"branch","condition":{"type":"field_set"}}],
					"no":[{"id":"st_hhhhhh","type":"branch","condition":{"type":"field_equals","field_id":"` + fieldID + `","value":"  "}}]}],
				"no":[{"id":"st_iiiiii","type":"branch","condition":{"type":"clicked"}}]}]}`,
			"st_aaaaaa:missing_email st_bbbbbb:missing_wait st_cccccc:missing_tag st_dddddd:missing_tag st_eeeeee:missing_condition " +
				"st_ffffff:missing_tag st_gggggg:missing_field st_hhhhhh:missing_value st_iiiiii:missing_step"},
		{"field_empty and field_equals without a field", `{"trigger":{"type":"signed_up"},"steps":[{"id":"st_aaaaaa","type":"branch",
			"yes":[{"id":"st_bbbbbb","type":"branch","condition":{"type":"field_empty"}}],
			"no":[{"id":"st_cccccc","type":"branch","condition":{"type":"field_equals","value":"x"}}],
			"condition":{"type":"has_tag","tag_id":"` + tagID + `"}}]}`,
			"st_bbbbbb:missing_field st_cccccc:missing_field"},
		// opened and clicked look at a send step earlier on the same path,
		// with tracking on.
		{"opened a later step", `{"trigger":{"type":"signed_up"},"steps":[
			{"id":"st_aaaaaa","type":"branch","condition":{"type":"opened","step_id":"st_bbbbbb"},
				"yes":[{"id":"st_bbbbbb","type":"send_email","email_id":"` + emailID + `"}]}]}`,
			"st_aaaaaa:step_not_before"},
		{"clicked on another path", `{"trigger":{"type":"signed_up"},"steps":[
			{"id":"st_aaaaaa","type":"branch","condition":{"type":"has_tag","tag_id":"` + tagID + `"},
				"yes":[{"id":"st_bbbbbb","type":"send_email","email_id":"` + emailID + `"}],
				"no":[{"id":"st_cccccc","type":"branch","condition":{"type":"clicked","step_id":"st_bbbbbb"}}]}]}`,
			"st_cccccc:step_not_before"},
		{"opened a wait", `{"trigger":{"type":"signed_up"},"steps":[{"id":"st_aaaaaa","type":"wait","amount":1},
			{"id":"st_bbbbbb","type":"branch","condition":{"type":"opened","step_id":"st_aaaaaa"}}]}`,
			"st_bbbbbb:step_not_before"},
		{"opened an untracked send", `{"trigger":{"type":"signed_up"},"steps":[
			{"id":"st_aaaaaa","type":"send_email","email_id":"` + emailID + `","tracking":false},
			{"id":"st_bbbbbb","type":"branch","condition":{"type":"opened","step_id":"st_aaaaaa"}}]}`,
			"st_bbbbbb:tracking_off"},
		{"opened a send further up the path", `{"trigger":{"type":"signed_up"},"steps":[
			{"id":"st_aaaaaa","type":"send_email","email_id":"` + emailID + `"},
			{"id":"st_bbbbbb","type":"branch","condition":{"type":"field_set","field_id":"` + fieldID + `"},
				"no":[{"id":"st_cccccc","type":"branch","condition":{"type":"clicked","step_id":"st_aaaaaa"}}]}]}`,
			""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := problemCodes(mustParse(t, c.doc).Problems()); got != c.want {
				t.Errorf("problems = %q, want %q", got, c.want)
			}
		})
	}
}

func TestAssignIDs(t *testing.T) {
	d := mustParse(t, `{"steps":[{"id":"st_aaaaaa","type":"wait"},{"type":"branch","yes":[{"type":"add_tag"}]}]}`)
	made := d.AssignIDs([]string{"st_zzzzzz"})
	if len(made) != 2 {
		t.Fatalf("made %v", made)
	}
	seen := map[string]bool{}
	for _, id := range d.StepIDs() {
		if !stepIDPattern.MatchString(id) || seen[id] || id == "st_zzzzzz" {
			t.Errorf("id %q", id)
		}
		seen[id] = true
	}
	if d.Steps[0].ID != "st_aaaaaa" {
		t.Errorf("a given id changed: %s", d.Steps[0].ID)
	}
	if again := d.AssignIDs(nil); len(again) != 0 {
		t.Errorf("assigned again: %v", again)
	}
	for range 1000 {
		if id := NewStepID(); !stepIDPattern.MatchString(id) {
			t.Fatalf("NewStepID = %q", id)
		}
	}
}

// A used id is never handed out again, however often ids are drawn.
func TestAssignIDsSkipsUsed(t *testing.T) {
	var used []string
	for range 200 {
		d := mustParse(t, `{"steps":[{"type":"wait"}]}`)
		made := d.AssignIDs(used)
		for _, u := range used {
			if made[0] == u {
				t.Fatalf("%s reused", u)
			}
		}
		used = append(used, made...)
	}
}
