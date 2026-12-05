package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gremlin-technologies/mailgoose/internal/forms"
)

var addedForms sync.Map // *testing.T -> form id

// formLayoutBody is a form with every block type that needs nothing of the
// account's: content blocks, names and the button.
const formLayoutBody = `{"name":"Layout","width":560,"blocks":[
	{"type":"heading","text":"Join us","level":2},
	{"type":"text","text":"Fresh **bread** news."},
	{"type":"image","src":"https://img.example/loaf.png","alt":"A loaf"},
	{"type":"email","placeholder":"you@example.com"},
	{"type":"first_name","required":true},
	{"type":"last_name","label":"Surname"},
	{"type":"consent","text":"I agree to the [privacy policy](https://bakery.example/privacy)."},
	{"type":"divider"},
	{"type":"spacer","height":12},
	{"type":"button","text":"Count me in","align":"center"}]}`

// addedForm creates a form through h with the test's key and keeps its id
// for formPath.
func addedForm(t *testing.T, h http.Handler) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, bearer(jsonRequest(http.MethodPost, "/v1/forms", `{"name":"Footer"}`))(t))
	if rec.Code != http.StatusCreated {
		t.Fatalf("add form: %d %s", rec.Code, rec.Body)
	}
	var f struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &f); err != nil {
		t.Fatal(err)
	}
	addedForms.Store(t, f.ID)
	t.Cleanup(func() { addedForms.Delete(t) })
}

// formPath is a request to /v1/forms/{the test's form}{suffix}, or to one
// that doesn't exist when the test added none.
func formPath(method, suffix, body string) func(*testing.T) *http.Request {
	return func(t *testing.T) *http.Request {
		id := noSuchID
		if v, ok := addedForms.Load(t); ok {
			id = v.(string)
		}
		if body != "" {
			return jsonRequest(method, "/v1/forms/"+id+suffix, body)(t)
		}
		return httptest.NewRequest(method, "/v1/forms/"+id+suffix, nil)
	}
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %s: %v", rec.Body, err)
	}
	return v
}

type formOut struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Fields []struct {
		Name     string `json:"name"`
		Label    string `json:"label"`
		Required bool   `json:"required"`
	} `json:"fields"`
	Tags []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"tags"`
	ButtonText     string  `json:"button_text"`
	SuccessMessage string  `json:"success_message"`
	RedirectURL    *string `json:"redirect_url"`
	DoubleOptIn    bool    `json:"double_opt_in"`
}

func TestForms(t *testing.T) {
	srv := fullKey(authServer)(t)
	srv.WebURL = "https://app.mailgoose.example"
	at := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	srv.Now = func() time.Time { return at }
	h := srv.Handler()
	do := func(req *http.Request) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	rec := do(bearer(jsonRequest(http.MethodPost, "/v1/tags", `{"name":"Newsletter"}`))(t))
	if rec.Code != http.StatusCreated {
		t.Fatalf("tag: %d %s", rec.Code, rec.Body)
	}
	tag := decode[struct {
		ID string `json:"id"`
	}](t, rec)

	// Email needn't say it's required; the defaults fill in the rest.
	rec = do(bearer(jsonRequest(http.MethodPost, "/v1/forms",
		`{"name":"Footer","fields":[{"name":"email"},{"name":"first_name","label":"Your name"}],"tag_ids":["`+tag.ID+`"]}`))(t))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	f := decode[formOut](t, rec)
	if len(f.Fields) != 2 || !f.Fields[0].Required || f.Fields[0].Label != "Email" || f.Fields[1].Label != "Your name" ||
		f.Fields[1].Required || !f.DoubleOptIn || f.ButtonText != forms.DefaultButtonText ||
		f.SuccessMessage != forms.DefaultSuccessConfirm || f.RedirectURL != nil || len(f.Tags) != 1 || f.Tags[0].Name != "Newsletter" {
		t.Errorf("created %+v", f)
	}

	rec = do(bearer(jsonRequest(http.MethodPatch, "/v1/forms/"+f.ID,
		`{"redirect_url":"https://bakery.example/thanks","double_opt_in":false,"tag_ids":[]}`))(t))
	u := decode[formOut](t, rec)
	if rec.Code != http.StatusOK || u.Name != "Footer" || u.RedirectURL == nil || u.DoubleOptIn || len(u.Tags) != 0 {
		t.Errorf("update: %d %+v", rec.Code, u)
	}

	// Each refusal names the part that's wrong.
	for body, want := range map[string]string{
		`{"redirect_url":"http://bakery.example"}`:                     "redirect_url",
		`{"fields":[{"name":"first_name"}]}`:                           "fields",
		`{"fields":[{"name":"email","required":false}]}`:               "fields[0].required",
		`{"button_text":""}`:                                           "button_text",
		`{"fields":[{"name":"email"},{"name":"email"}]}`:               "fields[1].name",
		`{"fields":[{"name":"email"},{"name":"phone"}]}`:               "", // the schema refuses it
		`{"tag_ids":["` + noSuchID + `"]}`:                             "unknown_tag",
		`{"name":"` + strings.Repeat("x", forms.MaxNameChars+1) + `"}`: "name",
	} {
		rec := do(bearer(jsonRequest(http.MethodPatch, "/v1/forms/"+f.ID, body))(t))
		var e struct {
			Error struct {
				Code    string         `json:"code"`
				Details map[string]any `json:"details"`
			} `json:"error"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &e)
		switch want {
		case "":
			if rec.Code != http.StatusUnprocessableEntity && rec.Code != http.StatusBadRequest {
				t.Errorf("%s: %d %s", body, rec.Code, rec.Body)
			}
		case "unknown_tag":
			if rec.Code != http.StatusUnprocessableEntity || e.Error.Code != "unknown_tag" {
				t.Errorf("%s: %d %s", body, rec.Code, rec.Body)
			}
		default:
			if rec.Code != http.StatusUnprocessableEntity || e.Error.Code != "invalid_form" || e.Error.Details["field"] != want {
				t.Errorf("%s: %d %s", body, rec.Code, rec.Body)
			}
		}
	}

	rec = do(bearer(request(http.MethodGet, "/v1/forms/"+f.ID+"/embed"))(t))
	if rec.Code != http.StatusOK {
		t.Fatalf("embed: %d %s", rec.Code, rec.Body)
	}
	e := decode[struct {
		ActionURL string `json:"action_url"`
		HTML      string `json:"html"`
		Script    string `json:"script"`
	}](t, rec)
	if e.ActionURL != "https://app.mailgoose.example/f/"+f.ID || !strings.Contains(e.HTML, `action="`+e.ActionURL+`"`) ||
		!strings.Contains(e.HTML, `value="`+formStamp(at)) || !strings.Contains(e.Script, "<script>") {
		t.Errorf("embed %+v", e)
	}

	rec = do(bearer(request(http.MethodGet, "/v1/forms"))(t))
	list := decode[struct {
		Data []formOut `json:"data"`
	}](t, rec)
	if rec.Code != http.StatusOK || len(list.Data) != 1 || list.Data[0].ID != f.ID {
		t.Errorf("list: %d %s", rec.Code, rec.Body)
	}
	if rec := do(bearer(request(http.MethodGet, "/v1/forms?cursor=nope"))(t)); rec.Code != http.StatusBadRequest {
		t.Errorf("bad cursor: %d", rec.Code)
	}
}

