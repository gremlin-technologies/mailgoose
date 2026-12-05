package forms

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/gremlin-technologies/mailgoose/internal/emails"
)

// A form's layout is an ordered list of blocks, one column (MG-149,
// docs/form-builder.md): field blocks people fill in, content blocks
// shared with the email designer, and one button, last.

// Block types.
const (
	BlockEmail      = FieldEmail
	BlockFirstName  = FieldFirstName
	BlockLastName   = FieldLastName
	BlockField      = "field"
	BlockTagChoices = "tag_choices"
	BlockConsent    = "consent"
	BlockHidden     = "hidden"
	BlockHeading    = emails.TypeHeading
	BlockText       = emails.TypeText
	BlockImage      = emails.TypeImage
	BlockDivider    = emails.TypeDivider
	BlockSpacer     = emails.TypeSpacer
	BlockButton     = "button"
)

// BlockTypes lists every block type a form can have, in the order the docs
// give them.
var BlockTypes = []string{BlockEmail, BlockFirstName, BlockLastName, BlockField, BlockTagChoices, BlockConsent, BlockHidden,
	BlockHeading, BlockText, BlockImage, BlockDivider, BlockSpacer, BlockButton}

// contentTypes are the blocks a form shares with emails.
var contentTypes = []string{BlockHeading, BlockText, BlockImage, BlockDivider, BlockSpacer}

// The inputs a contact field block can have.
const (
	InputText     = "text"
	InputDropdown = "dropdown"
)

// ButtonAligns are where a form's button can sit; full is the form's whole
// width, as every form's button was before blocks.
var ButtonAligns = []string{"left", "center", "right", "full"}

// Limits and defaults of a layout.
const (
	MaxBlocks           = 30
	MaxPlaceholderChars = 100
	MaxOptions          = 50
	MaxOptionChars      = 100
	MaxChoices          = 20
	MaxConsentChars     = 500
	MaxValueChars       = 500

	MinWidth     = 280
	MaxWidth     = 720
	DefaultWidth = 420

	DefaultButtonAlign     = "full"
	DefaultButtonColor     = "#5562A3"
	DefaultButtonTextColor = "#ffffff"
	DefaultQuestion        = "I'm interested in"
)

// TagChoice is one tag a tag choices block offers, with its label.
type TagChoice struct {
	TagID string `json:"tag_id"`
	Label string `json:"label"`
}

// Block is one block of a form. Which fields mean anything depends on Type;
// MarshalJSON writes only those.
type Block struct {
	ID   string
	Type string
	// Label, Placeholder and Required: email, first_name, last_name and
	// field. Required also for tag_choices.
	Label       string
	Placeholder string
	Required    bool
	// Key is the contact field a field or hidden block fills in.
	Key string
	// Input and Options: field.
	Input   string
	Options []string
	// Question and Choices: tag_choices.
	Question string
	Choices  []TagChoice
	// Text: consent (the Markdown subset) and button.
	Text string
	// Value: hidden.
	Value string
	// Align and the colors: button.
	Align           string
	BackgroundColor string
	TextColor       string
	// Content is a heading, text, image, divider or spacer block, as an
	// email has it. An image's link is always nil.
	Content emails.Block
}

func (b Block) isField() bool {
	return b.Type == BlockEmail || b.Type == BlockFirstName || b.Type == BlockLastName
}

