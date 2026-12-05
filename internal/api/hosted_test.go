package api

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"flag"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gremlin-technologies/mailgoose/internal/forms"
	"github.com/gremlin-technologies/mailgoose/internal/linkrisk"
	"github.com/gremlin-technologies/mailgoose/internal/signups"
)

// MG-155: a form's hosted page at GET /f/{form_id}.

const hostedBase = "https://example.com" // httptest's host, as webURL gives it

// hostedGet opens the form's hosted page.
func (f *signupFixture) hostedGet(t *testing.T) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, forms.HostedPath(f.form), nil))
	return rec
}

// api sends an API request with the account's key.
func (f *signupFixture) api(t *testing.T, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, bearer(jsonRequest(method, path, body))(t))
	return rec
}

// expectHosted is expectPage for a form's hosted page, whose referrer
// policy lets its post carry its address.
func expectHosted(t *testing.T, rec *httptest.ResponseRecorder, wants ...string) {
	t.Helper()
	if got := rec.Header().Get("Referrer-Policy"); got != "same-origin" {
		t.Errorf("Referrer-Policy = %q", got)
	}
	rec.Header().Set("Referrer-Policy", "no-referrer")
	expectPage(t, rec, http.StatusOK, wants...)
}

var stampInPage = regexp.MustCompile(`name="` + forms.StampField + `" value="([^"]+)"`)

// pageStamp is the stamp the page carries.
func pageStamp(t *testing.T, body string) string {
	t.Helper()
	m := stampInPage.FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("no stamp in the page:\n%s", body)
	}
	return m[1]
}

type hostedForm struct {
	Signups       int     `json:"signups"`
	Hosted        bool    `json:"hosted"`
	HostedURL     *string `json:"hosted_url"`
	PageTitle     string  `json:"page_title"`
	HostedSignups int     `json:"hosted_signups"`
}

