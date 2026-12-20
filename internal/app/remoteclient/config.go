// Package remoteclient holds the pure application core for the remote chamber
// CLI/TUI: multi-server configuration, single-session state, event transcript
// folding, folder/session summarization, and slash command parsing.
package remoteclient

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type TransportMode string

const (
	TransportAuto   TransportMode = "auto"
	TransportWebRTC TransportMode = "webrtc"
	TransportHTTP   TransportMode = "http"
)

func (m TransportMode) Valid() bool {
	return m == "" || m == TransportAuto || m == TransportWebRTC || m == TransportHTTP
}

type SignalingMode string

const (
	SignalingAuto       SignalingMode = "auto"
	SignalingDirect     SignalingMode = "direct"
	SignalingRendezvous SignalingMode = "rendezvous"
)

func (m SignalingMode) Valid() bool {
	return m == "" || m == SignalingAuto || m == SignalingDirect || m == SignalingRendezvous
}

var (
	ErrInvalidConfig  = errors.New("invalid chamber config")
	ErrServerNotFound = errors.New("server not found")
)

const DefaultWebRTCTimeout = 12 * time.Second

// ServerProfile configures one remote go-chamber server.
type ServerProfile struct {
	Name            string             `yaml:"-"`
	URL             string             `yaml:"url,omitempty"`
	Token           string             `yaml:"token,omitempty"`
	TokenEnv        string             `yaml:"token_env,omitempty"`
	TokenFile       string             `yaml:"token_file,omitempty"`
	Transport       TransportMode      `yaml:"transport,omitempty"`
	Signaling       SignalingMode      `yaml:"signaling,omitempty"`
	SignalingURL    string             `yaml:"signaling_url,omitempty"`
	SignalingSecret string             `yaml:"signaling_secret,omitempty"`
	ICEServers      []domain.ICEServer `yaml:"ice_servers,omitempty"`
	Interface       string             `yaml:"interface,omitempty"`
	WebRTCTimeout   time.Duration      `yaml:"webrtc_timeout,omitempty"`
	DefaultAgent    domain.AgentKind   `yaml:"default_agent,omitempty"`
}

// EffectiveTransport returns the profile's transport mode with defaults applied.
func (p ServerProfile) EffectiveTransport() TransportMode {
	if p.Transport == "" {
		return TransportAuto
	}
	return p.Transport
}

// EffectiveSignaling returns the profile's signaling mode with defaults applied.
func (p ServerProfile) EffectiveSignaling() SignalingMode {
	if p.Signaling == "" {
		if strings.TrimSpace(p.URL) == "" && strings.TrimSpace(p.SignalingURL) != "" {
			return SignalingRendezvous
		}
		return SignalingAuto
	}
	return p.Signaling
}

// EffectiveWebRTCTimeout returns the WebRTC handshake budget.
func (p ServerProfile) EffectiveWebRTCTimeout() time.Duration {
	if p.WebRTCTimeout <= 0 {
		return DefaultWebRTCTimeout
	}
	return p.WebRTCTimeout
}

// Validate checks server profile invariants.
func (p ServerProfile) Validate() error {
	if strings.TrimSpace(p.Name) == "" {
		return fmt.Errorf("%w: empty server name", ErrInvalidConfig)
	}
	rawURL := strings.TrimSpace(p.URL)
	rawSig := strings.TrimSpace(p.SignalingURL)
	if rawURL == "" && rawSig == "" {
		return fmt.Errorf("%w: server %q requires url or signaling_url", ErrInvalidConfig, p.Name)
	}
	if rawURL != "" {
		u, err := url.Parse(rawURL)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return fmt.Errorf("%w: server %q has invalid url %q", ErrInvalidConfig, p.Name, p.URL)
		}
	}
	if rawSig != "" {
		u, err := url.Parse(rawSig)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "ws" && u.Scheme != "wss") {
			return fmt.Errorf("%w: server %q has invalid signaling_url %q", ErrInvalidConfig, p.Name, p.SignalingURL)
		}
	}
	if !p.Transport.Valid() {
		return fmt.Errorf("%w: server %q invalid transport %q", ErrInvalidConfig, p.Name, p.Transport)
	}
	if !p.Signaling.Valid() {
		return fmt.Errorf("%w: server %q invalid signaling %q", ErrInvalidConfig, p.Name, p.Signaling)
	}
	if rawURL == "" && p.EffectiveTransport() == TransportHTTP {
		return fmt.Errorf("%w: server %q uses http transport without url", ErrInvalidConfig, p.Name)
	}
	if rawURL == "" && p.EffectiveSignaling() == SignalingDirect {
		return fmt.Errorf("%w: server %q uses direct signaling without url", ErrInvalidConfig, p.Name)
	}
	if rawSig == "" && p.EffectiveSignaling() == SignalingRendezvous {
		return fmt.Errorf("%w: server %q uses rendezvous signaling without signaling_url", ErrInvalidConfig, p.Name)
	}
	if p.DefaultAgent != "" && !p.DefaultAgent.Valid() {
		return fmt.Errorf("%w: server %q invalid default_agent %q", ErrInvalidConfig, p.Name, p.DefaultAgent)
	}
	return nil
}