// MarshalJSON writes the block as the API's FormBlock of its type.
func (b Block) MarshalJSON() ([]byte, error) {
	switch b.Type {
	case BlockEmail, BlockFirstName, BlockLastName:
		return json.Marshal(struct {
			ID          string `json:"id"`
			Type        string `json:"type"`
			Label       string `json:"label"`
			Placeholder string `json:"placeholder"`
			Required    bool   `json:"required"`
		}{b.ID, b.Type, b.Label, b.Placeholder, b.Required})
	case BlockField:
		options := b.Options
		if options == nil {
			options = []string{}
		}
		return json.Marshal(struct {
			ID          string   `json:"id"`
			Type        string   `json:"type"`
			Key         string   `json:"key"`
			Input       string   `json:"input"`
			Label       string   `json:"label"`
			Placeholder string   `json:"placeholder"`
			Required    bool     `json:"required"`
			Options     []string `json:"options"`
		}{b.ID, b.Type, b.Key, b.Input, b.Label, b.Placeholder, b.Required, options})
	case BlockTagChoices:
		choices := b.Choices
		if choices == nil {
			choices = []TagChoice{}
		}
		return json.Marshal(struct {
			ID       string      `json:"id"`
			Type     string      `json:"type"`
			Question string      `json:"question"`
			Choices  []TagChoice `json:"choices"`
			Required bool        `json:"required"`
		}{b.ID, b.Type, b.Question, choices, b.Required})
	case BlockConsent:
		return json.Marshal(struct {
			ID   string `json:"id"`
			Type string `json:"type"`
			Text string `json:"text"`
		}{b.ID, b.Type, b.Text})
	case BlockHidden:
		return json.Marshal(struct {
			ID    string `json:"id"`
			Type  string `json:"type"`
			Key   string `json:"key"`
			Value string `json:"value"`
		}{b.ID, b.Type, b.Key, b.Value})
	case BlockButton:
		return json.Marshal(struct {
			ID              string `json:"id"`
			Type            string `json:"type"`
			Text            string `json:"text"`
			Align           string `json:"align"`
			BackgroundColor string `json:"background_color"`
			TextColor       string `json:"text_color"`
		}{b.ID, b.Type, b.Text, b.Align, b.BackgroundColor, b.TextColor})
	}
	if img, ok := b.Content.(*emails.Image); ok {
		// A form's image has no link: a click shouldn't leave the page.
		return json.Marshal(struct {
			ID    string `json:"id"`
			Type  string `json:"type"`
			Src   string `json:"src"`
			Alt   string `json:"alt"`
			Width *int   `json:"width"`
			Align string `json:"align"`
		}{img.ID, img.Type, img.Src, img.Alt, img.Width, img.Align})
	}
	if b.Content != nil {
		return json.Marshal(b.Content)
	}
	return nil, fmt.Errorf("forms: block %s has unknown type %q", b.ID, b.Type)
}

var hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// oneLine checks an optional line of text, after trimming, at path.
func oneLine(path, v string, max int) (string, error) {
	v = strings.TrimSpace(v)
	if utf8.RuneCountInString(v) > max || strings.ContainsAny(v, "\r\n") {
		return v, invalid(path, "is one line of up to %d characters", max)
	}
	return v, nil
}

// decodeStrict reads raw into v, refusing fields v doesn't have.
func decodeStrict(raw json.RawMessage, v any, path, typ string) error {
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		var typeErr *json.UnmarshalTypeError
		switch {
		case errors.As(err, &typeErr):
			field := typeErr.Field
			if i := strings.LastIndex(field, "."); i >= 0 {
				field = field[i+1:]
			}
			if field == "" {
				return invalid(path, "must be a %s block object", typ)
			}
			return invalid(path+"."+field, "must be %s, not a JSON %s", kindName(typeErr.Type.Kind().String()), typeErr.Value)
		case strings.HasPrefix(err.Error(), "json: unknown field "):
			field := strings.Trim(strings.TrimPrefix(err.Error(), "json: unknown field "), `"`)
			return invalid(path+"."+field, "isn't a field %s blocks have", typ)
		default:
			return invalid(path, "isn't a valid %s block: %v", typ, err)
		}
	}
	return nil
}

func kindName(goKind string) string {
	switch goKind {
	case "string":
		return "a string"
	case "bool":
		return "true or false"
	case "slice":
		return "a list"
	case "struct", "map":
		return "an object"
	case "int", "int64":
		return "a whole number"
	default:
		return "a " + goKind
	}
}

// parseBlocks reads and checks a layout's blocks one by one, filling in
// defaults. stored is true for a layout read back from the database, whose
// tag choices may have lost every tag (deleted tags drop off). Rules about
// the layout as a whole are checkLayout's, and whether keys and tags are
// the account's is checkRefs'.
func parseBlocks(raws []json.RawMessage, stored bool) ([]Block, error) {
	if raws == nil {
		return nil, invalid("blocks", "is a list of blocks")
	}
	if len(raws) > MaxBlocks {
		return nil, invalid("blocks", "has %d blocks; a form holds at most %d", len(raws), MaxBlocks)
	}
	out := make([]Block, 0, len(raws))
	ids := map[string]string{}
	for i, raw := range raws {
		path := fmt.Sprintf("blocks[%d]", i)
		b, err := parseBlock(raw, path, stored)
		if err != nil {
			return nil, err
		}
		if b.ID != "" {
			if !emails.ValidBlockID(b.ID) {
				return nil, invalid(path+".id", "is 1 to 40 letters, digits, - or _; leave it out to get a new one")
			}
			if prev, ok := ids[b.ID]; ok {
				return nil, invalid(path+".id", "%q is already the id of %s", b.ID, prev)
			}
			ids[b.ID] = path
		}
		out = append(out, b)
	}
	// New blocks get ids once every id the layout brought is known.
	for i := range out {
		if out[i].ID != "" {
			continue
		}
		id := emails.NewBlockID()
		for ids[id] != "" {
			id = emails.NewBlockID()
		}
		ids[id] = "new"
		out[i].ID = id
		if out[i].Content != nil {
			emails.SetBlockID(out[i].Content, id)
		}
	}
	return out, nil
}

