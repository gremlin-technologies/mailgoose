package forms

import (
	"strings"
	"time"
)

// Names of the hidden fields the embed code posts besides the form's own.
const (
	// HoneypotField is hidden from people; a bot that fills it in gives
	// itself away.
	HoneypotField = "website"
	// StampField holds the signed time the embed code was made.
	StampField = "_mg_ts"
	// ElapsedField is how long the page was open before the post, in
	// milliseconds, when the optional script sends it.
	ElapsedField = "_mg_ms"
)

// ActionPath is the public endpoint a form posts to, under the app's URL;
// internal/signups takes the posts.
func ActionPath(formID string) string { return "/f/" + formID }

// Embed is a form's embed code.
type Embed struct {
	// ActionURL is where the form posts.
	ActionURL string
	// HTML is the form itself. It works with no script at all: the post
	// goes to ActionURL, which redirects back with the result.
	HTML string
	// Script is optional: pasted after the form, it posts in the page and
	// shows the success message there, or follows the redirect.
	Script string
}

// MakeEmbed builds the embed code for a form that posts to baseURL (the
// app's public URL, without a trailing slash), stamped with now. It draws
// the form's blocks in order (MG-150, docs/form-builder.md "Embed code");
// a form of email, names and a button alone, with the default width and
// button, renders exactly as forms did before blocks.
func MakeEmbed(f *Form, baseURL string, now time.Time) Embed {
	return makeEmbed(f, baseURL, Stamp(f.SigningKey, f.ID, now))
}

// MakeHostedEmbed is the form as its hosted page draws it (MG-155): the
// embed code, stamped as the page loads with a stamp that marks its
// signups as the page's.
func MakeHostedEmbed(f *Form, baseURL string, now time.Time) Embed {
	return makeEmbed(f, baseURL, HostedStamp(f.SigningKey, f.ID, now))
}

// HostedPath is the form's own page (MG-155): the address it posts to.
func HostedPath(formID string) string { return ActionPath(formID) }

func makeEmbed(f *Form, baseURL, stamp string) Embed {
	action := baseURL + ActionPath(f.ID)
	var b strings.Builder
	w := func(parts ...string) {
		for _, p := range parts {
			b.WriteString(p)
		}
	}
	w(`<form class="mg-form" data-mg-form="`, esc(f.ID), `" action="`, esc(action), `" method="post" accept-charset="utf-8">`, "\n")
	marks := marksRequired(f.Blocks)
	used := map[string]bool{}
	var button *Block
	for i := range f.Blocks {
		bl := &f.Blocks[i]
		if bl.Type == BlockButton {
			button = bl
			continue
		}
		writeBlock(w, bl, marks, used)
	}
	// The honeypot: off screen, skipped by the keyboard and by screen
	// readers, so only a bot fills it in.
	w(`  <div class="mg-hp" aria-hidden="true"><label>Leave this empty<input type="text" name="`, HoneypotField,
		`" tabindex="-1" autocomplete="off"></label></div>`, "\n")
	w(`  <input type="hidden" name="`, StampField, `" value="`, stamp, `">`, "\n")
	w(`  <button type="submit" class="mg-button">`, esc(f.ButtonText), "</button>\n")
	w(`  <p class="mg-note" role="status" hidden></p>`, "\n")
	w("</form>\n")
	// Basic styling that takes the site's own fonts and colors.
	w(baseStyle)
	for _, r := range extraStyles {
		if used[r.element] {
			w(r.css, "\n")
		}
	}
	w(formStyle(f, button), "</style>\n")
	script := `<script>
(function () {
  var form = document.querySelector('form[data-mg-form="` + f.ID + `"]');
  if (!form || !window.fetch || !window.URLSearchParams || !window.FormData) return;
  var opened = Date.now();
  form.addEventListener('submit', function (event) {
    event.preventDefault();
    var data = new URLSearchParams(new FormData(form));
    data.set('` + ElapsedField + `', String(Date.now() - opened));
    var button = form.querySelector('.mg-button');
    var note = form.querySelector('.mg-note');
    button.disabled = true;
    fetch(form.action, { method: 'POST', body: data, headers: { Accept: 'application/json' } })
      .then(function (res) {
        return res.json().then(function (body) { return { ok: res.ok, body: body }; });
      })
      .then(function (res) {
        if (res.ok && res.body.redirect_url) {
          window.location.href = res.body.redirect_url;
          return;
        }
        note.textContent = res.ok ? res.body.message
          : (res.body.error && res.body.error.message) || 'Something went wrong. Please try again.';
        note.hidden = false;
        button.disabled = false;
        if (res.ok) form.reset();
      })
      .catch(function () { form.submit(); });
  });
})();
</script>
`
	return Embed{ActionURL: action, HTML: b.String(), Script: script}
}
