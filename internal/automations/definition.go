package automations

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// The triggers an automation can have (docs/automations.md, Triggers).
const (
	TriggerSignedUp   = "signed_up"
	TriggerTagAdded   = "tag_added"
	TriggerTagRemoved = "tag_removed"
)

// The steps an automation can have.
const (
	StepSendEmail = "send_email"
	StepWait      = "wait"
	StepAddTag    = "add_tag"
	StepRemoveTag = "remove_tag"
	StepBranch    = "branch"
)

// The conditions an if/else (branch) step can check. There are no negated
// ones: the No path is the negation.
const (
	CondHasTag      = "has_tag"
	CondFieldSet    = "field_set"
	CondFieldEmpty  = "field_empty"
	CondFieldEquals = "field_equals"
	CondOpened      = "opened"
	CondClicked     = "clicked"
)

// The units a wait step counts in.
const (
	UnitMinutes = "minutes"
	UnitHours   = "hours"
	UnitDays    = "days"
)

const (
	// MaxSteps is the most steps an automation may have, counting those on
	// every if/else path.
	MaxSteps = 50
	// MaxBranchDepth is how deep if/else steps may nest: an if/else on a
	// top-level path is 1 deep, one on its Yes or No path 2, and so on.
	MaxBranchDepth = 5
	// MinWait is the shortest a wait step may be.
	MinWait = time.Minute
	// MaxWait is the longest a wait step may be.
	MaxWait = 365 * 24 * time.Hour
	// MaxValueLen is the most characters a field_equals value may have, the
	// same as a contact field's value.
	MaxValueLen = 500
)

var unitLength = map[string]time.Duration{UnitMinutes: time.Minute, UnitHours: time.Hour, UnitDays: 24 * time.Hour}

// Definition is an automation's definition document: its trigger, whether
// a contact may go through it more than once, and its steps. It's stored
// as JSON, and the web app, API and CLI all edit the same document.
type Definition struct {
	// Trigger is nil until one is chosen.
	Trigger *Trigger
	// Reentry lets a contact start again once its earlier run has ended.
	Reentry bool
	// Steps is the top-level path, in order.
	Steps []*Step
}

// Trigger is what starts a run.
type Trigger struct {
	Type string
	// TagID is a tag trigger's tag; nil until chosen.
	TagID *string
	// FormID is a signed_up trigger's form; nil means any form.
	FormID *string
}

// Step is one step. Which fields it uses depends on Type; a setting that's
// nil hasn't been chosen yet, which leaves the draft incomplete (a
// Problem) but saveable.
type Step struct {
	// ID is made by the server: "st_" and six lowercase letters and digits.
	ID   string
	Type string

	// EmailID and Tracking are a send_email step's.
	EmailID  *string
	Tracking bool
	// Amount and Unit are a wait step's.
	Amount *int
	Unit   string
	// TagID is an add_tag or remove_tag step's.
	TagID *string
	// Condition, Yes and No are a branch step's. A branch is always the last
	// step of its path.
	Condition *Condition
	Yes, No   []*Step
}

// Condition is what an if/else checks.
type Condition struct {
	Type string
	// TagID is has_tag's tag.
	TagID *string
	// FieldID is the contact field of field_set, field_empty and
	// field_equals.
	FieldID *string
	// Value is what field_equals compares with, case and surrounding spaces
	// ignored.
	Value *string
	// StepID is the earlier send step on the same path that opened and
	// clicked look at.
	StepID *string
}

// New returns an empty definition with the trigger given (nil for none).
func New(t *Trigger) *Definition {
	return &Definition{Trigger: t, Steps: []*Step{}}
}

// DefinitionError says what's wrong with a document's shape and where, as
// a path such as steps[2].yes[0].amount.
type DefinitionError struct {
	Path    string
	Message string
}

func (e *DefinitionError) Error() string {
	if e.Path == "" {
		return e.Message
	}
	return e.Path + ": " + e.Message
}

func defErr(path, format string, args ...any) error {
	return &DefinitionError{Path: path, Message: fmt.Sprintf(format, args...)}
}

