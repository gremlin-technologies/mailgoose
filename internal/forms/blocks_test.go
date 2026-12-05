package forms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// layout turns blocks written as JSON into the raw list Changes takes.
func layout(t *testing.T, blocks ...string) *[]json.RawMessage {
	t.Helper()
	out := make([]json.RawMessage, len(blocks))
	for i, b := range blocks {
		if !json.Valid([]byte(b)) {
			t.Fatalf("block %d isn't JSON: %s", i, b)
		}
		out[i] = json.RawMessage(b)
	}
	return &out
}

func (h *harness) field(t *testing.T, account, key, name string) {
	t.Helper()
	if _, err := h.db.Exec(context.Background(), `INSERT INTO contact_fields (account_id, key, name, created_at, updated_at)
		VALUES ($1, $2, $3, now(), now())`, account, key, name); err != nil {
		t.Fatal(err)
	}
}

const (
	emailJSON  = `{"type":"email"}`
	buttonJSON = `{"type":"button"}`
)

// Every rule a layout has is refused with the place that breaks it.
func TestBlockRules(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.field(t, h.acc, "company", "Company")
	h.field(t, h.acc, "origin", "Origin")
	news := h.tag(t, h.acc, "News")
	theirs := h.tag(t, h.acc2, "Theirs")
	long := strings.Repeat("x", 101)
	var tooMany []string
	for range MaxBlocks - 1 {
		tooMany = append(tooMany, `{"type":"divider"}`)
	}
	tooMany[0] = emailJSON
	tooMany = append(tooMany, `{"type":"spacer"}`, buttonJSON)
	var options []string
	for i := range MaxOptions + 1 {
		options = append(options, fmt.Sprintf("%q", fmt.Sprint("o", i)))
	}
	var choices []string
	for i := range MaxChoices + 1 {
		choices = append(choices, fmt.Sprintf(`{"tag_id":%q}`, h.tag(t, h.acc, fmt.Sprint("t", i))))
	}
	cases := []struct {
		want   string
		blocks []string
	}{
		{"blocks", nil},
		{"blocks", tooMany},
		{"blocks", []string{buttonJSON}},
		{"blocks", []string{emailJSON}},
		{"blocks[0]", []string{buttonJSON, emailJSON}},
		{"blocks[1]", []string{emailJSON, buttonJSON, buttonJSON}},
		{"blocks[1].type", []string{emailJSON, emailJSON, buttonJSON}},
		{"blocks[0].required", []string{`{"type":"email","required":false}`, buttonJSON}},
		{"blocks[2].type", []string{emailJSON, `{"type":"first_name"}`, `{"type":"first_name"}`, buttonJSON}},
		{"blocks[2].type", []string{emailJSON, `{"type":"last_name"}`, `{"type":"last_name"}`, buttonJSON}},
		{"blocks[2].type", []string{emailJSON, `{"type":"consent","text":"Yes"}`, `{"type":"consent","text":"Yes"}`, buttonJSON}},
		{"blocks[0].label", []string{`{"type":"email","label":"a\nb"}`, buttonJSON}},
		{"blocks[1].label", []string{emailJSON, `{"type":"first_name","label":"` + long + `"}`, buttonJSON}},
		{"blocks[0].placeholder", []string{`{"type":"email","placeholder":"` + long + `"}`, buttonJSON}},
		{"blocks[0].colour", []string{`{"type":"email","colour":"red"}`, buttonJSON}},
		{"blocks[1].type", []string{emailJSON, `{"type":"columns"}`, buttonJSON}},
		{"blocks[1].type", []string{emailJSON, `{"type":"social"}`, buttonJSON}},
		{"blocks[1].type", []string{emailJSON, `{"label":"x"}`, buttonJSON}},
		{"blocks[1].key", []string{emailJSON, `{"type":"field"}`, buttonJSON}},
		{"blocks[1].input", []string{emailJSON, `{"type":"field","key":"company","input":"radio"}`, buttonJSON}},
		{"blocks[1].options", []string{emailJSON, `{"type":"field","key":"company","input":"dropdown"}`, buttonJSON}},
		{"blocks[1].options", []string{emailJSON, `{"type":"field","key":"company","input":"dropdown","options":[` + strings.Join(options, ",") + `]}`, buttonJSON}},
		{"blocks[1].options[1]", []string{emailJSON, `{"type":"field","key":"company","input":"dropdown","options":["a","` + long + `"]}`, buttonJSON}},
		{"blocks[1].options[1]", []string{emailJSON, `{"type":"field","key":"company","input":"dropdown","options":["a","a"]}`, buttonJSON}},
		{"blocks[1].options[0]", []string{emailJSON, `{"type":"field","key":"company","input":"dropdown","options":[" "]}`, buttonJSON}},
		{"blocks[1].options", []string{emailJSON, `{"type":"field","key":"company","options":["a"]}`, buttonJSON}},
		{"blocks[1].placeholder", []string{emailJSON, `{"type":"field","key":"company","input":"dropdown","options":["a"],"placeholder":"Pick"}`, buttonJSON}},
		{"blocks[2].key", []string{emailJSON, `{"type":"field","key":"company"}`, `{"type":"field","key":"company"}`, buttonJSON}},
		{"blocks[2].key", []string{emailJSON, `{"type":"field","key":"company"}`, `{"type":"hidden","key":"company","value":"x"}`, buttonJSON}},
		{"blocks[1].key", []string{emailJSON, `{"type":"field","key":"phone"}`, buttonJSON}},
		{"blocks[1].value", []string{emailJSON, `{"type":"hidden","key":"origin","value":""}`, buttonJSON}},
		{"blocks[1].value", []string{emailJSON, `{"type":"hidden","key":"origin","value":"` + strings.Repeat("v", 501) + `"}`, buttonJSON}},
		{"blocks[1].key", []string{emailJSON, `{"type":"hidden","key":"nope","value":"x"}`, buttonJSON}},
		{"blocks[1].choices", []string{emailJSON, `{"type":"tag_choices","choices":[]}`, buttonJSON}},
		{"blocks[1].choices", []string{emailJSON, `{"type":"tag_choices","choices":[` + strings.Join(choices, ",") + `]}`, buttonJSON}},
		{"blocks[1].question", []string{emailJSON, `{"type":"tag_choices","question":"` + long + `","choices":[{"tag_id":"` + news + `"}]}`, buttonJSON}},
		{"blocks[1].choices[0].label", []string{emailJSON, `{"type":"tag_choices","choices":[{"tag_id":"` + news + `","label":"a\nb"}]}`, buttonJSON}},
		{"blocks[1].choices[1].tag_id", []string{emailJSON, `{"type":"tag_choices","choices":[{"tag_id":"` + news + `"},{"tag_id":"` + news + `"}]}`, buttonJSON}},
		{"blocks[2].choices[0].tag_id", []string{emailJSON, `{"type":"tag_choices","choices":[{"tag_id":"` + news + `"}]}`,
			`{"type":"tag_choices","choices":[{"tag_id":"` + news + `"}]}`, buttonJSON}},
		{"blocks[1].choices[0].tag_id", []string{emailJSON, `{"type":"tag_choices","choices":[{"tag_id":"` + theirs + `"}]}`, buttonJSON}},
		{"blocks[1].choices[0].tag_id", []string{emailJSON, `{"type":"tag_choices","choices":[{"tag_id":"not-a-tag"}]}`, buttonJSON}},
		{"blocks[1].text", []string{emailJSON, `{"type":"consent","text":" "}`, buttonJSON}},
		{"blocks[1].text", []string{emailJSON, `{"type":"consent","text":"` + strings.Repeat("c", 501) + `"}`, buttonJSON}},
		{"blocks[1].text", []string{emailJSON, `{"type":"heading","text":""}`, buttonJSON}},
		{"blocks[1].level", []string{emailJSON, `{"type":"heading","text":"Hi","level":4}`, buttonJSON}},
		{"blocks[1].src", []string{emailJSON, `{"type":"image","src":"ftp://x"}`, buttonJSON}},
		{"blocks[1].href", []string{emailJSON, `{"type":"image","src":"https://img.example/a.png","href":"https://example.com"}`, buttonJSON}},
		{"blocks[1].height", []string{emailJSON, `{"type":"spacer","height":1}`, buttonJSON}},
		{"blocks[1].text", []string{emailJSON, `{"type":"button","text":"` + strings.Repeat("b", 51) + `"}`}},
		{"blocks[1].align", []string{emailJSON, `{"type":"button","align":"middle"}`}},
		{"blocks[1].background_color", []string{emailJSON, `{"type":"button","background_color":"blue"}`}},
		{"blocks[1].text_color", []string{emailJSON, `{"type":"button","text_color":"#fff"}`}},
		{"blocks[1].id", []string{emailJSON, `{"type":"button","id":"no spaces"}`}},
		{"blocks[1].id", []string{`{"type":"email","id":"b_same"}`, `{"type":"button","id":"b_same"}`}},
		{"blocks[0].required", []string{`{"type":"email","required":"yes"}`, buttonJSON}},
	}
	for _, c := range cases {
		var blocks *[]json.RawMessage
		if c.blocks != nil {
			blocks = layout(t, c.blocks...)
		} else {
			blocks = &[]json.RawMessage{}
		}
		_, err := h.svc.Create(ctx, h.acc, Changes{Name: ptr("x"), Blocks: blocks})
		var re *RefError
		got := field(err)
		if errors.As(err, &re) {
			got = re.Field
		}
		if got != c.want {
			t.Errorf("%v: got %q, want %q (%v)", c.blocks, got, c.want, err)
		}
	}
	for want, width := range map[string]int{"width": MinWidth - 1, "width ": MaxWidth + 1} {
		if _, err := h.svc.Create(ctx, h.acc, Changes{Name: ptr("x"), Width: ptr(width)}); field(err) != strings.TrimSpace(want) {
			t.Errorf("width %d: %v", width, err)
		}
	}
	var n int
	_ = h.db.QueryRow(ctx, `SELECT count(*) FROM forms`).Scan(&n)
	if n != 0 {
		t.Errorf("%d forms saved by refused layouts", n)
	}
}

