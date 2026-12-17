package nativetools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
	"golang.org/x/sys/unix"
)

func applyPatchCall(input string, dryRun bool) domain.ModelToolCall {
	args := map[string]any{"input": input}
	if dryRun {
		args["dry_run"] = true
	}
	raw, _ := json.Marshal(args)
	return domain.ModelToolCall{Name: "apply_patch", Arguments: raw}
}

func TestApplyPatchAddUpdateMoveDelete(t *testing.T) {
	dir := t.TempDir()
	tools := &Tools{Cwd: dir}

	if err := os.WriteFile(filepath.Join(dir, "keep.txt"), []byte("line1\nold1\nline3\nline4\nold2\n"), 0640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "move_src.txt"), []byte("alpha\nbeta\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "remove.txt"), []byte("bye\n"), 0644); err != nil {
		t.Fatal(err)
	}

	patch := strings.Join([]string{
		"*** Begin Patch",
		"*** Add File: nested/new.txt",
		"+hello",
		"+world",
		"*** Update File: keep.txt",
		"@@ line1",
		"-old1",
		"+new1",
		"@@ line4",
		"-old2",
		"+new2",
		"*** End of File",
		"*** Update File: move_src.txt",
		"*** Move to: moved/dst.txt",
		"@@",
		" alpha",
		"-beta",
		"+gamma",
		"*** Delete File: remove.txt",
		"*** End Patch",
	}, "\n")

	out, err := tools.Execute(context.Background(), applyPatchCall(patch, false))
	if err != nil {
		t.Fatalf("apply_patch failed: %v", err)
	}
	for _, want := range []string{"A nested/new.txt", "M keep.txt", "R move_src.txt -> moved/dst.txt", "D remove.txt"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output %q missing %q", out, want)
		}
	}

	gotNew, err := os.ReadFile(filepath.Join(dir, "nested/new.txt"))
	if err != nil || string(gotNew) != "hello\nworld\n" {
		t.Fatalf("new file = %q, err=%v", gotNew, err)
	}

	gotKeep, err := os.ReadFile(filepath.Join(dir, "keep.txt"))
	if err != nil || string(gotKeep) != "line1\nnew1\nline3\nline4\nnew2\n" {
		t.Fatalf("keep.txt = %q, err=%v", gotKeep, err)
	}
	info, err := os.Stat(filepath.Join(dir, "keep.txt"))
	if err != nil || info.Mode().Perm() != 0640 {
		t.Fatalf("keep.txt mode = %v, err=%v", info.Mode().Perm(), err)
	}

	if _, err := os.Stat(filepath.Join(dir, "move_src.txt")); !os.IsNotExist(err) {
		t.Fatalf("move_src.txt still exists: %v", err)
	}
	gotMoved, err := os.ReadFile(filepath.Join(dir, "moved/dst.txt"))
	if err != nil || string(gotMoved) != "alpha\ngamma\n" {
		t.Fatalf("moved/dst.txt = %q, err=%v", gotMoved, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "remove.txt")); !os.IsNotExist(err) {
		t.Fatalf("remove.txt still exists: %v", err)
	}
}

func TestApplyPatchMoveWithoutHunks(t *testing.T) {
	dir := t.TempDir()
	tools := &Tools{Cwd: dir}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("same\n"), 0644); err != nil {
		t.Fatal(err)
	}
	patch := "*** Begin Patch\n*** Update File: a.txt\n*** Move to: b.txt\n*** End Patch"
	out, err := tools.Execute(context.Background(), applyPatchCall(patch, false))
	if err != nil {
		t.Fatalf("move failed: %v", err)
	}
	if !strings.Contains(out, "R a.txt -> b.txt") {
		t.Fatalf("unexpected output: %q", out)
	}
	got, err := os.ReadFile(filepath.Join(dir, "b.txt"))
	if err != nil || string(got) != "same\n" {
		t.Fatalf("b.txt = %q, err=%v", got, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "a.txt")); !os.IsNotExist(err) {
		t.Fatalf("a.txt still exists")
	}
}

