package domain

import (
	"errors"
	"strings"
	"testing"
)

func TestSessionRefEncodeFormatAndParse(t *testing.T) {
	id := SessionID("sess/1+abc")
	mention := FormatSessionMention(id, "Fix [tests] \\ now")
	if !strings.HasPrefix(mention, "@[Fix [tests\\] \\\\ now](chamber-session:") {
		t.Fatalf("unexpected mention: %q", mention)
	}

	cleaned, refs, err := ParseSessionMentions("Please check " + mention + " and @plain")
	if err != nil {
		t.Fatalf("ParseSessionMentions: %v", err)
	}
	if cleaned != "Please check @Fix [tests] \\ now and @plain" {
		t.Fatalf("cleaned = %q", cleaned)
	}
	if len(refs) != 1 || refs[0].ID != id || refs[0].Label != "Fix [tests] \\ now" {
		t.Fatalf("refs = %+v", refs)
	}

	// Code blocks and inline code are ignored.
	codeText := "`" + mention + "`\n```\n" + mention + "\n```\nhello"
	cleaned, refs, err = ParseSessionMentions(codeText)
	if err != nil || len(refs) != 0 || cleaned != codeText {
		t.Fatalf("code block mention should be ignored: refs=%+v err=%v", refs, err)
	}

	// Malformed payload -> ErrInvalidSessionReference
	if _, _, err := ParseSessionMentions("@[bad](chamber-session:!!!)"); !errors.Is(err, ErrInvalidSessionReference) {
		t.Fatalf("expected ErrInvalidSessionReference, got %v", err)
	}

	// Deduplication + max 3 limit
	m1 := FormatSessionMention("s1", "One")
	m2 := FormatSessionMention("s2", "Two")
	m3 := FormatSessionMention("s3", "Three")
	m4 := FormatSessionMention("s4", "Four")
	if _, refs, err := ParseSessionMentions(m1 + " " + m1 + " " + m2 + " " + m3); err != nil || len(refs) != 3 {
		t.Fatalf("expected 3 deduped refs, got %d err=%v", len(refs), err)
	}
	if _, _, err := ParseSessionMentions(m1 + " " + m2 + " " + m3 + " " + m4); !errors.Is(err, ErrTooManySessionReferences) {
		t.Fatalf("expected ErrTooManySessionReferences, got %v", err)
	}
}
