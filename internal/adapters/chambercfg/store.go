// Package chambercfg persists the remote chamber CLI's multi-server YAML
// configuration (mode 0600) and lightweight JSON navigation state.
package chambercfg

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/igorzygin/go-chamber/internal/app/remoteclient"
	"go.yaml.in/yaml/v3"
)

// Store implements remoteclient.ConfigStore on the local filesystem.
type Store struct {
	ConfigPath string
	StatePath  string
}

// DefaultStore resolves XDG/OS-appropriate default paths for chamber config
// and local state (overridable via CHAMBER_CONFIG).
func DefaultStore(explicitConfig string) (*Store, error) {
	cfgPath := strings.TrimSpace(explicitConfig)
	if cfgPath == "" {
		cfgPath = strings.TrimSpace(os.Getenv("CHAMBER_CONFIG"))
	}
	if cfgPath == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			home, herr := os.UserHomeDir()
			if herr != nil {
				return nil, err
			}
			base = filepath.Join(home, ".config")
		}
		cfgPath = filepath.Join(base, "chamber", "config.yaml")
	}
	cfgPath = expandHome(cfgPath)

	stateDir := strings.TrimSpace(os.Getenv("XDG_STATE_HOME"))
	if stateDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			stateDir = filepath.Dir(cfgPath)
		} else {
			stateDir = filepath.Join(home, ".local", "state")
		}
	}
	statePath := filepath.Join(expandHome(stateDir), "chamber", "state.json")
	return &Store{ConfigPath: cfgPath, StatePath: statePath}, nil
}

func (s *Store) LoadConfig() (remoteclient.Config, error) {
	data, err := os.ReadFile(s.ConfigPath)
	if errors.Is(err, fs.ErrNotExist) {
		return remoteclient.Config{Servers: map[string]remoteclient.ServerProfile{}}, nil
	}
	if err != nil {
		return remoteclient.Config{}, err
	}
	var cfg remoteclient.Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return remoteclient.Config{}, fmt.Errorf("parse %s: %w", s.ConfigPath, err)
	}
	if cfg.Servers == nil {
		cfg.Servers = map[string]remoteclient.ServerProfile{}
	}
	for name, p := range cfg.Servers {
		p.Name = name
		if err := p.Validate(); err != nil {
			return remoteclient.Config{}, err
		}
		cfg.Servers[name] = p
	}
	return cfg, nil
}

func (s *Store) SaveConfig(cfg remoteclient.Config) error {
	for name, p := range cfg.Servers {
		p.Name = name
		if err := p.Validate(); err != nil {
			return err
		}
	}
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return err
	}
	return writeAtomic(s.ConfigPath, data, 0o600)
}

func (s *Store) LoadState() (remoteclient.LocalState, error) {
	data, err := os.ReadFile(s.StatePath)
	if errors.Is(err, fs.ErrNotExist) {
		return remoteclient.LocalState{Servers: map[string]remoteclient.ServerState{}}, nil
	}
	if err != nil {
		return remoteclient.LocalState{}, err
	}
	var st remoteclient.LocalState
	if err := json.Unmarshal(data, &st); err != nil {
		// Corrupted local state is non-fatal; reset cleanly.
		return remoteclient.LocalState{Servers: map[string]remoteclient.ServerState{}}, nil
	}
	if st.Servers == nil {
		st.Servers = map[string]remoteclient.ServerState{}
	}
	return st, nil
}

func (s *Store) SaveState(st remoteclient.LocalState) error {
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(s.StatePath, append(data, '\n'), 0o600)
}

// ResolveToken resolves the bearer token from profile.Token, profile.TokenEnv,
// or profile.TokenFile (in that priority order).
func (s *Store) ResolveToken(p remoteclient.ServerProfile) (string, error) {
	if tok := strings.TrimSpace(p.Token); tok != "" {
		return tok, nil
	}
	if envName := strings.TrimSpace(p.TokenEnv); envName != "" {
		if tok := strings.TrimSpace(os.Getenv(envName)); tok != "" {
			return tok, nil
		}
		return "", fmt.Errorf("environment variable %s is empty", envName)
	}
	if file := strings.TrimSpace(p.TokenFile); file != "" {
		raw, err := os.ReadFile(expandHome(file))
		if err != nil {
			return "", fmt.Errorf("read token_file %s: %w", file, err)
		}
		if tok := strings.TrimSpace(string(raw)); tok != "" {
			return tok, nil
		}
		return "", fmt.Errorf("token_file %s is empty", file)
	}
	return "", fmt.Errorf("server %q has no token, token_env, or token_file configured", p.Name)
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			if p == "~" {
				return home
			}
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

func writeAtomic(target string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".chamber-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, target); err != nil {
		return err
	}
	cleanup = false
	return nil
}

var _ remoteclient.ConfigStore = (*Store)(nil)
