package main

import (
	"context"
	"fmt"
	"io"
	"sync"

	"github.com/igorzygin/go-chamber/internal/adapters/rtcsignal"
	"github.com/igorzygin/go-chamber/internal/domain"
	"github.com/pion/webrtc/v4"
)

type rtcOfferHandler interface {
	HandleOffer(ctx context.Context, offer webrtc.SessionDescription) (*webrtc.SessionDescription, error)
}

// signalingSupervisor manages the lifecycle of the outbound rendezvous host
// connection, restarting it whenever RTCSettings change.
type signalingSupervisor struct {
	parent         context.Context
	defaultToken   string
	overrideURL    string
	overrideSecret string
	handler        rtcOfferHandler
	errOut         io.Writer
	mu             sync.Mutex
	activeURL      string
	activeSecret   string
	cancel         context.CancelFunc
	done           chan struct{}
}

func newSignalingSupervisor(parent context.Context, defaultToken, overrideURL, overrideSecret string, handler rtcOfferHandler, errOut io.Writer) *signalingSupervisor {
	return &signalingSupervisor{
		parent:         parent,
		defaultToken:   defaultToken,
		overrideURL:    overrideURL,
		overrideSecret: overrideSecret,
		handler:        handler,
		errOut:         errOut,
	}
}

func (s *signalingSupervisor) Apply(settings domain.RTCSettings) {
	url := settings.SignalingURL
	if s.overrideURL != "" {
		url = s.overrideURL
	}
	secret := settings.SignalingSecret
	if s.overrideSecret != "" {
		secret = s.overrideSecret
	}
	if secret == "" {
		secret = s.defaultToken
	}
	enabled := settings.Enabled && url != ""

	s.mu.Lock()
	if !enabled {
		s.stopLocked()
		s.mu.Unlock()
		return
	}
	if s.cancel != nil && s.activeURL == url && s.activeSecret == secret {
		s.mu.Unlock()
		return
	}
	s.stopLocked()

	client, err := rtcsignal.NewHostClient(rtcsignal.HostConfig{
		BaseURL: url,
		Secret:  secret,
		Answer: func(ctx context.Context, offer rtcsignal.SDPMessage) (rtcsignal.SDPMessage, error) {
			ans, err := s.handler.HandleOffer(ctx, webrtc.SessionDescription{
				Type: webrtc.SDPTypeOffer,
				SDP:  offer.SDP,
			})
			if err != nil {
				return rtcsignal.SDPMessage{}, err
			}
			return rtcsignal.SDPMessage{Type: "answer", SDP: ans.SDP}, nil
		},
		OnError: func(err error) {
			if s.errOut != nil {
				_, _ = fmt.Fprintln(s.errOut, "rtc signaling:", err)
			}
		},
	})
	if err != nil {
		s.mu.Unlock()
		if s.errOut != nil {
			_, _ = fmt.Fprintln(s.errOut, "rtc signaling config:", err)
		}
		return
	}
	ctx, cancel := context.WithCancel(s.parent)
	done := make(chan struct{})
	s.activeURL = url
	s.activeSecret = secret
	s.cancel = cancel
	s.done = done
	s.mu.Unlock()

	go func() {
		defer close(done)
		client.Run(ctx)
	}()
}

func (s *signalingSupervisor) Stop() {
	s.mu.Lock()
	s.stopLocked()
	s.mu.Unlock()
}

func (s *signalingSupervisor) stopLocked() {
	if s.cancel == nil {
		return
	}
	cancel := s.cancel
	done := s.done
	s.cancel = nil
	s.done = nil
	s.activeURL = ""
	s.activeSecret = ""
	cancel()
	s.mu.Unlock()
	<-done
	s.mu.Lock()
}
