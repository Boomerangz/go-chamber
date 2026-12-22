package domain

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

// ErrDelegateUnchecked is why someone who may not grant permissions cannot
// drive a session: it would act with no check the owner controls.
var ErrDelegateUnchecked = errors.New("the agent would act unchecked")

// editsUnasked are the modes in which the agent changes files in its folder
// without asking.
var editsUnasked = map[AgentKind][]string{
	AgentClaude:      {"acceptEdits"},
	AgentCodex:       {"auto"},
	AgentAntigravity: {"accept-edits", "auto"},
}

// DelegateMayDrive reports whether someone who may not grant permissions
// (another agent over MCP, unless the owner allowed it) may run agent in
// mode within cwd. It may not when the agent would act unchecked:
//   - in an unbounded mode;
//   - as an agent whose asking go-chamber does not control (OpenCode: its
//     default policy allows shell commands and edits);
//   - editing unasked in the home directory or above it, where shell
//     startup files and the agents' own settings turn an edit into a command.
//
// home may be empty when unknown; then only the first two apply.
func DelegateMayDrive(agent AgentKind, mode, cwd, home string) error {
	if _, managed := permissionModes[agent]; !managed {
		return fmt.Errorf("%w: go-chamber cannot make %s ask before it acts", ErrDelegateUnchecked, agent)
	}
	if UnboundedPermissionMode(mode) {
		return fmt.Errorf("%w: permission mode %q", ErrDelegateUnchecked, mode)
	}
	effective := mode
	if agent == AgentAntigravity && effective == "" {
		// An empty mode defers to agy's settings.json, which may auto-approve edits.
		effective = "auto"
	}
	if home != "" && effective != "" && slices.Contains(editsUnasked[agent], effective) && containsPath(cwd, home) {
		return fmt.Errorf("%w: %q edits files unasked, and %s holds the home directory", ErrDelegateUnchecked, mode, cwd)
	}
	return nil
}

// containsPath reports whether dir is path or one of its ancestors.
func containsPath(dir, path string) bool {
	dir, path = filepath.Clean(dir), filepath.Clean(path)
	if dir == path || dir == string(filepath.Separator) {
		return true
	}
	return strings.HasPrefix(path, dir+string(filepath.Separator))
}
