package mcpapi

import (
	"context"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type readIn struct {
	SessionID string     `json:"session_id"`
	SinceSeq  domain.Seq `json:"since_seq,omitempty"`
	MaxChars  int        `json:"max_chars,omitempty" jsonschema:"keep the last this many bytes; 20000 when omitted"`
}

type readOut struct {
	Status string     `json:"status"`
	Seq    domain.Seq `json:"seq"`
}

func (s *Server) readSession(ctx context.Context, _ *sdk.CallToolRequest, in readIn) (*sdk.CallToolResult, readOut, error) {
	id := domain.SessionID(in.SessionID)
	snap, err := s.cfg.Sessions.GetSession(ctx, id)
	if err != nil {
		return nil, readOut{}, err
	}
	events := s.cfg.Events.History(id, in.SinceSeq)
	limit := in.MaxChars
	if limit <= 0 {
		limit = 20000
	}
	text := domain.Fold(events).Render(limit)
	if text == "" {
		text = "nothing yet"
	}
	out := readOut{Status: string(snap.Status), Seq: lastSeq(events, in.SinceSeq)}
	return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: text}}}, out, nil
}
