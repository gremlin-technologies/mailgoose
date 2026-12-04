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
