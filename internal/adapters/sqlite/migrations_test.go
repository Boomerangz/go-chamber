package sqlite

import (
	"database/sql"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"testing"
)

// The schema version counts the files applied in name order, so each file
// takes the next number: two with one number (from branches merged side by
// side) leave their order to the rest of the name, and a third branch's file
// can land between them.
func TestMigrationsAreNumberedInSequence(t *testing.T) {
	names, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(names)
	for i, name := range names {
		want := fmt.Sprintf("migrations/%04d_", i+1)
		if !strings.HasPrefix(name, want) {
			t.Fatalf("migration %d is %s, want a name starting %s", i+1, name, want)
		}
	}
}

func TestLastTurnFailedMigrationUsesTheMostRecentResult(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`
		CREATE TABLE sessions (id TEXT PRIMARY KEY);
		CREATE TABLE events (session_id TEXT, seq INTEGER, type TEXT, body TEXT);
		INSERT INTO sessions VALUES ('failed'), ('recovered'), ('stopped'), ('interrupted'), ('fresh');
		INSERT INTO events VALUES
		  ('failed', 1, 'turn.ended', '{"result":{"isError":true}}'),
		  ('recovered', 1, 'turn.ended', '{"result":{"isError":true}}'),
		  ('recovered', 2, 'turn.ended', '{"result":{"text":"ok"}}'),
		  ('stopped', 1, 'turn.ended', '{"result":{"isError":true,"stopped":true}}'),
		  ('interrupted', 1, 'turn.ended', '{"result":{"isError":true,"interruptionReason":"crashed"}}');
	`)
	if err != nil {
		t.Fatal(err)
	}
	body, err := migrations.ReadFile("migrations/0050_last_turn_failed.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(string(body)); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"failed", "recovered", "stopped", "interrupted", "fresh"} {
		var failed bool
		if err := db.QueryRow("SELECT last_turn_failed FROM sessions WHERE id = ?", id).Scan(&failed); err != nil || failed != (id == "failed") {
			t.Fatalf("%s: last_turn_failed = %v, error = %v", id, failed, err)
		}
	}
}
