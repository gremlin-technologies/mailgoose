package forms

import (
	"context"
	"fmt"
	"strings"

	"github.com/gremlin-technologies/mailgoose/internal/emails"
	"github.com/gremlin-technologies/mailgoose/internal/render"
)

// UnsafeLinkError means a link in a form's text or consent is on the
// phishing and malware lists (MG-64), so the form can't be saved with it
// (MG-155: a hosted page is on our domain). Field is the block's path.
type UnsafeLinkError struct {
	Field   string
	Link    string
	Threats []string
}

func (e *UnsafeLinkError) Error() string {
	return fmt.Sprintf("%s: the link %s is listed as %s", e.Field, e.Link, strings.Join(e.Threats, ", "))
}

// linkText is the Markdown of a text or consent block, the blocks of a
// form that hold links; false for any other block.
func linkText(b *Block) (string, bool) {
	switch b.Type {
	case BlockConsent:
		return b.Text, true
	case BlockText:
		if t, ok := b.Content.(*emails.Text); ok {
			return t.Text, true
		}
	}
	return "", false
}

// checkLinks refuses a text or consent link that isn't a full web address
// (or mailto:), or whose address a merge tag decides, in the email check's
// words (MG-155). The renderer would show such a link as plain text.
func checkLinks(blocks []Block) error {
	for i := range blocks {
		text, ok := linkText(&blocks[i])
		if !ok {
			continue
		}
		if problems := render.LinkProblems(text); len(problems) > 0 {
			return invalid(fmt.Sprintf("blocks[%d].text", i), "%s", problems[0])
		}
	}
	return nil
}

// checkSafety looks the layout's text and consent links up on the
// phishing and malware lists, and refuses the first listed one. Links that
// couldn't be looked up pass, as they do for an email.
func (s *Service) checkSafety(ctx context.Context, blocks []Block) error {
	if s.Safety == nil {
		return nil
	}
	type found struct{ path, link string }
	var links []found
	var urls []string
	for i := range blocks {
		text, ok := linkText(&blocks[i])
		if !ok {
			continue
		}
		for _, l := range render.WebLinks(text) {
			links = append(links, found{fmt.Sprintf("blocks[%d].text", i), l})
			urls = append(urls, l)
		}
	}
	if len(urls) == 0 {
		return nil
	}
	res := s.Safety.Check(ctx, urls)
	for _, l := range links {
		if threats, listed := res.Listed[l.link]; listed {
			return &UnsafeLinkError{Field: l.path, Link: l.link, Threats: threats}
		}
	}
	return nil
}
