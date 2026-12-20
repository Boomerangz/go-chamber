package domain

import (
	"errors"
	"testing"
)

func TestRTCSettingsValidateSignalingURL(t *testing.T) {
	valid := []RTCSettings{
		{},
		{Enabled: true, SignalingURL: "https://signal.example.com"},
		{Enabled: true, SignalingURL: "http://127.0.0.1:8787"},
		{Enabled: true, SignalingURL: "wss://signal.example.com/relay"},
		{Enabled: true, SignalingURL: "ws://localhost:8787"},
	}
	for _, s := range valid {
		if err := s.Validate(); err != nil {
			t.Errorf("Validate(%+v) unexpected error: %v", s, err)
		}
	}

	invalid := []RTCSettings{
		{SignalingURL: "ftp://signal.example.com"},
		{SignalingURL: "://bad"},
		{SignalingURL: "https://"},
		{SignalingURL: "signal.example.com"},
	}
	for _, s := range invalid {
		err := s.Validate()
		if !errors.Is(err, ErrInvalidRTCSettings) {
			t.Errorf("Validate(%+v) = %v, want ErrInvalidRTCSettings", s, err)
		}
	}
}