// Config is the user's multi-server configuration file.
type Config struct {
	DefaultServer string                   `yaml:"default_server,omitempty"`
	Servers       map[string]ServerProfile `yaml:"servers,omitempty"`
}

// ServerNames returns all configured server names in sorted order.
func (c Config) ServerNames() []string {
	names := make([]string, 0, len(c.Servers))
	for name := range c.Servers {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// GetServer returns a named server profile with its Name populated.
func (c Config) GetServer(name string) (ServerProfile, error) {
	p, ok := c.Servers[name]
	if !ok {
		return ServerProfile{}, fmt.Errorf("%w: %q", ErrServerNotFound, name)
	}
	p.Name = name
	return p, nil
}

// ResolveServer chooses the target server given an explicit flag and local state.
func (c Config) ResolveServer(explicit string, state LocalState) (ServerProfile, error) {
	if explicit != "" {
		return c.GetServer(explicit)
	}
	if state.LastServer != "" {
		if p, err := c.GetServer(state.LastServer); err == nil {
			return p, nil
		}
	}
	if c.DefaultServer != "" {
		if p, err := c.GetServer(c.DefaultServer); err == nil {
			return p, nil
		}
	}
	names := c.ServerNames()
	if len(names) == 0 {
		return ServerProfile{}, ErrServerNotFound
	}
	return c.GetServer(names[0])
}

// UpsertServer validates and stores profile under profile.Name.
func (c *Config) UpsertServer(profile ServerProfile) error {
	if err := profile.Validate(); err != nil {
		return err
	}
	if c.Servers == nil {
		c.Servers = make(map[string]ServerProfile)
	}
	c.Servers[profile.Name] = profile
	if c.DefaultServer == "" {
		c.DefaultServer = profile.Name
	}
	return nil
}

// RemoveServer deletes a server and updates DefaultServer if needed.
func (c *Config) RemoveServer(name string) error {
	if _, ok := c.Servers[name]; !ok {
		return fmt.Errorf("%w: %q", ErrServerNotFound, name)
	}
	delete(c.Servers, name)
	if c.DefaultServer == name {
		names := c.ServerNames()
		if len(names) > 0 {
			c.DefaultServer = names[0]
		} else {
			c.DefaultServer = ""
		}
	}
	return nil
}

// ServerState remembers the last visited remote directory and session per server.
type ServerState struct {
	LastDir       string           `json:"lastDir,omitempty"`
	LastSessionID domain.SessionID `json:"lastSessionId,omitempty"`
	RecentDirs    []string         `json:"recentDirs,omitempty"`
}

// LocalState persists lightweight client navigation recents.
type LocalState struct {
	LastServer string                 `json:"lastServer,omitempty"`
	Servers    map[string]ServerState `json:"servers,omitempty"`
}

const maxRecentDirs = 12

// RecordFolder records dir as the most recent folder for server.
func (s *LocalState) RecordFolder(server, dir string) {
	if server == "" || dir == "" {
		return
	}
	if s.Servers == nil {
		s.Servers = make(map[string]ServerState)
	}
	s.LastServer = server
	st := s.Servers[server]
	st.LastDir = dir
	next := []string{dir}
	for _, existing := range st.RecentDirs {
		if existing != dir && len(next) < maxRecentDirs {
			next = append(next, existing)
		}
	}
	st.RecentDirs = next
	s.Servers[server] = st
}

// RecordSession records active session + folder for server.
func (s *LocalState) RecordSession(server, dir string, id domain.SessionID) {
	s.RecordFolder(server, dir)
	if server == "" || id == "" {
		return
	}
	st := s.Servers[server]
	st.LastSessionID = id
	s.Servers[server] = st
}
