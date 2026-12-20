// Package remotetransport implements the client-side remote transport layer for
// chamber: HTTP+WebSocket, direct P2P WebRTC DataChannels (over Direct HTTP or
// Zero-Trust Rendezvous signaling), and adaptive fallback/reconnection.
package remotetransport

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/igorzygin/go-chamber/internal/adapters/rtcproto"
	"github.com/igorzygin/go-chamber/internal/app/remoteclient"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type eventSink func(remoteclient.StreamEvent)

type rawTransport interface {
	Do(ctx context.Context, req rtcproto.APIRequest) (rtcproto.APIResponse, error)
	SetSubscribedSession(id domain.SessionID)
	Status() remoteclient.TransportStatus
	Close() error
}

// decodeEventFrame parses a JSON frame from either /api/ws or chamber-events-v1.
func decodeEventFrame(raw []byte) (remoteclient.StreamEvent, bool) {
	var peek struct {
		Type    string `json:"type"`
		Version string `json:"version"`
		Token   string `json:"token"`
	}
	if json.Unmarshal(raw, &peek) != nil || peek.Type == "" {
		return remoteclient.StreamEvent{}, false
	}
	switch peek.Type {
	case "server.version":
		return remoteclient.StreamEvent{ServerVersion: peek.Version}, true
	case "lagged":
		return remoteclient.StreamEvent{Lagged: true, ResyncRequired: true}, true
	case "presence", "pong", "ping":
		return remoteclient.StreamEvent{}, false
	}
	var ev domain.Event
	if json.Unmarshal(raw, &ev) != nil || ev.Type == "" {
		return remoteclient.StreamEvent{}, false
	}
	return remoteclient.StreamEvent{Event: &ev}, true
}

func httpClientOrDefault(hc *http.Client) *http.Client {
	if hc != nil {
		return hc
	}
	return &http.Client{}
}

func trimBaseURL(raw string) string {
	return strings.TrimRight(strings.TrimSpace(raw), "/")
}
