package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"

	"github.com/igorzygin/go-chamber/internal/domain"
	"github.com/pion/stun/v4"
)

type rtcSettingsBody struct {
	Enabled         bool               `json:"enabled"`
	ICEServers      []domain.ICEServer `json:"iceServers"`
	Interface       string             `json:"interface"`
	SignalingURL    string             `json:"signalingUrl,omitempty"`
	SignalingSecret string             `json:"signalingSecret,omitempty"`
}

type rtcLifecycle struct {
	mu     sync.Mutex
	ctx    context.Context
	cancel context.CancelFunc
}

func (s *server) loadRTCSettings(ctx context.Context) (domain.RTCSettings, error) {
	if s.cfg.RTCSettings == nil {
		return domain.RTCSettings{}, nil
	}
	return s.cfg.RTCSettings.LoadRTCSettings(ctx)
}

func (s *server) rtcOfferSettings(ctx context.Context) (domain.RTCSettings, context.Context, error) {
	s.rtcLifecycle.mu.Lock()
	defer s.rtcLifecycle.mu.Unlock()
	settings, err := s.loadRTCSettings(ctx)
	if err != nil || !settings.Enabled {
		return settings, nil, err
	}
	if s.rtcLifecycle.ctx == nil {
		parent := s.cfg.Lifecycle
		if parent == nil {
			parent = context.Background()
		}
		s.rtcLifecycle.ctx, s.rtcLifecycle.cancel = context.WithCancel(parent)
	}
	return settings, s.rtcLifecycle.ctx, nil
}

func (s *server) getRTCSettings(w http.ResponseWriter, r *http.Request) {
	settings, err := s.loadRTCSettings(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeRTCSettings(w, settings)
}

func (s *server) setRTCSettings(w http.ResponseWriter, r *http.Request) {
	var body rtcSettingsBody
	if !decode(w, r, &body) {
		return
	}
	if err := validateICEServers(body.ICEServers); err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
		return
	}
	settings := domain.RTCSettings{
		Enabled:         body.Enabled,
		ICEServers:      body.ICEServers,
		Interface:       strings.TrimSpace(body.Interface),
		SignalingURL:    strings.TrimSpace(body.SignalingURL),
		SignalingSecret: strings.TrimSpace(body.SignalingSecret),
	}
	if err := settings.Validate(); err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
		return
	}
	if err := s.saveRTCSettings(r.Context(), settings); err != nil {
		s.fail(w, err)
		return
	}
	writeRTCSettings(w, settings)
}

func (s *server) saveRTCSettings(ctx context.Context, settings domain.RTCSettings) error {
	s.rtcLifecycle.mu.Lock()
	defer s.rtcLifecycle.mu.Unlock()
	if err := s.cfg.RTCSettings.SaveRTCSettings(ctx, settings); err != nil {
		return err
	}
	if !settings.Enabled && s.rtcLifecycle.cancel != nil {
		s.rtcLifecycle.cancel()
		s.rtcLifecycle.ctx, s.rtcLifecycle.cancel = nil, nil
	}
	if s.cfg.OnRTCSettingsChanged != nil {
		s.cfg.OnRTCSettingsChanged(settings)
	}
	return nil
}

func writeRTCSettings(w http.ResponseWriter, settings domain.RTCSettings) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, rtcSettingsBody{
		Enabled:         settings.Enabled,
		ICEServers:      nonNilICEServers(settings.ICEServers),
		Interface:       settings.Interface,
		SignalingURL:    settings.SignalingURL,
		SignalingSecret: settings.SignalingSecret,
	})
}

func nonNilICEServers(servers []domain.ICEServer) []domain.ICEServer {
	if servers == nil {
		return []domain.ICEServer{}
	}
	return servers
}

func validateICEServers(servers []domain.ICEServer) error {
	for _, server := range servers {
		if len(server.URLs) == 0 {
			return errors.New("ICE server has no URLs")
		}
		for _, url := range server.URLs {
			uri, err := stun.ParseURI(url)
			if err != nil {
				return errors.New("invalid ICE server URL")
			}
			if (uri.Scheme == stun.SchemeTypeTURN || uri.Scheme == stun.SchemeTypeTURNS) && (server.Username == "" || server.Credential == "") {
				return errors.New("TURN server requires username and credential")
			}
		}
	}
	return nil
}
