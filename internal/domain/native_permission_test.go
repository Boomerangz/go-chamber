package domain

import "testing"

func TestNativePermissionMatchesToolAndWholeResource(t *testing.T) {
	for _, tc := range []struct {
		rule           NativePermissionRule
		tool, resource string
		matches        bool
	}{
		{NativePermissionRule{Tool: "read", Resource: "secrets/*.txt"}, "read", "secrets/sub/a.txt", true},
		{NativePermissionRule{Tool: "read", Resource: "secrets/*.txt"}, "read", "public/secrets/a.txt", false},
		{NativePermissionRule{Tool: "mcp_*", Resource: "*"}, "mcp_test_lookup", "{}", true},
		{NativePermissionRule{Tool: "bash", Resource: "git status *", Effect: NativePermissionDeny}, "bash", "git status", true},
		{NativePermissionRule{Tool: "bash", Resource: "git status *", Effect: NativePermissionAllow}, "bash", "git status", true},
		{NativePermissionRule{Tool: "bash", Resource: "git status *", Effect: NativePermissionAllow}, "bash", "git status --short", true},
		{NativePermissionRule{Tool: "bash", Resource: "git status *", Effect: NativePermissionAllow}, "bash", "git status; touch report", false},
		{NativePermissionRule{Tool: "bash", Resource: "go test *", Effect: NativePermissionAllow}, "bash", "go test ./... -v", true},
		{NativePermissionRule{Tool: "bash", Resource: "go test *", Effect: NativePermissionAllow}, "bash", "go test ./... && rm -rf /", false},
		{NativePermissionRule{Tool: "bash", Resource: "go test *", Effect: NativePermissionAllow}, "bash", `go test $'a\'' ; rm -rf / # '`, false},
		{NativePermissionRule{Tool: "bash", Resource: "go test *", Effect: NativePermissionAllow}, "bash", "go test\x00rm", false},
		{NativePermissionRule{Tool: "bash", Resource: "FOO=1 *", Effect: NativePermissionAllow}, "bash", "FOO=1 rm -rf /", false},
		{NativePermissionRule{Tool: "bash", Resource: "*", Effect: NativePermissionAllow}, "bash", "git status", false},
		{NativePermissionRule{Tool: "*", Resource: "*", Effect: NativePermissionAllow}, "bash", "git status", false},
		{NativePermissionRule{Tool: "bash", Resource: "git status", Literal: true, Effect: NativePermissionAllow}, "bash", "git status", true},
		{NativePermissionRule{Tool: "bash", Resource: "git status", Literal: true, Effect: NativePermissionAllow}, "bash", "git status --short", false},
		{NativePermissionRule{Tool: "find", Resource: "*.go", Literal: true, Effect: NativePermissionDeny}, "find", "*.go", true},
	} {
		if got := tc.rule.Matches(tc.tool, tc.resource); got != tc.matches {
			t.Errorf("%+v on %s %q = %v, want %v", tc.rule, tc.tool, tc.resource, got, tc.matches)
		}
	}
}
