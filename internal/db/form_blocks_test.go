package db

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"testing"

	"github.com/gremlin-technologies/mailgoose/internal/config"
	"github.com/gremlin-technologies/mailgoose/internal/emails"
	"github.com/gremlin-technologies/mailgoose/internal/forms"
)

// formBlocksMigration turns forms' fields into blocks (MG-149).
const formBlocksMigration = 66

// TestFormBlocksMigration checks that migration 00066 turns every shape a
// form could have before it (email alone or with either name or both, in
// any order, each name optional or required, default or own labels, any
// button text, drafts too) into blocks that read back with the same fields
// and button text, and a button in today's look; and that going down gives
// the same fields back.
func TestFormBlocksMigration(t *testing.T) {
	dsn := os.Getenv("MAILGOOSE_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("MAILGOOSE_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := Open(ctx, config.Database{URL: dsn}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	m, err := NewMigrator(pool)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Close() }()
	if _, err := m.Up(ctx); err != nil {
		t.Fatalf("up: %v", err)
	}
	defer func() {
		if _, err := pool.Exec(ctx, `DELETE FROM accounts`); err != nil {
			t.Error(err)
		}
		for {
			v, err := m.Down(ctx)
			if err != nil || len(v) == 0 {
				break
			}
		}
	}()
	for applied(ctx, t, m, formBlocksMigration) {
		if _, err := m.Down(ctx); err != nil {
			t.Fatalf("down: %v", err)
		}
	}

	var account string
	if err := pool.QueryRow(ctx, `INSERT INTO accounts (name) VALUES ('Bakery') RETURNING id`).Scan(&account); err != nil {
		t.Fatal(err)
	}
	type shape struct {
		fields []forms.Field
		button string
		draft  bool
	}
	email := forms.Field{Name: "email", Label: "Email", Required: true}
	var shapes []shape
	names := []string{"first_name", "last_name"}
	// Every order of email with no name, one name or both.
	orders := [][]string{{"email"}}
	for _, n := range names {
		orders = append(orders, []string{"email", n}, []string{n, "email"})
	}
	for _, p := range [][]int{{0, 1, 2}, {0, 2, 1}, {1, 0, 2}, {1, 2, 0}, {2, 0, 1}, {2, 1, 0}} {
		all := []string{"email", "first_name", "last_name"}
		orders = append(orders, []string{all[p[0]], all[p[1]], all[p[2]]})
	}
	for i, order := range orders {
		for _, variant := range []int{0, 1} {
			var fields []forms.Field
			for j, name := range order {
				if name == "email" {
					fl := email
					if variant == 1 {
						fl.Label = "Your email address"
					}
					fields = append(fields, fl)
					continue
				}
				fl := forms.Field{Name: name, Label: forms.DefaultLabels[name], Required: (i+j+variant)%2 == 0}
				if variant == 1 {
					fl.Label = "Your " + name
				}
				fields = append(fields, fl)
			}
			button := "Subscribe"
			if variant == 1 {
				button = fmt.Sprintf("Join us %d", i)
			}
			shapes = append(shapes, shape{fields: fields, button: button, draft: i%3 == 0})
		}
	}
	ids := make([]string, len(shapes))
	for i, s := range shapes {
		raw, _ := json.Marshal(s.fields)
		if err := pool.QueryRow(ctx, `
			INSERT INTO forms (account_id, name, fields, button_text, success_message, confirm_subject, confirm_text, signing_key, draft)
			VALUES ($1, $2, $3, $4, 'Thanks', 'Confirm', 'Please', '\x00', $5) RETURNING id`,
			account, fmt.Sprint("Form ", i), raw, s.button, s.draft).Scan(&ids[i]); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := m.Up(ctx); err != nil {
		t.Fatalf("up: %v", err)
	}
	svc := &forms.Service{DB: pool}
	for i, s := range shapes {
		f, err := svc.Get(ctx, account, ids[i])
		if err != nil {
			t.Fatalf("form %d: %v", i, err)
		}
		if !reflect.DeepEqual(f.Fields, s.fields) || f.ButtonText != s.button || f.Draft != s.draft {
			t.Errorf("form %d reads back fields %+v button %q, was %+v %q", i, f.Fields, f.ButtonText, s.fields, s.button)
		}
		last := f.Blocks[len(f.Blocks)-1]
		if len(f.Blocks) != len(s.fields)+1 || last.Type != forms.BlockButton || last.Align != "full" ||
			last.BackgroundColor != "#5562A3" || last.TextColor != "#ffffff" || f.Width != 420 || f.Version != 1 {
			t.Errorf("form %d: blocks %+v width %d version %d", i, f.Blocks, f.Width, f.Version)
		}
		seen := map[string]bool{}
		for _, b := range f.Blocks {
			if !emails.ValidBlockID(b.ID) || seen[b.ID] {
				t.Errorf("form %d: block id %q", i, b.ID)
			}
			seen[b.ID] = true
		}
	}

	// Down gives the same fields and button text back (taking any later
	// migrations down first).
	for applied(ctx, t, m, formBlocksMigration) {
		if _, err := m.Down(ctx); err != nil {
			t.Fatalf("down: %v", err)
		}
	}
	for i, s := range shapes {
		var raw []byte
		var button string
		if err := pool.QueryRow(ctx, `SELECT fields, button_text FROM forms WHERE id = $1`, ids[i]).Scan(&raw, &button); err != nil {
			t.Fatal(err)
		}
		var fields []forms.Field
		_ = json.Unmarshal(raw, &fields)
		if !reflect.DeepEqual(fields, s.fields) || button != s.button {
			t.Errorf("form %d after down: %s %q", i, raw, button)
		}
	}
}
