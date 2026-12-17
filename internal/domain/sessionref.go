package domain

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const (
	SessionRefScheme     = "chamber-session:"
	MaxSessionReferences = 3
)

var (
	ErrInvalidSessionReference  = errors.New("invalid session reference")
	ErrTooManySessionReferences = fmt.Errorf("at most %d session references are allowed", MaxSessionReferences)
)

type SessionRef struct {
	ID    SessionID `json:"id"`
	Label string    `json:"label"`
}

func EncodeSessionRef(id SessionID) string {
	b, _ := json.Marshal(string(id))
	return SessionRefScheme + base64.RawURLEncoding.EncodeToString(b)
}

func DecodeSessionRefURI(uri string) (SessionID, error) {
	if !strings.HasPrefix(uri, SessionRefScheme) {
		return "", ErrInvalidSessionReference
	}
	payload := strings.TrimPrefix(uri, SessionRefScheme)
	if payload == "" {
		return "", ErrInvalidSessionReference
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidSessionReference, err)
	}
	var id string
	if err := json.Unmarshal(raw, &id); err != nil || strings.TrimSpace(id) == "" {
		return "", ErrInvalidSessionReference
	}
	return SessionID(id), nil
}

func FormatSessionMention(id SessionID, label string) string {
	if strings.TrimSpace(label) == "" {
		label = string(id)
	}
	return "@[" + escapeMentionLabel(label) + "](" + EncodeSessionRef(id) + ")"
}

func escapeMentionLabel(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `]`, `\]`)
	return s
}

func unescapeMentionLabel(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && (s[i+1] == '\\' || s[i+1] == ']') {
			b.WriteByte(s[i+1])
			i++
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// ParseSessionMentions extracts canonical @[label](chamber-session:...) mentions
// outside fenced and inline code blocks, returning cleaned text with @label.
func ParseSessionMentions(text string) (string, []SessionRef, error) {
	if !strings.Contains(text, SessionRefScheme) {
		return text, nil, nil
	}
	var out strings.Builder
	out.Grow(len(text))

	var refs []SessionRef
	seen := make(map[SessionID]bool)

	inFence := false
	inInline := false
	lineStart := true

	for i := 0; i < len(text); {
		if lineStart && !inInline {
			trimmed := strings.TrimLeft(text[i:], " \t")
			if strings.HasPrefix(trimmed, "```") {
				inFence = !inFence
			}
		}
		if text[i] == '\n' {
			lineStart = true
			out.WriteByte('\n')
			i++
			continue
		}
		lineStart = false

		if !inFence && text[i] == '`' {
			inInline = !inInline
			out.WriteByte('`')
			i++
			continue
		}

		if !inFence && !inInline && i+1 < len(text) && text[i] == '@' && text[i+1] == '[' {
			if ref, endIdx, matched, err := parseMentionAt(text, i); err != nil {
				return "", nil, err
			} else if matched {
				if !seen[ref.ID] {
					seen[ref.ID] = true
					refs = append(refs, ref)
					if len(refs) > MaxSessionReferences {
						return "", nil, ErrTooManySessionReferences
					}
				}
				out.WriteByte('@')
				out.WriteString(ref.Label)
				i = endIdx
				continue
			}
		}

		out.WriteByte(text[i])
		i++
	}

	return out.String(), refs, nil
}

func parseMentionAt(text string, start int) (SessionRef, int, bool, error) {
	// text[start:start+2] == "@["
	pos := start + 2
	labelEnd := -1
	for pos < len(text) {
		if text[pos] == '\\' && pos+1 < len(text) {
			pos += 2
			continue
		}
		if text[pos] == ']' {
			labelEnd = pos
			break
		}
		if text[pos] == '\n' {
			return SessionRef{}, 0, false, nil
		}
		pos++
	}
	if labelEnd < 0 || labelEnd+1 >= len(text) || text[labelEnd+1] != '(' {
		return SessionRef{}, 0, false, nil
	}
	uriStart := labelEnd + 2
	uriEnd := strings.IndexByte(text[uriStart:], ')')
	if uriEnd < 0 {
		return SessionRef{}, 0, false, nil
	}
	uri := text[uriStart : uriStart+uriEnd]
	if !strings.HasPrefix(uri, SessionRefScheme) {
		return SessionRef{}, 0, false, nil
	}
	id, err := DecodeSessionRefURI(uri)
	if err != nil {
		return SessionRef{}, 0, false, err
	}
	label := unescapeMentionLabel(text[start+2 : labelEnd])
	return SessionRef{ID: id, Label: label}, uriStart + uriEnd + 1, true, nil
}
