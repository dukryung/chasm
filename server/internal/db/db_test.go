package db

import (
	"context"
	"io/fs"
	"path/filepath"
	"testing"
)

func TestMigrateIsIdempotent(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "chasm.db")
	conn, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, conn); err != nil {
		t.Fatalf("second migrate: %v", err)
	}
	var patterns, versions int
	conn.QueryRow(`SELECT COUNT(*) FROM patterns WHERE user_id IS NULL`).Scan(&patterns)
	conn.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&versions)
	conn.Close()
	if patterns != 15 {
		t.Errorf("default patterns = %d, want 15", patterns)
	}
	// One row per migration file, however many there are.
	files, _ := fs.Glob(migrations, "migrations/*.sql")
	if versions != len(files) || versions < 6 {
		t.Errorf("schema_migrations rows = %d, want %d", versions, len(files))
	}

	// Reopening an existing file keeps data and applies nothing twice.
	conn, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.QueryRow(`SELECT COUNT(*) FROM patterns`).Scan(&patterns)
	if patterns != 15 {
		t.Errorf("patterns after reopen = %d", patterns)
	}
}

func TestForeignKeysOn(t *testing.T) {
	conn, err := Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Exec(`INSERT INTO sessions(user_id, token_hash, expires_at) VALUES (999, 'x', '2099-01-01T00:00:00Z')`); err == nil {
		t.Fatal("session for a missing user was accepted: foreign keys are off")
	}
}
