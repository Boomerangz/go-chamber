package git

import (
	"context"
	"strings"
	"testing"
)

func TestParsePullRequestPatchKeepsGitPathsAndRejectsBrokenHunks(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	patch := "diff --git a/old name.txt b/new name.txt\nsimilarity index 100%\nrename from old name.txt\nrename to new name.txt\n" +
		"diff --git a/mode.txt b/mode.txt\nold mode 100644\nnew mode 100755\n" +
		"diff --git a/file.go b/file.go\n--- a/file.go\n+++ b/file.go\n@@ -1 +1 @@\n-old\n+new\n"
	files, err := (Repo{}).ParsePullRequestPatch(ctx, root, patch)
	if err != nil || len(files) != 3 || files[0].Path != "new name.txt" || files[1].Path != "mode.txt" ||
		files[2].Path != "file.go" || !strings.Contains(files[2].Diff, "+new\n") {
		t.Fatalf("patch files %+v, %v", files, err)
	}
	if _, err := (Repo{}).ParsePullRequestPatch(ctx, root, strings.TrimSuffix(patch, "+new\n")); err == nil {
		t.Fatal("truncated hunk was accepted")
	}
}
