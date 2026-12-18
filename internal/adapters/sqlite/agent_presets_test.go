package sqlite

import (
	"database/sql"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/igorzygin/go-chamber/internal/app/apptest"
	"github.com/igorzygin/go-chamber/internal/app/extensions"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestAgentPresetRepoContract(t *testing.T) {
	apptest.AgentPresetRepoContract(t, func(t *testing.T) extensions.AgentPresetRepo {
		return openTest(t).AgentPresets()
	})
}

func TestSessionPresetRoundTrips(t *testing.T) {
	store := openTest(t)
	ctx := t.Context()
	row := domain.SessionSnapshot{ID: "native", Agent: domain.AgentNative, Cwd: "/p", Preset: "reviewer", Status: domain.StatusDetached}
	if err := store.Sessions().Save(ctx, row); err != nil {
		t.Fatal(err)
	}
	got, err := store.Sessions().Get(ctx, "native")
	if err != nil || got.Preset != "reviewer" {
		t.Fatalf("saved preset = %+v, %v", got, err)
	}
	row.Preset = ""
	if err := store.Sessions().Save(ctx, row); err != nil {
		t.Fatal(err)
	}
	got, err = store.Sessions().Get(ctx, "native")
	if err != nil || got.Preset != "" {
		t.Fatalf("cleared preset = %+v, %v", got, err)
	}
}

func TestMigrationsFrom0052AddPresetsAndPreserveSessions(t *testing.T) {
	names, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	old := fstest.MapFS{}
	for _, name := range names {
		base := filepath.Base(name)
		if len(base) >= 4 && base[:4] > "0052" {
			continue
		}
		body, err := migrations.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		old[name] = &fstest.MapFile{Data: body}
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "upgrade.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if err := migrate(db, old); err != nil {
		t.Fatalf("migrate old schema: %v", err)
	}
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 52 {
		t.Fatalf("old version = %d, %v", version, err)
	}
	if _, err := db.Exec(`INSERT INTO sessions (id, agent, cwd, status) VALUES ('legacy', 'claude', '/p', 'detached')`); err != nil {
		t.Fatal(err)
	}
	if err := migrate(db, migrations); err != nil {
		t.Fatalf("upgrade migrations: %v", err)
	}
	var preset string
	if err := db.QueryRow(`SELECT preset_id FROM sessions WHERE id = 'legacy'`).Scan(&preset); err != nil || preset != "" {
		t.Fatalf("legacy preset_id = %q, %v", preset, err)
	}
	if _, err := db.Exec(`INSERT INTO agent_presets (project, id, body) VALUES ('', 'custom', '{"id":"custom"}')`); err != nil {
		t.Fatalf("agent_presets table missing after upgrade: %v", err)
	}
	var body string
	if err := db.QueryRow(`SELECT body FROM agent_presets WHERE project='' AND id='custom'`).Scan(&body); err != nil || !strings.Contains(body, "custom") {
		t.Fatalf("agent preset row = %q, %v", body, err)
	}
}
