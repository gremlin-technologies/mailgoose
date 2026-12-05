package db

import (
	"context"
	"os"
	"testing"

	"github.com/gremlin-technologies/mailgoose/internal/config"
)

// hostedFormsMigration gives every form a hosted page (MG-155).
const hostedFormsMigration = 67

// TestHostedFormsMigration checks that migration 00067 switches the hosted
// page on for forms made before it, with no page title and no hosted
// signups, and that going down turns hosted consent records back into
// form ones.
func TestHostedFormsMigration(t *testing.T) {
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
	for applied(ctx, t, m, hostedFormsMigration) {
		if _, err := m.Down(ctx); err != nil {
			t.Fatalf("down: %v", err)
		}
	}

	var account, form, contact string
	if err := pool.QueryRow(ctx, `INSERT INTO accounts (name) VALUES ('Bakery') RETURNING id`).Scan(&account); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO forms (account_id, name, blocks, success_message, confirm_subject, confirm_text, signing_key, signup_count)
		VALUES ($1, 'Footer', '[]', 'Thanks', 'Confirm', 'Please', '\x00', 4) RETURNING id`,
		account).Scan(&form); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO contacts (account_id, email, status, source) VALUES ($1, 'ann@example.com', 'subscribed', 'form') RETURNING id`,
		account).Scan(&contact); err != nil {
		t.Fatal(err)
	}

	if _, err := m.Up(ctx); err != nil {
		t.Fatalf("up: %v", err)
	}
	var hosted bool
	var title string
	var signups, hostedSignups int
	if err := pool.QueryRow(ctx, `SELECT hosted, page_title, signup_count, hosted_signup_count FROM forms WHERE id = $1`, form).
		Scan(&hosted, &title, &signups, &hostedSignups); err != nil {
		t.Fatal(err)
	}
	if !hosted || title != "" || signups != 4 || hostedSignups != 0 {
		t.Fatalf("after up: hosted %v, title %q, signups %d, hosted signups %d", hosted, title, signups, hostedSignups)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO consents (account_id, contact_id, form_id, source, ip, wording)
		VALUES ($1, $2, $3, 'hosted', '192.0.2.1', '{}')`, account, contact, form); err != nil {
		t.Fatalf("a hosted consent: %v", err)
	}

	// Down keeps the consent record, as one from the form.
	for applied(ctx, t, m, hostedFormsMigration) {
		if _, err := m.Down(ctx); err != nil {
			t.Fatalf("down: %v", err)
		}
	}
	var source string
	if err := pool.QueryRow(ctx, `SELECT source FROM consents WHERE form_id = $1`, form).Scan(&source); err != nil || source != "form" {
		t.Fatalf("after down: %q %v", source, err)
	}
}
