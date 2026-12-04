package automations

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Step operations (MG-136) change one step of a draft at a time, the way
// block operations change an email (MG-20). They work on a Definition in
// memory; Service.ChangeSteps saves the result.

// PathTrigger names the trigger's path, the top-level one, in a Place.
const PathTrigger = "trigger"

// ErrStepNotFound means the draft has no step with that id.
var ErrStepNotFound = errors.New("automations: step not found")

// PlaceError says why a step can't go, or move, where it was asked to.
type PlaceError struct {
	Message string
}

func (e *PlaceError) Error() string { return e.Message }

func placeErr(format string, args ...any) error {
	return &PlaceError{Message: fmt.Sprintf(format, args...)}
}

// Place says where a step goes. With After, it goes right after that step,
// on that step's path. With Path, it goes first on that path: PathTrigger,
// or an if/else's id and ":yes" or ":no". Adding with neither puts the
// step last on the trigger's path; a move needs one of them.
type Place struct {
	After string
	Path  string
}

// location is where a step is: its path's list, its index there, the
// path's name (as in Place.Path) and how many if/else steps hold the path.
type location struct {
	list  *[]*Step
	index int
	path  string
	depth int
}

// find looks a step up by id.
func (d *Definition) find(id string) (location, bool) {
	var found location
	ok := false
	var walk func(list *[]*Step, path string, depth int)
	walk = func(list *[]*Step, path string, depth int) {
		for i, s := range *list {
			if ok {
				return
			}
			if s.ID == id {
				found, ok = location{list: list, index: i, path: path, depth: depth}, true
				return
			}
			if s.Type == StepBranch {
				walk(&s.Yes, s.ID+":yes", depth+1)
				walk(&s.No, s.ID+":no", depth+1)
			}
		}
	}
	walk(&d.Steps, PathTrigger, 0)
	return found, ok
}

// Locate says where a step is: its path (as in Place.Path) and its index
// on it, counting from 0.
func (d *Definition) Locate(id string) (path string, index int, ok bool) {
	l, ok := d.find(id)
	return l.path, l.index, ok
}

// Find returns the step with that id.
func (d *Definition) Find(id string) (*Step, bool) {
	l, ok := d.find(id)
	if !ok {
		return nil, false
	}
	return (*l.list)[l.index], true
}

// pathList resolves a Place.Path to its list and depth.
func (d *Definition) pathList(path string) (*[]*Step, int, error) {
	if path == PathTrigger {
		return &d.Steps, 0, nil
	}
	id, side, ok := strings.Cut(path, ":")
	if !ok || (side != "yes" && side != "no") || !stepIDPattern.MatchString(id) {
		return nil, 0, placeErr("path %q isn't a path; it's %q, or an if/else's id and :yes or :no, like st_8k2m4q:yes", path, PathTrigger)
	}
	l, found := d.find(id)
	if !found {
		return nil, 0, placeErr("path %q names step %s, which this automation doesn't have", path, id)
	}
	s := (*l.list)[l.index]
	if s.Type != StepBranch {
		return nil, 0, placeErr("path %q names step %s, which is a %s step, not an if/else", path, id, s.Type)
	}
	if side == "yes" {
		return &s.Yes, l.depth + 1, nil
	}
	return &s.No, l.depth + 1, nil
}

// afterBranch is the error for a step put after an if/else.
func afterBranch(id string) error {
	return placeErr("step %s is an if/else, which is always the last step of its path; put the step on its yes or no path instead (path %s:yes or %s:no)", id, id, id)
}

// count is how many steps a path holds, counting those on if/else paths.
func count(steps []*Step) int {
	n := 0
	for _, s := range steps {
		n += 1 + count(s.Yes) + count(s.No)
	}
	return n
}

