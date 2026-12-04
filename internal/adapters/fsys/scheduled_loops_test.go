package fsys

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"
)

func TestScheduledLoopsStopAtTheWorktreeAndIgnoreSymlinks(t *testing.T) {
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(parent, "checkout")
	project := filepath.Join(repo, "package")
	home := filepath.Join(parent, "home")
	outside := writeLoopForTest(t, parent, "outside.md", "Ignored")
	rootFile := writeLoopForTest(t, repo, "root.md", "Inherited")
	projectFile := writeLoopForTest(t, project, "package.md", "Local")
	personalFile := writeLoopForTest(t, home, "personal.md", "Personal")
	link := filepath.Join(project, loopDirectory, "link.md")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	loops := ScheduledLoops{Home: home, Toplevel: func(_ context.Context, folder string) (string, error) {
		if folder != project {
			t.Fatalf("unexpected project %q", folder)
		}
		return repo, nil
	}}
	projectPath, files, err := loops.Scan(t.Context(), project)
	if err != nil || projectPath != project {
		t.Fatalf("project %q, error %v", projectPath, err)
	}
	var paths []string
	for _, file := range files {
		paths = append(paths, file.Path)
		if file.Project != (file.Path != personalFile) || file.Version == "" {
			t.Fatalf("incorrect file scope or version: %+v", file)
		}
	}
	if want := []string{projectFile, rootFile, personalFile}; !reflect.DeepEqual(paths, want) {
		t.Fatalf("scanned %v, want %v", paths, want)
	}
	if _, err := loops.Read(link); !errors.Is(err, app.ErrInvalidScheduledTask) {
		t.Fatalf("symlink read returned %v", err)
	}
	if _, _, err := loops.Scan(t.Context(), "relative"); !errors.Is(err, app.ErrInvalidScheduledTask) {
		t.Fatalf("relative project returned %v", err)
	}
}

func TestScheduledLoopChangesRequireTheCurrentFileRevision(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	file := writeLoopForTest(t, root, "daily.md", "First version")
	loops := ScheduledLoops{}
	first, err := loops.Read(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := loops.Write(file, first.Version, first.Markdown); err != nil {
		t.Fatal(err)
	}
	if err := loops.SetEnabled(file, first.Version, true); err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{
		loops.Write(file, first.Version, "Stale write"),
		loops.SetEnabled(file, first.Version, false),
		loops.Remove(file, first.Version),
	} {
		if !errors.Is(err, app.ErrScheduledTaskChanged) {
			t.Fatalf("stale change returned %v", err)
		}
	}
	current, err := loops.Read(file)
	if err != nil || current.Version == first.Version {
		t.Fatalf("current document %+v, error %v", current, err)
	}
	definition, err := loops.Parse(current.Markdown)
	if err != nil || !definition.Enabled || definition.Prompt != "Inspect the reports.\n" {
		t.Fatalf("updated definition %+v, error %v", definition, err)
	}
	if err := loops.Remove(file, current.Version); err != nil {
		t.Fatal(err)
	}
	if _, err := loops.Read(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("removed file remains readable: %v", err)
	}
}

func TestScheduledLoopParserRejectsInvalidFiles(t *testing.T) {
	for _, tc := range []struct{ name, markdown string }{
		{"invalid encoding", "\xff"},
		{"oversized", strings.Repeat("A", maxLoopBytes+1)},
		{"no header", "Inspect reports"},
		{"unclosed header", "---\nname: Daily\n"},
		{"invalid YAML", "---\nname: [Daily\n---\n"},
		{"sequence header", "---\n- Daily\n---\n"},
		{"bad enabled value", "---\nenabled: maybe\n---\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if definition, err := (ScheduledLoops{}).Parse(tc.markdown); !errors.Is(err, app.ErrInvalidScheduledTask) {
				t.Fatalf("accepted bad loop: %+v, error %v", definition, err)
			}
		})
	}
}

func writeLoopForTest(t *testing.T, cwd, name, title string) string {
	t.Helper()
	dir := filepath.Join(cwd, loopDirectory)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, name)
	if err := os.WriteFile(file, []byte("---\nname: "+title+"\nschedule: '0 9 * * *'\n---\nInspect the reports.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}
