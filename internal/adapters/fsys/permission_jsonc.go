package fsys

import (
	"bytes"
	"errors"
)

// permissionJSONC replaces comments and trailing commas with whitespace.
// Keeping their width preserves the decoder's error offsets.
func permissionJSONC(raw []byte) ([]byte, error) {
	out := bytes.Clone(raw)
	for i := 0; i < len(raw); i++ {
		if raw[i] == '"' {
			i = permissionJSONStringEnd(raw, i)
			continue
		}
		if raw[i] != '/' || i+1 == len(raw) {
			continue
		}
		start, end := i, i
		switch raw[i+1] {
		case '/':
			for end < len(raw) && raw[end] != '\n' && raw[end] != '\r' {
				end++
			}
		case '*':
			closeIndex := bytes.Index(raw[i+2:], []byte("*/"))
			if closeIndex < 0 {
				return nil, errors.New("unterminated block comment")
			}
			end = i + closeIndex + 4
		default:
			continue
		}
		for j := start; j < end; j++ {
			if out[j] != '\n' && out[j] != '\r' {
				out[j] = ' '
			}
		}
		i = end - 1
	}
	for i := 0; i < len(out); i++ {
		switch out[i] {
		case '"':
			i = permissionJSONStringEnd(out, i)
		case ',':
			next := bytes.TrimLeft(out[i+1:], " \t\r\n")
			if len(next) > 0 && (next[0] == ']' || next[0] == '}') {
				out[i] = ' '
			}
		}
	}
	return out, nil
}

func permissionJSONStringEnd(data []byte, start int) int {
	for i := start + 1; i < len(data); i++ {
		switch data[i] {
		case '\\':
			i++
		case '"':
			return i
		}
	}
	return len(data)
}
