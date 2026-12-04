package automations

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// outline is a definition's steps as "id(type)" in path order, a branch's
// paths in brackets: st_a(wait) st_b(branch)[yes: st_c(add_tag) | no: ].
func outline(steps []*Step) string {
	var parts []string
	for _, s := range steps {
		p := s.ID + "(" + s.Type + ")"
		if s.Type == StepBranch {
			p += "[yes: " + outline(s.Yes) + " | no: " + outline(s.No) + "]"
		}
		parts = append(parts, p)
	}
	return strings.Join(parts, " ")
}

// stepsDoc is a draft with a send, a wait and an if/else whose yes path
// holds a tag step and whose no path is empty.
const stepsDoc = `{"trigger":{"type":"signed_up"},"steps":[
	{"id":"st_aaaaaa","type":"send_email","email_id":"` + emailID + `"},
	{"id":"st_bbbbbb","type":"wait","amount":2},
	{"id":"st_cccccc","type":"branch","condition":{"type":"opened","step_id":"st_aaaaaa"},
		"yes":[{"id":"st_dddddd","type":"add_tag","tag_id":"` + tagID + `"},{"id":"st_eeeeee","type":"wait","amount":1}],"no":[]}]}`

func isPlaceErr(err error) bool {
	var pe *PlaceError
	return errors.As(err, &pe)
}

func defPath(err error) string {
	var de *DefinitionError
	if errors.As(err, &de) {
		return de.Path
	}
	return ""
}

