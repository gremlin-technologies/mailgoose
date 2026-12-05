package api

import (
	"errors"
	"html/template"
	"net/http"
	"strings"
	"time"

	"github.com/gremlin-technologies/mailgoose/internal/signups"
	"github.com/gremlin-technologies/mailgoose/internal/tracking"
	"github.com/gremlin-technologies/mailgoose/internal/unsubscribe"
)

// recipientPagesPerMinute limits the pages recipients reach from an email
// (unsubscribing) per IP. It's far above the API's limit because one-click
// unsubscribes arrive from a mail provider's few servers, for every
// recipient of a campaign at once.
const recipientPagesPerMinute = 1200

// maxRecipientFormBytes caps the body of a post to a recipient page.
const maxRecipientFormBytes = 4 << 10

// recipientPages serves the pages people reach from an email or a website,
// with no sign-in: the unsubscribe page and the RFC 8058 one-click endpoint
// at /u/{token}, signup forms' endpoint at /f/{form_id} and confirm links
// at /confirm/{token}. They're for people and websites, not API operations,
// so they're outside the spec and skip the API's sign-in, cross-origin and
// idempotency layers; the token or form is the only authority.
func (s *Server) recipientPages(now func() time.Time) http.Handler {
	mux := http.NewServeMux()
	s.signupRoutes(mux, now)
	mux.HandleFunc("GET "+unsubscribe.PathPrefix+"{token}", s.unsubscribePage)
	mux.HandleFunc("POST "+unsubscribe.PathPrefix+"{token}", s.unsubscribePost)
	mux.HandleFunc(unsubscribe.PathPrefix, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodPost {
			w.Header().Set("Allow", "GET, HEAD, POST")
			writePage(w, http.StatusMethodNotAllowed, page{Title: "This page can't do that", Body: []string{"Open the unsubscribe link from your email instead."}})
			return
		}
		writePage(w, http.StatusBadRequest, badLinkPage)
	})
	return mux
}

// isRecipientPage reports whether a path is one of recipientPages'.
func isRecipientPage(path string) bool {
	return strings.HasPrefix(path, unsubscribe.PathPrefix) || strings.HasPrefix(path, signupPathPrefix) ||
		strings.HasPrefix(path, signups.ConfirmPrefix)
}

// logPath is a request's path for the logs, with any unsubscribe or
// confirm token left out: a token is enough to unsubscribe or subscribe
// someone.
func logPath(path string) string {
	for _, prefix := range []string{unsubscribe.PathPrefix, signups.ConfirmPrefix, tracking.OpenPrefix, tracking.ClickPrefix} {
		if strings.HasPrefix(path, prefix) && len(path) > len(prefix) {
			return prefix + "[token]"
		}
	}
	return path
}

// testToken is the token in a test send's unsubscribe link
// (sending.TestUnsubscribePath). Real tokens start "u1".
const testToken = "test"

var testSendPage = page{
	Title: "This was a test email",
	Body: []string{
		"In the campaign itself, this link unsubscribes the person it's sent to, with one click.",
		"Nothing has been changed.",
	},
}

func (s *Server) unsubscribePage(w http.ResponseWriter, r *http.Request) {
	if r.PathValue("token") == testToken {
		writePage(w, http.StatusOK, testSendPage)
		return
	}
	if s.Unsubscribe == nil {
		writePage(w, http.StatusServiceUnavailable, unavailablePage)
		return
	}
	t, err := s.Unsubscribe.Lookup(r.Context(), r.PathValue("token"))
	if err != nil {
		s.writeUnsubscribeError(w, r, err)
		return
	}
	if !t.Subscribed() {
		writePage(w, http.StatusOK, donePage(t))
		return
	}
	writePage(w, http.StatusOK, page{
		Title:  "Unsubscribe from " + t.AccountName + "?",
		Body:   []string{t.Email + " will stop getting emails from " + t.AccountName + "."},
		Button: "Unsubscribe",
		Small:  "Changed your mind? Just close this page.",
	})
}