var (
	uuidPattern   = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	stepIDPattern = regexp.MustCompile(`^st_[a-z0-9]{6}$`)
)

// NewStepID makes a step id: "st_" and six random lowercase letters and
// digits. Callers keep it unique within the automation (AssignIDs).
func NewStepID() string {
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	buf := make([]byte, 6)
	if _, err := rand.Read(buf); err != nil {
		panic(err)
	}
	for i, c := range buf {
		buf[i] = alphabet[int(c)%len(alphabet)]
	}
	return "st_" + string(buf)
}

// object reads raw as a JSON object, by key.
func object(raw json.RawMessage, path, what string) (map[string]json.RawMessage, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return nil, defErr(path, "must be %s", what)
	}
	return m, nil
}

// only refuses any key of m not in keys. what names the thing for the
// message, such as "a wait step".
func only(m map[string]json.RawMessage, path, what string, keys ...string) error {
	for k := range m {
		ok := false
		for _, want := range keys {
			if k == want {
				ok = true
				break
			}
		}
		if !ok {
			return defErr(join(path, k), "isn't a field %s has", what)
		}
	}
	return nil
}

func join(path, field string) string {
	if path == "" {
		return field
	}
	return path + "." + field
}

func isNull(raw json.RawMessage) bool {
	return len(raw) == 0 || string(bytes.TrimSpace(raw)) == "null"
}

// str reads m[key] as a string; it's "" when missing or null.
func str(m map[string]json.RawMessage, key, path string) (string, bool, error) {
	raw, ok := m[key]
	if !ok || isNull(raw) {
		return "", false, nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", false, defErr(join(path, key), "must be a string")
	}
	return s, true, nil
}

// id reads m[key] as an optional uuid, lowercased.
func id(m map[string]json.RawMessage, key, path, what string) (*string, error) {
	s, ok, err := str(m, key, path)
	if err != nil || !ok {
		return nil, err
	}
	if !uuidPattern.MatchString(s) {
		return nil, defErr(join(path, key), "must be %s id (a uuid) or null", what)
	}
	s = strings.ToLower(s)
	return &s, nil
}

// typeOf reads an object's required type, which must be one of types.
func typeOf(m map[string]json.RawMessage, path, what string, types ...string) (string, error) {
	t, ok, err := str(m, "type", path)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", defErr(join(path, "type"), "is required: %s", strings.Join(types, ", "))
	}
	for _, want := range types {
		if t == want {
			return t, nil
		}
	}
	return "", defErr(join(path, "type"), "%q isn't %s; it's one of %s", t, what, strings.Join(types, ", "))
}

// Parse reads and checks a definition document's shape: types, fields,
// ids, a branch last in its path, at most MaxSteps steps, if/else at most
// MaxBranchDepth deep, and waits from MinWait to MaxWait. Settings not
// chosen yet (null or left out) are allowed; Problems lists them. Steps
// may come without ids, for AssignIDs to give them. Anything else wrong is
// a *DefinitionError.
func Parse(raw []byte) (*Definition, error) {
	m, err := object(raw, "", "a JSON object with trigger, reentry and steps")
	if err != nil {
		return nil, err
	}
	if err := only(m, "", "a definition", "trigger", "reentry", "steps"); err != nil {
		return nil, err
	}
	d := &Definition{}
	if d.Trigger, err = ParseTrigger(m["trigger"], "trigger"); err != nil {
		return nil, err
	}
	if d.Reentry, err = ParseReentry(m["reentry"], "reentry"); err != nil {
		return nil, err
	}
	p := &parser{ids: map[string]string{}}
	if d.Steps, err = p.steps(m["steps"], "steps", 0); err != nil {
		return nil, err
	}
	if p.count > MaxSteps {
		return nil, defErr("steps", "has %d steps; an automation has at most %d, counting those on if/else paths", p.count, MaxSteps)
	}
	return d, nil
}

