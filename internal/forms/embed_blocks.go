package forms

import (
	"html"
	"strconv"
	"strings"

	"github.com/gremlin-technologies/mailgoose/internal/emails"
	"github.com/gremlin-technologies/mailgoose/internal/render"
)

var esc = html.EscapeString

// Names a post carries for the blocks beyond email and names (MG-150).
const (
	// FieldPrefix starts a contact field block's name: field_<key>.
	FieldPrefix = "field_"
	// TagsField is the tag choices' name, once for each ticked tag id.
	TagsField = "tags"
	// ConsentField is the consent tick box's name; ConsentValue its value.
	ConsentField = "consent"
	ConsentValue = "yes"
	// ChooseOption is a dropdown's empty first option.
	ChooseOption = "Choose…"
	// RequiredMark follows a required field's label when the form also has
	// optional ones.
	RequiredMark = " (required)"
)

// FieldName is the name a contact field block posts as.
func FieldName(key string) string { return FieldPrefix + key }

// baseStyle is the style every form has had since before blocks.
const baseStyle = `<style>
.mg-form{display:grid;gap:12px;max-width:420px;font:inherit;color:inherit}
.mg-form .mg-field{display:grid;gap:4px}
.mg-form input{font:inherit;padding:10px 12px;border:1px solid #c8c8d0;border-radius:6px}
.mg-form .mg-button{font:inherit;font-weight:600;padding:10px 16px;border:0;border-radius:6px;background:#5562a3;color:#fff;cursor:pointer}
.mg-form .mg-button[disabled]{opacity:.6;cursor:default}
.mg-form .mg-hp{position:absolute;left:-10000px;width:1px;height:1px;overflow:hidden}
`

// extraStyles are the rules for the newer elements, each added only to a
// form that has them, in this order.
var extraStyles = []struct{ element, css string }{
	{"select", `.mg-form select{font:inherit;padding:10px 12px;border:1px solid #c8c8d0;border-radius:6px}`},
	{"choices", `.mg-form .mg-choices{display:grid;gap:8px;margin:0;padding:0;border:0;min-width:0}
.mg-form .mg-choices legend{padding:0;margin:0 0 4px}`},
	{"check", `.mg-form .mg-check{display:flex;gap:8px;align-items:flex-start}
.mg-form .mg-check input{flex:none;margin:.2em 0 0;padding:0}`},
	{"heading", `.mg-form h2,.mg-form h3,.mg-form h4{margin:0;line-height:1.3}
.mg-form h2{font-size:1.5em}
.mg-form h3{font-size:1.25em}
.mg-form h4{font-size:1.1em}`},
	{"text", `.mg-form .mg-text>*{margin:0 0 8px}
.mg-form .mg-text>:last-child{margin-bottom:0}
.mg-form .mg-text ul,.mg-form .mg-text ol{padding-left:24px}`},
	{"image", `.mg-form .mg-image img{display:inline-block;max-width:100%;height:auto;border:0}`},
	{"divider", `.mg-form .mg-divider{margin:0;border:0;border-top:1px solid #c8c8d0}`},
}

// cssColor writes a color as the base style does: lower case, and short
// where it can be (#ffffff is #fff).
func cssColor(c string) string {
	c = strings.ToLower(c)
	if len(c) == 7 && c[1] == c[2] && c[3] == c[4] && c[5] == c[6] {
		return "#" + c[1:2] + c[3:4] + c[5:6]
	}
	return c
}

// formStyle is the rules this form has of its own, scoped to it so two
// forms on one page keep their own: its width and its button's look, when
// they aren't the base style's.
func formStyle(f *Form, button *Block) string {
	scope := `.mg-form[data-mg-form="` + esc(f.ID) + `"]`
	var b strings.Builder
	if f.Width != 0 && f.Width != DefaultWidth {
		b.WriteString(scope + "{max-width:" + strconv.Itoa(f.Width) + "px}\n")
	}
	if button == nil {
		return b.String()
	}
	var rules []string
	if bg := cssColor(button.BackgroundColor); bg != "" && bg != "#5562a3" {
		rules = append(rules, "background:"+bg)
	}
	if fg := cssColor(button.TextColor); fg != "" && fg != "#fff" {
		rules = append(rules, "color:"+fg)
	}
	switch button.Align {
	case "left":
		rules = append(rules, "justify-self:start")
	case "center":
		rules = append(rules, "justify-self:center")
	case "right":
		rules = append(rules, "justify-self:end")
	}
	if len(rules) > 0 {
		b.WriteString(scope + " .mg-button{" + strings.Join(rules, ";") + "}\n")
	}
	return b.String()
}

// shown reports whether the embed draws a block that people fill in: a
// tag choices block that has lost every tag isn't drawn.
func shown(b *Block) bool {
	switch b.Type {
	case BlockEmail, BlockFirstName, BlockLastName, BlockField, BlockConsent:
		return true
	case BlockTagChoices:
		return len(b.Choices) > 0
	}
	return false
}

