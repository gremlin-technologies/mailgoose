package cli

import (
	"strings"
	"testing"
)

// MG-135: automations round trip through the real API, by name.
func TestAutomationCommands(t *testing.T) {
	h := liveAPI(t)
	must := func(args ...string) string {
		t.Helper()
		if code := h.run(args...); code != ExitOK {
			t.Fatalf("%v: exit %d %s", args, code, h.errOut)
		}
		return h.out.String()
	}
	must("tags", "create", "vip")
	must("tags", "list", "--json")
	tagID := h.jsonOut(t)["data"].([]any)[0].(map[string]any)["id"].(string)

	if out := must("automation", "create", "Welcome", "--trigger", "tag_added", "--tag", "vip"); !strings.Contains(out, `Created the draft automation "Welcome"`) {
		t.Errorf("create: %q", out)
	}
	must("automations", "get", "welcome", "--json")
	a := h.jsonOut(t)
	if tr := a["draft"].(map[string]any)["trigger"].(map[string]any); tr["type"] != "tag_added" || tr["tag_id"] != tagID || a["status"] != "draft" {
		t.Errorf("get --json: %v", a)
	}
	if out := must("automation", "get", "Welcome"); !strings.Contains(out, "Trigger: a contact gains tag "+tagID) || !strings.Contains(out, "Status: draft") ||
		!strings.Contains(out, "go through it once") || strings.Contains(out, "To fix") {
		t.Errorf("get: %q", out)
	}

	// A signup trigger for any form, then a form that isn't the account's.
	if out := must("automation", "trigger", "Welcome", "signed_up"); !strings.Contains(out, "signs up through any form") {
		t.Errorf("trigger: %q", out)
	}
	if code := h.run("automation", "trigger", "Welcome", "signed_up", "--form", "00000000-0000-4000-8000-000000000000"); code == ExitOK ||
		!strings.Contains(h.errOut.String(), "No signup form") {
		t.Errorf("unknown form: exit %d %s", code, h.errOut)
	}
	if code := h.run("automation", "trigger", "Welcome", "tag_added"); code != ExitUsage {
		t.Errorf("tag trigger without --tag: exit %d", code)
	}
	if code := h.run("automation", "trigger", "Welcome", "signed_up", "--tag", "vip"); code != ExitUsage {
		t.Errorf("signup trigger with --tag: exit %d", code)
	}
	if code := h.run("automation", "trigger", "Welcome", "opened"); code != ExitUsage {
		t.Errorf("unknown trigger: exit %d", code)
	}
	must("automation", "trigger", "Welcome", "tag_removed", "--tag", "vip", "--json")
	if tr := h.jsonOut(t)["draft"].(map[string]any)["trigger"].(map[string]any); tr["type"] != "tag_removed" {
		t.Errorf("trigger --json: %v", tr)
	}

	if out := must("automation", "update", "Welcome", "--reentry"); !strings.Contains(out, "more than once") {
		t.Errorf("update: %q", out)
	}
	must("automation", "update", "Welcome", "--reentry=false", "--json")
	if v := h.jsonOut(t); v["draft"].(map[string]any)["reentry"] != false || v["draft_version"] != 5.0 {
		t.Errorf("update --json: %v", v)
	}
	if code := h.run("automation", "update", "Welcome"); code != ExitUsage {
		t.Errorf("update with nothing to change: exit %d", code)
	}

	if out := must("automation", "rename", "welcome", "Welcome series"); !strings.Contains(out, `"Welcome series"`) {
		t.Errorf("rename: %q", out)
	}
	if code := h.run("automation", "create", "Welcome series", "--trigger", "signed_up"); code == ExitOK ||
		!strings.Contains(h.errOut.String(), "already has an automation") {
		t.Errorf("same name: exit %d %s", code, h.errOut)
	}
	if code := h.run("automation", "create", "No trigger"); code != ExitUsage {
		t.Errorf("create without --trigger: exit %d", code)
	}
	must("automation", "create", "Signups", "--trigger", "signed_up", "--reentry", "--json")
	if v := h.jsonOut(t); v["draft"].(map[string]any)["reentry"] != true || len(v["problems"].([]any)) != 0 {
		t.Errorf("create --json: %v", v)
	}

	out := must("automation", "list")
	if !strings.Contains(out, "Signups") || !strings.Contains(out, "Welcome series") || !strings.Contains(out, "loses tag") {
		t.Errorf("list: %q", out)
	}
	must("automation", "list", "--json")
	if v := h.jsonOut(t); len(v["data"].([]any)) != 2 {
		t.Errorf("list --json: %v", v)
	}

	if code := h.run("automation", "delete", "Signups"); code != ExitUsage {
		t.Errorf("delete without --yes: exit %d", code)
	}
	must("automation", "delete", "Signups", "--yes", "--json")
	if v := h.jsonOut(t); v["deleted"] != true {
		t.Errorf("delete --json: %v", v)
	}
	if code := h.run("automation", "get", "Signups"); code != ExitNotFound {
		t.Errorf("get after delete: exit %d", code)
	}
}