func parseBlock(raw json.RawMessage, path string, stored bool) (Block, error) {
	var head struct {
		Type *string `json:"type"`
	}
	if err := json.Unmarshal(raw, &head); err != nil {
		return Block{}, invalid(path, "must be a block object with a type")
	}
	if head.Type == nil {
		return Block{}, invalid(path+".type", "is missing; it's one of %s", strings.Join(BlockTypes, ", "))
	}
	t := *head.Type
	switch t {
	case BlockEmail, BlockFirstName, BlockLastName:
		var in struct {
			ID          string `json:"id"`
			Type        string `json:"type"`
			Label       string `json:"label"`
			Placeholder string `json:"placeholder"`
			Required    *bool  `json:"required"`
		}
		if err := decodeStrict(raw, &in, path, t); err != nil {
			return Block{}, err
		}
		b := Block{ID: in.ID, Type: t, Required: t == BlockEmail}
		if in.Required != nil {
			if t == BlockEmail && !*in.Required {
				return Block{}, invalid(path+".required", "email is always required")
			}
			b.Required = *in.Required
		}
		var err error
		if b.Label, err = oneLine(path+".label", in.Label, MaxLabelChars); err != nil {
			return Block{}, err
		}
		if b.Label == "" {
			b.Label = DefaultLabels[t]
		}
		if b.Placeholder, err = oneLine(path+".placeholder", in.Placeholder, MaxPlaceholderChars); err != nil {
			return Block{}, err
		}
		return b, nil
	case BlockField:
		var in struct {
			ID          string   `json:"id"`
			Type        string   `json:"type"`
			Key         string   `json:"key"`
			Input       string   `json:"input"`
			Label       string   `json:"label"`
			Placeholder string   `json:"placeholder"`
			Required    bool     `json:"required"`
			Options     []string `json:"options"`
		}
		if err := decodeStrict(raw, &in, path, t); err != nil {
			return Block{}, err
		}
		b := Block{ID: in.ID, Type: t, Key: strings.TrimSpace(in.Key), Input: in.Input, Required: in.Required}
		if b.Key == "" {
			return Block{}, invalid(path+".key", "names the contact field, by its key")
		}
		var err error
		if b.Label, err = oneLine(path+".label", in.Label, MaxLabelChars); err != nil {
			return Block{}, err
		}
		if b.Placeholder, err = oneLine(path+".placeholder", in.Placeholder, MaxPlaceholderChars); err != nil {
			return Block{}, err
		}
		if b.Input == "" {
			b.Input = InputText
		}
		switch b.Input {
		case InputText:
			if len(in.Options) > 0 {
				return Block{}, invalid(path+".options", "are for a dropdown; a text input has none")
			}
		case InputDropdown:
			if b.Placeholder != "" {
				return Block{}, invalid(path+".placeholder", "is for a text input; a dropdown has none")
			}
			if len(in.Options) == 0 || len(in.Options) > MaxOptions {
				return Block{}, invalid(path+".options", "a dropdown has 1 to %d options", MaxOptions)
			}
			seen := map[string]bool{}
			for j, o := range in.Options {
				op := fmt.Sprintf("%s.options[%d]", path, j)
				o, err := oneLine(op, o, MaxOptionChars)
				if err != nil {
					return Block{}, err
				}
				if o == "" {
					return Block{}, invalid(op, "is empty")
				}
				if seen[o] {
					return Block{}, invalid(op, "%q is in the list twice", o)
				}
				seen[o] = true
				b.Options = append(b.Options, o)
			}
		default:
			return Block{}, invalid(path+".input", "is text or dropdown")
		}
		return b, nil
	case BlockTagChoices:
		var in struct {
			ID       string      `json:"id"`
			Type     string      `json:"type"`
			Question string      `json:"question"`
			Choices  []TagChoice `json:"choices"`
			Required bool        `json:"required"`
		}
		if err := decodeStrict(raw, &in, path, t); err != nil {
			return Block{}, err
		}
		b := Block{ID: in.ID, Type: t, Required: in.Required, Choices: []TagChoice{}}
		var err error
		if b.Question, err = oneLine(path+".question", in.Question, MaxLabelChars); err != nil {
			return Block{}, err
		}
		if b.Question == "" {
			b.Question = DefaultQuestion
		}
		if (len(in.Choices) == 0 && !stored) || len(in.Choices) > MaxChoices {
			return Block{}, invalid(path+".choices", "offers 1 to %d tags", MaxChoices)
		}
		for j, c := range in.Choices {
			cp := fmt.Sprintf("%s.choices[%d]", path, j)
			c.TagID = strings.TrimSpace(c.TagID)
			if c.TagID == "" {
				return Block{}, invalid(cp+".tag_id", "is one of the account's tag ids")
			}
			if c.Label, err = oneLine(cp+".label", c.Label, MaxLabelChars); err != nil {
				return Block{}, err
			}
			b.Choices = append(b.Choices, c)
		}
		return b, nil
	case BlockConsent:
		var in struct {
			ID   string `json:"id"`
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if err := decodeStrict(raw, &in, path, t); err != nil {
			return Block{}, err
		}
		text := strings.TrimSpace(in.Text)
		if text == "" || utf8.RuneCountInString(text) > MaxConsentChars {
			return Block{}, invalid(path+".text", "is 1 to %d characters", MaxConsentChars)
		}
		return Block{ID: in.ID, Type: t, Text: text, Required: true}, nil
	case BlockHidden:
		var in struct {
			ID    string `json:"id"`
			Type  string `json:"type"`
			Key   string `json:"key"`
			Value string `json:"value"`
		}
		if err := decodeStrict(raw, &in, path, t); err != nil {
			return Block{}, err
		}
		b := Block{ID: in.ID, Type: t, Key: strings.TrimSpace(in.Key)}
		if b.Key == "" {
			return Block{}, invalid(path+".key", "names the contact field, by its key")
		}
		var err error
		if b.Value, err = oneLine(path+".value", in.Value, MaxValueChars); err != nil {
			return Block{}, err
		}
		if b.Value == "" {
			return Block{}, invalid(path+".value", "is one line of 1 to %d characters", MaxValueChars)
		}
		return b, nil
	case BlockButton:
		in := struct {
			ID              string `json:"id"`
			Type            string `json:"type"`
			Text            string `json:"text"`
			Align           string `json:"align"`
			BackgroundColor string `json:"background_color"`
			TextColor       string `json:"text_color"`
		}{Text: DefaultButtonText, Align: DefaultButtonAlign, BackgroundColor: DefaultButtonColor, TextColor: DefaultButtonTextColor}
		if err := decodeStrict(raw, &in, path, t); err != nil {
			return Block{}, err
		}
		b := Block{ID: in.ID, Type: t, Align: in.Align, BackgroundColor: in.BackgroundColor, TextColor: in.TextColor}
		var err error
		if b.Text, err = buttonText(path+".text", in.Text); err != nil {
			return Block{}, err
		}
		if !slices.Contains(ButtonAligns, b.Align) {
			return Block{}, invalid(path+".align", "is one of %s", strings.Join(ButtonAligns, ", "))
		}
		for field, v := range map[string]string{"background_color": b.BackgroundColor, "text_color": b.TextColor} {
			if !hexColor.MatchString(v) {
				return Block{}, invalid(path+"."+field, "is a color like #5562A3")
			}
		}
		return b, nil
	case BlockHeading, BlockText, BlockImage, BlockDivider, BlockSpacer:
		c, err := emails.ParseBlock(raw, path, contentTypes...)
		var de *emails.DocError
		if errors.As(err, &de) {
			return Block{}, invalid(de.Path, "%s", de.Message)
		}
		if err != nil {
			return Block{}, err
		}
		if img, ok := c.(*emails.Image); ok && img.Href != nil {
			return Block{}, invalid(path+".href", "a form's image has no link, so a click on it doesn't leave the page")
		}
		return Block{ID: c.BlockID(), Type: t, Content: c}, nil
	}
	return Block{}, invalid(path+".type", "%q isn't a block a form can have; use one of %s", t, strings.Join(BlockTypes, ", "))
}

// buttonText checks a button's words.
func buttonText(path, v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" || utf8.RuneCountInString(v) > MaxButtonChars || strings.ContainsAny(v, "\r\n") {
		return v, invalid(path, "the button text is one line of 1 to %d characters", MaxButtonChars)
	}
	return v, nil
}

