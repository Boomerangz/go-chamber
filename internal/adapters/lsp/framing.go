// Package lsp implements a read-only stdio Language Server Protocol client and
// Native ToolProvider for semantic code navigation.
package lsp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/igorzygin/go-chamber/internal/app"
)

const (
	maxHeaderBytes  = 64 << 10
	maxMessageBytes = 16 << 20
)

func writeMessage(w io.Writer, msg any) error {
	body, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	if len(body) > maxMessageBytes {
		return &app.LspError{Code: app.LspErrMessageTooLarge, Message: fmt.Sprintf("outgoing message %d bytes exceeds limit %d", len(body), maxMessageBytes)}
	}
	header := fmt.Sprintf("Content-Length: %d\r\n\r\n", len(body))
	buf := make([]byte, 0, len(header)+len(body))
	buf = append(buf, header...)
	buf = append(buf, body...)
	_, err = w.Write(buf)
	return err
}

func readHeaderLine(r *bufio.Reader, headerBytes *int) (string, error) {
	var lineBuf []byte
	for {
		chunk, err := r.ReadSlice('\n')
		*headerBytes += len(chunk)
		if *headerBytes > maxHeaderBytes {
			return "", &app.LspError{Code: app.LspErrProtocolError, Message: "LSP header exceeds 64 KiB"}
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			lineBuf = append(lineBuf, chunk...)
			continue
		}
		if err != nil {
			if errors.Is(err, io.EOF) && *headerBytes == 0 && len(lineBuf) == 0 {
				return "", io.EOF
			}
			return "", &app.LspError{Code: app.LspErrProtocolError, Message: fmt.Sprintf("read LSP header: %v", err)}
		}
		if len(lineBuf) > 0 {
			lineBuf = append(lineBuf, chunk...)
			return string(lineBuf), nil
		}
		return string(chunk), nil
	}
}

func readMessage(r *bufio.Reader) (json.RawMessage, error) {
	headerBytes := 0
	contentLength := -1
	for {
		rawLine, err := readHeaderLine(r, &headerBytes)
		if err != nil {
			return nil, err
		}
		trimmed := strings.TrimRight(rawLine, "\r\n")
		if trimmed == "" {
			break
		}
		key, val, ok := strings.Cut(trimmed, ":")
		if !ok {
			return nil, &app.LspError{Code: app.LspErrProtocolError, Message: fmt.Sprintf("malformed LSP header %q", trimmed)}
		}
		if strings.EqualFold(strings.TrimSpace(key), "Content-Length") {
			n, convErr := strconv.Atoi(strings.TrimSpace(val))
			if convErr != nil || n < 0 {
				return nil, &app.LspError{Code: app.LspErrProtocolError, Message: fmt.Sprintf("invalid Content-Length %q", strings.TrimSpace(val))}
			}
			if contentLength >= 0 && contentLength != n {
				return nil, &app.LspError{Code: app.LspErrProtocolError, Message: "conflicting duplicate Content-Length headers"}
			}
			contentLength = n
		}
	}
	if contentLength < 0 {
		return nil, &app.LspError{Code: app.LspErrProtocolError, Message: "missing Content-Length header"}
	}
	if contentLength > maxMessageBytes {
		return nil, &app.LspError{Code: app.LspErrMessageTooLarge, Message: fmt.Sprintf("LSP message %d bytes exceeds limit %d", contentLength, maxMessageBytes)}
	}
	body := make([]byte, contentLength)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, &app.LspError{Code: app.LspErrProtocolError, Message: fmt.Sprintf("truncated LSP body: %v", err)}
	}
	trimmed := bytes.TrimSpace(body)
	if !json.Valid(trimmed) {
		return nil, &app.LspError{Code: app.LspErrProtocolError, Message: "invalid JSON in LSP message body"}
	}
	return json.RawMessage(trimmed), nil
}
