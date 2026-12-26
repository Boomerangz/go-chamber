package office

import (
	"bytes"
	"strings"
	"testing"
)

func TestLimitedBufferCapsStderr(t *testing.T) {
	t.Parallel()

	var b limitedBuffer
	b.limit = 32
	chunk := bytes.Repeat([]byte("a"), 100)
	n, err := b.Write(chunk)
	if err != nil {
		t.Fatalf("Write error: %v", err)
	}
	if n != len(chunk) {
		t.Fatalf("Write len = %d, want %d", n, len(chunk))
	}
	if got := len(b.String()); got != 32 {
		t.Fatalf("capped len = %d, want 32", got)
	}
	if !strings.HasPrefix(b.String(), "aaaa") {
		t.Fatalf("unexpected content: %q", b.String())
	}
}
