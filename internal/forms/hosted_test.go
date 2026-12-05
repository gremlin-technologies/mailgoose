package forms

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/gremlin-technologies/mailgoose/internal/linkrisk"
)

// MG-155: a form's hosted page.

func TestHostedStamp(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	at := time.Unix(1_800_000_000, 0)
	hosted := HostedStamp(key, "form-1", at)
	got, err := ReadStamp(key, "form-1", hosted)
	if err != nil || !got.Hosted || !got.At.Equal(at) {
		t.Fatalf("hosted: %+v %v", got, err)
	}
	// CheckStamp takes it too, so a hosted page's post passes as before.
	if at2, err := CheckStamp(key, "form-1", hosted); err != nil || !at2.Equal(at) {
		t.Fatalf("check hosted: %v %v", at2, err)
	}
	got, err = ReadStamp(key, "form-1", Stamp(key, "form-1", at))
	if err != nil || got.Hosted {
		t.Fatalf("embed: %+v %v", got, err)
	}
	if hosted == Stamp(key, "form-1", at) {
		t.Fatal("a hosted stamp is the embed code's")
	}
	for name, bad := range map[string]string{
		"other form": HostedStamp(key, "form-2", at),
		"other key":  HostedStamp([]byte("another key"), "form-1", at),
		"other time": "1800000001." + strings.SplitN(hosted, ".", 2)[1],
	} {
		if _, err := ReadStamp(key, "form-1", bad); !errors.Is(err, ErrBadStamp) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestHostedEmbed(t *testing.T) {
	f := goldenForm(plainField(BlockEmail, "Email", true), plainButton("Subscribe"))
	e := MakeHostedEmbed(f, goldenBase, goldenNow)
	plain := MakeEmbed(f, goldenBase, goldenNow)
	want := `name="_mg_ts" value="` + HostedStamp(goldenKey, f.ID, goldenNow) + `"`
	if !strings.Contains(e.HTML, want) || e.Script != plain.Script || e.ActionURL != plain.ActionURL {
		t.Fatalf("hosted embed: %s", e.HTML)
	}
	// Apart from its stamp, the page draws the form as the embed code does.
	if strings.Replace(e.HTML, HostedStamp(goldenKey, f.ID, goldenNow), Stamp(goldenKey, f.ID, goldenNow), 1) != plain.HTML {
		t.Fatal("the hosted form differs from the embed code")
	}
	if HostedPath(f.ID) != ActionPath(f.ID) {
		t.Fatal("the page isn't at the address the form posts to")
	}
}

func TestHostedSettings(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	f, err := h.svc.Create(ctx, h.acc, Changes{Name: ptr("Footer")})
	if err != nil {
		t.Fatal(err)
	}
	if !f.Hosted || f.PageTitle != "" || f.HostedSignups != 0 {
		t.Fatalf("new form: hosted %v, title %q, signups %d", f.Hosted, f.PageTitle, f.HostedSignups)
	}
	f, err = h.svc.Update(ctx, h.acc, f.ID, Changes{Hosted: ptr(false), PageTitle: ptr("  Pat's Bakery news  ")})
	if err != nil || f.Hosted || f.PageTitle != "Pat's Bakery news" {
		t.Fatalf("update: %+v %v", f, err)
	}
	// Other changes leave them.
	f, err = h.svc.Update(ctx, h.acc, f.ID, Changes{Name: ptr("Footer 2")})
	if err != nil || f.Hosted || f.PageTitle != "Pat's Bakery news" {
		t.Fatalf("other change: %+v %v", f, err)
	}
	f, err = h.svc.Update(ctx, h.acc, f.ID, Changes{Hosted: ptr(true), PageTitle: ptr("")})
	if err != nil || !f.Hosted || f.PageTitle != "" {
		t.Fatalf("back: %+v %v", f, err)
	}
	for name, title := range map[string]string{
		"too long":  strings.Repeat("x", MaxPageTitleChars+1),
		"two lines": "Pat's\nBakery",
	} {
		if _, err := h.svc.Update(ctx, h.acc, f.ID, Changes{PageTitle: ptr(title)}); field(err) != "page_title" {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := h.svc.Update(ctx, h.acc, f.ID, Changes{PageTitle: ptr(strings.Repeat("é", MaxPageTitleChars))}); err != nil {
		t.Errorf("100 characters: %v", err)
	}
	if f, err := h.svc.Create(ctx, h.acc, Changes{Name: ptr("Off"), Hosted: ptr(false), PageTitle: ptr("News")}); err != nil || f.Hosted || f.PageTitle != "News" {
		t.Errorf("create: %+v %v", f, err)
	}
}

// linkLayout is a form's blocks with a text block and a consent box holding
// text and consent.
func linkLayout(text, consent string) *[]json.RawMessage {
	raw := []json.RawMessage{
		json.RawMessage(`{"type":"text","text":` + quote(text) + `}`),
		json.RawMessage(`{"type":"email"}`),
		json.RawMessage(`{"type":"consent","text":` + quote(consent) + `}`),
		json.RawMessage(`{"type":"button"}`),
	}
	return &raw
}

func quote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestFormLinkChecks(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	ok := "See [our privacy policy](https://patsbakery.example/privacy) or [write](mailto:hi@patsbakery.example)."
	f, err := h.svc.Create(ctx, h.acc, Changes{Name: ptr("Links"), Blocks: linkLayout(ok, "I agree to the [terms](https://patsbakery.example/terms).")})
	if err != nil {
		t.Fatalf("good links: %v", err)
	}
	for name, c := range map[string]struct{ text, consent, field string }{
		"text not a web address":        {"See [here](javascript:alert(1)).", "I agree.", "blocks[0].text"},
		"text relative":                 {"See [here](/privacy).", "I agree.", "blocks[0].text"},
		"consent not a web address":     {"Hi.", "I agree to [the terms](terms.html).", "blocks[2].text"},
		"consent link from a merge tag": {"Hi.", "I agree to [the terms]({{company}}).", "blocks[2].text"},
	} {
		_, err := h.svc.Update(ctx, h.acc, f.ID, Changes{Blocks: linkLayout(c.text, c.consent)})
		var ie *InvalidError
		if !errors.As(err, &ie) || ie.Field != c.field || !strings.Contains(ie.Message, "link") {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := h.svc.Create(ctx, h.acc, Changes{Name: ptr("x"), Blocks: linkLayout(c.text, c.consent)}); field(err) != c.field {
			t.Errorf("%s on create: %v", name, err)
		}
	}
}

func TestFormLinkSafety(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	fake := &linkrisk.Fake{}
	fake.List("https://phish.example/login", linkrisk.SocialEngineering)
	h.svc.Safety = &linkrisk.Checker{Lookup: fake}
	f, err := h.svc.Create(ctx, h.acc, Changes{Name: ptr("Safe"), Blocks: linkLayout("See [this](https://patsbakery.example/).", "I agree.")})
	if err != nil {
		t.Fatalf("safe: %v", err)
	}
	for _, c := range []struct{ text, consent, field string }{
		{"Log in [here](https://phish.example/login).", "I agree.", "blocks[0].text"},
		{"Hi.", "I agree to [the terms](https://phish.example/login).", "blocks[2].text"},
	} {
		_, err := h.svc.Update(ctx, h.acc, f.ID, Changes{Blocks: linkLayout(c.text, c.consent)})
		var unsafe *UnsafeLinkError
		if !errors.As(err, &unsafe) || unsafe.Field != c.field || unsafe.Link != "https://phish.example/login" || unsafe.Threats[0] != linkrisk.SocialEngineering {
			t.Errorf("update %q: %v", c.text, err)
		}
		if _, err := h.svc.Create(ctx, h.acc, Changes{Name: ptr("x"), Blocks: linkLayout(c.text, c.consent)}); !errors.As(err, &unsafe) {
			t.Errorf("create %q: %v", c.text, err)
		}
	}
	got, err := h.svc.Get(ctx, h.acc, f.ID)
	if err != nil || got.Version != 1 {
		t.Fatalf("an unsafe layout was saved: %+v %v", got, err)
	}
}