// unsubscribePost unsubscribes: from the page's button, or from a mail
// app's one-click button (RFC 8058), which posts
// "List-Unsubscribe=One-Click" and reads only the status.
func (s *Server) unsubscribePost(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxRecipientFormBytes)
	oneClick := false
	if err := r.ParseForm(); err == nil {
		oneClick = r.PostForm.Get("List-Unsubscribe") == "One-Click"
	}
	source := unsubscribe.SourceLink
	if oneClick {
		source = unsubscribe.SourceOneClick
	}
	if r.PathValue("token") == testToken {
		writePage(w, http.StatusOK, testSendPage)
		return
	}
	if s.Unsubscribe == nil {
		writePage(w, http.StatusServiceUnavailable, unavailablePage)
		return
	}
	t, _, err := s.Unsubscribe.Unsubscribe(r.Context(), r.PathValue("token"), source)
	if err != nil {
		s.writeUnsubscribeError(w, r, err)
		return
	}
	writePage(w, http.StatusOK, donePage(t))
}

func (s *Server) writeUnsubscribeError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, unsubscribe.ErrBadToken):
		writePage(w, http.StatusBadRequest, badLinkPage)
	case errors.Is(err, unsubscribe.ErrNotFound):
		writePage(w, http.StatusNotFound, page{
			Title: "You're not on this list",
			Body: []string{
				"This address has already been removed, so there's nothing to unsubscribe from.",
				"Nothing has been changed.",
			},
		})
	default:
		s.Log.ErrorContext(r.Context(), "unsubscribe", "err", err)
		writePage(w, http.StatusInternalServerError, unavailablePage)
	}
}

func donePage(t *unsubscribe.Target) page {
	return page{
		Title: "You're unsubscribed",
		Body:  []string{t.Email + " won't get any more emails from " + t.AccountName + "."},
		Small: "Unsubscribed by mistake? Sign up again through " + t.AccountName + "'s signup form.",
	}
}

var badLinkPage = page{
	Title: "This unsubscribe link doesn't work",
	Body: []string{
		"It may have been cut short or changed on the way. Open the link straight from the email, or reply to the email and ask to be taken off the list.",
		"Nothing has been changed.",
	},
}

// recipientPageLimited answers a recipient who hit the limit with a page,
// not the API's JSON. A limited one-click POST is logged, because a mail
// provider's unsubscribe that never lands is a compliance problem.
func (s *Server) recipientPageLimited(w http.ResponseWriter, r *http.Request, retryAfter int) {
	if !strings.HasPrefix(r.URL.Path, unsubscribe.PathPrefix) {
		// Signup forms and confirm links keep the API's JSON error, as
		// they had before this limiter answered with a page. A form's
		// answer carries the CORS header like its others, so the embed
		// script can read it.
		if strings.HasPrefix(r.URL.Path, signupPathPrefix) {
			allowAnyOrigin(w)
		}
		writeTooManyRequests(w, r, retryAfter)
		return
	}
	if r.Method == http.MethodPost {
		r.Body = http.MaxBytesReader(w, r.Body, maxRecipientFormBytes)
		s.Log.WarnContext(r.Context(), "unsubscribe post rate limited",
			"ip", ClientIP(r), "retry_after", retryAfter, "one_click", r.PostFormValue("List-Unsubscribe") == "One-Click")
	}
	writePage(w, http.StatusTooManyRequests, busyPage)
}

var busyPage = page{
	Title: "Too many tries just now",
	Body:  []string{"Please wait a minute and open the link again. Nothing has been changed."},
}

var unavailablePage = page{
	Title: "Unsubscribing isn't working right now",
	Body:  []string{"Please try the link again in a few minutes. Nothing has been changed."},
}

// page is what a recipient page shows. Button, when set, posts back to
// the page's own address; Back, when set, links to the page the person came
// from, in BackText's words (by default "Back to the page you came from").
// A form's hosted page (MG-155) sets the rest: hostedPage builds it.
type page struct {
	Title    string
	Body     []string
	Button   string
	Small    string
	Back     string
	BackText string
	// Light keeps the page light whatever the device's setting, so a form
	// drawn for a light page reads as its owner saw it.
	Light bool
	// Wide is main's maximum width in pixels when the default 440 is too
	// narrow for what it holds.
	Wide int
	// Form is a hosted form, its styles and its script, drawn after Body.
	Form   template.HTML
	Script template.HTML
	// Hosted, when set, replaces the footer with the hosted page's.
	Hosted *hostedFooter
	// CSP and Referrer replace the strict defaults, for a page that runs
	// its own script.
	CSP      string
	Referrer string
}

// hostedFooter is what a hosted form page shows under the form.
type hostedFooter struct {
	AccountName string
	// MadeWith links to mailgoose's site on a free account's page; empty
	// on a paid account's.
	MadeWith string
	// Report is a mailto: link to the abuse address; empty when none is
	// set.
	Report string
}