func TestHostedPage(t *testing.T) {
	f := newSignupFixture(t, `{"name":"Footer","double_opt_in":false,"fields":[{"name":"email"},{"name":"first_name"}]}`)
	f.srv.AbuseEmail = "abuse@mailgoose.example"
	f.canSend(t)
	pageURL := hostedBase + forms.HostedPath(f.form)

	// The form tells where its page is.
	got := decode[hostedForm](t, f.api(t, http.MethodGet, "/v1/forms/"+f.form, ""))
	if !got.Hosted || got.HostedURL == nil || *got.HostedURL != pageURL || got.PageTitle != "" || got.HostedSignups != 0 {
		t.Fatalf("form: %+v", got)
	}
	var embed struct {
		HostedURL *string `json:"hosted_url"`
	}
	if err := json.Unmarshal(f.api(t, http.MethodGet, "/v1/forms/"+f.form+"/embed", "").Body.Bytes(), &embed); err != nil || embed.HostedURL == nil || *embed.HostedURL != pageURL {
		t.Fatalf("embed: %+v %v", embed, err)
	}

	rec := f.hostedGet(t)
	body := rec.Body.String()
	expectHosted(t, rec,
		"<title>Pat&#39;s Bakery</title>", "<h1>Pat&#39;s Bakery</h1>",
		`<meta name="robots" content="noindex">`, `<meta name="color-scheme" content="light">`,
		`<form class="mg-form" data-mg-form="`+f.form+`" action="`+pageURL+`" method="post"`,
		`name="first_name"`, "Signing up for emails from Pat&#39;s Bakery",
		`<a href="https://mailgoose.app/?ref=hosted-form">Made with mailgoose</a>`,
		`<a href="mailto:abuse@mailgoose.example?subject=Report%20a%20signup%20form%20page&amp;body=The%20page%3A%20`+url.QueryEscape(pageURL)+`%0A%0A`,
		">Report this page</a>")
	if strings.Contains(body, "Sent with mailgoose") {
		t.Error("the hosted page has the recipient pages' footer")
	}
	h := rec.Header()
	if h.Get("X-Robots-Tag") != "noindex" || h.Get("Cache-Control") != "no-store" || h.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("headers: %v", h)
	}
	// The strict policy runs the form's own script and nothing else: no
	// inline script but the one hashed, no frames.
	csp := h.Get("Content-Security-Policy")
	start := strings.Index(body, "<script>") + len("<script>")
	end := strings.Index(body, "</script>")
	if start < len("<script>") || end < start || strings.Count(body, "<script") != 1 {
		t.Fatalf("the page doesn't have the form's one script:\n%s", body)
	}
	sum := sha256.Sum256([]byte(body[start:end]))
	for _, want := range []string{
		"default-src 'none'", "script-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "';",
		"frame-ancestors 'none'", "base-uri 'none'", "connect-src 'self' https://example.com;", "form-action 'self' https://example.com;",
		"img-src 'self' https:;",
	} {
		if !strings.Contains(csp, want) {
			t.Errorf("CSP %q lacks %q", csp, want)
		}
	}
	if strings.Contains(csp, "unsafe-eval") || strings.Contains(strings.Split(strings.Split(csp, "script-src")[1], ";")[0], "unsafe-inline") {
		t.Errorf("CSP allows other scripts: %q", csp)
	}
	// The stamp was made as the page loaded, and says it's the page's.
	st, err := forms.ReadStamp(f.key, f.form, pageStamp(t, body))
	if err != nil || !st.Hosted || st.At.Unix() != f.now.Unix() {
		t.Fatalf("stamp: %+v %v", st, err)
	}
	head := httptest.NewRecorder()
	f.h.ServeHTTP(head, httptest.NewRequest(http.MethodHead, forms.HostedPath(f.form), nil))
	if head.Code != http.StatusOK {
		t.Errorf("HEAD: %d", head.Code)
	}

	// Without JavaScript: a plain post shows the message on the same
	// layout, with a link back to the form.
	f.now = f.now.Add(10 * time.Second)
	vals := url.Values{forms.FieldEmail: {"ann@example.com"}, forms.FieldFirstName: {"Ann"}, forms.StampField: {pageStamp(t, body)}}
	post := f.post(vals, "192.0.2.10", func(r *http.Request) {
		r.Header.Del("Origin")
		r.Header.Set("Referer", pageURL)
	})
	expectPage(t, post, http.StatusOK, "Thanks for signing up!", `<a href="`+pageURL+`">Back to the form</a>`)
	// With the script: JSON, as the embed code's script asks.
	jsVals := url.Values{forms.FieldEmail: {"bob@example.com"}, forms.StampField: {pageStamp(t, body)}, forms.ElapsedField: {"5000"}}
	if rec := f.post(jsVals, "192.0.2.11", acceptJSON); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Thanks for signing up!") {
		t.Fatalf("with the script: %d %s", rec.Code, rec.Body)
	}
	// And through the embed code, for the counts.
	if rec := f.post(f.values("cat@example.com"), "192.0.2.12", acceptJSON); rec.Code != http.StatusOK {
		t.Fatalf("embed: %d %s", rec.Code, rec.Body)
	}
	for _, email := range []string{"ann@example.com", "bob@example.com", "cat@example.com"} {
		if f.status(t, email) != "subscribed" {
			t.Errorf("%s: %s", email, f.status(t, email))
		}
	}
	got = decode[hostedForm](t, f.api(t, http.MethodGet, "/v1/forms/"+f.form, ""))
	if got.Signups != 3 || got.HostedSignups != 2 {
		t.Errorf("counts: %+v", got)
	}
	// The contact's consent record says it came through the page.
	var contactID string
	if err := f.db.QueryRow(t.Context(), `SELECT id FROM contacts WHERE account_id = $1 AND email = 'ann@example.com'`, f.acc).Scan(&contactID); err != nil {
		t.Fatal(err)
	}
	var data struct {
		Consents []struct {
			FormID *string `json:"form_id"`
			Source string  `json:"source"`
		} `json:"consents"`
	}
	exp := f.api(t, http.MethodGet, "/v1/contacts/"+contactID+"/data", "")
	if err := json.Unmarshal(exp.Body.Bytes(), &data); err != nil || len(data.Consents) != 1 || data.Consents[0].Source != signups.SourceHosted ||
		data.Consents[0].FormID == nil || *data.Consents[0].FormID != f.form {
		t.Errorf("consents: %d %s", exp.Code, exp.Body)
	}

	// A page title of its own; a paid account's page has no "Made with
	// mailgoose".
	if rec := f.api(t, http.MethodPatch, "/v1/forms/"+f.form, `{"page_title":"  Bakery news  "}`); rec.Code != http.StatusOK ||
		decode[hostedForm](t, rec).PageTitle != "Bakery news" {
		t.Fatalf("page title: %d %s", rec.Code, rec.Body)
	}
	if _, err := f.db.Exec(t.Context(), `UPDATE accounts SET plan = 'paid' WHERE id = $1`, f.acc); err != nil {
		t.Fatal(err)
	}
	rec = f.hostedGet(t)
	expectHosted(t, rec, "<title>Bakery news</title>", "Signing up for emails from Pat&#39;s Bakery", "Report this page")
	if strings.Contains(rec.Body.String(), "Made with mailgoose") {
		t.Error("a paid account's page says Made with mailgoose")
	}
	if rec := f.api(t, http.MethodPatch, "/v1/forms/"+f.form, `{"page_title":"`+strings.Repeat("x", 101)+`"}`); rec.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(rec.Body.String(), `"field":"page_title"`) {
		t.Errorf("long title: %d %s", rec.Code, rec.Body)
	}

	// With a redirect, a plain post goes there, and the policy lets it.
	if rec := f.api(t, http.MethodPatch, "/v1/forms/"+f.form, `{"redirect_url":"https://patsbakery.com/thanks"}`); rec.Code != http.StatusOK {
		t.Fatalf("redirect: %d %s", rec.Code, rec.Body)
	}
	rec = f.hostedGet(t)
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "form-action 'self' https://example.com https://patsbakery.com;") {
		t.Errorf("CSP with a redirect: %q", csp)
	}
	vals = url.Values{forms.FieldEmail: {"dan@example.com"}, forms.StampField: {pageStamp(t, rec.Body.String())}}
	if rec := f.post(vals, "192.0.2.13"); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "https://patsbakery.com/thanks" {
		t.Errorf("redirect post: %d %v", rec.Code, rec.Header())
	}
}