// checkLayout checks the rules a layout has as a whole: one email and one
// button, the button last; at most one first name, last name and consent;
// each contact field once, shown or hidden; each tag offered once.
func checkLayout(blocks []Block) error {
	if len(blocks) > MaxBlocks {
		return invalid("blocks", "has %d blocks; a form holds at most %d", len(blocks), MaxBlocks)
	}
	once := map[string]string{} // type -> path of the first
	keys := map[string]Block{}
	tags := map[string]string{}
	for i, b := range blocks {
		path := fmt.Sprintf("blocks[%d]", i)
		switch b.Type {
		case BlockEmail, BlockFirstName, BlockLastName, BlockConsent, BlockButton:
			if prev, ok := once[b.Type]; ok {
				return invalid(path+".type", "a form has one %s block, and %s is one already", strings.ReplaceAll(b.Type, "_", " "), prev)
			}
			once[b.Type] = path
		case BlockField, BlockHidden:
			if prev, ok := keys[b.Key]; ok {
				if prev.Type == b.Type {
					return invalid(path+".key", "the field %s is on the form already", b.Key)
				}
				return invalid(path+".key", "the field %s is on the form already as a %s field; a field is shown or hidden, not both",
					b.Key, map[string]string{BlockField: "shown", BlockHidden: "hidden"}[prev.Type])
			}
			keys[b.Key] = b
		case BlockTagChoices:
			for j, c := range b.Choices {
				if prev, ok := tags[c.TagID]; ok {
					return invalid(fmt.Sprintf("%s.choices[%d].tag_id", path, j), "the tag is offered already, at %s", prev)
				}
				tags[c.TagID] = fmt.Sprintf("%s.choices[%d]", path, j)
			}
		}
		if b.Type == BlockButton && i != len(blocks)-1 {
			return invalid(path, "the button is always the last block")
		}
	}
	if _, ok := once[BlockEmail]; !ok {
		return invalid("blocks", "every form has an email block")
	}
	if _, ok := once[BlockButton]; !ok {
		return invalid("blocks", "every form ends with a button block")
	}
	return nil
}

