package domain

import (
	"regexp"
	"strings"
)

type NativePermissionEffect string

const (
	NativePermissionAllow NativePermissionEffect = "allow"
	NativePermissionAsk   NativePermissionEffect = "ask"
	NativePermissionDeny  NativePermissionEffect = "deny"
)

type NativePermissionRule struct {
	ID       int64                  `json:"id"`
	Scope    string                 `json:"scope"`
	Tool     string                 `json:"tool"`
	Resource string                 `json:"resource"`
	Literal  bool                   `json:"literal"`
	Effect   NativePermissionEffect `json:"effect"`
}

func (r NativePermissionRule) Matches(tool, resource string) bool {
	if !permissionPattern(r.Tool, tool) {
		return false
	}
	if tool == "bash" && r.Effect == NativePermissionAllow {
		if r.Tool != "bash" {
			return false
		}
		if r.Literal {
			return r.Resource == resource
		}
		if !ValidBashAllowPattern(r.Resource) || hasUnsafeShellMetachars(resource) {
			return false
		}
	}
	if r.Literal {
		return r.Resource == resource
	}
	if base, hasArgs := strings.CutSuffix(r.Resource, " *"); tool == "bash" && hasArgs && resource == base {
		return true
	}
	return permissionPattern(r.Resource, resource)
}

func permissionPattern(pattern, value string) bool {
	if !strings.ContainsAny(pattern, "*?") {
		return pattern == value
	}
	if pattern == "*" {
		return true
	}
	escaped := strings.NewReplacer(`\*`, ".*", `\?`, ".").Replace(regexp.QuoteMeta(pattern))
	matched, _ := regexp.MatchString("(?s)\\A"+escaped+"\\z", value)
	return matched
}
