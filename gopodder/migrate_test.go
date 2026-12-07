package gopodder

import (
	"database/sql"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func schemaVersion(t *testing.T, s *SQLStore) string {
	t.Helper()
	v, err := s.GetSetting(t.Context(), settingSchemaVersion)
	if err != nil {
		t.Fatalf("reading schema version: %v", err)
	}
	return v
}

// hasLegacySessionColumn reports whether users still has the column the first
// migration drops.
func hasLegacySessionColumn(s *SQLStore) bool {
	rows, err := s.db.Query("SELECT session_id FROM users")
	if err != nil {
		return false
	}
	_ = rows.Close()
	return true
}

func TestMigrate_FreshDatabase(t *testing.T) {
	store := openTestStore(t)

	entries, err := migrationFS.ReadDir(migrationDir)
	if err != nil || len(entries) == 0 {
		t.Fatalf("no embedded migrations: %v", err)
	}
	if got, want := schemaVersion(t, store), strconv.Itoa(len(entries)); got != want {
		t.Errorf("schema version = %q, want %q", got, want)
	}
	if hasLegacySessionColumn(store) {
		t.Error("users.session_id should be dropped on a fresh database")
	}
}

// Opening a database that is already up to date must not touch the schema
// again. The baseline creates an index on a column a migration drops, so
// re-running it would fail.
func TestMigrate_ReopenIsNoop(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gopodder.db")

	store, err := NewSQLiteStore(path)
	if err != nil {
		t.Fatalf("first open: %v", err)
	}
	must(t, store.CreateAccount(t.Context(), "a1", "acct", "hash", RoleAdmin, time.Now()))
	must(t, store.CreateUser(t.Context(), "bob", "hash", "a1"))
	version := schemaVersion(t, store)
	must(t, store.Close())

	store, err = NewSQLiteStore(path)
	if err != nil {
		t.Fatalf("second open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if _, err := store.GetUser(t.Context(), "bob"); err != nil {
		t.Errorf("user lost after reopen: %v", err)
	}
	if got := schemaVersion(t, store); got != version {
		t.Errorf("schema version changed on reopen: %q -> %q", version, got)
	}
}

// A database created before schema versions existed has the baseline tables
// and no recorded version.
func TestMigrate_UpgradesUnversionedDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gopodder.db")

	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		schema,
		`INSERT INTO accounts (id, username, pwhash, role, created_at) VALUES ('a1', 'acct', 'hash', 'admin', 1)`,
		`INSERT INTO users (username, pwhash, session_id, session_created, account_id) VALUES ('bob', 'hash', 'legacy', 1, 'a1')`,
		`INSERT INTO subscriptions (username, url, created) VALUES ('bob', 'https://example.net/feed', 1)`,
	} {
		if _, err := old.Exec(stmt); err != nil {
			t.Fatalf("seeding old database: %v", err)
		}
	}
	must(t, old.Close())

	store, err := NewSQLiteStore(path)
	if err != nil {
		t.Fatalf("opening old database: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	if hasLegacySessionColumn(store) {
		t.Error("users.session_id should be dropped by the upgrade")
	}
	if _, err := store.GetUser(t.Context(), "bob"); err != nil {
		t.Errorf("user lost in upgrade: %v", err)
	}
	if subs := subscriptionsOf(t, store, "bob"); len(subs) != 1 {
		t.Errorf("subscriptions after upgrade = %v, want 1", subs)
	}
	if got := schemaVersion(t, store); got == "" || got == "0" {
		t.Errorf("schema version = %q, want it recorded", got)
	}
}

func TestMigrate_RejectsNewerDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gopodder.db")

	store, err := NewSQLiteStore(path)
	if err != nil {
		t.Fatal(err)
	}
	must(t, store.SetSetting(t.Context(), settingSchemaVersion, "9999"))
	must(t, store.Close())

	if store, err := NewSQLiteStore(path); err == nil {
		_ = store.Close()
		t.Fatal("expected an error for a database newer than this binary")
	}
}
