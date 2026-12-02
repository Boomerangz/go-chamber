package git

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestFileDiffIsCutAtTheLimitWithAMarker(t *testing.T) {
	defer func(n int) { diffLimit = n }(diffLimit)
	diffLimit = 4 << 10
	repo := newRepo(t)
	var b strings.Builder
	for i := range 2000 {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	write(t, filepath.Join(repo, "a.txt"), b.String())
	write(t, filepath.Join(repo, "new.txt"), b.String())
	for _, path := range []string{"a.txt", "new.txt"} {
		d, err := Repo{}.FileDiff(context.Background(), repo, "HEAD", path)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if len(d) > diffLimit+200 {
			t.Fatalf("%s: diff is %d bytes, limit %d", path, len(d), diffLimit)
		}
		lines := strings.Split(strings.TrimSuffix(d, "\n"), "\n")
		last := lines[len(lines)-1]
		// A "\" line is what the diff view shows as a note, like git's
		// "\ No newline at end of file".
		if !strings.HasPrefix(last, `\ `) || !strings.Contains(last, "truncated") {
			t.Fatalf("%s: last line %q, want a truncation note", path, last)
		}
		if prev := lines[len(lines)-2]; !strings.HasPrefix(prev, "+line ") && !strings.HasPrefix(prev, "-") {
			t.Fatalf("%s: cut mid-line: %q", path, prev)
		}
	}
	// Within the limit nothing changes.
	write(t, filepath.Join(repo, "a.txt"), "two\n")
	d, err := Repo{}.FileDiff(context.Background(), repo, "HEAD", "a.txt")
	if err != nil || strings.Contains(d, "truncated") {
		t.Fatalf("diff %q, err %v", d, err)
	}
}

func TestChangesRefuseAListOverTheLimit(t *testing.T) {
	defer func(n int) { outputLimit = n }(outputLimit)
	outputLimit = 1 << 10
	repo := newRepo(t)
	for i := range 200 {
		write(t, filepath.Join(repo, fmt.Sprintf("dir/file-with-a-long-name-%03d.txt", i)), "x\n")
	}
	sh(t, repo, "add", ".")
	if _, err := (Repo{}).Changes(context.Background(), repo, "HEAD"); err == nil || !strings.Contains(err.Error(), "over") {
		t.Fatalf("err = %v, want output over the limit", err)
	}
}

func TestChangesStopCountingUntrackedLinesPastABudget(t *testing.T) {
	defer func(n int64) { countBudget = n }(countBudget)
	countBudget = 10
	repo := newRepo(t)
	write(t, filepath.Join(repo, "u1.txt"), "1\n2\n3\n4\n") // 8 bytes, counted
	write(t, filepath.Join(repo, "u2.txt"), "1\n2\n3\n4\n") // over the budget
	files, err := (Repo{}).Changes(context.Background(), repo, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	counted := map[string]int{}
	for _, f := range files {
		counted[f.Path] = f.Added
	}
	if counted["u1.txt"] != 4 || counted["u2.txt"] != 0 {
		t.Fatalf("counts = %v, want u1 counted and u2 listed bare", counted)
	}
}