// A layout with every kind of block saves with its defaults filled in,
// reads back the same, and keeps the ids it was sent.
func TestEveryBlock(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.field(t, h.acc, "company", "Company size")
	h.field(t, h.acc, "role", "Role")
	h.field(t, h.acc, "origin", "Origin")
	bread, cake := h.tag(t, h.acc, "Bread"), h.tag(t, h.acc, "Cake")
	f, err := h.svc.Create(ctx, h.acc, Changes{Name: ptr("Everything"), Width: ptr(560), Blocks: layout(t,
		`{"type":"heading","text":"Join us","level":2}`,
		`{"type":"text","text":"Fresh **bread** news."}`,
		`{"type":"image","src":"https://img.example/loaf.png","alt":"A loaf","width":200}`,
		`{"type":"email","id":"b_mine","placeholder":"you@example.com"}`,
		`{"type":"first_name","label":"Your name","required":true}`,
		`{"type":"field","key":"company","input":"dropdown","options":[" Small ","Medium","Large"],"required":true}`,
		`{"type":"field","key":"role","label":"What you do","placeholder":"Baker"}`,
		`{"type":"tag_choices","choices":[{"tag_id":"`+bread+`"},{"tag_id":"`+strings.ToUpper(cake)+`","label":"Cakes"}]}`,
		`{"type":"consent","text":"I agree to the [privacy policy](https://bakery.example/privacy)."}`,
		`{"type":"hidden","key":"origin","value":" footer "}`,
		`{"type":"divider"}`,
		`{"type":"spacer","height":12}`,
		`{"type":"button","text":"Count me in","align":"center"}`,
	)})
	if err != nil {
		t.Fatal(err)
	}
	if f.Width != 560 || f.Version != 1 || len(f.Blocks) != 13 {
		t.Fatalf("form: width %d version %d, %d blocks", f.Width, f.Version, len(f.Blocks))
	}
	ids := map[string]bool{}
	for _, b := range f.Blocks {
		if b.ID == "" || ids[b.ID] {
			t.Errorf("block %+v has no id of its own", b)
		}
		ids[b.ID] = true
	}
	if f.Blocks[3].ID != "b_mine" || f.Blocks[3].Label != "Email" || !f.Blocks[3].Required || f.Blocks[3].Placeholder != "you@example.com" {
		t.Errorf("email block %+v", f.Blocks[3])
	}
	if b := f.Blocks[5]; b.Label != "Company size" || b.Input != InputDropdown || strings.Join(b.Options, "|") != "Small|Medium|Large" || !b.Required {
		t.Errorf("dropdown %+v", b)
	}
	if b := f.Blocks[6]; b.Label != "What you do" || b.Input != InputText || b.Placeholder != "Baker" {
		t.Errorf("text field %+v", b)
	}
	if b := f.Blocks[7]; b.Question != DefaultQuestion || len(b.Choices) != 2 || b.Choices[0] != (TagChoice{bread, "Bread"}) ||
		b.Choices[1] != (TagChoice{cake, "Cakes"}) {
		t.Errorf("tag choices %+v", b)
	}
	if b := f.Blocks[9]; b.Key != "origin" || b.Value != "footer" {
		t.Errorf("hidden %+v", b)
	}
	if b := f.Blocks[12]; b.Text != "Count me in" || b.Align != "center" || b.BackgroundColor != DefaultButtonColor || b.TextColor != DefaultButtonTextColor {
		t.Errorf("button %+v", b)
	}
	// fields and button_text are worked out from the blocks.
	if len(f.Fields) != 2 || f.Fields[0] != (Field{"email", "Email", true}) || f.Fields[1] != (Field{"first_name", "Your name", true}) ||
		f.ButtonText != "Count me in" {
		t.Errorf("fields %+v, button %q", f.Fields, f.ButtonText)
	}

	// The JSON is the API's: an image has no link, a text field lists no options.
	raw, _ := json.Marshal(f.Blocks)
	for _, want := range []string{`{"id":"` + f.Blocks[2].ID + `","type":"image","src":"https://img.example/loaf.png","alt":"A loaf","width":200,"align":"center"}`,
		`"type":"field","key":"role","input":"text","label":"What you do","placeholder":"Baker","required":false,"options":[]}`,
		`"type":"hidden","key":"origin","value":"footer"}`,
		`"type":"heading","text":"Join us","level":2,"align":"left"}`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("JSON lacks %s:\n%s", want, raw)
		}
	}

	// Sent back as it is, every id stays; a new block gets its own.
	var back []json.RawMessage
	_ = json.Unmarshal(raw, &back)
	back = append(back[:12], json.RawMessage(`{"type":"divider"}`), back[12])
	u, err := h.svc.Update(ctx, h.acc, f.ID, Changes{Blocks: &back, Version: ptr(1)})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 12 {
		if u.Blocks[i].ID != f.Blocks[i].ID {
			t.Errorf("block %d id %s, was %s", i, u.Blocks[i].ID, f.Blocks[i].ID)
		}
	}
	if u.Blocks[12].Type != BlockDivider || ids[u.Blocks[12].ID] || u.Blocks[13].ID != f.Blocks[12].ID || u.Version != 2 {
		t.Errorf("after adding a divider: %+v, version %d", u.Blocks[12:], u.Version)
	}
	g, err := h.svc.Get(ctx, h.acc, f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := json.Marshal(g.Blocks); string(got) != string(mustJSON(u.Blocks)) {
		t.Errorf("read back:\n%s\nsaved:\n%s", got, mustJSON(u.Blocks))
	}
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

// A stale version is refused and changes nothing; no version saves.
func TestVersion(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	f, err := h.svc.Create(ctx, h.acc, Changes{Name: ptr("Footer")})
	if err != nil || f.Version != 1 {
		t.Fatalf("create: %+v %v", f, err)
	}
	if f, err = h.svc.Update(ctx, h.acc, f.ID, Changes{Name: ptr("Footer 2"), Version: ptr(1)}); err != nil || f.Version != 2 {
		t.Fatalf("update at 1: %+v %v", f, err)
	}
	var ce *ChangedError
	if _, err := h.svc.Update(ctx, h.acc, f.ID, Changes{Name: ptr("Stale"), Version: ptr(1)}); !errors.As(err, &ce) || ce.Current != 2 {
		t.Errorf("stale version: %v", err)
	}
	if f, err = h.svc.Update(ctx, h.acc, f.ID, Changes{Name: ptr("No version")}); err != nil || f.Version != 3 || f.Name != "No version" {
		t.Errorf("no version: %+v %v", f, err)
	}
}

// Writing fields and button_text changes the email and name blocks and the
// button, and leaves every other block where it is.
func TestFieldsKeepCustomBlocks(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.field(t, h.acc, "company", "Company")
	f, err := h.svc.Create(ctx, h.acc, Changes{Name: ptr("Custom"), Blocks: layout(t,
		`{"type":"heading","text":"Join"}`,
		`{"type":"email","placeholder":"you@example.com"}`,
		`{"type":"field","key":"company"}`,
		`{"type":"last_name"}`,
		`{"type":"consent","text":"Yes please"}`,
		`{"type":"button","text":"Go","background_color":"#112233"}`,
	)})
	if err != nil {
		t.Fatal(err)
	}
	types := func(f *Form) string {
		var out []string
		for _, b := range f.Blocks {
			out = append(out, b.Type)
		}
		return strings.Join(out, ",")
	}
	// Relabel email, drop last name, add first name: it goes before the button.
	u, err := h.svc.Update(ctx, h.acc, f.ID, Changes{
		Fields:     &[]Field{{Name: "email", Label: "Your email", Required: true}, {Name: "first_name", Required: true}},
		ButtonText: ptr("Join us"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := types(u); got != "heading,email,field,consent,first_name,button" {
		t.Errorf("blocks %s", got)
	}
	if u.Blocks[1].ID != f.Blocks[1].ID || u.Blocks[1].Label != "Your email" || u.Blocks[1].Placeholder != "you@example.com" {
		t.Errorf("email block %+v", u.Blocks[1])
	}
	if b := u.Blocks[5]; b.ID != f.Blocks[5].ID || b.Text != "Join us" || b.BackgroundColor != "#112233" {
		t.Errorf("button %+v", b)
	}
	if u.Blocks[4].Label != "First name" || !u.Blocks[4].Required || u.ButtonText != "Join us" ||
		len(u.Fields) != 2 || u.Fields[1].Name != "first_name" {
		t.Errorf("form %+v", u)
	}
	// The order fields give fills the places those blocks hold.
	u, err = h.svc.Update(ctx, h.acc, f.ID, Changes{Fields: &[]Field{{Name: "first_name"}, {Name: "email", Required: true}}})
	if err != nil {
		t.Fatal(err)
	}
	if got := types(u); got != "heading,first_name,field,consent,email,button" {
		t.Errorf("reordered: %s", got)
	}
	// Sent with blocks, fields and button_text that are what the form has
	// now change nothing, so a form as read can go back with only its
	// blocks changed.
	raw, _ := json.Marshal(u.Blocks)
	edited := json.RawMessage(strings.Replace(string(raw), `"Join us"`, `"Sign me up"`, 1))
	var blocks []json.RawMessage
	_ = json.Unmarshal(edited, &blocks)
	fields := u.Fields
	u, err = h.svc.Update(ctx, h.acc, f.ID, Changes{Blocks: &blocks, Fields: &fields, ButtonText: ptr("Join us")})
	if err != nil || u.ButtonText != "Sign me up" {
		t.Errorf("blocks with unchanged button_text: %q %v", u.ButtonText, err)
	}
	// One that differs still applies on top.
	u, err = h.svc.Update(ctx, h.acc, f.ID, Changes{Blocks: &blocks, ButtonText: ptr("Subscribe")})
	if err != nil || u.ButtonText != "Subscribe" || types(u) != "heading,first_name,field,consent,email,button" {
		t.Errorf("blocks with a new button_text: %q %v", u.ButtonText, err)
	}
}

// A deleted tag drops off a form's tag choices; a block left with none
// stays, for the form to list as a problem, and the form can still be
// saved. Deleting the field a form uses is refused (package contacts).
func TestDeletedTagLeavesEmptyChoices(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	bread, cake := h.tag(t, h.acc, "Bread"), h.tag(t, h.acc, "Cake")
	f, err := h.svc.Create(ctx, h.acc, Changes{Name: ptr("Interests"), Blocks: layout(t, emailJSON,
		`{"type":"tag_choices","question":"Pick","choices":[{"tag_id":"`+bread+`"}]}`,
		`{"type":"tag_choices","question":"More","choices":[{"tag_id":"`+cake+`"}]}`,
		buttonJSON)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.Exec(ctx, `DELETE FROM tags WHERE id = $1`, bread); err != nil {
		t.Fatal(err)
	}
	g, err := h.svc.Get(ctx, h.acc, f.ID)
	if err != nil || len(g.Blocks) != 4 || len(g.Blocks[1].Choices) != 0 || len(g.Blocks[2].Choices) != 1 {
		t.Fatalf("after deleting the tag: %+v %v", g, err)
	}
	if list, _ := h.svc.List(ctx, h.acc, nil, 10); len(list) != 1 || len(list[0].Blocks[1].Choices) != 0 {
		t.Errorf("list: %+v", list)
	}
	if _, err := h.db.Exec(ctx, `UPDATE accounts SET status = 'active'`); err != nil {
		t.Fatal(err)
	}
	if p, _ := h.svc.Public(ctx, f.ID); p == nil || len(p.Blocks[1].Choices) != 0 {
		t.Errorf("public: %+v", p)
	}
	u, err := h.svc.Update(ctx, h.acc, f.ID, Changes{Name: ptr("Renamed")})
	if err != nil || len(u.Blocks[1].Choices) != 0 {
		t.Errorf("save with an empty block: %+v %v", u, err)
	}
	// Sending the empty block back is refused: it needs a tag again.
	raw, _ := json.Marshal(u.Blocks)
	var blocks []json.RawMessage
	_ = json.Unmarshal(raw, &blocks)
	if _, err := h.svc.Update(ctx, h.acc, f.ID, Changes{Blocks: &blocks}); field(err) != "blocks[1].choices" {
		t.Errorf("sending the empty block: %v", err)
	}
}

// A new form and a Mailchimp draft are made of blocks.
func TestNewFormsAreBlocks(t *testing.T) {
	f := newForm("acc")
	if len(f.Blocks) != 2 || f.Blocks[0].Type != BlockEmail || f.Blocks[1].Type != BlockButton || f.Blocks[1].Align != "full" ||
		f.Blocks[1].BackgroundColor != "#5562A3" || f.Width != DefaultWidth || f.ButtonText != DefaultButtonText {
		t.Errorf("new form %+v", f)
	}
}

func TestWithFields(t *testing.T) {
	order := func(blocks []Block) string {
		var out []string
		for _, b := range blocks {
			out = append(out, b.Type+"/"+b.Label)
		}
		return strings.Join(out, ",")
	}
	// With other blocks, a new one goes just before the button.
	blocks := []Block{{ID: "h", Type: BlockHeading}, {ID: "e", Type: BlockEmail, Label: "Email", Required: true}, {ID: "b", Type: BlockButton}}
	got := withFields(blocks, []Field{{Name: "last_name", Label: "Surname"}, {Name: "email", Label: "Email", Required: true}})
	if order(got) != "heading/,email/Email,last_name/Surname,button/" || got[1].ID != "e" || got[2].ID == "" {
		t.Errorf("with a heading: %s %+v", order(got), got)
	}
	// A form of fields alone takes the list's order, as before blocks.
	blocks = []Block{{ID: "e", Type: BlockEmail, Label: "Email", Required: true}, {ID: "b", Type: BlockButton}}
	got = withFields(blocks, []Field{{Name: "last_name", Label: "Surname"}, {Name: "email", Label: "Email", Required: true}})
	if order(got) != "last_name/Surname,email/Email,button/" || got[1].ID != "e" || got[0].ID == "" || got[2].ID != "b" {
		t.Errorf("fields alone: %s %+v", order(got), got)
	}
}
