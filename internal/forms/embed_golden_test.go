package forms

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gremlin-technologies/mailgoose/internal/emails"
)

// -update rewrites the golden embed files from today's renderer.
var updateGolden = flag.Bool("update", false, "rewrite the golden files in testdata/embed")

var (
	goldenKey = []byte("0123456789abcdef0123456789abcdef")
	goldenNow = time.Unix(1_800_000_000, 0)
)

const goldenBase = "https://app.mailgoose.example"

// goldenForm is a form of blocks, as a read gives it.
func goldenForm(blocks ...Block) *Form {
	f := &Form{ID: "3f1c9a2e-6b7d-4c1e-9f0a-1b2c3d4e5f60", Blocks: blocks, Width: DefaultWidth, SigningKey: goldenKey}
	for i := range f.Blocks {
		if f.Blocks[i].ID == "" {
			f.Blocks[i].ID = "b" + string(rune('a'+i))
		}
	}
	f.derive()
	return f
}

func plainField(name, label string, required bool) Block {
	return Block{Type: name, Label: label, Required: required || name == BlockEmail}
}

func plainButton(text string) Block {
	return Block{Type: BlockButton, Text: text, Align: DefaultButtonAlign, BackgroundColor: DefaultButtonColor, TextColor: DefaultButtonTextColor}
}

// plainShapes are forms of email, names and a button alone: every form
// before blocks. Their goldens were made by the renderer before MG-150, so
// code already on sites keeps rendering the same.
var plainShapes = map[string]*Form{
	"plain_email_only": goldenForm(plainField(BlockEmail, "Email", true), plainButton("Subscribe")),
	"plain_all_names": goldenForm(plainField(BlockEmail, "Email", true), plainField(BlockFirstName, "First name", true),
		plainField(BlockLastName, "Last name", false), plainButton("Subscribe")),
	"plain_names_first_escaped": goldenForm(plainField(BlockFirstName, `Name "please" <b>`, false),
		plainField(BlockLastName, "Surname & family", true), plainField(BlockEmail, "Your email", true), plainButton("Join & save")),
	"plain_all_required": goldenForm(plainField(BlockLastName, "Last", true), plainField(BlockEmail, "E-mail", true),
		plainField(BlockFirstName, "First", true), plainButton("Sign me up")),
}

// checkGolden compares the embed's HTML and script with the golden file
// name, or rewrites it with -update.
func checkGolden(t *testing.T, name string, f *Form) {
	t.Helper()
	e := MakeEmbed(f, goldenBase, goldenNow)
	got := e.HTML + "<!-- script -->\n" + e.Script
	path := filepath.Join("testdata", "embed", name+".html")
	// The plain goldens are today's forms before blocks: never rewritten.
	if *updateGolden && !strings.HasPrefix(name, "plain_") {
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
		t.Fatalf("%v (run with -update to make it)", err)
	}
	if got != string(want) {
		t.Errorf("%s: the embed differs from %s:\n--- got\n%s\n--- want\n%s", name, path, got, want)
	}
}

// TestEmbedPlainFormsUnchanged: a form of email, names and a button
// renders byte for byte as before blocks (docs/form-builder.md, default 9).
func TestEmbedPlainFormsUnchanged(t *testing.T) {
	for name, f := range plainShapes {
		t.Run(name, func(t *testing.T) { checkGolden(t, name, f) })
	}
}

// everyBlockJSON is a form with every block type, as the API takes it.
const everyBlockJSON = `[
  {"id": "intro", "type": "heading", "text": "Join the {{first_name|flock}}", "level": 1, "align": "center"},
  {"id": "pitch", "type": "text", "text": "Tips **every** week.\n\n- Short\n- *Useful*\n\nSee [our site](https://example.com/about) or [you]({{unsubscribe_url}}).", "align": "left"},
  {"id": "goose", "type": "image", "src": "https://example.com/goose.png", "alt": "A goose waving", "width": 120, "align": "center"},
  {"id": "email", "type": "email", "label": "Email", "placeholder": "you@example.com"},
  {"id": "first", "type": "first_name", "label": "First name", "required": false},
  {"id": "last", "type": "last_name", "label": "Last name", "required": true},
  {"id": "co", "type": "field", "key": "company", "input": "text", "label": "Company", "placeholder": "Acme & Co"},
  {"id": "size", "type": "field", "key": "size", "input": "dropdown", "label": "Team size", "required": true, "options": ["1-10", "11-50", "51+ \"big\""]},
  {"id": "line", "type": "divider", "color": "#E4E4E7", "thickness": 2},
  {"id": "topics", "type": "tag_choices", "question": "I'm interested in", "required": true, "choices": [
    {"tag_id": "0b0e8e0a-1111-4c1e-9f0a-1b2c3d4e5f60", "label": "News"},
    {"tag_id": "0b0e8e0a-2222-4c1e-9f0a-1b2c3d4e5f60", "label": "Deals & offers"}]},
  {"id": "gap", "type": "spacer", "height": 16},
  {"id": "ok", "type": "consent", "text": "I agree to the [privacy policy](https://example.com/privacy) and **want** emails."},
  {"id": "src", "type": "hidden", "key": "origin", "value": "footer"},
  {"id": "go", "type": "button", "text": "Count me in", "align": "center", "background_color": "#1F7A4D", "text_color": "#FFFFFF"}
]`

