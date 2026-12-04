package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

var addedAutomations sync.Map // *testing.T -> automation id

// addedAutomation adds a tag and a draft automation named Welcome that
// starts when a contact gains it, and keeps the automation's id for
// automationPath.
func addedAutomation(t *testing.T, h http.Handler) {
	t.Helper()
	addedTag(t, h)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, bearer(withTag(http.MethodPost, "/v1/automations", `{"name":"Welcome","trigger":{"type":"tag_added","tag_id":"TAG"}}`))(t))
	if rec.Code != http.StatusCreated {
		t.Fatalf("add automation: %d %s", rec.Code, rec.Body)
	}
	var a struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &a); err != nil {
		t.Fatal(err)
	}
	addedAutomations.Store(t, a.ID)
	t.Cleanup(func() { addedAutomations.Delete(t) })
}

// activeAutomation is addedAutomation turned on, its draft published as
// version 1 (turning on is a later ticket, so it's done in the database).
func activeAutomation(t *testing.T, h http.Handler) {
	t.Helper()
	addedAutomation(t, h)
	id, _ := addedAutomations.Load(t)
	db, _ := testDBs.Load(t)
	if _, err := db.(*pgxpool.Pool).Exec(t.Context(), `
		WITH v AS (INSERT INTO automation_versions (automation_id, version, definition, published_at) SELECT id, 1, draft, now() FROM automations WHERE id = $1)
		UPDATE automations SET status = 'active', live_version = 1, activated_at = now() WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
}

// automationPath is a request to /v1/automations/{the test's automation},
// or to one that doesn't exist when the test added none. TAG in body
// becomes the test's tag.
func automationPath(method, body string) func(*testing.T) *http.Request {
	return func(t *testing.T) *http.Request {
		id := "00000000-0000-4000-8000-000000000000"
		if v, ok := addedAutomations.Load(t); ok {
			id = v.(string)
		}
		if body != "" {
			return withTag(method, "/v1/automations/"+id, body)(t)
		}
		return httptest.NewRequest(method, "/v1/automations/"+id, nil)
	}
}

func TestAutomationsFlow(t *testing.T) {
	s := draftKey(authServer)(t)
	h := s.Handler()
	do := func(req func(*testing.T) *http.Request) (int, map[string]any) {
		t.Helper()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, bearer(req)(t))
		var body map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		return rec.Code, body
	}
	errOf := func(body map[string]any) (code, msg string, details map[string]any) {
		e, _ := body["error"].(map[string]any)
		code, _ = e["code"].(string)
		msg, _ = e["message"].(string)
		details, _ = e["details"].(map[string]any)
		return
	}
	problems := func(a map[string]any) string {
		var out []string
		for _, p := range a["problems"].([]any) {
			p := p.(map[string]any)
			id := "trigger"
			if s, ok := p["step_id"].(string); ok {
				id = s
			}
			out = append(out, id+":"+p["code"].(string))
		}
		return strings.Join(out, " ")
	}
	addedTag(t, h)
	tag, _ := addedTags.Load(t)

	// A draft with only a name says it needs a trigger.
	code, welcome := do(jsonRequest(http.MethodPost, "/v1/automations", `{"name":"Welcome"}`))
	if code != http.StatusCreated || welcome["status"] != "draft" || welcome["draft_version"] != 1.0 || welcome["live"] != nil ||
		welcome["live_version"] != nil || welcome["activated_at"] != nil || problems(welcome) != "trigger:no_trigger" {
		t.Fatalf("create: %d %v", code, welcome)
	}
	if d := welcome["draft"].(map[string]any); d["trigger"] != nil || d["reentry"] != false || len(d["steps"].([]any)) != 0 {
		t.Errorf("draft: %v", d)
	}
	path := "/v1/automations/" + welcome["id"].(string)
	if code, b := do(jsonRequest(http.MethodPost, "/v1/automations", `{"name":"WELCOME"}`)); code != http.StatusConflict {
		t.Errorf("same name: %d %v", code, b)
	} else if c, _, _ := errOf(b); c != "automation_exists" {
		t.Errorf("same name code: %s", c)
	}

	// A tag trigger without its tag yet is a gap; with it, the draft is
	// complete.
	code, b := do(jsonRequest(http.MethodPatch, path, `{"trigger":{"type":"tag_added"}}`))
	if code != http.StatusOK || problems(b) != "trigger:missing_tag" || b["draft_version"] != 2.0 {
		t.Errorf("tag trigger without a tag: %d %v", code, b)
	}
	code, b = do(withTag(http.MethodPatch, path, `{"trigger":{"type":"tag_added","tag_id":"TAG"},"reentry":true}`))
	if code != http.StatusOK || problems(b) != "" || b["draft_version"] != 3.0 {
		t.Fatalf("set trigger: %d %v", code, b)
	}
	if tr := b["draft"].(map[string]any)["trigger"].(map[string]any); tr["type"] != "tag_added" || tr["tag_id"] != tag || b["draft"].(map[string]any)["reentry"] != true {
		t.Errorf("trigger: %v", b["draft"])
	}

	// Malformed triggers are refused with the shared error shape and the
	// place.
	for body, wantPath := range map[string]string{
		`{"trigger":"tag_added"}`:                                          "trigger",
		`{"trigger":{"type":"opened"}}`:                                    "trigger.type",
		`{"trigger":{"type":"signed_up","tag_id":"` + tag.(string) + `"}}`: "trigger.tag_id",
		`{"trigger":{"type":"tag_added","tag_id":"vip"}}`:                  "trigger.tag_id",
		`{"reentry":"yes"}`:                                                "reentry",
		`{"reentry":null}`:                                                 "reentry",
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, bearer(jsonRequest(http.MethodPatch, path, body))(t))
		if rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s: %d %s", body, rec.Code, rec.Body)
			continue
		}
		var eb ErrorBody
		_ = json.Unmarshal(rec.Body.Bytes(), &eb)
		if eb.Error.Code != "invalid_definition" || eb.Error.Details["path"] != wantPath || eb.Error.Hint == "" {
			t.Errorf("%s: %+v", body, eb.Error)
		}
	}
	if code, b := do(jsonRequest(http.MethodPost, "/v1/automations", `{"name":"Bad","trigger":{"type":"tag_added","form_id":null}}`)); code != http.StatusUnprocessableEntity {
		t.Errorf("malformed trigger on create: %d %v", code, b)
	}
	if code, b := do(jsonRequest(http.MethodPatch, path, `{"trigger":{"type":"tag_removed","tag_id":"00000000-0000-4000-8000-000000000000"}}`)); code != http.StatusUnprocessableEntity {
		t.Errorf("unknown tag: %d %v", code, b)
	} else if c, _, d := errOf(b); c != "unknown_tag" || d["field"] != "trigger.tag_id" {
		t.Errorf("unknown tag: %v", b)
	}
	if code, b := do(jsonRequest(http.MethodPost, "/v1/automations", `{"name":"Signups","trigger":{"type":"signed_up","form_id":"00000000-0000-4000-8000-000000000000"}}`)); code != http.StatusUnprocessableEntity {
		t.Errorf("unknown form: %d %v", code, b)
	} else if c, _, _ := errOf(b); c != "unknown_form" {
		t.Errorf("unknown form: %v", b)
	}
	if code, b := do(jsonRequest(http.MethodPatch, path, `{}`)); code != http.StatusBadRequest {
		t.Errorf("empty update: %d %v", code, b)
	} else if c, _, _ := errOf(b); c != "empty_update" {
		t.Errorf("empty update: %v", b)
	}
	if code, b := do(jsonRequest(http.MethodPatch, path, `{"name":" "}`)); code != http.StatusUnprocessableEntity {
		t.Errorf("blank name: %d %v", code, b)
	} else if c, _, _ := errOf(b); c != "invalid_automation_name" {
		t.Errorf("blank name: %v", b)
	}

	// A rename doesn't count a draft version.
	code, b = do(jsonRequest(http.MethodPatch, path, `{"name":"Welcome series"}`))
	if code != http.StatusOK || b["name"] != "Welcome series" || b["draft_version"] != 3.0 {
		t.Errorf("rename: %d %v", code, b)
	}
	code, b = do(request(http.MethodGet, path))
	if code != http.StatusOK || b["name"] != "Welcome series" || b["draft"].(map[string]any)["reentry"] != true {
		t.Errorf("get: %d %v", code, b)
	}

	// A draft with steps (only the database can hold one until the step
	// endpoints, MG-136) reports each gap on its step.
	db, _ := testDBs.Load(t)
	if _, err := db.(*pgxpool.Pool).Exec(t.Context(), `UPDATE automations SET draft = jsonb_set(draft, '{steps}', $2::text::jsonb) WHERE id = $1`,
		welcome["id"], `[{"id":"st_aaaaaa","type":"send_email","email_id":null,"tracking":true},{"id":"st_bbbbbb","type":"wait","amount":2,"unit":"days"},
			{"id":"st_cccccc","type":"branch","condition":{"type":"opened","step_id":"st_aaaaaa"},"yes":[{"id":"st_dddddd","type":"add_tag","tag_id":null}],"no":[]}]`); err != nil {
		t.Fatal(err)
	}
	code, b = do(request(http.MethodGet, path))
	if code != http.StatusOK || problems(b) != "st_aaaaaa:missing_email st_dddddd:missing_tag" {
		t.Errorf("get incomplete: %d %v", code, b)
	}
	if steps := b["draft"].(map[string]any)["steps"].([]any); len(steps) != 3 || steps[2].(map[string]any)["no"] == nil {
		t.Errorf("steps: %v", steps)
	}
	// A trigger change keeps the steps.
	code, b = do(jsonRequest(http.MethodPatch, path, `{"trigger":{"type":"signed_up"}}`))
	if code != http.StatusOK || len(b["draft"].(map[string]any)["steps"].([]any)) != 3 {
		t.Errorf("trigger change: %d %v", code, b)
	}

	code, list := do(request(http.MethodGet, "/v1/automations"))
	if data := list["data"].([]any); code != http.StatusOK || len(data) != 1 || data[0].(map[string]any)["name"] != "Welcome series" {
		t.Errorf("list: %d %v", code, list)
	}
	if code, list := do(request(http.MethodGet, "/v1/automations?name=welcome%20SERIES")); code != http.StatusOK || len(list["data"].([]any)) != 1 {
		t.Errorf("list by name: %d %v", code, list)
	}
	if code, list := do(request(http.MethodGet, "/v1/automations?name=nope")); code != http.StatusOK || len(list["data"].([]any)) != 0 {
		t.Errorf("list by another name: %d %v", code, list)
	}

	if code, _ := do(request(http.MethodDelete, path)); code != http.StatusNoContent {
		t.Errorf("delete: %d", code)
	}
	if code, _ := do(request(http.MethodGet, path)); code != http.StatusNotFound {
		t.Errorf("get after delete: %d", code)
	}

	// The plan says how many automations the account may have, and the
	// next one past it is refused, naming the limit.
	_, p := do(request(http.MethodGet, "/v1/plan"))
	limit, _ := p["automation_limit"].(float64)
	if limit != 20 {
		t.Fatalf("automation_limit = %v, want 20", p["automation_limit"])
	}
	for i := range int(limit) {
		if code, b := do(jsonRequest(http.MethodPost, "/v1/automations", fmt.Sprintf(`{"name":"Automation %d"}`, i))); code != http.StatusCreated {
			t.Fatalf("automation %d: %d %v", i, code, b)
		}
	}
	code, b = do(jsonRequest(http.MethodPost, "/v1/automations", `{"name":"One more"}`))
	if c, msg, d := errOf(b); code != http.StatusConflict || c != "automation_limit" || !strings.Contains(msg, "20") || d["limit"] != 20.0 || d["count"] != 20.0 {
		t.Errorf("past the limit: %d %v", code, b)
	}
	// Pages follow the name order.
	code, b = do(request(http.MethodGet, "/v1/automations?limit=15"))
	if code != http.StatusOK || len(b["data"].([]any)) != 15 || b["next_cursor"] == nil {
		t.Fatalf("first page: %d %v", code, b)
	}
	code, b = do(request(http.MethodGet, "/v1/automations?limit=15&cursor="+b["next_cursor"].(string)))
	if code != http.StatusOK || len(b["data"].([]any)) != 5 || b["next_cursor"] != nil {
		t.Errorf("second page: %d %v", code, b)
	}
}

// An active automation can't be deleted; its live version shows.
func TestAutomationActive(t *testing.T) {
	s := fullKey(authServer)(t)
	h := s.Handler()
	activeAutomation(t, h)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, bearer(automationPath(http.MethodGet, ""))(t))
	var a struct {
		Status      string          `json:"status"`
		Live        json.RawMessage `json:"live"`
		LiveVersion *int            `json:"live_version"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &a); err != nil || a.Status != "active" || a.LiveVersion == nil || *a.LiveVersion != 1 ||
		!strings.Contains(string(a.Live), `"tag_added"`) {
		t.Errorf("get active: %s", rec.Body)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, bearer(automationPath(http.MethodDelete, ""))(t))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "automation_active") {
		t.Errorf("delete active: %d %s", rec.Code, rec.Body)
	}
}