func TestApplyPatchValidationRejectsWithoutChangingDisk(t *testing.T) {
	dir := t.TempDir()
	tools := &Tools{Cwd: dir}

	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\ntwo\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "dup.txt"), []byte("x\ny\nx\ny\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "existing.txt"), []byte("exists\n"), 0644); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name  string
		patch string
	}{
		{
			name:  "hunk mismatch after valid add",
			patch: "*** Begin Patch\n*** Add File: created.txt\n+no\n*** Update File: a.txt\n@@\n-missing\n+x\n*** End Patch",
		},
		{
			name:  "ambiguous hunk",
			patch: "*** Begin Patch\n*** Update File: dup.txt\n@@\n x\n-y\n+z\n*** End Patch",
		},
		{
			name:  "duplicate path",
			patch: "*** Begin Patch\n*** Update File: a.txt\n@@\n-one\n+1\n*** Delete File: a.txt\n*** End Patch",
		},
		{
			name:  "move target already exists",
			patch: "*** Begin Patch\n*** Update File: a.txt\n*** Move to: existing.txt\n*** End Patch",
		},
		{
			name:  "add file already exists",
			patch: "*** Begin Patch\n*** Add File: a.txt\n+nope\n*** End Patch",
		},
		{
			name:  "out of order hunks",
			patch: "*** Begin Patch\n*** Update File: a.txt\n@@\n-two\n+2\n@@\n-one\n+1\n*** End Patch",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := tools.Execute(context.Background(), applyPatchCall(tc.patch, false)); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
			if _, err := os.Stat(filepath.Join(dir, "created.txt")); !os.IsNotExist(err) {
				t.Fatalf("created.txt was written despite validation failure")
			}
			got, _ := os.ReadFile(filepath.Join(dir, "a.txt"))
			if string(got) != "one\ntwo\n" {
				t.Fatalf("a.txt modified despite failure: %q", got)
			}
		})
	}
}

func TestApplyPatchSyntaxAndSecurityErrors(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("secret\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(dir, "escape.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bin.dat"), []byte{0xff, 0x00, 0xfe}, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "adir"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(filepath.Join(dir, "fifo"), 0644); err != nil {
		t.Fatal(err)
	}

	tools := &Tools{Cwd: dir}
	badPatches := []string{
		"",
		"not a patch",
		"*** Begin Patch\n*** End Patch",
		"*** Begin Patch\n*** Unknown: a.txt\n*** End Patch",
		"*** Begin Patch\n*** Add File: ../escape.txt\n+hi\n*** End Patch",
		"*** Begin Patch\n*** Add File: /tmp/abs.txt\n+hi\n*** End Patch",
		"*** Begin Patch\n*** Update File: escape.txt\n@@\n-secret\n+x\n*** End Patch",
		"*** Begin Patch\n*** Update File: bin.dat\n@@\n-a\n+b\n*** End Patch",
		"*** Begin Patch\n*** Update File: adir\n@@\n-a\n+b\n*** End Patch",
		"*** Begin Patch\n*** Update File: fifo\n@@\n-a\n+b\n*** End Patch",
	}
	for _, p := range badPatches {
		if _, err := tools.Execute(context.Background(), applyPatchCall(p, false)); err == nil {
			t.Fatalf("expected error for patch %q", p)
		}
	}

	// Patch size limit (> 512 KiB).
	huge := "*** Begin Patch\n*** Add File: huge.txt\n+" + strings.Repeat("a", 513<<10) + "\n*** End Patch"
	if _, err := tools.Execute(context.Background(), applyPatchCall(huge, false)); err == nil {
		t.Fatal("expected error for oversized patch")
	}

	// File count limit (> 50).
	var sb strings.Builder
	sb.WriteString("*** Begin Patch\n")
	for i := range 51 {
		sb.WriteString("*** Add File: f")
		sb.WriteString(strings.Repeat("x", i%3+1))
		sb.WriteString(string(rune('a' + i/26)))
		sb.WriteString(string(rune('a' + i%26)))
		sb.WriteString(".txt\n+1\n")
	}
	sb.WriteString("*** End Patch")
	if _, err := tools.Execute(context.Background(), applyPatchCall(sb.String(), false)); err == nil {
		t.Fatal("expected error for >50 files")
	}
}

