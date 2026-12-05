// Package dbtest gives tests a migrated Postgres database of their own.
//
// Tests that need Postgres call New. It skips the test unless
// MAILGOOSE_TEST_DATABASE_URL is set (CI and `make test-db` set it). Each
// call gets a fresh database, so tests and packages that run in parallel
// never see each other's rows or migrations, and the database is dropped
// when the test ends.
//
// Running every migration for every test took most of a test's time (MG-156),
// so the migrations run once into a template database, named after a hash of
// the migrations, and each test's database is a copy of it (CREATE DATABASE
// ... TEMPLATE). Test processes share the template; an advisory lock lets
// one build it while the others wait. A role that can't create databases
// gets the old way instead: a fresh schema in the given database, migrated
// for the test.
package dbtest

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/gremlin-technologies/mailgoose/internal/db"
)

// EnvURL names the variable that points tests at a throwaway database.
const EnvURL = "MAILGOOSE_TEST_DATABASE_URL"

// New returns a pool on a new database (or schema) with every migration
// applied.
func New(t testing.TB) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv(EnvURL)
	if dsn == "" {
		t.Skip(EnvURL + " not set")
	}
	tpl, admin, err := templateFor(dsn)
	if err != nil {
		t.Fatalf("template database: %v", err)
	}
	if tpl == "" {
		return newSchema(t, dsn)
	}
	return newDatabase(t, dsn, tpl, admin)
}

// newDatabase copies the template into a database of the test's own. admin
// is the process's pool on dsn's database, for creating and dropping.
func newDatabase(t testing.TB, dsn, tpl string, admin *pgxpool.Pool) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()
	name := "mailgoose_test_" + randomHex(t)

	if _, err := admin.Exec(ctx, "CREATE DATABASE "+ident(name)+" TEMPLATE "+ident(tpl)); err != nil {
		t.Fatalf("create database: %v", err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(context.Background(), "DROP DATABASE "+ident(name)+" WITH (FORCE)"); err != nil {
			t.Errorf("drop database %s: %v", name, err)
		}
	})

	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.Database = name
	// A test's database is thrown away, so its commits needn't wait for the
	// disk; nothing a test can see changes.
	cfg.ConnConfig.RuntimeParams["synchronous_commit"] = "off"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// newSchema migrates a new schema in the given database, for a role that
// can't create databases.
func newSchema(t testing.TB, dsn string) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()
	schema := "test_" + randomHex(t)

	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = admin.Close(ctx) }()
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+ident(schema)); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	t.Cleanup(func() {
		c, err := pgx.Connect(context.Background(), dsn)
		if err != nil {
			t.Errorf("drop schema %s: %v", schema, err)
			return
		}
		defer func() { _ = c.Close(context.Background()) }()
		if _, err := c.Exec(context.Background(), "DROP SCHEMA "+ident(schema)+" CASCADE"); err != nil {
			t.Errorf("drop schema %s: %v", schema, err)
		}
	})

	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	// The schema is this test's alone, so it needs no migration lock.
	if err := migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return pool
}

// shared is the template database this process copies, and a pool for
// creating and dropping copies, worked out once. The pool stays open for the
// life of the test process.
var shared struct {
	sync.Mutex
	done  bool
	name  string
	admin *pgxpool.Pool
	err   error
}

// templateFor returns the migrated template database for dsn's server,
// building it if no process has yet, and the pool to copy it with. It
// returns "" when the role can't create databases.
func templateFor(dsn string) (string, *pgxpool.Pool, error) {
	shared.Lock()
	defer shared.Unlock()
	if !shared.done {
		shared.done = true
		shared.name, shared.err = buildTemplate(context.Background(), dsn)
		if shared.err == nil && shared.name != "" {
			shared.admin, shared.err = pgxpool.New(context.Background(), dsn)
		}
	}
	return shared.name, shared.admin, shared.err
}

func buildTemplate(ctx context.Context, dsn string) (string, error) {
	sum, err := migrationsHash()
	if err != nil {
		return "", err
	}
	name := "mailgoose_template_" + sum

	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return "", fmt.Errorf("connect: %w", err)
	}
	defer func() { _ = admin.Close(ctx) }()

	var canCreate bool
	if err := admin.QueryRow(ctx,
		`SELECT rolcreatedb OR rolsuper FROM pg_roles WHERE rolname = current_user`).Scan(&canCreate); err != nil {
		return "", fmt.Errorf("check privileges: %w", err)
	}
	if !canCreate {
		return "", nil
	}

	// Other test processes (go test runs packages at once) wait here while
	// one builds the template. The lock is the session's, so it goes with
	// the connection if this process dies.
	if _, err := admin.Exec(ctx, `SELECT pg_advisory_lock(hashtext($1))`, name); err != nil {
		return "", fmt.Errorf("lock: %w", err)
	}
	defer func() { _, _ = admin.Exec(ctx, `SELECT pg_advisory_unlock(hashtext($1))`, name) }()

	var isTemplate bool
	err = admin.QueryRow(ctx, `SELECT datistemplate FROM pg_database WHERE datname = $1`, name).Scan(&isTemplate)
	switch {
	case err == nil && isTemplate:
		return name, nil
	case err == nil:
		// A build that stopped midway; it's marked a template only at the end.
		if _, err := admin.Exec(ctx, "DROP DATABASE "+ident(name)+" WITH (FORCE)"); err != nil {
			return "", fmt.Errorf("drop unfinished template: %w", err)
		}
	case !errors.Is(err, pgx.ErrNoRows):
		return "", fmt.Errorf("look up template: %w", err)
	}

	if _, err := admin.Exec(ctx, "CREATE DATABASE "+ident(name)); err != nil {
		return "", fmt.Errorf("create template: %w", err)
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return "", err
	}
	cfg.ConnConfig.Database = name
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return "", err
	}
	err = migrate(ctx, pool)
	pool.Close()
	if err != nil {
		return "", fmt.Errorf("migrate template: %w", err)
	}
	// No connections, so nothing can change it or keep a copy from being made.
	if _, err := admin.Exec(ctx, "ALTER DATABASE "+ident(name)+" WITH IS_TEMPLATE true ALLOW_CONNECTIONS false"); err != nil {
		return "", fmt.Errorf("mark template: %w", err)
	}
	return name, nil
}

// migrate applies every migration without the migration lock: the schema or
// database is only this caller's.
func migrate(ctx context.Context, pool *pgxpool.Pool) error {
	m, err := db.NewUnlockedMigrator(pool)
	if err != nil {
		return err
	}
	defer func() { _ = m.Close() }()
	_, err = m.Up(ctx)
	return err
}

// migrationsHash names the migrations' contents, so a changed or added
// migration gets a template of its own.
func migrationsHash() (string, error) {
	h := sha256.New()
	err := fs.WalkDir(db.Migrations(), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(db.Migrations(), path)
		if err != nil {
			return err
		}
		_, _ = fmt.Fprintf(h, "%s\x00%d\x00", path, len(b))
		_, _ = h.Write(b)
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("hash migrations: %w", err)
	}
	return hex.EncodeToString(h.Sum(nil))[:16], nil
}

func randomHex(t testing.TB) string {
	t.Helper()
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b[:])
}

func ident(s string) string { return pgx.Identifier{s}.Sanitize() }