// givenID finds a step id in a new step, for the error that says ids are
// the server's to give.
func givenID(s *Step, path string) error {
	if s.ID != "" {
		return defErr(join(path, "id"), "is given by the server; leave it out")
	}
	for i, c := range s.Yes {
		if err := givenID(c, fmt.Sprintf("%s.yes[%d]", path, i)); err != nil {
			return err
		}
	}
	for i, c := range s.No {
		if err := givenID(c, fmt.Sprintf("%s.no[%d]", path, i)); err != nil {
			return err
		}
	}
	return nil
}

// AddStep reads a new step (with no id: the server gives ids) from raw and
// puts it at the place given. An if/else goes only at the end of a path,
// and nothing goes after one. The new step, and any on its if/else paths,
// get ids that aren't in used or the document. It returns the new step.
func (d *Definition) AddStep(raw json.RawMessage, at Place, used []string) (*Step, error) {
	var list *[]*Step
	var index, depth int
	switch {
	case at.After != "" && at.Path != "":
		return nil, placeErr("give after or path, not both")
	case at.After != "":
		l, ok := d.find(at.After)
		if !ok {
			return nil, placeErr("after names step %s, which this automation doesn't have", at.After)
		}
		if (*l.list)[l.index].Type == StepBranch {
			return nil, afterBranch(at.After)
		}
		list, index, depth = l.list, l.index+1, l.depth
	case at.Path != "":
		var err error
		if list, depth, err = d.pathList(at.Path); err != nil {
			return nil, err
		}
	default:
		list = &d.Steps
		index = len(d.Steps)
		if index > 0 && d.Steps[index-1].Type == StepBranch {
			return nil, placeErr("the trigger's path ends with the if/else %s, so nothing goes after it; give path %s:yes or %s:no, or after an earlier step",
				d.Steps[index-1].ID, d.Steps[index-1].ID, d.Steps[index-1].ID)
		}
	}
	p := &parser{ids: map[string]string{}}
	s, err := p.step(raw, "step", depth)
	if err != nil {
		return nil, err
	}
	if err := givenID(s, "step"); err != nil {
		return nil, err
	}
	if s.Type == StepBranch && index != len(*list) {
		return nil, placeErr("an if/else goes only at the end of a path, and this place has steps after it; add it after the path's last step, or move those steps onto its yes or no path afterwards")
	}
	if n := count(d.Steps) + p.count; n > MaxSteps {
		return nil, defErr("step", "would make %d steps; an automation has at most %d, counting those on if/else paths", n, MaxSteps)
	}
	*list = append((*list)[:index], append([]*Step{s}, (*list)[index:]...)...)
	d.AssignIDs(used)
	return s, nil
}

// UpdateStep sets the settings in fields (a JSON object of the step's
// fields, as the API shows the step) and leaves the rest. A step's id and
// type can't change, and an if/else's yes and no paths change one step at
// a time. It returns the step as it now is.
func (d *Definition) UpdateStep(id string, fields json.RawMessage) (*Step, error) {
	l, ok := d.find(id)
	if !ok {
		return nil, ErrStepNotFound
	}
	m, err := object(fields, "fields", "an object of the step's settings to change")
	if err != nil {
		return nil, err
	}
	if len(m) == 0 {
		return nil, defErr("fields", "names no setting to change")
	}
	for _, k := range []string{"id", "type"} {
		if _, ok := m[k]; ok {
			return nil, defErr(join("fields", k), "can't change; add a new step and remove this one instead")
		}
	}
	cur := (*l.list)[l.index]
	if cur.Type == StepBranch {
		for _, k := range []string{"yes", "no"} {
			if _, ok := m[k]; ok {
				return nil, defErr(join("fields", k), "can't be set here: add, move and remove the steps on an if/else's paths one at a time, or replace the whole definition")
			}
		}
	}
	raw, err := json.Marshal(cur)
	if err != nil {
		return nil, err
	}
	merged := map[string]json.RawMessage{}
	if err := json.Unmarshal(raw, &merged); err != nil {
		return nil, err
	}
	for k, v := range m {
		merged[k] = v
	}
	if raw, err = json.Marshal(merged); err != nil {
		return nil, err
	}
	p := &parser{ids: map[string]string{}}
	s, err := p.step(raw, "fields", l.depth)
	if err != nil {
		return nil, err
	}
	(*l.list)[l.index] = s
	return s, nil
}

