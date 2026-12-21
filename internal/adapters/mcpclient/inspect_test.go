package mcpclient

import (
	"context"
	"testing"
)

func TestInspectReportsFailureCleanly(t *testing.T) {
	res := Inspect(context.Background(), Config{
		Name:    "broken",
		Command: "/nonexistent/mcp-binary-that-does-not-exist",
	}, t.TempDir(), nil)
	if res.OK || res.Error == "" || res.ServerName != "broken" {
		t.Fatalf("Inspect(broken) = %+v", res)
	}
}
