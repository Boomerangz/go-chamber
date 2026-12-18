package domain

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestTeamTaskValidate(t *testing.T) {
	now := time.Now().UTC()
	valid := TeamTask{
		ID:          "task-1",
		Revision:    1,
		Subject:     "Implement API",
		Description: "Add endpoints and tests",
		Status:      TeamTaskPending,
		BlockedBy:   []TeamTaskID{"task-2"},
		WriteScopes: []string{"internal/app/team.go", "web/src/lib"},
		UpdatedAt:   now,
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid task rejected: %v", err)
	}

	cases := []struct {
		name   string
		mutate func(*TeamTask)
	}{
		{"bad id prefix", func(x *TeamTask) { x.ID = "t-1" }},
		{"bad id zero", func(x *TeamTask) { x.ID = "task-0" }},
		{"bad id non-number", func(x *TeamTask) { x.ID = "task-abc" }},
		{"revision zero", func(x *TeamTask) { x.Revision = 0 }},
		{"empty subject", func(x *TeamTask) { x.Subject = "   " }},
		{"multiline subject", func(x *TeamTask) { x.Subject = "a\nb" }},
		{"nul subject", func(x *TeamTask) { x.Subject = "a\x00b" }},
		{"too long subject", func(x *TeamTask) { x.Subject = strings.Repeat("a", 121) }},
		{"too long description", func(x *TeamTask) { x.Description = strings.Repeat("a", 8193) }},
		{"bad status", func(x *TeamTask) { x.Status = "done" }},
		{"self dependency", func(x *TeamTask) { x.BlockedBy = []TeamTaskID{"task-1"} }},
		{"dup dependency", func(x *TeamTask) { x.BlockedBy = []TeamTaskID{"task-2", "task-2"} }},
		{"bad dependency id", func(x *TeamTask) { x.BlockedBy = []TeamTaskID{"nope"} }},
		{"too many dependencies", func(x *TeamTask) {
			x.BlockedBy = make([]TeamTaskID, 33)
			for i := range x.BlockedBy {
				x.BlockedBy[i] = FormatTeamTaskID(i + 2)
			}
		}},
		{"abs write scope", func(x *TeamTask) { x.WriteScopes = []string{"/etc/passwd"} }},
		{"parent write scope", func(x *TeamTask) { x.WriteScopes = []string{"../secret"} }},
		{"empty write scope", func(x *TeamTask) { x.WriteScopes = []string{" "} }},
		{"dot write scope", func(x *TeamTask) { x.WriteScopes = []string{"."} }},
		{"dup write scope", func(x *TeamTask) { x.WriteScopes = []string{"a/b", "a/b/"} }},
		{"too long write scope", func(x *TeamTask) { x.WriteScopes = []string{strings.Repeat("a", 257)} }},
		{"too many write scopes", func(x *TeamTask) {
			x.WriteScopes = make([]string, 33)
			for i := range x.WriteScopes {
				x.WriteScopes[i] = "f/" + string(rune('a'+i%26)) + FormatTeamTaskID(i+1).String()
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			copyTask := valid
			copyTask.BlockedBy = append([]TeamTaskID(nil), valid.BlockedBy...)
			copyTask.WriteScopes = append([]string(nil), valid.WriteScopes...)
			tc.mutate(&copyTask)
			if err := copyTask.Validate(); !errors.Is(err, ErrInvalidTeamTask) {
				t.Fatalf("got err=%v, want ErrInvalidTeamTask", err)
			}
		})
	}
}

func TestValidateTeamDependencies(t *testing.T) {
	tasks := map[TeamTaskID]TeamTask{
		"task-1": {ID: "task-1", Status: TeamTaskPending},
		"task-2": {ID: "task-2", Status: TeamTaskPending, BlockedBy: []TeamTaskID{"task-1"}},
		"task-3": {ID: "task-3", Status: TeamTaskDeleted},
	}
	if err := ValidateTeamDependencies(tasks, "task-4", []TeamTaskID{"task-2"}); err != nil {
		t.Fatalf("acyclic dep rejected: %v", err)
	}
	if err := ValidateTeamDependencies(tasks, "task-1", []TeamTaskID{"task-2"}); !errors.Is(err, ErrTeamDependencyCycle) {
		t.Fatalf("cycle err=%v, want ErrTeamDependencyCycle", err)
	}
	if err := ValidateTeamDependencies(tasks, "task-4", []TeamTaskID{"task-99"}); !errors.Is(err, ErrInvalidTeamTask) {
		t.Fatalf("missing dep err=%v, want ErrInvalidTeamTask", err)
	}
	if err := ValidateTeamDependencies(tasks, "task-4", []TeamTaskID{"task-3"}); !errors.Is(err, ErrInvalidTeamTask) {
		t.Fatalf("deleted dep err=%v, want ErrInvalidTeamTask", err)
	}
}

func TestWriteScopeNormalizationAndOverlap(t *testing.T) {
	norm, err := NormalizeWriteScopes([]string{"internal/app/../app/team.go", "web/src/"})
	if err != nil {
		t.Fatalf("NormalizeWriteScopes: %v", err)
	}
	if len(norm) != 2 || norm[0] != "internal/app/team.go" || norm[1] != "web/src" {
		t.Fatalf("norm = %v", norm)
	}
	if !WriteScopeOverlap("internal/app", "internal/app/team.go") {
		t.Fatal("expected dir/file overlap")
	}
	if !WriteScopeOverlap("internal/app/team.go", "internal/app") {
		t.Fatal("expected symmetric file/dir overlap")
	}
	if !WriteScopeOverlap("internal/app/team.go", "internal/app/team.go") {
		t.Fatal("expected exact overlap")
	}
	if WriteScopeOverlap("internal/app", "internal/app2/team.go") {
		t.Fatal("prefix without boundary must not overlap")
	}
}