// formStamp is the start of a stamp made at t: its unix seconds.
func formStamp(t time.Time) string {
	return strings.Split(forms.Stamp([]byte("k"), "f", t), ".")[0] + "."
}

func TestFormsPaging(t *testing.T) {
	h := fullKey(authServer)(t).Handler()
	for _, n := range []string{"A", "B", "C"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, bearer(jsonRequest(http.MethodPost, "/v1/forms", `{"name":"`+n+`"}`))(t))
		if rec.Code != http.StatusCreated {
			t.Fatal(rec.Body)
		}
	}
	var names []string
	cursor := ""
	for i := 0; i < 5; i++ {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, bearer(request(http.MethodGet, "/v1/forms?limit=2"+cursor))(t))
		page := decode[struct {
			Data       []formOut `json:"data"`
			NextCursor *string   `json:"next_cursor"`
		}](t, rec)
		for _, f := range page.Data {
			names = append(names, f.Name)
		}
		if page.NextCursor == nil {
			break
		}
		cursor = "&cursor=" + url.QueryEscape(*page.NextCursor)
	}
	if strings.Join(names, "") != "CBA" {
		t.Errorf("pages gave %v", names)
	}
}

// TestFormLayouts: a form's layout as blocks through the API (MG-149):
// refusals name the block, a stale version is a 409, fields keep custom
// blocks, a field a form uses can't be deleted, and a deleted tag leaves
// the form a problem.
func TestFormLayouts(t *testing.T) {
	h := fullKey(authServer)(t).Handler()
	do := func(method, path, body string) (*httptest.ResponseRecorder, map[string]any) {
		var req *http.Request
		if body == "" {
			req = bearer(request(method, path))(t)
		} else {
			req = bearer(jsonRequest(method, path, body))(t)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec, out
	}
	errOf := func(out map[string]any) (string, map[string]any) {
		e, _ := out["error"].(map[string]any)
		d, _ := e["details"].(map[string]any)
		code, _ := e["code"].(string)
		return code, d
	}
	_, field := do(http.MethodPost, "/v1/contact-fields", `{"name":"Company"}`)
	_, tag := do(http.MethodPost, "/v1/tags", `{"name":"Bread"}`)

	rec, f := do(http.MethodPost, "/v1/forms", `{"name":"Interests","blocks":[
		{"type":"heading","text":"Join us"},
		{"type":"email"},
		{"type":"field","key":"company","input":"dropdown","options":["Small","Large"],"required":true},
		{"type":"tag_choices","choices":[{"tag_id":"`+tag["id"].(string)+`"}]},
		{"type":"button"}]}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	id := f["id"].(string)
	blocks := f["blocks"].([]any)
	if len(blocks) != 5 || f["version"] != 1.0 || f["width"] != 420.0 || f["button_text"] != "Subscribe" || len(f["fields"].([]any)) != 1 {
		t.Fatalf("created %v", f)
	}
	if b := blocks[2].(map[string]any); b["label"] != "Company" || b["id"] == "" {
		t.Errorf("field block %v", b)
	}
	if c := blocks[3].(map[string]any)["choices"].([]any)[0].(map[string]any); c["label"] != "Bread" {
		t.Errorf("tag choice %v", c)
	}

	// Refusals name the block and its part.
	for body, want := range map[string][2]string{
		`{"blocks":[{"type":"email"},{"type":"field","key":"company","input":"dropdown"},{"type":"button"}]}`:              {"invalid_form", "blocks[1].options"},
		`{"blocks":[{"type":"button"},{"type":"email"}]}`:                                                                  {"invalid_form", "blocks[0]"},
		`{"blocks":[{"type":"email"},{"type":"field","key":"phone"},{"type":"button"}]}`:                                   {"unknown_field", "blocks[1].key"},
		`{"blocks":[{"type":"email"},{"type":"tag_choices","choices":[{"tag_id":"` + noSuchID + `"}]},{"type":"button"}]}`: {"unknown_tag", "blocks[1].choices[0].tag_id"},
		`{"width":900}`: {"invalid_form", "width"},
	} {
		rec, out := do(http.MethodPatch, "/v1/forms/"+id, body)
		code, d := errOf(out)
		if rec.Code != http.StatusUnprocessableEntity || code != want[0] || d["field"] != want[1] {
			t.Errorf("%s: %d %s", body, rec.Code, rec.Body)
		}
	}

	// A stale version changes nothing; no version saves.
	rec, out := do(http.MethodPatch, "/v1/forms/"+id, `{"name":"Stale","version":0}`)
	if code, d := errOf(out); rec.Code != http.StatusConflict || code != "form_changed" || d["current_version"] != 1.0 {
		t.Errorf("stale: %d %s", rec.Code, rec.Body)
	}
	rec, u := do(http.MethodPatch, "/v1/forms/"+id, `{"name":"Renamed","version":1}`)
	if rec.Code != http.StatusOK || u["version"] != 2.0 {
		t.Errorf("current version: %d %s", rec.Code, rec.Body)
	}
	rec, u = do(http.MethodPatch, "/v1/forms/"+id, `{"width":600}`)
	if rec.Code != http.StatusOK || u["version"] != 3.0 || u["width"] != 600.0 {
		t.Errorf("no version: %d %s", rec.Code, rec.Body)
	}

	// fields and button_text change their blocks and keep the rest.
	rec, u = do(http.MethodPatch, "/v1/forms/"+id, `{"fields":[{"name":"email"},{"name":"last_name","required":true}],"button_text":"Join"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("fields: %d %s", rec.Code, rec.Body)
	}
	var types []string
	for _, b := range u["blocks"].([]any) {
		types = append(types, b.(map[string]any)["type"].(string))
	}
	if strings.Join(types, ",") != "heading,email,field,tag_choices,last_name,button" || u["button_text"] != "Join" {
		t.Errorf("after fields: %v %v", types, u["button_text"])
	}

	// The field can't be deleted while the form shows it.
	rec, out = do(http.MethodDelete, "/v1/contact-fields/"+field["id"].(string), "")
	code, d := errOf(out)
	forms, _ := d["forms"].([]any)
	if rec.Code != http.StatusConflict || code != "field_in_use" || len(forms) != 1 || forms[0].(map[string]any)["id"] != id ||
		!strings.Contains(out["error"].(map[string]any)["message"].(string), `The signup form "Renamed" asks for it or sets it`) {
		t.Errorf("delete a field the form uses: %d %s", rec.Code, rec.Body)
	}

	// Deleting the offered tag leaves the block empty, and the form says so.
	if rec, _ := do(http.MethodDelete, "/v1/tags/"+tag["id"].(string), ""); rec.Code != http.StatusOK {
		t.Fatalf("delete tag: %d %s", rec.Code, rec.Body)
	}
	rec, g := do(http.MethodGet, "/v1/forms/"+id, "")
	choices := g["blocks"].([]any)[3].(map[string]any)["choices"].([]any)
	var problems []string
	for _, p := range g["problems"].([]any) {
		problems = append(problems, p.(map[string]any)["code"].(string))
	}
	if rec.Code != http.StatusOK || len(choices) != 0 || !slices.Contains(problems, "tag_choices_empty") {
		t.Errorf("after deleting the tag: %d choices %v problems %v", rec.Code, choices, problems)
	}
}
