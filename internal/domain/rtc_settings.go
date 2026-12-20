package domain

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

var ErrInvalidRTCSettings = errors.New("invalid RTC settings")

type RTCSettings struct {
	Enabled         bool
	ICEServers      []ICEServer
	Interface       string
	SignalingURL    string
	SignalingSecret string
}

type ICEServer struct {
	URLs       []string `json:"urls"`
	Username   string   `json:"username,omitempty"`
	Credential string   `json:"credential,omitempty"`
}

// Validate checks domain-level invariants on RTCSettings (URL syntax and scheme).
func (s RTCSettings) Validate() error {
	raw := strings.TrimSpace(s.SignalingURL)
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Errorf("%w: invalid signaling URL", ErrInvalidRTCSettings)
	}
	switch u.Scheme {
	case "http", "https", "ws", "wss":
		return nil
	default:
		return fmt.Errorf("%w: signaling URL scheme must be http, https, ws, or wss", ErrInvalidRTCSettings)
	}
}
