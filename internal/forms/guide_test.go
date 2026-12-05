package forms

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// The agent guide's signup form example (MG-154) is checked here as the
// guide has it, read from the guide's source: its layout is one the API
// takes, and its embed code has the dropdown, the tag choices and the
// consent box. scripts/e2e-cli.sh runs the same JSON through the CLI
// against the local stack and signs up through it.

// guideFormJSON is the first JSON code block after the guide's "A worked
// example: a signup form" heading.
func guideFormJSON(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile("../cli/agentguide.md")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(raw), "\n### A worked example: a signup form\n")
	if !ok {
		t.Fatal("the agent guide has no signup form example")
	}
	_, rest, ok = strings.Cut(rest, "\n```json\n")
	if !ok {
		t.Fatal("the signup form example has no JSON block")
	}
	body, _, ok := strings.Cut(rest, "\n```\n")
	if !ok {
		t.Fatal("the signup form example's JSON block doesn't end")
	}
	return body
}

func TestAgentGuideFormExample(t *testing.T) {
	const news, events = "0b0e8e0a-1111-4c1e-9f0a-1b2c3d4e5f60", "0b0e8e0a-2222-4c1e-9f0a-1b2c3d4e5f60"
	text := guideFormJSON(t)
	for _, p := range []string{"<news-tag-id>", "<events-tag-id>"} {
		if !strings.Contains(text, p) {
			t.Fatalf("the example lacks %s:\n%s", p, text)
		}
	}
	text = strings.NewReplacer("<news-tag-id>", news, "<events-tag-id>", events).Replace(text)

	var doc struct {
		Name   string            `json:"name"`
		Blocks []json.RawMessage `json:"blocks"`
	}
	if err := json.Unmarshal([]byte(text), &doc); err != nil {
		t.Fatalf("the example isn't JSON: %v\n%s", err, text)
	}
	if doc.Name == "" {
		t.Error("the example has no name, which form create needs")
	}
	blocks, err := parseBlocks(doc.Blocks, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkLayout(blocks); err != nil {
		t.Fatal(err)
	}
	var types []string
	for _, b := range blocks {
		types = append(types, b.Type)
	}
	if got, want := strings.Join(types, ","), "heading,email,first_name,field,tag_choices,consent,hidden,button"; got != want {
		t.Errorf("block types = %s, want %s", got, want)
	}

	html := MakeEmbed(goldenForm(blocks...), goldenBase, goldenNow).HTML
	for _, want := range []string{
		`<select name="field_team_size" required>`,
		`<option value="2 to 10">2 to 10</option>`,
		`<input type="checkbox" name="tags" value="` + events + `"> Events</label>`,
		`<input type="checkbox" name="consent" value="yes" required>`,
		`<a href="https://example.com/privacy">privacy policy</a>`,
		`Sign me up</button>`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("the embed code lacks %s:\n%s", want, html)
		}
	}
	// The hidden value is set by the server and never in the page.
	if strings.Contains(html, "field_origin") || strings.Contains(html, `value="footer"`) {
		t.Errorf("the embed code shows the hidden value:\n%s", html)
	}
}
