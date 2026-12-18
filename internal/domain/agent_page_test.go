package domain

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestAgentPageInvariantsAndTransitions(t *testing.T) {
	if !AgentPageHTML.Valid() || !AgentPageForm.Valid() || AgentPageKind("other").Valid() {
		t.Fatal("unexpected AgentPageKind.Valid result")
	}
	if !AgentPageOpen.Valid() || !AgentPageSubmitted.Valid() || !AgentPageDismissed.Valid() || AgentPageStatus("x").Valid() {
		t.Fatal("unexpected AgentPageStatus.Valid result")
	}
	if !RequestPage.Valid() {
		t.Fatal("RequestPage should be a valid RequestKind")
	}

	// Invalid creations
	bad := []AgentPage{
		{SessionID: "s1", Title: "T", Kind: AgentPageHTML, Body: "<p>hi</p>"},
		{ID: "p1", Title: "T", Kind: AgentPageHTML, Body: "<p>hi</p>"},
		{ID: "p1", SessionID: "s1", Title: "", Kind: AgentPageHTML, Body: "<p>hi</p>"},
		{ID: "p1", SessionID: "s1", Title: "T", Kind: "bad", Body: "<p>hi</p>"},
		{ID: "p1", SessionID: "s1", Title: "T", Kind: AgentPageHTML, Body: ""},
		{ID: "p1", SessionID: "s1", Title: "T", Kind: AgentPageHTML, Body: strings.Repeat("a", MaxAgentPageBodyBytes+1)},
		{ID: "p1", SessionID: "s1", Title: "T", Kind: AgentPageForm, Body: "<form/>", Schema: json.RawMessage(`{bad`)},
	}
	for i, tc := range bad {
		if _, err := NewAgentPage(tc); !errors.Is(err, ErrInvalidAgentPage) {
			t.Errorf("case %d: err = %v, want ErrInvalidAgentPage", i, err)
		}
	}

	// Valid creation and submit
	page, err := NewAgentPage(AgentPage{
		ID: "p1", SessionID: "s1", TurnID: "t1", Title: "Choose layout", Kind: AgentPageHTML,
		Body: "<button>A</button>", Schema: json.RawMessage(`{"type":"object"}`), WaitForResponse: true,
	})
	if err != nil {
		t.Fatalf("NewAgentPage: %v", err)
	}
	if page.Status != AgentPageOpen || page.CreatedAt.IsZero() {
		t.Fatalf("unexpected initial page: %+v", page)
	}
	if err := page.Submit(json.RawMessage(`{invalid`), time.Now()); !errors.Is(err, ErrInvalidAgentPage) {
		t.Fatalf("bad json submit err = %v", err)
	}
	if err := page.Submit(nil, time.Time{}); err != nil {
		t.Fatalf("empty submit failed: %v", err)
	}
	if page.Status != AgentPageSubmitted || string(page.Response) != "{}" || page.AnsweredAt == nil {
		t.Fatalf("after submit: %+v", page)
	}
	if err := page.Submit(json.RawMessage(`{"a":1}`), time.Now()); !errors.Is(err, ErrAgentPageClosed) {
		t.Fatalf("double submit err = %v", err)
	}
	if err := page.Dismiss(time.Now()); !errors.Is(err, ErrAgentPageClosed) {
		t.Fatalf("dismiss after submit err = %v", err)
	}

	// Dismiss transition
	page2, err := NewAgentPage(AgentPage{ID: "p2", SessionID: "s1", Title: "Preview", Kind: AgentPageForm, Body: "<form/>"})
	if err != nil {
		t.Fatal(err)
	}
	if err := page2.Dismiss(time.Time{}); err != nil {
		t.Fatalf("Dismiss: %v", err)
	}
	if page2.Status != AgentPageDismissed || page2.AnsweredAt == nil {
		t.Fatalf("after dismiss: %+v", page2)
	}
}
