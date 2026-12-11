// Package storetest gives tests a Postgres database with the API's migrations
// applied, for the store and the controller. It doesn't import the store
// package, so the store's own tests can use it.
package storetest

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib" // registers the pgx driver
)

// These tests need a real Postgres (the queries use FOR UPDATE SKIP LOCKED and
// = ANY, which have no fake), migrated by the API's own migration runner, so
// the schema is exactly what production gets (#406). Nothing here applies
// migrations. CANETTE_TEST_DATABASE_URL names that migrated database, and each
// test gets a copy of it (CREATE DATABASE ... TEMPLATE). For example:
//
//	docker run --rm -d -e POSTGRES_PASSWORD=pg -e POSTGRES_DB=canette_template -p 127.0.0.1:55432:5432 postgres:16-alpine
//	export CANETTE_TEST_DATABASE_URL=postgres://postgres:pg@127.0.0.1:55432/canette_template
//	DATABASE_URL=$CANETTE_TEST_DATABASE_URL bun run --cwd apps/api db:migrate
//	go test ./apps/controller/...
//
// Run db:migrate again after adding a migration. Without the variable the
// tests are skipped, except in CI (CI set, as GitHub Actions does), where they
// fail: build-go.yml provides the database, and a silent skip there hid these
// tests.

// DB returns a connection to a new database copied from the migrated one, with
// SeedProject's rows. It is dropped when the test ends.
func DB(t *testing.T) *sql.DB {
	t.Helper()
	template := os.Getenv("CANETTE_TEST_DATABASE_URL")
	if template == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("CANETTE_TEST_DATABASE_URL not set: in CI these tests must run, not skip (see build-go.yml)")
		}
		t.Skip("CANETTE_TEST_DATABASE_URL not set")
	}
	u, err := url.Parse(template)
	if err != nil {
		t.Fatalf("parse CANETTE_TEST_DATABASE_URL: %v", err)
	}
	templateName := strings.TrimPrefix(u.Path, "/")
	if templateName == "" {
		t.Fatal("CANETTE_TEST_DATABASE_URL must name the migrated database, e.g. .../canette_template")
	}

	// Postgres copies a template only while nobody is connected to it, so
	// databases are created and dropped from the server's postgres database.
	admin := *u
	admin.Path = "/postgres"
	ctx := context.Background()
	adminDB, err := sql.Open("pgx", admin.String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = adminDB.Close() }()
	name := fmt.Sprintf("t_%d", time.Now().UnixNano())
	if _, err := adminDB.ExecContext(ctx, fmt.Sprintf("CREATE DATABASE %s TEMPLATE %q", name, templateName)); err != nil {
		t.Fatalf("copy the migrated database %s: %v", templateName, err)
	}

	testURL := *u
	testURL.Path = "/" + name
	db, err := sql.Open("pgx", testURL.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = db.Close()
		if a, err := sql.Open("pgx", admin.String()); err == nil {
			_, _ = a.Exec(fmt.Sprintf("DROP DATABASE IF EXISTS %s WITH (FORCE)", name))
			_ = a.Close()
		}
	})

	var migrated bool
	if err := db.QueryRowContext(ctx, `SELECT to_regclass('schema_migrations') IS NOT NULL`).Scan(&migrated); err != nil {
		t.Fatal(err)
	}
	if !migrated {
		t.Fatalf("%s has no migrations: run DATABASE_URL=<CANETTE_TEST_DATABASE_URL> bun run --cwd apps/api db:migrate first", templateName)
	}
	SeedProject(t, db)
	return db
}

// SeedProject inserts user u1, team t1, project p1 and app a1.
func SeedProject(t *testing.T, db *sql.DB) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	for _, stmt := range []string{
		`INSERT INTO "user" (id, name, email, "createdAt", "updatedAt") VALUES ('u1', 'u', 'u@example.com', 'x', 'x')`,
		`INSERT INTO teams (id, name, owner_id, created_at, updated_at) VALUES ('t1', 't', 'u1', $1, $1)`,
		`INSERT INTO projects (id, team_id, name, slug, created_at, updated_at) VALUES ('p1', 't1', 'p', 'p', $1, $1)`,
		`INSERT INTO apps (id, project_id, name, slug, created_at, updated_at) VALUES ('a1', 'p1', 'a', 'a', $1, $1)`,
	} {
		args := []any{now}
		if !strings.Contains(stmt, "$1") {
			args = nil
		}
		if _, err := db.ExecContext(ctx, stmt, args...); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
}
