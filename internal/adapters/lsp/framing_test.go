package lsp

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"
)

func TestFramingRoundTripAndErrors(t *testing.T) {
	var buf bytes.Buffer
	if err := writeMessage(&buf, map[string]any{"jsonrpc": "2.0", "id": 1}); err != nil {
		t.Fatal(err)
	}
	if err := writeMessage(&buf, map[string]any{"jsonrpc": "2.0", "id": 2}); err != nil {
		t.Fatal(err)
	}
	r := bufio.NewReader(&buf)
	m1, err := readMessage(r)
	if err != nil || !strings.Contains(string(m1), `"id":1`) {
		t.Fatalf("m1 = %s, err=%v", m1, err)
	}
	m2, err := readMessage(r)
	if err != nil || !strings.Contains(string(m2), `"id":2`) {
		t.Fatalf("m2 = %s, err=%v", m2, err)
	}
	if _, err := readMessage(r); !errors.Is(err, io.EOF) {
		t.Fatalf("expected EOF, got %v", err)
	}

	// Case-insensitive header + extra Content-Type header
	raw := "content-type: application/vscode-jsonrpc; charset=utf-8\r\ncontent-length: 2\r\n\r\n{}"
	m, err := readMessage(bufio.NewReader(strings.NewReader(raw)))
	if err != nil || string(m) != "{}" {
		t.Fatalf("case-insensitive = %s, err=%v", m, err)
	}

	// Single header line spanning small bufio.Reader buffer (bufio.ErrBufferFull)
	longHeader := "X-Long: " + strings.Repeat("a", 200) + "\r\nContent-Length: 2\r\n\r\n{}"
	m, err = readMessage(bufio.NewReaderSize(strings.NewReader(longHeader), 32))
	if err != nil || string(m) != "{}" {
		t.Fatalf("long header spanning buffer = %s, err=%v", m, err)
	}

	// Error cases
	errCases := []struct {
		name string
		in   string
		code string
	}{
		{"missing length", "Content-Type: x\r\n\r\n{}", app.LspErrProtocolError},
		{"negative length", "Content-Length: -1\r\n\r\n", app.LspErrProtocolError},
		{"duplicate conflicting length", "Content-Length: 2\r\nContent-Length: 4\r\n\r\n{}", app.LspErrProtocolError},
		{"too large", fmt.Sprintf("Content-Length: %d\r\n\r\n", maxMessageBytes+1), app.LspErrMessageTooLarge},
		{"bad json", "Content-Length: 3\r\n\r\n{xx", app.LspErrProtocolError},
		{"truncated", "Content-Length: 10\r\n\r\n{}", app.LspErrProtocolError},
		{"huge header", strings.Repeat("X-Pad: aaaaa\r\n", 6000) + "\r\n", app.LspErrProtocolError},
	}
	for _, tc := range errCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := readMessage(bufio.NewReader(strings.NewReader(tc.in)))
			var lerr *app.LspError
			if !errors.As(err, &lerr) || lerr.Code != tc.code {
				t.Fatalf("err = %v, want code %s", err, tc.code)
			}
		})
	}
}
