package nativecore

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type runtimeSnapshotSessions struct {
	app.SessionRepo
	snap domain.SessionSnapshot
	err  error
}

func (s *runtimeSnapshotSessions) Get(context.Context, domain.SessionID) (domain.SessionSnapshot, error) {
	return s.snap, s.err
}

func TestRuntimeSettingsUseUnpersistedSessionSnapshot(t *testing.T) {
	ctx := context.Background()
	sessions := &runtimeSnapshotSessions{err: fmt.Errorf("missing: %w", app.ErrSessionNotFound)}
	root := func(_ context.Context, dir string) (string, error) { return dir, nil }
	hooksRepo := &memHooksRepo{}
	_ = hooksRepo.SaveNativeHook(ctx, "", domain.NativeHook{ID: "personal", Enabled: true})
	_ = hooksRepo.SaveNativeHook(ctx, "/repo", domain.NativeHook{ID: "project", Enabled: true})
	compRepo := &memCompactionRepo{}
	percent := 75
	_ = compRepo.SaveNativeCompaction(ctx, "/repo", domain.NativeCompactionOverride{ThresholdPercent: &percent})
	overrides := &memSessionOverridesRepo{}
	overridePercent := 85
	_ = overrides.SaveNativeSessionOverrides(ctx, "overridden", domain.NativeSessionOverrides{Hooks: map[string]bool{"hook:project": false}, Compaction: &domain.NativeCompactionOverride{ThresholdPercent: &overridePercent}})
	settings := NewNativeSessionSettings(NativeSessionSettingsConfig{Repo: overrides, Hooks: NewNativeHooksSettings(hooksRepo, sessions, root), Compaction: NewNativeCompactionSettings(compRepo, sessions, root)})
	for _, tc := range []struct {
		name    string
		snap    domain.SessionSnapshot
		hooks   int
		percent int
	}{
		{"worktree", domain.SessionSnapshot{ID: "fork", Cwd: "/worktree", Worktree: &domain.Worktree{Repo: "/repo"}}, 2, 75},
		{"chat", domain.SessionSnapshot{ID: "fork", Cwd: "/repo", ChatWorkspace: "chat"}, 1, domain.DefaultNativeCompactionConfig().ThresholdPercent},
		{"overrides", domain.SessionSnapshot{ID: "overridden", Cwd: "/repo"}, 1, 85},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hooks, err := settings.EffectiveCommandHooksForSnapshot(ctx, tc.snap, domain.AgentPreset{})
			if err != nil || len(hooks) != tc.hooks {
				t.Fatalf("hooks = %+v, err = %v", hooks, err)
			}
			cfg, err := settings.EffectiveCompactionForSnapshot(ctx, tc.snap)
			if err != nil || cfg.ThresholdPercent != tc.percent {
				t.Fatalf("compaction = %+v, err = %v", cfg, err)
			}
		})
	}
}

func TestRuntimeCompactionTracksPersistedSessionScope(t *testing.T) {
	ctx := context.Background()
	sessions := &runtimeSnapshotSessions{err: fmt.Errorf("missing: %w", app.ErrSessionNotFound)}
	root := func(_ context.Context, dir string) (string, error) { return dir, nil }
	repo := &memCompactionRepo{}
	a, b := 70, 80
	_ = repo.SaveNativeCompaction(ctx, "/old", domain.NativeCompactionOverride{ThresholdPercent: &a})
	_ = repo.SaveNativeCompaction(ctx, "/new", domain.NativeCompactionOverride{ThresholdPercent: &b})
	settings := NewNativeSessionSettings(NativeSessionSettingsConfig{Compaction: NewNativeCompactionSettings(repo, sessions, root)})
	snapshot := domain.SessionSnapshot{ID: "fork", Cwd: "/tree", Worktree: &domain.Worktree{Repo: "/old"}}
	check := func(want int) {
		t.Helper()
		got, err := settings.EffectiveCompactionForSnapshot(ctx, snapshot)
		if err != nil || got.ThresholdPercent != want {
			t.Fatalf("compaction = %+v, err = %v; want %d", got, err, want)
		}
	}
	check(a)
	sessions.err = nil
	sessions.snap = domain.SessionSnapshot{ID: "fork", Cwd: "/tree", Worktree: &domain.Worktree{Repo: "/new"}}
	check(b)
	sessions.snap.ChatWorkspace = "chat"
	check(domain.DefaultNativeCompactionConfig().ThresholdPercent)
	failure := errors.New("database unavailable")
	sessions.err = failure
	if _, err := settings.EffectiveCompactionForSnapshot(ctx, snapshot); !errors.Is(err, failure) {
		t.Fatalf("error = %v, want %v", err, failure)
	}
}
