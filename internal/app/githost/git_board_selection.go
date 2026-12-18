package githost

type GitBoardSelectionChange struct {
	Add    []string `json:"add"`
	Remove []string `json:"remove"`
}

type GitBoardSelectionResult struct {
	Item      GitBoardItem            `json:"item"`
	Remaining GitBoardSelectionChange `json:"remaining"`
	Warning   string                  `json:"warning,omitempty"`
}

func validateBoardSelection(change GitBoardSelectionChange, key func(string) string) error {
	if len(change.Add)+len(change.Remove) > 200 {
		return ErrInvalidGitBoard
	}
	seen := make(map[string]bool)
	for _, operation := range [][]string{change.Add, change.Remove} {
		for _, value := range operation {
			name := key(value)
			if name == "" || seen[name] {
				return ErrInvalidGitBoard
			}
			seen[name] = true
		}
	}
	return nil
}