// RemoveStep takes a step out of the draft, and an if/else's paths with
// it. It returns the ids of every step removed, the step's first.
func (d *Definition) RemoveStep(id string) ([]string, error) {
	l, ok := d.find(id)
	if !ok {
		return nil, ErrStepNotFound
	}
	s := (*l.list)[l.index]
	removed := (&Definition{Steps: []*Step{s}}).StepIDs()
	*l.list = append((*l.list)[:l.index], (*l.list)[l.index+1:]...)
	return removed, nil
}

// MoveStep moves a step, and an if/else's paths with it, along its own
// path: after another step on the path, or first on it (Path, which must
// be the step's own path). A step can't move to another path, and an
// if/else stays the last step of its path.
func (d *Definition) MoveStep(id string, at Place) error {
	l, ok := d.find(id)
	if !ok {
		return ErrStepNotFound
	}
	moving := (*l.list)[l.index]
	var target int
	switch {
	case at.After != "" && at.Path != "":
		return placeErr("give after or path, not both")
	case at.After == id:
		return placeErr("a step can't go after itself")
	case at.After != "":
		al, ok := d.find(at.After)
		if !ok {
			return placeErr("after names step %s, which this automation doesn't have", at.After)
		}
		if al.list != l.list {
			return placeErr("step %s is on path %s and step %s on path %s; a step moves only along its own path. To put it on another path, remove it and add it there",
				id, l.path, at.After, al.path)
		}
		if (*al.list)[al.index].Type == StepBranch {
			return afterBranch(at.After)
		}
		target = al.index + 1
	case at.Path != "":
		list, _, err := d.pathList(at.Path)
		if err != nil {
			return err
		}
		if list != l.list {
			return placeErr("step %s is on path %s, not %s; a step moves only along its own path. To put it on another path, remove it and add it there",
				id, l.path, at.Path)
		}
		target = 0
	default:
		return placeErr("say where it goes: after a step on its path, or path for first on it")
	}
	// Take it out, then put it back where it goes: past the place it left,
	// the indexes after it are one less.
	steps := append([]*Step{}, (*l.list)[:l.index]...)
	steps = append(steps, (*l.list)[l.index+1:]...)
	if target > l.index {
		target--
	}
	steps = append(steps[:target], append([]*Step{moving}, steps[target:]...)...)
	for i, s := range steps {
		if s.Type == StepBranch && i != len(steps)-1 {
			if s == moving {
				return placeErr("step %s is an if/else, which stays the last step of its path; move the other steps instead", id)
			}
			return afterBranch(s.ID)
		}
	}
	*l.list = steps
	return nil
}

// CheckIDs refuses a document that gives a step an id the automation once
// had for a step it no longer has (in retired), since a step id is never
// reused. Ids the document's draft or live version still has (keep) are
// fine, as are new ones.
func (d *Definition) CheckIDs(retired, keep []string) error {
	gone := map[string]bool{}
	for _, id := range retired {
		gone[id] = true
	}
	for _, id := range keep {
		delete(gone, id)
	}
	var err error
	var walk func(steps []*Step, path string)
	walk = func(steps []*Step, path string) {
		for i, s := range steps {
			if err != nil {
				return
			}
			sp := fmt.Sprintf("%s[%d]", path, i)
			if gone[s.ID] {
				err = defErr(join(sp, "id"), "%q was the id of a step this automation no longer has, and step ids aren't reused; leave it out to get a new one", s.ID)
				return
			}
			walk(s.Yes, join(sp, "yes"))
			walk(s.No, join(sp, "no"))
		}
	}
	walk(d.Steps, "steps")
	return err
}