// marksRequired reports whether required fields' labels say so: on a form
// that mixes required and optional fields. A form of email, names and a
// button alone is drawn as before blocks, without the mark.
func marksRequired(blocks []Block) bool {
	plain, required, optional := true, false, false
	for i := range blocks {
		b := &blocks[i]
		if !b.isField() && b.Type != BlockButton {
			plain = false
		}
		if !shown(b) {
			continue
		}
		if b.Required {
			required = true
		} else {
			optional = true
		}
	}
	return !plain && required && optional
}

// label is a field's visible text, marked when it's required and the form
// marks them.
func label(text string, required, marks bool) string {
	if required && marks {
		return esc(text) + RequiredMark
	}
	return esc(text)
}

// writeBlock draws one block that isn't the button, noting in used which
// newer elements it needs styles for.
func writeBlock(w func(...string), b *Block, marks bool, used map[string]bool) {
	req := ""
	if b.Required {
		req = " required"
	}
	placeholder := ""
	if b.Placeholder != "" {
		placeholder = ` placeholder="` + esc(b.Placeholder) + `"`
	}
	switch b.Type {
	case BlockEmail, BlockFirstName, BlockLastName:
		typ, auto := "text", "given-name"
		switch b.Type {
		case BlockEmail:
			typ, auto = "email", "email"
		case BlockLastName:
			auto = "family-name"
		}
		w(`  <label class="mg-field">`, label(b.Label, b.Required, marks), "\n",
			`    <input type="`, typ, `" name="`, b.Type, `" autocomplete="`, auto, `"`, placeholder, req, ">\n",
			"  </label>\n")
	case BlockField:
		name := esc(FieldName(b.Key))
		w(`  <label class="mg-field">`, label(b.Label, b.Required, marks), "\n")
		if b.Input == InputDropdown {
			used["select"] = true
			w(`    <select name="`, name, `"`, req, ">\n",
				`      <option value="">`, ChooseOption, "</option>\n")
			for _, o := range b.Options {
				w(`      <option value="`, esc(o), `">`, esc(o), "</option>\n")
			}
			w("    </select>\n")
		} else {
			w(`    <input type="text" name="`, name, `" maxlength="`, strconv.Itoa(MaxValueChars), `"`, placeholder, req, ">\n")
		}
		w("  </label>\n")
	case BlockTagChoices:
		if len(b.Choices) == 0 {
			return
		}
		used["choices"], used["check"] = true, true
		w(`  <fieldset class="mg-choices">`, "\n",
			"    <legend>", label(b.Question, b.Required, marks), "</legend>\n")
		for _, c := range b.Choices {
			w(`    <label class="mg-check"><input type="checkbox" name="`, TagsField, `" value="`, esc(c.TagID), `"> `, esc(c.Label), "</label>\n")
		}
		w("  </fieldset>\n")
	case BlockConsent:
		used["check"] = true
		text := render.FormInlineHTML(b.Text)
		if marks {
			text += RequiredMark
		}
		w(`  <label class="mg-check"><input type="checkbox" name="`, ConsentField, `" value="`, ConsentValue, `" required> `, text, "</label>\n")
	case BlockHidden:
		// Applied by the server; nothing on the page can change it.
	default:
		writeContent(w, b.Content, used)
	}
}

// align is a content block's alignment as a style attribute; left, the
// default, has none.
func align(a string) string {
	if a == "center" || a == "right" {
		return ` style="text-align:` + a + `"`
	}
	return ""
}

// writeContent draws a heading, text, image, divider or spacer block as
// plain HTML.
func writeContent(w func(...string), c emails.Block, used map[string]bool) {
	switch c := c.(type) {
	case *emails.Heading:
		used["heading"] = true
		tag := "h" + strconv.Itoa(min(max(c.Level, 1), 3)+1)
		w("  <", tag, align(c.Align), ">", esc(render.WithoutTags(c.Text)), "</", tag, ">\n")
	case *emails.Text:
		used["text"] = true
		w(`  <div class="mg-text"`, align(c.Align), ">", render.FormHTML(c.Text), "</div>\n")
	case *emails.Image:
		used["image"] = true
		width := ""
		if c.Width != nil {
			width = ` width="` + strconv.Itoa(*c.Width) + `"`
		}
		w(`  <div class="mg-image"`, align(c.Align), `><img src="`, esc(c.Src), `" alt="`, esc(c.Alt), `"`, width, "></div>\n")
	case *emails.Divider:
		used["divider"] = true
		w(`  <hr class="mg-divider" style="border-top:`, strconv.Itoa(c.Thickness), `px solid `, esc(cssColor(c.Color)), `">`, "\n")
	case *emails.Spacer:
		w(`  <div class="mg-spacer" style="height:`, strconv.Itoa(c.Height), `px"></div>`, "\n")
	}
}
