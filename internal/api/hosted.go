package api

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gremlin-technologies/mailgoose/internal/forms"
	"github.com/gremlin-technologies/mailgoose/internal/signups"
)

// A form's hosted page (MG-155, docs/form-builder.md "Hosted page"): the
// saved form on the public pages' layout at GET /f/{form_id}, the address
// it posts to, as a link to share where there's no site to put the form on.

// siteURL is mailgoose's site, which free accounts' pages link to.
const siteURL = "https://mailgoose.app/"

// madeWithURL is the "Made with mailgoose" link, marked so visits from
// hosted pages can be counted.
const madeWithURL = siteURL + "?ref=hosted-form"

// hostedPageChrome is the width main adds to the form's: its padding and
// border.
const hostedPageChrome = 58

var hostedNotFoundPage = page{
	Title: "This page doesn't exist",
	Body:  []string{"The signup form may have been deleted, or its page switched off. Check the link you were given."},
}

var hostedUnavailablePage = page{
	Title: "This page isn't working right now",
	Body:  []string{"Please try again in a few minutes."},
}

// hostedPageGet shows a form's hosted page. A form that doesn't exist, or
// has its page off, is a 404; a draft, or a form whose account can't take
// signups now, says so as its post would (form_draft, form_closed).
func (s *Server) hostedPageGet(w http.ResponseWriter, r *http.Request) {
	formID := r.PathValue("form_id")
	if !uuidPattern.MatchString(formID) {
		writePage(w, http.StatusNotFound, hostedNotFoundPage)
		return
	}
	if s.Signups == nil {
		writePage(w, http.StatusServiceUnavailable, hostedUnavailablePage)
		return
	}
	p, err := s.Signups.HostedPage(r.Context(), formID)
	switch {
	case errors.Is(err, signups.ErrFormNotFound):
		writePage(w, http.StatusNotFound, hostedNotFoundPage)
		return
	case err != nil:
		s.Log.ErrorContext(r.Context(), "show a hosted form page", "err", err)
		writePage(w, http.StatusInternalServerError, hostedUnavailablePage)
		return
	case errors.Is(p.Refused, signups.ErrFormDraft):
		writePage(w, http.StatusForbidden, page{Title: "This form isn't taking signups yet",
			Body: []string{"Its owner hasn't finished setting it up. Please try again later."}})
		return
	case errors.Is(p.Refused, signups.ErrFormClosed):
		writePage(w, http.StatusForbidden, page{Title: "This form isn't taking signups right now",
			Body: []string{"Please try again later."}})
		return
	}
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	base := s.webURL(r)
	writePage(w, http.StatusOK, hostedPage(p, forms.MakeHostedEmbed(p.Form, base, now()), base, s.AbuseEmail))
}

// hostedPage is a form's hosted page: the form e (made with
// MakeHostedEmbed) under the page's title, the account's name under it,
// and in the footer "Made with mailgoose" on a free account's page and a
// link to report the page to abuse. Its security policy runs only the
// form's own script, and lets the form post to the app's origin (and, for
// a plain post, go on to the form's redirect).
func hostedPage(p *signups.Page, e forms.Embed, base, abuse string) page {
	pageURL := base + forms.HostedPath(p.Form.ID)
	footer := &hostedFooter{AccountName: p.AccountName}
	if p.Branded {
		footer.MadeWith = madeWithURL
	}
	if abuse != "" {
		footer.Report = "mailto:" + abuse + "?subject=" + mailtoEscape("Report a signup form page") +
			"&body=" + mailtoEscape("The page: "+pageURL+"\n\nWhat's wrong with it:\n")
	}
	posts := []string{"'self'"}
	if o := origin(e.ActionURL); o != "" {
		posts = append(posts, o)
	}
	formAction := strings.Join(posts, " ")
	if r := p.Form.RedirectURL; r != nil {
		if o := origin(*r); o != "" {
			formAction += " " + o
		}
	}
	script := strings.TrimSuffix(strings.TrimSpace(e.Script), "</script>")
	script = strings.TrimPrefix(script, "<script>")
	sum := sha256.Sum256([]byte(script))
	csp := "default-src 'none'; style-src 'unsafe-inline'; img-src 'self' https:; " +
		"script-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'; connect-src " + strings.Join(posts, " ") +
		"; form-action " + formAction + "; frame-ancestors 'none'; base-uri 'none'"
	return page{
		Title:  p.Title(),
		Light:  true,
		Wide:   max(440, p.Form.Width+hostedPageChrome),
		Form:   template.HTML(e.HTML),   //nolint:gosec // the form's renderer escapes everything the form holds
		Script: template.HTML(e.Script), //nolint:gosec // the embed code's fixed script
		Hosted: footer,
		CSP:    csp,
		// The form's post carries the page's address, so a page answering
		// it can link back to the form.
		Referrer: "same-origin",
	}
}

// origin is a URL's scheme and host, or "" when it has none.
func origin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// mailtoEscape escapes a mailto: link's subject or body, spaces as %20.
func mailtoEscape(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

// hostedBack is the link back to a form's hosted page after a plain post
// from it: the page's own address when the post came from it (its stamp
// says so, or its Referer is the page), with words that say so. Otherwise
// it's the Referer, as for embed code on a site.
func hostedBack(r *http.Request, base string, hosted bool) (link, text string) {
	formID := r.PathValue("form_id")
	pagePath := forms.HostedPath(formID)
	if hosted {
		return base + pagePath, "Back to the form"
	}
	back := backURL(r)
	if u, err := url.Parse(back); err == nil && back != "" && u.Path == pagePath && (u.Host == r.Host || origin(back) == origin(base)) {
		return back, "Back to the form"
	}
	return back, ""
}