// ParseReentry reads the reentry setting: true or false, and false when
// missing or null.
func ParseReentry(raw json.RawMessage, path string) (bool, error) {
	if isNull(raw) {
		return false, nil
	}
	var b bool
	if err := json.Unmarshal(raw, &b); err != nil {
		return false, defErr(path, "must be true or false")
	}
	return b, nil
}

// ParseTrigger reads a trigger at path; null or missing is no trigger
// (nil).
func ParseTrigger(raw json.RawMessage, path string) (*Trigger, error) {
	if isNull(raw) {
		return nil, nil
	}
	m, err := object(raw, path, "a trigger object, or null for none yet")
	if err != nil {
		return nil, err
	}
	t := &Trigger{}
	if t.Type, err = typeOf(m, path, "a trigger", TriggerSignedUp, TriggerTagAdded, TriggerTagRemoved); err != nil {
		return nil, err
	}
	switch t.Type {
	case TriggerSignedUp:
		if err := only(m, path, "a signed_up trigger", "type", "form_id"); err != nil {
			return nil, err
		}
		t.FormID, err = id(m, "form_id", path, "a form's")
	default:
		if err := only(m, path, "a "+t.Type+" trigger", "type", "tag_id"); err != nil {
			return nil, err
		}
		t.TagID, err = id(m, "tag_id", path, "a tag's")
	}
	if err != nil {
		return nil, err
	}
	return t, nil
}

// parser checks steps and keeps the ids and count it has seen.
type parser struct {
	ids   map[string]string // step id -> path of the step that has it
	count int
}

// steps reads a path's steps. depth is how many if/else steps hold it.
func (p *parser) steps(raw json.RawMessage, path string, depth int) ([]*Step, error) {
	out := []*Step{}
	if isNull(raw) {
		return out, nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, defErr(path, "must be an array of steps")
	}
	for i, item := range items {
		sp := fmt.Sprintf("%s[%d]", path, i)
		s, err := p.step(item, sp, depth)
		if err != nil {
			return nil, err
		}
		if s.Type == StepBranch && i != len(items)-1 {
			return nil, defErr(sp, "an if/else must be the last step of its path; the steps after it go on its yes or no path")
		}
		out = append(out, s)
	}
	return out, nil
}