func TestAddStepPlaces(t *testing.T) {
	cases := []struct {
		name, step string
		at         Place
		want       string // where the new step (NEW) ends up
	}{
		{"last on the trigger's path", `{"type":"wait","amount":1}`, Place{},
			"st_xxxxxx(send_email) NEW(wait)"},
		{"after a step", `{"type":"add_tag"}`, Place{After: "st_xxxxxx"},
			"st_xxxxxx(send_email) NEW(add_tag) st_yyyyyy(wait)"},
		{"first on the trigger's path", `{"type":"remove_tag"}`, Place{Path: PathTrigger},
			"NEW(remove_tag) st_xxxxxx(send_email) st_yyyyyy(wait)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			doc := `{"steps":[{"id":"st_xxxxxx","type":"send_email"}]}`
			if c.at.After != "" || c.at.Path != "" {
				doc = `{"steps":[{"id":"st_xxxxxx","type":"send_email"},{"id":"st_yyyyyy","type":"wait"}]}`
			}
			d := mustParse(t, doc)
			s, err := d.AddStep(json.RawMessage(c.step), c.at, nil)
			if err != nil {
				t.Fatal(err)
			}
			if !stepIDPattern.MatchString(s.ID) {
				t.Errorf("new id %q", s.ID)
			}
			if got := strings.ReplaceAll(outline(d.Steps), s.ID, "NEW"); got != c.want {
				t.Errorf("steps = %s, want %s", got, c.want)
			}
		})
	}

	// First on a branch's yes and no paths, and after a step on one.
	d := mustParse(t, stepsDoc)
	yes, err := d.AddStep(json.RawMessage(`{"type":"send_email","tracking":false}`), Place{Path: "st_cccccc:yes"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	no, err := d.AddStep(json.RawMessage(`{"type":"wait","amount":3,"unit":"hours"}`), Place{Path: "st_cccccc:no"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	after, err := d.AddStep(json.RawMessage(`{"type":"remove_tag"}`), Place{After: "st_dddddd"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("st_aaaaaa(send_email) st_bbbbbb(wait) st_cccccc(branch)[yes: %s(send_email) st_dddddd(add_tag) %s(remove_tag) st_eeeeee(wait) | no: %s(wait)]",
		yes.ID, after.ID, no.ID)
	if got := outline(d.Steps); got != want {
		t.Errorf("steps = %s\nwant    %s", got, want)
	}
	if path, index, ok := d.Locate(after.ID); !ok || path != "st_cccccc:yes" || index != 2 {
		t.Errorf("Locate = %s %d %v", path, index, ok)
	}
	if yes.Tracking || no.Unit != UnitHours || *no.Amount != 3 {
		t.Errorf("settings: %+v %+v", yes, no)
	}

	// An if/else goes at the end of a path, with steps of its own.
	br, err := d.AddStep(json.RawMessage(`{"type":"branch","condition":{"type":"has_tag","tag_id":"`+tagID+`"},
		"yes":[{"type":"wait","amount":1}],"no":[{"type":"add_tag"}]}`), Place{After: "st_eeeeee"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(br.Yes) != 1 || len(br.No) != 1 || br.Yes[0].ID == "" || br.No[0].ID == "" {
		t.Errorf("new if/else: %s", outline([]*Step{br}))
	}
	if br2, err := d.AddStep(json.RawMessage(`{"type":"branch"}`), Place{After: no.ID}, nil); err != nil {
		t.Errorf("if/else after the last step of a path: %v", err)
	} else if path, _, _ := d.Locate(br2.ID); path != "st_cccccc:no" {
		t.Errorf("if/else path %s", path)
	}
}

func TestAddStepRefused(t *testing.T) {
	cases := []struct {
		name, step string
		at         Place
		place      bool   // a PlaceError
		path       string // or a DefinitionError at this path
	}{
		{"an if/else before other steps", `{"type":"branch"}`, Place{After: "st_aaaaaa"}, true, ""},
		{"an if/else first on a path with steps", `{"type":"branch"}`, Place{Path: "st_cccccc:yes"}, true, ""},
		{"an if/else first on the trigger's path", `{"type":"branch"}`, Place{Path: PathTrigger}, true, ""},
		{"after an if/else", `{"type":"wait"}`, Place{After: "st_cccccc"}, true, ""},
		{"last on a trigger's path that ends with an if/else", `{"type":"wait"}`, Place{}, true, ""},
		{"after and path", `{"type":"wait"}`, Place{After: "st_aaaaaa", Path: PathTrigger}, true, ""},
		{"after an unknown step", `{"type":"wait"}`, Place{After: "st_zzzzzz"}, true, ""},
		{"a path that isn't one", `{"type":"wait"}`, Place{Path: "st_cccccc:maybe"}, true, ""},
		{"a path of a step that isn't an if/else", `{"type":"wait"}`, Place{Path: "st_bbbbbb:yes"}, true, ""},
		{"a path of an unknown step", `{"type":"wait"}`, Place{Path: "st_zzzzzz:no"}, true, ""},
		{"an id", `{"id":"st_qqqqqq","type":"wait"}`, Place{Path: PathTrigger}, false, "step.id"},
		{"an id on a new if/else's path", `{"type":"branch","no":[{"id":"st_qqqqqq","type":"wait"}]}`, Place{After: "st_eeeeee"}, false, "step.no[0].id"},
		{"an unknown type", `{"type":"split"}`, Place{Path: PathTrigger}, false, "step.type"},
		{"a wait too long", `{"type":"wait","amount":400}`, Place{Path: PathTrigger}, false, "step.amount"},
		{"an unknown field", `{"type":"wait","colour":"red"}`, Place{Path: PathTrigger}, false, "step.colour"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := mustParse(t, stepsDoc)
			before := outline(d.Steps)
			_, err := d.AddStep(json.RawMessage(c.step), c.at, nil)
			if c.place && !isPlaceErr(err) {
				t.Errorf("err = %v, want a PlaceError", err)
			}
			if !c.place && defPath(err) != c.path {
				t.Errorf("err = %v, want a DefinitionError at %s", err, c.path)
			}
			if outline(d.Steps) != before {
				t.Errorf("steps changed: %s", outline(d.Steps))
			}
		})
	}
}

func TestAddStepLimits(t *testing.T) {
	// If/else 5 deep is the most; the sixth is refused where it would go.
	d := mustParse(t, `{"steps":[]}`)
	at := Place{Path: PathTrigger}
	for i := range MaxBranchDepth {
		s, err := d.AddStep(json.RawMessage(`{"type":"branch"}`), at, nil)
		if err != nil {
			t.Fatalf("if/else %d: %v", i+1, err)
		}
		at = Place{Path: s.ID + ":yes"}
	}
	if _, err := d.AddStep(json.RawMessage(`{"type":"branch"}`), at, nil); defPath(err) != "step" {
		t.Errorf("sixth if/else: %v", err)
	}
	if _, err := d.AddStep(json.RawMessage(`{"type":"wait"}`), at, nil); err != nil {
		t.Errorf("a wait on the deepest path: %v", err)
	}

	// 50 steps is the most, counting those a new if/else brings.
	d = mustParse(t, `{"steps":[]}`)
	for i := range MaxSteps - 1 {
		if _, err := d.AddStep(json.RawMessage(`{"type":"wait"}`), Place{}, nil); err != nil {
			t.Fatalf("step %d: %v", i+1, err)
		}
	}
	if _, err := d.AddStep(json.RawMessage(`{"type":"branch","yes":[{"type":"wait"}]}`), Place{}, nil); defPath(err) != "step" {
		t.Errorf("51 steps: %v", err)
	}
	if _, err := d.AddStep(json.RawMessage(`{"type":"wait"}`), Place{}, nil); err != nil {
		t.Errorf("the 50th step: %v", err)
	}
	if _, err := d.AddStep(json.RawMessage(`{"type":"wait"}`), Place{}, nil); defPath(err) != "step" {
		t.Errorf("the 51st step: %v", err)
	}
}

// New steps never get an id that's used, here or in the past.
func TestAddStepSkipsUsedIDs(t *testing.T) {
	d := mustParse(t, `{"steps":[]}`)
	used := []string{"st_aaaaaa"}
	seen := map[string]bool{"st_aaaaaa": true}
	for range 40 {
		s, err := d.AddStep(json.RawMessage(`{"type":"wait"}`), Place{}, used)
		if err != nil {
			t.Fatal(err)
		}
		if seen[s.ID] {
			t.Fatalf("%s given twice", s.ID)
		}
		seen[s.ID] = true
		used = append(used, s.ID)
		if _, err := d.RemoveStep(s.ID); err != nil {
			t.Fatal(err)
		}
	}
}

func TestUpdateStep(t *testing.T) {
	d := mustParse(t, stepsDoc)
	s, err := d.UpdateStep("st_bbbbbb", json.RawMessage(`{"amount":36,"unit":"hours"}`))
	if err != nil || *s.Amount != 36 || s.Unit != UnitHours || s.ID != "st_bbbbbb" {
		t.Fatalf("wait: %+v %v", s, err)
	}
	if s, err = d.UpdateStep("st_aaaaaa", json.RawMessage(`{"email_id":null,"tracking":false}`)); err != nil || s.EmailID != nil || s.Tracking {
		t.Errorf("send: %+v %v", s, err)
	}
	// An if/else's condition changes whole, and its paths stay.
	s, err = d.UpdateStep("st_cccccc", json.RawMessage(`{"condition":{"type":"field_equals","field_id":"`+fieldID+`","value":" Gold "}}`))
	if err != nil || s.Condition.Type != CondFieldEquals || *s.Condition.Value != "Gold" || len(s.Yes) != 2 {
		t.Errorf("condition: %+v %v", s, err)
	}
	if s, err = d.UpdateStep("st_dddddd", json.RawMessage(`{"tag_id":null}`)); err != nil || s.TagID != nil {
		t.Errorf("tag: %+v %v", s, err)
	}
	if got := problemCodes(d.Problems()); got != "st_aaaaaa:missing_email st_dddddd:missing_tag" {
		t.Errorf("problems %s", got)
	}

	for _, c := range []struct{ id, fields, path string }{
		{"st_bbbbbb", `{"type":"send_email"}`, "fields.type"},
		{"st_bbbbbb", `{"id":"st_qqqqqq"}`, "fields.id"},
		{"st_bbbbbb", `{}`, "fields"},
		{"st_bbbbbb", `[1]`, "fields"},
		{"st_bbbbbb", `{"unit":"weeks"}`, "fields.unit"},
		{"st_bbbbbb", `{"amount":0}`, "fields.amount"},
		{"st_bbbbbb", `{"email_id":"` + emailID + `"}`, "fields.email_id"},
		{"st_aaaaaa", `{"tracking":null}`, "fields.tracking"},
		{"st_cccccc", `{"yes":[]}`, "fields.yes"},
		{"st_cccccc", `{"condition":{"type":"opened","step_id":"x"}}`, "fields.condition.step_id"},
	} {
		before := outline(d.Steps)
		if _, err := d.UpdateStep(c.id, json.RawMessage(c.fields)); defPath(err) != c.path {
			t.Errorf("%s %s: %v, want a DefinitionError at %s", c.id, c.fields, err, c.path)
		}
		if outline(d.Steps) != before {
			t.Errorf("%s %s changed the steps", c.id, c.fields)
		}
	}
	if _, err := d.UpdateStep("st_zzzzzz", json.RawMessage(`{"amount":1}`)); !errors.Is(err, ErrStepNotFound) {
		t.Errorf("unknown step: %v", err)
	}
}

func TestRemoveStep(t *testing.T) {
	d := mustParse(t, stepsDoc)
	removed, err := d.RemoveStep("st_dddddd")
	if err != nil || strings.Join(removed, " ") != "st_dddddd" {
		t.Fatalf("removed %v %v", removed, err)
	}
	// An if/else takes its paths with it.
	removed, err = d.RemoveStep("st_cccccc")
	if err != nil || strings.Join(removed, " ") != "st_cccccc st_eeeeee" {
		t.Errorf("removed %v %v", removed, err)
	}
	if got := outline(d.Steps); got != "st_aaaaaa(send_email) st_bbbbbb(wait)" {
		t.Errorf("steps %s", got)
	}
	if _, err := d.RemoveStep("st_cccccc"); !errors.Is(err, ErrStepNotFound) {
		t.Errorf("removed twice: %v", err)
	}
	// Removing the send an opened condition looks at leaves a problem.
	d = mustParse(t, stepsDoc)
	if _, err := d.RemoveStep("st_aaaaaa"); err != nil {
		t.Fatal(err)
	}
	if got := problemCodes(d.Problems()); got != "st_cccccc:step_not_before" {
		t.Errorf("problems %s", got)
	}
}

func TestMoveStep(t *testing.T) {
	const doc = `{"steps":[{"id":"st_aaaaaa","type":"wait"},{"id":"st_bbbbbb","type":"add_tag"},{"id":"st_cccccc","type":"remove_tag"},
		{"id":"st_dddddd","type":"branch","yes":[{"id":"st_eeeeee","type":"wait"},{"id":"st_ffffff","type":"send_email"}],"no":[{"id":"st_gggggg","type":"wait"}]}]}`
	cases := []struct {
		id   string
		at   Place
		want string
	}{
		{"st_aaaaaa", Place{After: "st_cccccc"}, "b c a d"},
		{"st_cccccc", Place{After: "st_aaaaaa"}, "a c b d"},
		{"st_cccccc", Place{Path: PathTrigger}, "c a b d"},
		{"st_aaaaaa", Place{Path: PathTrigger}, "a b c d"},
		{"st_bbbbbb", Place{After: "st_aaaaaa"}, "a b c d"},
		{"st_dddddd", Place{After: "st_cccccc"}, "a b c d"},
	}
	short := func(steps []*Step) string {
		var out []string
		for _, s := range steps {
			out = append(out, s.ID[3:4])
		}
		return strings.Join(out, " ")
	}
	for _, c := range cases {
		d := mustParse(t, doc)
		if err := d.MoveStep(c.id, c.at); err != nil {
			t.Errorf("%s to %+v: %v", c.id, c.at, err)
			continue
		}
		if got := short(d.Steps); got != c.want {
			t.Errorf("%s to %+v: %s, want %s", c.id, c.at, got, c.want)
		}
	}
	// Along an if/else's path, its paths moving with it.
	d := mustParse(t, doc)
	if err := d.MoveStep("st_ffffff", Place{Path: "st_dddddd:yes"}); err != nil {
		t.Fatal(err)
	}
	if got := short(d.Steps[3].Yes); got != "f e" {
		t.Errorf("yes path %s", got)
	}

	// Moves across an if/else, onto another path or out of one, are
	// refused, as are moves that leave an if/else before other steps.
	for _, c := range []struct {
		id string
		at Place
	}{
		{"st_aaaaaa", Place{After: "st_eeeeee"}},
		{"st_aaaaaa", Place{Path: "st_dddddd:yes"}},
		{"st_eeeeee", Place{After: "st_aaaaaa"}},
		{"st_eeeeee", Place{Path: PathTrigger}},
		{"st_eeeeee", Place{Path: "st_dddddd:no"}},
		{"st_gggggg", Place{After: "st_ffffff"}},
		{"st_aaaaaa", Place{After: "st_dddddd"}},
		{"st_dddddd", Place{Path: PathTrigger}},
		{"st_dddddd", Place{After: "st_aaaaaa"}},
		{"st_aaaaaa", Place{After: "st_aaaaaa"}},
		{"st_aaaaaa", Place{}},
		{"st_aaaaaa", Place{After: "st_bbbbbb", Path: PathTrigger}},
		{"st_aaaaaa", Place{After: "st_zzzzzz"}},
	} {
		d := mustParse(t, doc)
		before := outline(d.Steps)
		if err := d.MoveStep(c.id, c.at); !isPlaceErr(err) {
			t.Errorf("%s to %+v: %v, want a PlaceError", c.id, c.at, err)
		}
		if outline(d.Steps) != before {
			t.Errorf("%s to %+v changed the steps", c.id, c.at)
		}
	}
	if err := mustParse(t, doc).MoveStep("st_zzzzzz", Place{Path: PathTrigger}); !errors.Is(err, ErrStepNotFound) {
		t.Errorf("unknown step: %v", err)
	}
}

func TestCheckIDs(t *testing.T) {
	d := mustParse(t, `{"steps":[{"id":"st_aaaaaa","type":"wait"},{"type":"branch","no":[{"id":"st_bbbbbb","type":"wait"}]}]}`)
	if err := d.CheckIDs([]string{"st_cccccc"}, nil); err != nil {
		t.Errorf("new ids: %v", err)
	}
	if err := d.CheckIDs([]string{"st_aaaaaa", "st_bbbbbb"}, []string{"st_aaaaaa", "st_bbbbbb"}); err != nil {
		t.Errorf("kept ids: %v", err)
	}
	if err := d.CheckIDs([]string{"st_aaaaaa", "st_bbbbbb"}, []string{"st_aaaaaa"}); defPath(err) != "steps[1].no[0].id" {
		t.Errorf("a retired id: %v", err)
	}
}

func TestProblemsWithRefs(t *testing.T) {
	const other = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	d := mustParse(t, `{"trigger":{"type":"signed_up","form_id":"`+formID+`"},"steps":[
		{"id":"st_aaaaaa","type":"send_email","email_id":"`+emailID+`"},
		{"id":"st_bbbbbb","type":"add_tag","tag_id":"`+tagID+`"},
		{"id":"st_cccccc","type":"remove_tag","tag_id":"`+other+`"},
		{"id":"st_dddddd","type":"branch","condition":{"type":"field_equals","field_id":"`+fieldID+`"},
			"yes":[{"id":"st_eeeeee","type":"branch","condition":{"type":"has_tag","tag_id":"`+tagID+`"}}]}]}`)
	tags, fields, emails, forms := d.References()
	if strings.Join(tags, " ") != tagID+" "+other+" "+tagID || strings.Join(fields, " ") != fieldID ||
		strings.Join(emails, " ") != emailID || strings.Join(forms, " ") != formID {
		t.Errorf("References = %v %v %v %v", tags, fields, emails, forms)
	}
	all := &Refs{Tags: map[string]bool{tagID: true, other: true}, Fields: map[string]bool{fieldID: true},
		Emails: map[string]bool{emailID: true}, Forms: map[string]bool{formID: true}}
	if got := problemCodes(d.ProblemsWith(all)); got != "st_dddddd:missing_value" {
		t.Errorf("everything there: %s", got)
	}
	if got := problemCodes(d.ProblemsWith(&Refs{Tags: map[string]bool{other: true}})); got !=
		"trigger:form_deleted st_aaaaaa:email_deleted st_bbbbbb:tag_deleted st_dddddd:field_deleted st_eeeeee:tag_deleted" {
		t.Errorf("deleted: %s", got)
	}
	if got := problemCodes(d.Problems()); got != "st_dddddd:missing_value" {
		t.Errorf("without refs: %s", got)
	}
	tr := mustParse(t, `{"trigger":{"type":"tag_removed","tag_id":"`+tagID+`"},"steps":[]}`)
	if got := problemCodes(tr.ProblemsWith(&Refs{})); got != "trigger:tag_deleted" {
		t.Errorf("trigger tag: %s", got)
	}
}
