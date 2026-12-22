package openai

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Bound provider-controlled records without Scanner's default 64 KiB limit.
const maxEventBytes = 8 << 20

var (
	errSSERead      = errors.New("model SSE read failed")
	errSSETruncated = fmt.Errorf("%w", io.ErrUnexpectedEOF)
	errSSETransient = errors.New("temporary model stream error")
)

func transientStreamError(raw []byte) bool {
	var e struct {
		Code json.RawMessage `json:"code"`
	}
	if json.Unmarshal(raw, &e) != nil {
		return false
	}
	switch string(e.Code) {
	case `"server_error"`, `"timeout"`, `"overloaded_error"`, `"rate_limit_exceeded"`:
		return true
	}
	var status int
	return json.Unmarshal(e.Code, &status) == nil && isRetryableStatus(status)
}

func readSSE(ctx context.Context, r io.Reader, accept func([]byte) (bool, error)) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 4096), maxEventBytes)
	var data strings.Builder
	dispatch := func() (bool, error) {
		if data.Len() == 0 {
			return false, nil
		}
		payload := []byte(strings.TrimSuffix(data.String(), "\n"))
		data.Reset()
		return accept(payload)
	}
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		line := scanner.Text()
		if line == "" {
			stop, err := dispatch()
			if err != nil || stop {
				return err
			}
		} else if value, ok := strings.CutPrefix(line, "data:"); ok {
			value = strings.TrimPrefix(value, " ")
			if data.Len()+len(value)+1 > maxEventBytes {
				return errors.New("model SSE event exceeds size limit")
			}
			data.WriteString(value)
			data.WriteByte('\n')
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(scanner.Err(), bufio.ErrTooLong) {
		return errors.New("model SSE event exceeds size limit")
	}
	if scanner.Err() != nil {
		return errSSERead
	}
	// Per SSE framing an unterminated event is not committed at EOF.
	return errSSETruncated
}