// MG-136: steps are added, changed, moved and removed one at a time, and a
// draft exports and imports unchanged.
func TestAutomationStepCommands(t *testing.T) {
	h := liveAPI(t)
	must := func(args ...string) string {
		t.Helper()
		if code := h.run(args...); code != ExitOK {
			t.Fatalf("%v: exit %d %s", args, code, h.errOut)
		}
		return h.out.String()
	}
	h.app.Stdin = strings.NewReader(springDoc)
	must("email", "create", "--name", "Spring", "--file", "-", "--json")
	emailID := h.jsonOut(t)["id"].(string)
	must("tags", "create", "engaged")
	must("fields", "create", "Plan")
	must("automation", "create", "Welcome", "--trigger", "signed_up")

	must("automation", "step", "add", "Welcome", "send_email", "--email", emailID, "--json")
	ch := h.jsonOut(t)
	send := ch["step"].(map[string]any)["id"].(string)
	if ch["path"] != "trigger" || ch["index"] != 0.0 || ch["automation"].(map[string]any)["draft_version"] != 2.0 {
		t.Errorf("add --json: %v", ch)
	}
	if out := must("automation", "step", "add", "Welcome", "wait", "--amount", "2"); !strings.Contains(out, "wait 2 days") ||
		!strings.Contains(out, "step 2 on the trigger's path") {
		t.Errorf("add wait: %q", out)
	}
	must("automation", "step", "add", "Welcome", "branch", "--condition", "opened", "--step", send, "--json")
	branch := h.jsonOut(t)["step"].(map[string]any)["id"].(string)
	must("automation", "step", "add", "Welcome", "add_tag", "--tag", "engaged", "--path", branch+":yes", "--json")
	tagStep := h.jsonOut(t)["step"].(map[string]any)["id"].(string)
	if out := must("automation", "step", "add", "Welcome", "branch", "--condition", "field_equals", "--field", "Plan",
		"--path", branch+":no"); !strings.Contains(out, "To fix") {
		t.Errorf("incomplete if/else lists what to fix: %q", out)
	}
	// Nothing goes after an if/else, nor with no place once the path ends in one.
	if code := h.run("automation", "step", "add", "Welcome", "wait", "--amount", "1"); code == ExitOK ||
		!strings.Contains(h.errOut.String(), "invalid_position") && !strings.Contains(h.errOut.String(), "if/else") {
		t.Errorf("add after an if/else: exit %d %s", code, h.errOut)
	}
	for _, args := range [][]string{
		{"automation", "step", "add", "Welcome", "jump"},
		{"automation", "step", "add", "Welcome", "wait", "--tag", "engaged"},
		{"automation", "step", "add", "Welcome", "branch", "--tag", "engaged"},
		{"automation", "step", "add", "Welcome", "branch", "--condition", "opened", "--field", "Plan"},
		{"automation", "step", "add", "Welcome", "wait", "--after", send, "--path", "trigger"},
		{"automation", "step", "add", "Welcome", "wait", "--path", "nowhere"},
		{"automation", "step", "add", "Welcome", "wait", "--data", "[1]"},
		{"automation", "step", "update", "Welcome", "nope", "--amount", "1"},
		{"automation", "step", "move", "Welcome", send},
	} {
		if code := h.run(args...); code != ExitUsage {
			t.Errorf("%v: exit %d %s", args, code, h.errOut)
		}
	}

	out := must("automation", "get", "Welcome")
	for _, want := range []string{"1. " + send + "  send email " + emailID, "2. st_", "wait 2 days", "3. " + branch + "  if it opened the email of " + send,
		"yes (" + branch + ":yes):", "1. " + tagStep + "  add tag "} {
		if !strings.Contains(out, want) {
			t.Errorf("get lacks %q: %q", want, out)
		}
	}
	must("email", "get", emailID)
	if !strings.Contains(h.out.String(), `Automations:  "Welcome"`) {
		t.Errorf("email get: %q", h.out)
	}

	if out := must("automation", "step", "update", "Welcome", send, "--tracking=false"); !strings.Contains(out, "tracking off") {
		t.Errorf("update: %q", out)
	}
	if code := h.run("automation", "step", "update", "Welcome", send); code != ExitUsage {
		t.Errorf("update with nothing: exit %d", code)
	}
	if code := h.run("automation", "step", "update", "Welcome", "st_zzzzzz", "--amount", "1"); code != ExitNotFound {
		t.Errorf("update of no step: exit %d %s", code, h.errOut)
	}
	// A stale --draft-version is refused.
	if code := h.run("automation", "step", "update", "Welcome", send, "--tracking", "--draft-version", "1"); code == ExitOK ||
		!strings.Contains(h.errOut.String(), "changed since") {
		t.Errorf("stale version: exit %d %s", code, h.errOut)
	}

	if out := must("automation", "step", "move", "Welcome", send, "--path", "trigger"); !strings.Contains(out, "step 1") {
		t.Errorf("move in place: %q", out)
	}
	must("automation", "get", "Welcome", "--json")
	wait := h.jsonOut(t)["draft"].(map[string]any)["steps"].([]any)[1].(map[string]any)["id"].(string)
	if out := must("automation", "step", "move", "Welcome", send, "--after", wait); !strings.Contains(out, "step 2 on the trigger's path") {
		t.Errorf("move: %q", out)
	}
	if code := h.run("automation", "step", "move", "Welcome", tagStep, "--path", "trigger"); code == ExitOK {
		t.Errorf("move across a branch: exit %d", code)
	}

	// Export, then import into another automation and back into this one.
	exported := must("automation", "export", "Welcome")
	must("automation", "get", "Welcome", "--json")
	version := h.jsonOut(t)["draft_version"]
	h.app.Stdin = strings.NewReader(exported)
	if out := must("automation", "import", "Welcome", "--file", "-"); !strings.Contains(out, "nothing changed") {
		t.Errorf("import unchanged: %q", out)
	}
	must("automation", "export", "Welcome", "--json")
	if v := h.jsonOut(t); v["draft_version"] != version {
		t.Errorf("export --json after a no-op import: %v (was %v)", v, version)
	}
	if again := must("automation", "export", "Welcome"); again != exported {
		t.Errorf("round trip:\n%s\n%s", exported, again)
	}
	must("automation", "create", "Copy", "--trigger", "signed_up")
	h.app.Stdin = strings.NewReader(exported)
	if out := must("automation", "import", "Copy", "--file", "-"); !strings.Contains(out, "Imported the definition into Copy") {
		t.Errorf("import: %q", out)
	}
	if code := h.run("automation", "import", "Copy"); code != ExitUsage {
		t.Errorf("import without --file: exit %d", code)
	}
	// An automation get --json is taken too, by its draft.
	must("automation", "get", "Copy", "--json")
	h.app.Stdin = strings.NewReader(h.out.String())
	must("automation", "import", "Copy", "--file", "-", "--json")
	if v := h.jsonOut(t); v["name"] != "Copy" {
		t.Errorf("import --json: %v", v)
	}

	// The email can't go while automations send it.
	if code := h.run("email", "delete", emailID, "--yes"); code == ExitOK || !strings.Contains(h.errOut.String(), "email_in_use") &&
		!strings.Contains(h.errOut.String(), "can't be deleted") {
		t.Errorf("delete in use: exit %d %s", code, h.errOut)
	}

	if out := must("automation", "step", "remove", "Welcome", branch); !strings.Contains(out, "and the 2 steps on its paths") {
		t.Errorf("remove: %q", out)
	}
	must("automation", "step", "rm", "Welcome", send, "--json")
	if v := h.jsonOut(t); len(v["removed_step_ids"].([]any)) != 1 {
		t.Errorf("remove --json: %v", v)
	}
}
