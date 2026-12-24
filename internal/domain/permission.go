package domain

import (
	"errors"
	"fmt"
	"slices"
)

var ErrInvalidPermissionMode = errors.New("invalid permission mode")

// permissionModes lists the approval behaviours each agent accepts. Claude
// takes its own --permission-mode names; Codex takes presets of approval
// policy and sandbox, as its /approvals command offers them. Empty defers
// to the agent's configuration.
var permissionModes = map[AgentKind][]string{
	AgentClaude:      {"default", "acceptEdits", "plan", "bypassPermissions"},
	AgentCodex:       {"read-only", "auto", "full-access"},
	AgentAntigravity: {"plan", "default", "accept-edits", "auto", "full-access"},
	AgentNative:      {"read-only", "auto", "safety-net", "full-access"},
}

// AcceptsPermissionMode reports whether the agent takes mode; every agent
// takes the empty one.
func AcceptsPermissionMode(agent AgentKind, mode string) bool {
	return mode == "" || slices.Contains(permissionModes[agent], mode)
}

// NativeChildPermissionMode resolves inheritance and enforces the parent's approval mode.
func NativeChildPermissionMode(parent, requested string) (string, error) {
	if requested == "" {
		return parent, nil
	}
	if !AcceptsPermissionMode(AgentNative, requested) {
		return "", fmt.Errorf("%w: %q for Native", ErrInvalidPermissionMode, requested)
	}
	if parent == "" {
		parent = "auto"
	}
	modes := permissionModes[AgentNative] // ordered from least to most permissive
	if slices.Index(modes, requested) > slices.Index(modes, parent) {
		return "", fmt.Errorf("%w: child permission mode cannot exceed the parent's permissions", ErrInvalidPermissionMode)
	}
	return requested, nil
}

// DelegateChildPermissionMode resolves a Native parent's permission ceiling and
// maps it into the target agent's permission vocabulary.
func DelegateChildPermissionMode(parentNative string, target AgentKind, requested string) (string, error) {
	if !target.Valid() {
		return "", fmt.Errorf("%w: unknown target agent %q", ErrInvalidPermissionMode, target)
	}
	effectiveParent := parentNative
	if effectiveParent == "" {
		effectiveParent = "auto"
	}
	nativeMode, err := NativeChildPermissionMode(parentNative, requested)
	if err != nil {
		return "", err
	}
	effectiveNative := nativeMode
	if effectiveNative == "" {
		effectiveNative = effectiveParent
	}
	switch target {
	case AgentNative:
		return nativeMode, nil
	case AgentCodex:
		if effectiveNative == "safety-net" {
			return "auto", nil
		}
		return effectiveNative, nil
	case AgentClaude:
		switch effectiveNative {
		case "read-only":
			return "plan", nil
		case "auto":
			return "default", nil
		case "safety-net":
			return "acceptEdits", nil
		case "full-access":
			return "bypassPermissions", nil
		}
	case AgentAntigravity:
		switch effectiveNative {
		case "read-only":
			return "plan", nil
		case "auto":
			return "default", nil
		case "safety-net":
			return "accept-edits", nil
		case "full-access":
			return "full-access", nil
		}
	case AgentOpenCode:
		if effectiveParent != "full-access" || (requested != "" && requested != "full-access") {
			return "", fmt.Errorf("%w: opencode delegation requires full-access parent; go-chamber cannot enforce its permission ceiling", ErrInvalidPermissionMode)
		}
		return "", nil
	}
	return "", fmt.Errorf("%w: unsupported delegation target %q", ErrInvalidPermissionMode, target)
}

// DelegateChildNeedsApproval reports whether model-initiated delegation to
// target requires explicit owner confirmation beyond ordinary child spawning.
func DelegateChildNeedsApproval(parentNative string, target AgentKind, mapped string) bool {
	effectiveParent := parentNative
	if effectiveParent == "" {
		effectiveParent = "auto"
	}
	return target == AgentCodex && mapped == "auto" && effectiveParent == "auto"
}

// UnboundedPermissionMode reports whether mode lets the agent act with no
// check at all: no question, no sandbox.
func UnboundedPermissionMode(mode string) bool {
	return mode == "bypassPermissions" || mode == "full-access"
}

func (s *Session) PermissionMode() string { return s.mode }

// SetPermissionMode chooses how the agent asks before acting from now on.
func (s *Session) SetPermissionMode(mode string) error {
	if !AcceptsPermissionMode(s.agent, mode) {
		return fmt.Errorf("%w: %q for %s", ErrInvalidPermissionMode, mode, s.agent)
	}
	s.mode = mode
	return nil
}