func TestHostedPageStates(t *testing.T) {
	f := newSignupFixture(t, `{"name":"Footer","double_opt_in":false}`)
	f.canSend(t)
	page := func(status int, wants ...string) {
		t.Helper()
		rec := f.hostedGet(t)
		if status == http.StatusOK {
			expectHosted(t, rec, wants...)
		} else {
			expectPage(t, rec, status, wants...)
		}
		if rec.Header().Get("X-Robots-Tag") != "noindex" {
			t.Errorf("no noindex on a %d", status)
		}
		if status != http.StatusOK && strings.Contains(rec.Body.String(), "<form") {
			t.Errorf("a %d page has a form", status)
		}
	}
	page(http.StatusOK, "Pat&#39;s Bakery")

	// A draft says it isn't taking signups yet, as its post does.
	if _, err := f.db.Exec(t.Context(), `UPDATE forms SET draft = true WHERE id = $1`, f.form); err != nil {
		t.Fatal(err)
	}
	page(http.StatusForbidden, "This form isn&#39;t taking signups yet")
	if _, err := f.db.Exec(t.Context(), `UPDATE forms SET draft = false WHERE id = $1`, f.form); err != nil {
		t.Fatal(err)
	}

	// An account that can't take signups says so, as its post does.
	if _, err := f.db.Exec(t.Context(), `UPDATE accounts SET review = 'waiting', review_at = now() WHERE id = $1`, f.acc); err != nil {
		t.Fatal(err)
	}
	page(http.StatusForbidden, "This form isn&#39;t taking signups right now")
	if _, err := f.db.Exec(t.Context(), `UPDATE accounts SET review = NULL, review_at = NULL WHERE id = $1`, f.acc); err != nil {
		t.Fatal(err)
	}
	page(http.StatusOK, "Pat&#39;s Bakery")

	// Switched off, the page is a 404 and the form gives no link; the
	// embed code still takes signups.
	rec := f.api(t, http.MethodPatch, "/v1/forms/"+f.form, `{"hosted":false}`)
	if got := decode[hostedForm](t, rec); rec.Code != http.StatusOK || got.Hosted || got.HostedURL != nil {
		t.Fatalf("off: %d %s", rec.Code, rec.Body)
	}
	var embed map[string]any
	_ = json.Unmarshal(f.api(t, http.MethodGet, "/v1/forms/"+f.form+"/embed", "").Body.Bytes(), &embed)
	if v, ok := embed["hosted_url"]; !ok || v != nil {
		t.Errorf("embed's hosted_url while off: %v", embed)
	}
	page(http.StatusNotFound, "This page doesn&#39;t exist")
	if rec := f.post(f.values("ann@example.com"), "192.0.2.10", acceptJSON); rec.Code != http.StatusOK {
		t.Errorf("embed post while off: %d %s", rec.Code, rec.Body)
	}

	// No such form, or not a form's id.
	for _, path := range []string{"/f/00000000-0000-4000-8000-000000000000", "/f/nope", "/f/"} {
		rec := httptest.NewRecorder()
		f.h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		expectPage(t, rec, http.StatusNotFound, "This page doesn&#39;t exist")
	}
}