// strictCSP is the recipient pages' content security policy: no scripts,
// no frames, posts only to the page's own origin.
const strictCSP = "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'"

// writePage writes a recipient page. The headers keep it out of caches,
// search results and frames, and keep the token in its address out of
// Referer headers.
func writePage(w http.ResponseWriter, status int, p page) {
	h := w.Header()
	csp, referrer := strictCSP, "no-referrer"
	if p.CSP != "" {
		csp = p.CSP
	}
	if p.Referrer != "" {
		referrer = p.Referrer
	}
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", referrer)
	h.Set("X-Robots-Tag", "noindex")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", csp)
	w.WriteHeader(status)
	_ = pageTemplate.Execute(w, p)
}

// The page uses the web app's tokens (web/src/styles.css), light and dark.
var pageTemplate = template.Must(template.New("page").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex">
{{if .Light}}<meta name="color-scheme" content="light">
{{end}}<title>{{.Title}}</title>
<style>
:root{--bg:#faf5ef;--surface:#fff;--text:#473e3b;--muted:#6b5f5a;--border:#ebddd2;--accent:#5562a3;--accent-hover:#47528a;--accent-text:#fff;--focus:#5562a3;--mark:#f68a3f}
{{if not .Light}}@media (prefers-color-scheme:dark){:root{--bg:#1f1b1a;--surface:#2a2523;--text:#f4e3d2;--muted:#c2b2a6;--border:#3d3532;--accent:#9aa7e0;--accent-hover:#b3bdea;--accent-text:#1f1b1a;--focus:#9aa7e0}}
{{end}}*{box-sizing:border-box}
body{margin:0;min-height:100vh;display:grid;place-items:center;padding:24px 16px;background:var(--bg);color:var(--text);font:16px/1.5 system-ui,-apple-system,"Segoe UI",Roboto,sans-serif}
body>div{width:100%;display:grid;justify-items:center}
main{width:100%;max-width:440px;background:var(--surface);border:1px solid var(--border);border-radius:16px;padding:32px 28px}
main::before{content:"";display:block;width:36px;height:4px;border-radius:2px;background:var(--mark);margin-bottom:20px}
h1{font-size:22px;line-height:1.3;margin:0 0 12px;overflow-wrap:anywhere}
p{margin:0 0 12px;overflow-wrap:anywhere}
.small{color:var(--muted);font-size:14px;margin-top:20px}
button:not(.mg-button){font:inherit;font-weight:600;width:100%;margin-top:12px;padding:12px 16px;border:0;border-radius:10px;background:var(--accent);color:var(--accent-text);cursor:pointer}
button:not(.mg-button):hover{background:var(--accent-hover)}
button:focus-visible{outline:3px solid var(--focus);outline-offset:2px}
input:focus-visible,select:focus-visible{outline:3px solid var(--focus);outline-offset:1px}
a{color:var(--accent)}
a:focus-visible{outline:3px solid var(--focus);outline-offset:2px}
footer{margin-top:20px;color:var(--muted);font-size:13px;text-align:center}
footer a{color:var(--muted)}
</style>
</head>
<body>
<div>
<main{{if .Wide}} style="max-width:{{.Wide}}px"{{end}}>
<h1>{{.Title}}</h1>
{{range .Body}}<p>{{.}}</p>
{{end}}{{if .Button}}<form method="post"><button type="submit">{{.Button}}</button></form>
{{end}}{{if .Form}}{{.Form}}{{.Script}}{{end}}{{if .Hosted}}<p class="small">Signing up for emails from {{.Hosted.AccountName}}</p>
{{end}}{{if .Small}}<p class="small">{{.Small}}</p>
{{end}}{{if .Back}}<p class="small"><a href="{{.Back}}">{{if .BackText}}{{.BackText}}{{else}}Back to the page you came from{{end}}</a></p>
{{end}}</main>
{{if .Hosted}}<footer>{{if .Hosted.MadeWith}}<a href="{{.Hosted.MadeWith}}">Made with mailgoose</a>{{end}}{{if and .Hosted.MadeWith .Hosted.Report}} · {{end}}{{if .Hosted.Report}}<a href="{{.Hosted.Report}}">Report this page</a>{{end}}</footer>
{{else}}<footer>Sent with mailgoose</footer>
{{end}}</div>
</body>
</html>
`))
