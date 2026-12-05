package render

import "testing"

func TestFormMarkdown(t *testing.T) {
	for _, tc := range []struct {
		fn       func(string) string
		in, want string
	}{
		{WithoutTags, "Hi {{first_name|there}}, from {{company}}!", "Hi there, from !"},
		{WithoutTags, "no tags { here }", "no tags { here }"},
		{FormHTML, "Hello **you** & *them*\nnext line\n\n- one\n- [two](https://example.com/a?b=1&c=2)\n\n1. first",
			`<p>Hello <strong>you</strong> &amp; <em>them</em><br>next line</p><ul><li>one</li><li><a href="https://example.com/a?b=1&amp;c=2">two</a></li></ul><ol><li>first</li></ol>`},
		// A link whose address holds a merge tag is its words; a link that
		// isn't allowed stays text.
		{FormHTML, "[Leave]({{unsubscribe_url}}) or [x](javascript:alert(1)) <b>", `<p>Leave or [x](javascript:alert(1)) &lt;b&gt;</p>`},
		{FormInlineHTML, "I agree to the [policy](https://example.com/p).\n\n- **Really**", `I agree to the <a href="https://example.com/p">policy</a>.<br>- <strong>Really</strong>`},
	} {
		if got := tc.fn(tc.in); got != tc.want {
			t.Errorf("%q:\n got %s\nwant %s", tc.in, got, tc.want)
		}
	}
}
