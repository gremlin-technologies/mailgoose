package render

import (
	"html"
	"regexp"
	"strings"
)

// Signup forms (MG-150) show text blocks and consent text with the same
// Markdown subset as emails, as plain HTML: no inline styles, so the form
// takes the site's own fonts and colors. A form has no contact, so a merge
// tag shows its fallback (nothing when it has none), and a link whose
// address holds a merge tag is shown as its words.

var mergeTag = regexp.MustCompile(`\{\{([^{}|]*)(?:\|([^{}]*))?\}\}`)

// WithoutTags replaces each merge tag in s with its fallback, trimmed, or
// with nothing.
func WithoutTags(s string) string {
	if !strings.Contains(s, "{{") {
		return s
	}
	return mergeTag.ReplaceAllStringFunc(s, func(m string) string {
		return strings.TrimSpace(mergeTag.FindStringSubmatch(m)[2])
	})
}

// FormHTML renders a text block's Markdown subset as plain HTML for a
// signup form: paragraphs, lists, bold, italic and links.
func FormHTML(src string) string {
	var b strings.Builder
	for _, mb := range parseBlocks(src) {
		switch mb.kind {
		case mdParagraph:
			b.WriteString("<p>")
			for j, line := range mb.lines {
				if j > 0 {
					b.WriteString("<br>")
				}
				formInline(&b, parseInline(line))
			}
			b.WriteString("</p>")
		case mdBullets, mdNumbers:
			tag := "ul"
			if mb.kind == mdNumbers {
				tag = "ol"
			}
			b.WriteString("<" + tag + ">")
			for _, item := range mb.lines {
				b.WriteString("<li>")
				formInline(&b, parseInline(item))
				b.WriteString("</li>")
			}
			b.WriteString("</" + tag + ">")
		}
	}
	return b.String()
}

// FormInlineHTML renders the Markdown subset's bold, italic and links for
// a signup form's consent text, which sits inside a label: every line
// that isn't blank, list markers and all, joined with line breaks.
func FormInlineHTML(src string) string {
	var b strings.Builder
	src = strings.ReplaceAll(strings.ReplaceAll(src, "\r\n", "\n"), "\r", "\n")
	first := true
	for _, line := range strings.Split(src, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if !first {
			b.WriteString("<br>")
		}
		first = false
		formInline(&b, parseInline(line))
	}
	return b.String()
}

func formInline(b *strings.Builder, nodes []inline) {
	for _, n := range nodes {
		switch n.kind {
		case "":
			b.WriteString(html.EscapeString(WithoutTags(n.text)))
		case "b":
			b.WriteString("<strong>")
			formInline(b, n.children)
			b.WriteString("</strong>")
		case "i":
			b.WriteString("<em>")
			formInline(b, n.children)
			b.WriteString("</em>")
		case "a":
			if strings.Contains(n.href, "{{") {
				formInline(b, n.children)
				continue
			}
			b.WriteString(`<a href="` + html.EscapeString(n.href) + `">`)
			formInline(b, n.children)
			b.WriteString("</a>")
		}
	}
}