func everyBlockForm(t *testing.T) *Form {
	t.Helper()
	var raws []json.RawMessage
	if err := json.Unmarshal([]byte(everyBlockJSON), &raws); err != nil {
		t.Fatal(err)
	}
	blocks, err := parseBlocks(raws, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkLayout(blocks); err != nil {
		t.Fatal(err)
	}
	f := goldenForm(blocks...)
	f.Width = 520
	return f
}

// TestEmbedEveryBlock: a form with every block type renders as expected.
// web/src/forms/embed.test.ts runs axe on the same file in a page.
func TestEmbedEveryBlock(t *testing.T) {
	checkGolden(t, "every_block", everyBlockForm(t))
}

// TestEmbedMarksAndStyles: "(required)" only where a form that isn't
// plain mixes required and optional fields; tag choices that lost every
// tag aren't drawn; a form's own width and button rules are scoped to it
// and left out at their defaults.
func TestEmbedMarksAndStyles(t *testing.T) {
	heading := Block{Type: BlockHeading, Content: &emails.Heading{Text: "Hi", Level: 2, Align: "left"}}
	embed := func(f *Form) string { return MakeEmbed(f, goldenBase, goldenNow).HTML }

	// Plain and mixed: drawn as before, no marks (the golden files).
	// With a heading, all required: no marks either.
	f := goldenForm(heading, plainField(BlockEmail, "Email", true), plainField(BlockFirstName, "First", true), plainButton("Go"))
	if html := embed(f); strings.Contains(html, RequiredMark) || !strings.Contains(html, `<h3>Hi</h3>`) {
		t.Errorf("all required:\n%s", html)
	}
	// With a heading and an optional field: required ones are marked.
	f = goldenForm(heading, plainField(BlockEmail, "Email", true), plainField(BlockFirstName, "First", false), plainButton("Go"))
	if html := embed(f); !strings.Contains(html, "Email (required)\n") || strings.Contains(html, "First (required)") {
		t.Errorf("mixed:\n%s", html)
	}
	// Empty tag choices aren't drawn, and don't make a form mixed.
	f = goldenForm(plainField(BlockEmail, "Email", true), Block{Type: BlockTagChoices, Question: "Topics", Choices: []TagChoice{}},
		Block{Type: BlockConsent, Text: "Yes", Required: true}, plainButton("Go"))
	html := embed(f)
	if strings.Contains(html, "fieldset") || strings.Contains(html, "Topics") || strings.Contains(html, RequiredMark) ||
		strings.Contains(html, ".mg-choices") {
		t.Errorf("empty tag choices:\n%s", html)
	}
	// Default width and button: no rules of the form's own.
	if strings.Contains(html, `.mg-form[data-mg-form=`) {
		t.Errorf("default look has scoped rules:\n%s", html)
	}
	// A right-aligned button with only a new text color.
	f.Blocks[len(f.Blocks)-1].Align, f.Blocks[len(f.Blocks)-1].TextColor = "right", "#112233"
	f.Width = MaxWidth
	html = embed(f)
	for _, want := range []string{`.mg-form[data-mg-form="` + f.ID + `"]{max-width:720px}`,
		`.mg-form[data-mg-form="` + f.ID + `"] .mg-button{color:#123;justify-self:end}`} {
		if !strings.Contains(html, want+"\n") {
			t.Errorf("lacks %s:\n%s", want, html)
		}
	}
}
