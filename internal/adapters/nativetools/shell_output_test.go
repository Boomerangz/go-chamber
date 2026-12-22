package nativetools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func runShell(t *testing.T, tools *Tools, command string) string {
	t.Helper()
	args, _ := json.Marshal(map[string]string{"command": command})
	out, err := tools.Execute(context.Background(), domain.ModelToolCall{Name: "bash", Arguments: args})
	if err != nil {
		t.Fatalf("%v: %.200q", err, out)
	}
	return out
}

// noisyBuild prints a start line, filler and a failure at the very end.
const noisyBuild = `echo "BUILD START"; for i in $(seq 1 4000); do echo "compiling unit $i of a long build"; done; echo "FAIL: the error at the end"`

func TestShellOutputBudget(t *testing.T) {
	for _, persistent := range []bool{false, true} {
		tools := &Tools{Cwd: t.TempDir(), OutputDir: t.TempDir(), UsePersistentShell: func(context.Context) (bool, error) { return persistent, nil }}
		t.Cleanup(func() { _ = tools.Close() })
		for _, limit := range []int{0, 32768, 12001, 0} {
			args := map[string]any{"command": `printf '%032768d' 0`}
			if limit != 0 {
				args["max_output_bytes"] = limit
			} else {
				limit = 8192
			}
			raw, _ := json.Marshal(args)
			out, err := tools.Execute(t.Context(), domain.ModelToolCall{Name: "bash", Arguments: raw})
			if err != nil {
				t.Fatal(err)
			}
			head, note, cut := strings.Cut(out, "\n[...")
			_, tail, _ := strings.Cut(note, "...]\n")
			if cut != (limit < 32768) || len(head)+len(tail) != limit || cut && (!strings.Contains(note, "saved to") || len(head) != limit/2) {
				t.Fatalf("persistent=%v limit=%d head=%d tail=%d cut=%v", persistent, limit, len(head), len(tail), cut)
			}
		}
	}
}

func TestShellRejectsInvalidOutputBudget(t *testing.T) {
	tools := &Tools{Cwd: t.TempDir()}
	for _, value := range []string{"0", "8191", "32769", "8192.5"} {
		_, err := tools.Execute(t.Context(), domain.ModelToolCall{Name: "bash", Arguments: []byte(`{"command":"true","max_output_bytes":` + value + `}`)})
		if err == nil || !strings.Contains(err.Error(), "max_output_bytes") {
			t.Fatalf("value %s: %v", value, err)
		}
	}
}

func TestShellKeepsTheStartAndTheEndOfLongOutput(t *testing.T) {
	out := runShell(t, &Tools{Cwd: t.TempDir()}, noisyBuild)
	if !strings.HasPrefix(out, "BUILD START") || !strings.HasSuffix(strings.TrimSpace(out), "FAIL: the error at the end") {
		t.Fatalf("lost an end: %.80q ... %q", out, out[max(0, len(out)-80):])
	}
	if len(out) > shellOutputLimit+512 || !strings.Contains(out, "bytes omitted") {
		t.Fatalf("output was not bounded: %d bytes", len(out))
	}
}

func TestShellSavesTheFullOutputWhereReadCanFindIt(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "outputs")
	tools := &Tools{Cwd: t.TempDir(), OutputDir: dir}
	out := runShell(t, tools, noisyBuild)
	path := regexp.MustCompile(`saved to (\S+);`).FindStringSubmatch(out)
	if path == nil {
		t.Fatalf("no path in %q", out[shellOutputLimit/2-100:shellOutputLimit/2+400])
	}
	full, err := os.ReadFile(path[1])
	want := runShell(t, &Tools{Cwd: t.TempDir()}, "("+noisyBuild+") | wc -c")
	if err != nil || strings.TrimSpace(want) != strconv.Itoa(len(full)) || !strings.Contains(string(full), "compiling unit 2000 of") {
		t.Fatalf("saved %d bytes, the command printed %s: %v", len(full), strings.TrimSpace(want), err)
	}
	args, _ := json.Marshal(map[string]any{"path": path[1], "offset": 2000, "limit": 1})
	line, err := tools.Execute(context.Background(), domain.ModelToolCall{Name: "read", Arguments: args})
	if err != nil || !strings.HasPrefix(line, "compiling unit 1999 of") {
		t.Fatalf("read of the saved output: %q %v", line, err)
	}
	args, _ = json.Marshal(map[string]string{"path": filepath.Join(dir, "x.txt"), "content": "x"})
	if _, err := tools.Execute(context.Background(), domain.ModelToolCall{Name: "write", Arguments: args}); err == nil {
		t.Fatal("the output folder is writable")
	}
}

func TestShellSavedOutputsAreBounded(t *testing.T) {
	dir := t.TempDir()
	tools := &Tools{Cwd: t.TempDir(), OutputDir: dir}
	out := runShell(t, tools, `head -c 5000000 /dev/zero | tr '\0' 'a'`)
	if !strings.Contains(out, "first 4 MiB") {
		t.Fatalf("does not say the saved file is partial: %q", out[shellOutputLimit/2-100:shellOutputLimit/2+400])
	}
	for range savedOutputs + 2 {
		runShell(t, tools, `head -c 40000 /dev/zero | tr '\0' 'b'`)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != savedOutputs {
		t.Fatalf("kept %d saved outputs: %v", len(entries), err)
	}
	for _, entry := range entries {
		if info, _ := entry.Info(); info.Size() > savedOutputLimit {
			t.Fatalf("%s holds %d bytes", entry.Name(), info.Size())
		}
	}
}

func TestShellCutsLongOutputBetweenCharacters(t *testing.T) {
	out := runShell(t, &Tools{Cwd: t.TempDir()}, `for i in $(seq 1 30000); do printf 'я'; done; printf x`)
	if !utf8.ValidString(out) || !strings.HasPrefix(out, "яя") || !strings.HasSuffix(out, "яx") {
		t.Fatalf("cut through a character: %q ... %q", out[:8], out[len(out)-8:])
	}
}

func TestShortShellOutputIsUnchanged(t *testing.T) {
	dir := t.TempDir()
	out := runShell(t, &Tools{Cwd: t.TempDir(), OutputDir: dir}, `printf 'one\ntwo'`)
	entries, _ := os.ReadDir(dir)
	if out != "one\ntwo" || len(entries) != 0 {
		t.Fatalf("%q, %d files saved", out, len(entries))
	}
}

func TestShellOutputStaysBoundedWhenItCannotBeSaved(t *testing.T) {
	blocked := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocked, nil, 0600); err != nil {
		t.Fatal(err)
	}
	out := runShell(t, &Tools{Cwd: t.TempDir(), OutputDir: filepath.Join(blocked, "outputs")}, noisyBuild)
	if strings.Contains(out, "saved to") || !strings.Contains(out, "bytes omitted") || !strings.HasSuffix(strings.TrimSpace(out), "the error at the end") {
		t.Fatalf("%q", out[shellOutputLimit/2-100:shellOutputLimit/2+300])
	}
}