func TestHostedPageWithoutADatabase(t *testing.T) {
	h := serverWith(nil)(t).Handler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/f/00000000-0000-4000-8000-000000000000", nil))
	expectPage(t, rec, http.StatusServiceUnavailable, "This page isn&#39;t working right now")
}

// TestFormLinksOnSave: a form's text and consent links get the email's
// link checks when it's saved (MG-155).
func TestFormLinksOnSave(t *testing.T) {
	f := newSignupFixture(t, `{"name":"Footer"}`)
	fake := &linkrisk.Fake{}
	fake.List("https://phish.example/login", linkrisk.SocialEngineering)
	f.srv.Forms.Safety = &linkrisk.Checker{Lookup: fake}
	layout := func(consent string) string {
		return `{"blocks":[{"type":"email"},{"type":"consent","text":` + strconvQuote(consent) + `},{"type":"button"}]}`
	}
	rec := f.api(t, http.MethodPatch, "/v1/forms/"+f.form, layout("I agree to the [terms](https://phish.example/login)."))
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"code":"unsafe_link"`) ||
		!strings.Contains(rec.Body.String(), `"field":"blocks[1].text"`) || !strings.Contains(rec.Body.String(), "phishing") {
		t.Errorf("unsafe: %d %s", rec.Code, rec.Body)
	}
	rec = f.api(t, http.MethodPatch, "/v1/forms/"+f.form, layout("I agree to the [terms](terms.html)."))
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"code":"invalid_form"`) ||
		!strings.Contains(rec.Body.String(), `"field":"blocks[1].text"`) {
		t.Errorf("not a web address: %d %s", rec.Code, rec.Body)
	}
	if rec := f.api(t, http.MethodPatch, "/v1/forms/"+f.form, layout("I agree to the [terms](https://patsbakery.com/terms).")); rec.Code != http.StatusOK {
		t.Errorf("a good link: %d %s", rec.Code, rec.Body)
	}
}

func strconvQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// -update-hosted rewrites testdata/hosted/every_block.html.
var updateHosted = flag.Bool("update-hosted", false, "rewrite testdata/hosted/every_block.html")

// TestHostedPageGolden draws the hosted page around the forms package's
// every-block golden form, a free account's with a report link.
// web/src/forms/hosted.test.ts runs axe on the file.
func TestHostedPageGolden(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "forms", "testdata", "embed", "every_block.html"))
	if err != nil {
		t.Fatal(err)
	}
	formHTML, script, ok := strings.Cut(string(raw), "<!-- script -->\n")
	if !ok {
		t.Fatal("no script in the embed golden")
	}
	id := "3f1c9a2e-6b7d-4c1e-9f0a-1b2c3d4e5f60"
	p := &signups.Page{Form: &forms.Form{ID: id, Width: 520, Hosted: true}, AccountName: "Pat's Bakery", Branded: true}
	pg := hostedPage(p, forms.Embed{ActionURL: "https://app.mailgoose.example/f/" + id, HTML: formHTML, Script: script},
		"https://app.mailgoose.example", "abuse@mailgoose.example")
	var b strings.Builder
	if err := pageTemplate.Execute(&b, pg); err != nil {
		t.Fatal(err)
	}
	got := b.String()
	if !strings.Contains(got, `<main style="max-width:578px">`) {
		t.Errorf("main isn't sized to the form's width:\n%s", got)
	}
	path := filepath.Join("testdata", "hosted", "every_block.html")
	if *updateHosted {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update-hosted to make it)", err)
	}
	if got != string(want) {
		t.Errorf("the hosted page differs from %s:\n--- got\n%s", path, got)
	}
}
