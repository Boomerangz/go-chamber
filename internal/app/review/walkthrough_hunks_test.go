package review

import (
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"
)

func TestWalkthroughTracksHunksIndependentlyOfLineOffsets(t *testing.T) {
	original := []app.ChangeSnapshotFile{{Path: "one.go", Diff: "diff --git a/one.go b/one.go\n" +
		"@@ -4 +4 @@ first\n-a\n+b\n@@ -24 +24 @@ second\n-c\n+d\n"}}
	hunks := walkthroughHunks(original)
	steps, uncovered, err := parseWalkthrough(`{"steps":[
		{"title":"First","explanation":"A","hunks":[1]},
		{"title":"Second","explanation":"B","hunks":[2]}
	]}`, hunks)
	if err != nil || len(steps) != 2 || len(uncovered) != 0 {
		t.Fatalf("steps %+v, uncovered %+v, %v", steps, uncovered, err)
	}
	state := WalkthroughState{Steps: steps}
	after := []app.ChangeSnapshotFile{{Path: "one.go", Diff: "diff --git a/one.go b/one.go\n" +
		"@@ -9 +9 @@ first\n-a\n+b\n@@ -29 +29 @@ second\n-c\n+changed\n@@ -40 +40 @@ third\n-e\n+new\n"}}
	got := recheckWalkthroughHunks(state, walkthroughHunks(after))
	if got.Steps[0].Outdated || !strings.Contains(got.Steps[0].Hunks[0].Diff, "@@ -9 +9 @@") ||
		!got.Steps[1].Outdated || !strings.Contains(got.Steps[1].Hunks[0].Diff, "+d\n") ||
		len(got.UncoveredHunks) != 2 || !strings.Contains(got.UncoveredHunks[0].Diff, "+changed\n") {
		t.Fatalf("verified state %+v", got)
	}
	if state.Steps[1].Outdated || !strings.Contains(state.Steps[0].Hunks[0].Diff, "@@ -4 +4 @@") {
		t.Fatalf("verification changed the cached state: %+v", state)
	}
}

func TestWalkthroughRejectsDuplicateOrUnknownHunks(t *testing.T) {
	hunks := walkthroughHunks([]app.ChangeSnapshotFile{{Path: "one.go", Diff: "@@ -1 +1 @@\n-old\n+new\n"}})
	for _, ids := range []string{"0", "2", "1,1", ""} {
		if _, _, err := parseWalkthrough(`{"steps":[{"title":"Read","explanation":"More","hunks":[`+ids+`]}]}`, hunks); err == nil {
			t.Fatalf("accepted invalid hunk references [%s]", ids)
		}
	}
}

func TestWalkthroughValidatesStepImportanceAndObservation(t *testing.T) {
	hunks := walkthroughHunks([]app.ChangeSnapshotFile{{Path: "one.go", Diff: "@@ -1 +1 @@\n-a\n+b\n"}})
	for _, tc := range []struct {
		fields string
		valid  bool
	}{
		{`"importance":"key","observation":{"kind":"decision","text":"Keeps the old format."}`, true},
		{`"importance":"normal","observation":null`, true},
		{`"importance":"context","observation":{"kind":"cost","text":"Adds a new dependency."}`, true},
		{`"importance":"verdict","observation":null`, false},
		{`"importance":"key","observation":{"kind":"verdict","text":"Reject this."}`, false},
		{`"importance":"key","observation":{"kind":"decision","text":" "}`, false},
	} {
		result := `{"steps":[{"title":"Step","explanation":"What changed","hunks":[1],` + tc.fields + `}]}`
		steps, _, err := parseWalkthrough(result, hunks)
		if (err == nil) != tc.valid {
			t.Fatalf("fields %s returned %+v, %v", tc.fields, steps, err)
		}
		if tc.valid && strings.Contains(tc.fields, `"kind":"decision"`) &&
			(steps[0].Importance != "key" || steps[0].Observation == nil || steps[0].Observation.Kind != "decision") {
			t.Fatalf("step lost its tag or observation: %+v", steps[0])
		}
	}
}

func TestWalkthroughRetainsGitMetadataAndAvoidsAmbiguousMatches(t *testing.T) {
	hunks := walkthroughHunks([]app.ChangeSnapshotFile{
		{Path: "moved.go", Diff: "diff --git a/old.go b/moved.go\nrename from old.go\nrename to moved.go\nindex 111..222\n--- a/old.go\n+++ b/moved.go\n" +
			"@@ -1 +1 @@\n-a\n+b\n@@ -20 +20 @@\n-a\n+b\n"},
		{Path: "binary.png", Diff: "diff --git a/binary.png b/binary.png\nindex 123..456\nBinary files a/binary.png and b/binary.png differ\n"},
	})
	if len(hunks) != 4 || strings.Contains(hunks[0].Diff, "index") || !strings.Contains(hunks[0].Diff, "rename from old.go") ||
		!strings.Contains(hunks[3].Diff, "index 123..456") {
		t.Fatalf("hunks %+v", hunks)
	}
	steps, uncovered, err := parseWalkthrough(`{"steps":[{"title":"Edit","explanation":"Two identical fragments","hunks":[2,3]}]}`, hunks)
	if err != nil {
		t.Fatal(err)
	}
	state := WalkthroughState{Steps: steps, UncoveredHunks: uncovered}
	remaining := []walkthroughInputHunk{hunks[1]}
	got := recheckWalkthroughHunks(state, remaining)
	if !got.Steps[0].Hunks[0].Outdated || !got.Steps[0].Hunks[1].Outdated || len(got.UncoveredHunks) != 1 {
		t.Fatalf("ambiguity was treated as coverage: %+v", got)
	}
}
