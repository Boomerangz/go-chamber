package domain

import "errors"

const (
	// NativeSubagentMaxDepth is the maximum allowed depth from a root session
	// (root=0, child=1, grandchild=2).
	NativeSubagentMaxDepth = 2
	// NativeSubagentMaxActive is the maximum concurrent active descendants per
	// root session tree.
	NativeSubagentMaxActive = 4
	// NativeSubagentMaxDepthHardLimit bounds any future configurable depth cap.
	NativeSubagentMaxDepthHardLimit = 4
)

var (
	ErrSubagentCycle         = errors.New("subagent parent cycle detected")
	ErrSubagentMissingParent = errors.New("subagent parent not found")
)

// SubagentDepthAllows reports whether conversation may spawn a child subagent.
// Both Parent and Depth are validated to reject corrupt or partially populated
// journals.
func SubagentDepthAllows(conversation Conversation) bool {
	if conversation.Parent == "" {
		return conversation.Depth == 0
	}
	return conversation.Depth >= 1 && conversation.Depth < NativeSubagentMaxDepth
}

// ResolveParentChainRoot walks Parent pointers via load(id) -> (parentID, found, err)
// and returns the root ID of the tree, rejecting cycles and dangling parents.
func ResolveParentChainRoot(id string, load func(string) (string, bool, error), maxSteps int) (string, error) {
	if id == "" {
		return "", ErrSubagentMissingParent
	}
	if maxSteps <= 0 {
		maxSteps = 16
	}
	visited := make(map[string]bool, 4)
	cur := id
	for step := 0; step <= maxSteps; step++ {
		if visited[cur] {
			return "", ErrSubagentCycle
		}
		visited[cur] = true
		parent, ok, err := load(cur)
		if err != nil {
			return "", err
		}
		if !ok {
			return "", ErrSubagentMissingParent
		}
		if parent == "" {
			return cur, nil
		}
		cur = parent
	}
	return "", ErrSubagentCycle
}
