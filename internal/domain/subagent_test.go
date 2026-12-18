package domain

import (
	"errors"
	"testing"
)

func TestSubagentDepthAllows(t *testing.T) {
	cases := []struct {
		name string
		conv Conversation
		want bool
	}{
		{"root depth 0", Conversation{ID: "r", Parent: "", Depth: 0}, true},
		{"child depth 1", Conversation{ID: "c", Parent: "r", Depth: 1}, true},
		{"grandchild depth 2 at limit", Conversation{ID: "g", Parent: "c", Depth: 2}, false},
		{"depth 3 exceeds limit", Conversation{ID: "x", Parent: "g", Depth: 3}, false},
		{"corrupt parent without depth", Conversation{ID: "c", Parent: "r", Depth: 0}, false},
		{"corrupt depth without parent", Conversation{ID: "c", Parent: "", Depth: 1}, false},
		{"negative depth", Conversation{ID: "c", Parent: "r", Depth: -1}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := SubagentDepthAllows(tc.conv); got != tc.want {
				t.Fatalf("SubagentDepthAllows(%+v) = %v, want %v", tc.conv, got, tc.want)
			}
		})
	}
}

func TestResolveParentChainRoot(t *testing.T) {
	parents := map[string]string{
		"root":  "",
		"child": "root",
		"grand": "child",
		"cycA":  "cycB",
		"cycB":  "cycA",
		"dng":   "missing",
	}
	load := func(id string) (string, bool, error) {
		p, ok := parents[id]
		return p, ok, nil
	}
	for id, want := range map[string]string{"root": "root", "child": "root", "grand": "root"} {
		got, err := ResolveParentChainRoot(id, load, 16)
		if err != nil || got != want {
			t.Fatalf("ResolveParentChainRoot(%q) = (%q, %v), want (%q, nil)", id, got, err, want)
		}
	}
	if _, err := ResolveParentChainRoot("cycA", load, 16); !errors.Is(err, ErrSubagentCycle) {
		t.Fatalf("cycle err = %v, want ErrSubagentCycle", err)
	}
	if _, err := ResolveParentChainRoot("dng", load, 16); !errors.Is(err, ErrSubagentMissingParent) {
		t.Fatalf("dangling err = %v, want ErrSubagentMissingParent", err)
	}
	if _, err := ResolveParentChainRoot("grand", load, 1); !errors.Is(err, ErrSubagentCycle) {
		t.Fatalf("step limit err = %v, want ErrSubagentCycle", err)
	}
	if _, err := ResolveParentChainRoot("", load, 8); !errors.Is(err, ErrSubagentMissingParent) {
		t.Fatalf("empty id err = %v, want ErrSubagentMissingParent", err)
	}
	boom := errors.New("boom")
	if _, err := ResolveParentChainRoot("root", func(string) (string, bool, error) { return "", false, boom }, 8); !errors.Is(err, boom) {
		t.Fatalf("propagated err = %v, want boom", err)
	}
}