// withFields fits the layout to a field list as `fields` writes it: the
// email, first name and last name blocks it names are kept (relabelled and
// with their required switch), added, or removed when it leaves them out.
// A form of those blocks and its button alone is laid out in the list's
// order, as forms were before blocks. Otherwise every other block stays
// where it is: the blocks kept fill the places those blocks held, in the
// list's order, and new ones go just before the button.
func withFields(blocks []Block, fields []Field) []Block {
	byType := map[string]Block{}
	var slots []int
	onlyFields := true
	for i, b := range blocks {
		switch {
		case b.isField():
			byType[b.Type] = b
			slots = append(slots, i)
		case b.Type != BlockButton:
			onlyFields = false
		}
	}
	var kept, added []Block
	for _, fl := range fields {
		b, ok := byType[fl.Name]
		if !ok {
			b = Block{ID: emails.NewBlockID(), Type: fl.Name}
		}
		b.Label, b.Required = fl.Label, fl.Required
		if ok || onlyFields {
			kept = append(kept, b)
		} else {
			added = append(added, b)
		}
	}
	out := make([]Block, 0, len(blocks)+len(fields))
	if onlyFields {
		out = append(out, kept...)
		for _, b := range blocks {
			if b.Type == BlockButton {
				out = append(out, b)
			}
		}
		return out
	}
	next := 0
	for i, b := range blocks {
		if slices.Contains(slots, i) {
			if next < len(kept) {
				out = append(out, kept[next])
				next++
			}
			continue
		}
		if b.Type == BlockButton {
			out = append(out, added...)
			added = nil
		}
		out = append(out, b)
	}
	return append(out, added...)
}

// derive works out the Fields and ButtonText the API still gives from the
// blocks.
func (f *Form) derive() {
	f.Fields = []Field{}
	f.ButtonText = ""
	for _, b := range f.Blocks {
		switch {
		case b.isField():
			f.Fields = append(f.Fields, Field{Name: b.Type, Label: b.Label, Required: b.Required})
		case b.Type == BlockButton:
			f.ButtonText = b.Text
		}
	}
}

// fieldBlock is a new email, first name or last name block.
func fieldBlock(name string, required bool) Block {
	return Block{ID: emails.NewBlockID(), Type: name, Label: DefaultLabels[name], Required: required || name == BlockEmail}
}

// buttonBlock is a new button with the default look.
func buttonBlock(text string) Block {
	return Block{ID: emails.NewBlockID(), Type: BlockButton, Text: text, Align: DefaultButtonAlign,
		BackgroundColor: DefaultButtonColor, TextColor: DefaultButtonTextColor}
}