func (p *parser) step(raw json.RawMessage, path string, depth int) (*Step, error) {
	m, err := object(raw, path, "a step object")
	if err != nil {
		return nil, err
	}
	p.count++
	s := &Step{}
	if s.Type, err = typeOf(m, path, "a step", StepSendEmail, StepWait, StepAddTag, StepRemoveTag, StepBranch); err != nil {
		return nil, err
	}
	sid, hasID, err := str(m, "id", path)
	if err != nil {
		return nil, err
	}
	if hasID {
		if !stepIDPattern.MatchString(sid) {
			return nil, defErr(join(path, "id"), "must be a step id like st_8k2m4q; leave it out to get a new one")
		}
		if prev, ok := p.ids[sid]; ok {
			return nil, defErr(join(path, "id"), "%q is already the id of %s", sid, prev)
		}
		p.ids[sid] = path
		s.ID = sid
	}
	what := "a " + s.Type + " step"
	switch s.Type {
	case StepSendEmail:
		if err := only(m, path, what, "id", "type", "email_id", "tracking"); err != nil {
			return nil, err
		}
		if s.EmailID, err = id(m, "email_id", path, "an email's"); err != nil {
			return nil, err
		}
		s.Tracking = true
		if raw, ok := m["tracking"]; ok {
			if err := json.Unmarshal(raw, &s.Tracking); err != nil || isNull(raw) {
				return nil, defErr(join(path, "tracking"), "must be true or false")
			}
		}
	case StepWait:
		if err := only(m, path, what, "id", "type", "amount", "unit"); err != nil {
			return nil, err
		}
		unit, ok, err := str(m, "unit", path)
		if err != nil {
			return nil, err
		}
		if !ok {
			unit = UnitDays
		}
		if _, known := unitLength[unit]; !known {
			return nil, defErr(join(path, "unit"), "%q isn't a unit; it's minutes, hours or days", unit)
		}
		s.Unit = unit
		if raw, ok := m["amount"]; ok && !isNull(raw) {
			var n int
			if err := json.Unmarshal(raw, &n); err != nil {
				return nil, defErr(join(path, "amount"), "must be a whole number")
			}
			if d := time.Duration(n) * unitLength[unit]; n < 1 || d < MinWait || d > MaxWait {
				return nil, defErr(join(path, "amount"), "a wait is 1 minute to 365 days, and %d %s isn't", n, unit)
			}
			s.Amount = &n
		}
	case StepAddTag, StepRemoveTag:
		if err := only(m, path, what, "id", "type", "tag_id"); err != nil {
			return nil, err
		}
		if s.TagID, err = id(m, "tag_id", path, "a tag's"); err != nil {
			return nil, err
		}
	case StepBranch:
		if err := only(m, path, "an if/else (branch) step", "id", "type", "condition", "yes", "no"); err != nil {
			return nil, err
		}
		if depth+1 > MaxBranchDepth {
			return nil, defErr(path, "if/else steps go at most %d deep, and this one would be %d deep", MaxBranchDepth, depth+1)
		}
		if s.Condition, err = parseCondition(m["condition"], join(path, "condition")); err != nil {
			return nil, err
		}
		if s.Yes, err = p.steps(m["yes"], join(path, "yes"), depth+1); err != nil {
			return nil, err
		}
		if s.No, err = p.steps(m["no"], join(path, "no"), depth+1); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func parseCondition(raw json.RawMessage, path string) (*Condition, error) {
	if isNull(raw) {
		return nil, nil
	}
	m, err := object(raw, path, "a condition object, or null for none yet")
	if err != nil {
		return nil, err
	}
	c := &Condition{}
	if c.Type, err = typeOf(m, path, "a condition", CondHasTag, CondFieldSet, CondFieldEmpty, CondFieldEquals, CondOpened, CondClicked); err != nil {
		return nil, err
	}
	what := "a " + c.Type + " condition"
	switch c.Type {
	case CondHasTag:
		if err := only(m, path, what, "type", "tag_id"); err != nil {
			return nil, err
		}
		c.TagID, err = id(m, "tag_id", path, "a tag's")
	case CondFieldSet, CondFieldEmpty:
		if err := only(m, path, what, "type", "field_id"); err != nil {
			return nil, err
		}
		c.FieldID, err = id(m, "field_id", path, "a contact field's")
	case CondFieldEquals:
		if err := only(m, path, what, "type", "field_id", "value"); err != nil {
			return nil, err
		}
		if c.FieldID, err = id(m, "field_id", path, "a contact field's"); err != nil {
			return nil, err
		}
		v, ok, verr := str(m, "value", path)
		if verr != nil {
			return nil, verr
		}
		v = strings.TrimSpace(v)
		if utf8.RuneCountInString(v) > MaxValueLen || strings.ContainsAny(v, "\r\n") {
			return nil, defErr(join(path, "value"), "must be at most %d characters on one line", MaxValueLen)
		}
		if ok && v != "" {
			c.Value = &v
		}
	case CondOpened, CondClicked:
		if err := only(m, path, what, "type", "step_id"); err != nil {
			return nil, err
		}
		s, ok, serr := str(m, "step_id", path)
		if serr != nil {
			return nil, serr
		}
		if ok {
			if !stepIDPattern.MatchString(s) {
				return nil, defErr(join(path, "step_id"), "must be a step id like st_8k2m4q, or null")
			}
			c.StepID = &s
		}
	}
	if err != nil {
		return nil, err
	}
	return c, nil
}

// Walk calls fn for every step in path order: each step, then its Yes
// path, then its No path.
func (d *Definition) Walk(fn func(s *Step)) {
	var walk func([]*Step)
	walk = func(steps []*Step) {
		for _, s := range steps {
			fn(s)
			walk(s.Yes)
			walk(s.No)
		}
	}
	walk(d.Steps)
}

// StepIDs lists the ids the document's steps have, in Walk order.
func (d *Definition) StepIDs() []string {
	var out []string
	d.Walk(func(s *Step) {
		if s.ID != "" {
			out = append(out, s.ID)
		}
	})
	return out
}

// AssignIDs gives every step without an id a new one, never one in used
// or already in the document, and returns the ids it gave.
func (d *Definition) AssignIDs(used []string) []string {
	taken := map[string]bool{}
	for _, id := range used {
		taken[id] = true
	}
	for _, id := range d.StepIDs() {
		taken[id] = true
	}
	var made []string
	d.Walk(func(s *Step) {
		if s.ID != "" {
			return
		}
		id := NewStepID()
		for taken[id] {
			id = NewStepID()
		}
		taken[id] = true
		s.ID = id
		made = append(made, id)
	})
	return made
}

// The codes a Problem can have.
const (
	ProblemNoTrigger        = "no_trigger"
	ProblemMissingTag       = "missing_tag"
	ProblemMissingEmail     = "missing_email"
	ProblemMissingWait      = "missing_wait"
	ProblemMissingCondition = "missing_condition"
	ProblemMissingField     = "missing_field"
	ProblemMissingValue     = "missing_value"
	ProblemMissingStep      = "missing_step"
	ProblemStepNotBefore    = "step_not_before"
	ProblemTrackingOff      = "tracking_off"
	// ProblemTagDeleted is a tag named by the trigger or a step that isn't
	// one of the account's (now): it was deleted, as a segment's deleted
	// tag is reported (MG-136).
	ProblemTagDeleted = "tag_deleted"
	// ProblemFieldDeleted is a contact field named by an if/else that isn't
	// one of the account's.
	ProblemFieldDeleted = "field_deleted"
	// ProblemEmailDeleted is a send step's email that isn't one of the
	// account's. An email an automation uses can't be deleted, so it's one
	// that never was.
	ProblemEmailDeleted = "email_deleted"
	// ProblemFormDeleted is a signed_up trigger's form that isn't one of
	// the account's.
	ProblemFormDeleted = "form_deleted"
)

// Refs says which of the tags, contact fields, emails and forms a
// definition names are the account's, for the problems that need the
// database (ProblemsWith). Service methods fill it in.
type Refs struct {
	Tags, Fields, Emails, Forms map[string]bool
}

// References lists the ids of the tags, contact fields, emails and forms
// the definition names, the trigger's included.
func (d *Definition) References() (tags, fields, emails, forms []string) {
	if t := d.Trigger; t != nil {
		if t.TagID != nil {
			tags = append(tags, *t.TagID)
		}
		if t.FormID != nil {
			forms = append(forms, *t.FormID)
		}
	}
	d.Walk(func(s *Step) {
		if s.TagID != nil {
			tags = append(tags, *s.TagID)
		}
		if s.EmailID != nil {
			emails = append(emails, *s.EmailID)
		}
		if c := s.Condition; c != nil {
			if c.TagID != nil {
				tags = append(tags, *c.TagID)
			}
			if c.FieldID != nil {
				fields = append(fields, *c.FieldID)
			}
		}
	})
	return tags, fields, emails, forms
}

// Problem is a gap in an incomplete draft: a setting not chosen yet, or
// one that doesn't fit where the step now is. A draft with problems saves,
// but can't be turned on.
type Problem struct {
	// StepID is the step it's on; nil for the trigger.
	StepID  *string
	Code    string
	Message string
}

// Problems lists the draft's gaps, the trigger's first, then each step's
// in path order (Walk order). It doesn't look at whether the tags, fields,
// emails and forms named are the account's; ProblemsWith does.
func (d *Definition) Problems() []Problem { return d.ProblemsWith(nil) }

// ProblemsWith is Problems, plus a problem for each tag, contact field,
// email or form named that refs says isn't the account's (tag_deleted,
// field_deleted, email_deleted, form_deleted). With nil refs it's
// Problems.
func (d *Definition) ProblemsWith(refs *Refs) []Problem {
	gone := func(set map[string]bool, id *string) bool {
		return refs != nil && id != nil && !set[*id]
	}
	out := []Problem{}
	add := func(s *Step, code, msg string) {
		var id *string
		if s != nil {
			v := s.ID
			id = &v
		}
		out = append(out, Problem{StepID: id, Code: code, Message: msg})
	}
	switch {
	case d.Trigger == nil:
		add(nil, ProblemNoTrigger, "Choose a trigger: signs up through a form, tag is added or tag is removed.")
	case d.Trigger.Type != TriggerSignedUp && d.Trigger.TagID == nil:
		add(nil, ProblemMissingTag, "Choose the tag the trigger watches.")
	case refs != nil && gone(refs.Tags, d.Trigger.TagID):
		add(nil, ProblemTagDeleted, "The trigger's tag was deleted. Choose another tag.")
	case refs != nil && gone(refs.Forms, d.Trigger.FormID):
		add(nil, ProblemFormDeleted, "The trigger's signup form was deleted. Choose another form, or any form.")
	}
	tagGone := func(s *Step, id *string, what string) {
		if refs != nil && gone(refs.Tags, id) {
			add(s, ProblemTagDeleted, fmt.Sprintf("The tag this step %s was deleted, or isn't one of this account's. Choose another tag.", what))
		}
	}
	// sends are the send steps earlier on the path being checked, by id.
	var check func(steps []*Step, sends map[string]*Step)
	check = func(steps []*Step, sends map[string]*Step) {
		here := map[string]*Step{}
		for k, v := range sends {
			here[k] = v
		}
		for _, s := range steps {
			switch s.Type {
			case StepSendEmail:
				if s.EmailID == nil {
					add(s, ProblemMissingEmail, "Choose the email this step sends.")
				} else if refs != nil && gone(refs.Emails, s.EmailID) {
					add(s, ProblemEmailDeleted, "The email this step sends isn't one of this account's. Choose another email.")
				}
			case StepWait:
				if s.Amount == nil {
					add(s, ProblemMissingWait, "Choose how long to wait, from 1 minute to 365 days.")
				}
			case StepAddTag, StepRemoveTag:
				if s.TagID == nil {
					add(s, ProblemMissingTag, "Choose the tag this step "+map[string]string{StepAddTag: "adds.", StepRemoveTag: "removes."}[s.Type])
				}
				tagGone(s, s.TagID, map[string]string{StepAddTag: "adds", StepRemoveTag: "removes"}[s.Type])
			case StepBranch:
				c := s.Condition
				switch {
				case c == nil:
					add(s, ProblemMissingCondition, "Choose what this if/else checks.")
				case c.Type == CondHasTag && c.TagID == nil:
					add(s, ProblemMissingTag, "Choose the tag this if/else checks for.")
				case (c.Type == CondFieldSet || c.Type == CondFieldEmpty || c.Type == CondFieldEquals) && c.FieldID == nil:
					add(s, ProblemMissingField, "Choose the contact field this if/else checks.")
				case refs != nil && gone(refs.Fields, c.FieldID):
					add(s, ProblemFieldDeleted, "The contact field this if/else checks was deleted, or isn't one of this account's. Choose another field.")
				case c.Type == CondFieldEquals && c.Value == nil:
					add(s, ProblemMissingValue, "Enter the value the field is compared with.")
				case c.Type == CondHasTag && refs != nil && gone(refs.Tags, c.TagID):
					tagGone(s, c.TagID, "checks for")
				case (c.Type == CondOpened || c.Type == CondClicked) && c.StepID == nil:
					add(s, ProblemMissingStep, "Choose the earlier send step whose email this if/else checks.")
				case c.Type == CondOpened || c.Type == CondClicked:
					sent, ok := here[*c.StepID]
					switch {
					case !ok:
						add(s, ProblemStepNotBefore, fmt.Sprintf("Step %s isn't a send step earlier on this path; an if/else can only check an email sent before it on the same path.", *c.StepID))
					case !sent.Tracking:
						add(s, ProblemTrackingOff, fmt.Sprintf("Step %s sends with open and click tracking off, so nobody opens or clicks it as far as mailgoose knows. Turn its tracking on.", *c.StepID))
					}
				}
				check(s.Yes, here)
				check(s.No, here)
			}
			if s.Type == StepSendEmail && s.ID != "" {
				here[s.ID] = s
			}
		}
	}
	check(d.Steps, nil)
	return out
}

// MarshalJSON writes the document as the API shows it: every field the
// trigger and each step have, with null for a setting not chosen yet.
func (d *Definition) MarshalJSON() ([]byte, error) {
	steps := d.Steps
	if steps == nil {
		steps = []*Step{}
	}
	return json.Marshal(struct {
		Trigger *Trigger `json:"trigger"`
		Reentry bool     `json:"reentry"`
		Steps   []*Step  `json:"steps"`
	}{d.Trigger, d.Reentry, steps})
}

// UnmarshalJSON reads a stored or given document with Parse's checks.
func (d *Definition) UnmarshalJSON(raw []byte) error {
	p, err := Parse(raw)
	if err != nil {
		return err
	}
	*d = *p
	return nil
}

// MarshalJSON writes the trigger with its type's fields.
func (t *Trigger) MarshalJSON() ([]byte, error) {
	if t.Type == TriggerSignedUp {
		return json.Marshal(struct {
			Type   string  `json:"type"`
			FormID *string `json:"form_id"`
		}{t.Type, t.FormID})
	}
	return json.Marshal(struct {
		Type  string  `json:"type"`
		TagID *string `json:"tag_id"`
	}{t.Type, t.TagID})
}

// MarshalJSON writes the step with its type's fields.
func (s *Step) MarshalJSON() ([]byte, error) {
	switch s.Type {
	case StepSendEmail:
		return json.Marshal(struct {
			ID       string  `json:"id"`
			Type     string  `json:"type"`
			EmailID  *string `json:"email_id"`
			Tracking bool    `json:"tracking"`
		}{s.ID, s.Type, s.EmailID, s.Tracking})
	case StepWait:
		return json.Marshal(struct {
			ID     string `json:"id"`
			Type   string `json:"type"`
			Amount *int   `json:"amount"`
			Unit   string `json:"unit"`
		}{s.ID, s.Type, s.Amount, s.Unit})
	case StepAddTag, StepRemoveTag:
		return json.Marshal(struct {
			ID    string  `json:"id"`
			Type  string  `json:"type"`
			TagID *string `json:"tag_id"`
		}{s.ID, s.Type, s.TagID})
	case StepBranch:
		yes, no := s.Yes, s.No
		if yes == nil {
			yes = []*Step{}
		}
		if no == nil {
			no = []*Step{}
		}
		return json.Marshal(struct {
			ID        string     `json:"id"`
			Type      string     `json:"type"`
			Condition *Condition `json:"condition"`
			Yes       []*Step    `json:"yes"`
			No        []*Step    `json:"no"`
		}{s.ID, s.Type, s.Condition, yes, no})
	}
	return nil, fmt.Errorf("automations: step %s has the unknown type %q", s.ID, s.Type)
}

// MarshalJSON writes the condition with its type's fields.
func (c *Condition) MarshalJSON() ([]byte, error) {
	switch c.Type {
	case CondHasTag:
		return json.Marshal(struct {
			Type  string  `json:"type"`
			TagID *string `json:"tag_id"`
		}{c.Type, c.TagID})
	case CondFieldSet, CondFieldEmpty:
		return json.Marshal(struct {
			Type    string  `json:"type"`
			FieldID *string `json:"field_id"`
		}{c.Type, c.FieldID})
	case CondFieldEquals:
		return json.Marshal(struct {
			Type    string  `json:"type"`
			FieldID *string `json:"field_id"`
			Value   *string `json:"value"`
		}{c.Type, c.FieldID, c.Value})
	default:
		return json.Marshal(struct {
			Type   string  `json:"type"`
			StepID *string `json:"step_id"`
		}{c.Type, c.StepID})
	}
}