func TestApplyPatchCRLFAndNoTrailingNewline(t *testing.T) {
	dir := t.TempDir()
	tools := &Tools{Cwd: dir}

	if err := os.WriteFile(filepath.Join(dir, "crlf.txt"), []byte("a\r\nb\r\nc\r\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "noeol.txt"), []byte("first\nsecond"), 0644); err != nil {
		t.Fatal(err)
	}

	patch := strings.Join([]string{
		"*** Begin Patch",
		"*** Update File: crlf.txt",
		"@@",
		" a",
		"-b",
		"+B",
		" c",
		"*** Update File: noeol.txt",
		"@@",
		" first",
		"-second",
		"+SECOND",
		"*** End of File",
		"*** End Patch",
	}, "\n")

	if _, err := tools.Execute(context.Background(), applyPatchCall(patch, false)); err != nil {
		t.Fatalf("apply_patch failed: %v", err)
	}
	gotCRLF, _ := os.ReadFile(filepath.Join(dir, "crlf.txt"))
	if string(gotCRLF) != "a\r\nB\r\nc\r\n" {
		t.Fatalf("crlf.txt = %q", gotCRLF)
	}
	gotNoEOL, _ := os.ReadFile(filepath.Join(dir, "noeol.txt"))
	if string(gotNoEOL) != "first\nSECOND" {
		t.Fatalf("noeol.txt = %q", gotNoEOL)
	}
}

func TestApplyPatchDryRunAndCancellation(t *testing.T) {
	dir := t.TempDir()
	tools := &Tools{Cwd: dir}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("old\n"), 0644); err != nil {
		t.Fatal(err)
	}
	patch := "*** Begin Patch\n*** Update File: a.txt\n@@\n-old\n+new\n*** End Patch"

	out, err := tools.Execute(context.Background(), applyPatchCall(patch, true))
	if err != nil {
		t.Fatalf("dry_run failed: %v", err)
	}
	if !strings.Contains(out, "dry run") || !strings.Contains(out, "-old") || !strings.Contains(out, "+new") {
		t.Fatalf("unexpected dry_run output: %q", out)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "a.txt"))
	if string(got) != "old\n" {
		t.Fatalf("dry_run modified file: %q", got)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := tools.Execute(ctx, applyPatchCall(patch, false)); err == nil {
		t.Fatal("expected error for cancelled context")
	}
}

func TestApplyPatchNeedsApproval(t *testing.T) {
	tools := &Tools{Cwd: t.TempDir()}
	if !tools.NeedsApproval(domain.ModelToolCall{Name: "apply_patch"}) {
		t.Fatal("apply_patch must require approval")
	}
}

func TestApplyPatchMoveIntoDeletedPathOrder(t *testing.T) {
	dir := t.TempDir()
	tools := &Tools{Cwd: dir}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("from-a\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.txt"), []byte("old-b\n"), 0644); err != nil {
		t.Fatal(err)
	}
	patch := "*** Begin Patch\n*** Update File: a.txt\n*** Move to: b.txt\n*** Delete File: b.txt\n*** End Patch"
	if _, err := tools.Execute(context.Background(), applyPatchCall(patch, false)); err != nil {
		t.Fatalf("move into deleted path failed: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "b.txt"))
	if err != nil || string(got) != "from-a\n" {
		t.Fatalf("b.txt = %q, err=%v", got, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "a.txt")); !os.IsNotExist(err) {
		t.Fatalf("a.txt still exists")
	}
}
