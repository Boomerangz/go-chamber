package app

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"

	"github.com/igorzygin/go-chamber/internal/domain"
)

var ErrInvalidCLIEnv = errors.New("invalid CLI environment settings")

const (
	maxCLIEnvVarsPerAgent = 64
	maxCLIEnvValueBytes   = 16384
)

var cliEnvNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

var cliAgents = []domain.AgentKind{
	domain.AgentClaude,
	domain.AgentCodex,
	domain.AgentOpenCode,
	domain.AgentAntigravity,
}

// CLIEnvStored is the persisted record for one CLI agent environment variable.
type CLIEnvStored struct {
	Name   string
	Value  string
	Secret bool
}

// CLIEnvVarInput is one row submitted when updating an agent's environment.
// When Secret is true and Value is nil, an existing stored secret with the
// same Name is preserved without exposing it over the API.
type CLIEnvVarInput struct {
	Name   string  `json:"name"`
	Value  *string `json:"value,omitempty"`
	Secret bool    `json:"secret,omitempty"`
}

// CLIEnvVarView is the API-safe representation of an environment variable.
// Secret values are never populated in Value; HasValue indicates a stored secret.
type CLIEnvVarView struct {
	Name     string `json:"name"`
	Value    string `json:"value,omitempty"`
	Secret   bool   `json:"secret,omitempty"`
	HasValue bool   `json:"hasValue,omitempty"`
}

// CLIEnvRepo persists per-agent environment variables.
type CLIEnvRepo interface {
	LoadAllCLIEnv(context.Context) (map[domain.AgentKind][]CLIEnvStored, error)
	LoadCLIEnv(context.Context, domain.AgentKind) ([]CLIEnvStored, error)
	SaveCLIEnv(context.Context, domain.AgentKind, []CLIEnvStored) error
}

// CLIEnvSettings manages custom environment variables for CLI agent processes
// and maintains an in-memory cache for zero-I/O subprocess spawning.
type CLIEnvSettings struct {
	repo     CLIEnvRepo
	onChange func(domain.AgentKind)

	writeMu sync.Mutex

	cacheMu sync.RWMutex
	cached  map[domain.AgentKind][]string
}

func NewCLIEnvSettings(repo CLIEnvRepo) *CLIEnvSettings {
	return &CLIEnvSettings{
		repo:   repo,
		cached: make(map[domain.AgentKind][]string, len(cliAgents)),
	}
}

func (s *CLIEnvSettings) WithOnChange(fn func(domain.AgentKind)) *CLIEnvSettings {
	s.onChange = fn
	return s
}

// Warm loads persisted environment variables into the in-memory spawn cache.
func (s *CLIEnvSettings) Warm(ctx context.Context) error {
	if s == nil || s.repo == nil {
		return nil
	}
	all, err := s.repo.LoadAllCLIEnv(ctx)
	if err != nil {
		return err
	}
	next := make(map[domain.AgentKind][]string, len(all))
	for agent, entries := range all {
		if agent.IsCLI() {
			next[agent] = formatCLIEnvPairs(entries)
		}
	}
	s.cacheMu.Lock()
	s.cached = next
	s.cacheMu.Unlock()
	return nil
}

// Env returns a defensive copy of KEY=VALUE strings configured for agent.
func (s *CLIEnvSettings) Env(agent domain.AgentKind) []string {
	if s == nil || !agent.IsCLI() {
		return nil
	}
	s.cacheMu.RLock()
	pairs := s.cached[agent]
	out := append([]string(nil), pairs...)
	s.cacheMu.RUnlock()
	return out
}

// GetAll returns the masked API view for all supported CLI agents.
func (s *CLIEnvSettings) GetAll(ctx context.Context) (map[domain.AgentKind][]CLIEnvVarView, error) {
	out := make(map[domain.AgentKind][]CLIEnvVarView, len(cliAgents))
	for _, agent := range cliAgents {
		out[agent] = []CLIEnvVarView{}
	}
	if s == nil || s.repo == nil {
		return out, nil
	}
	all, err := s.repo.LoadAllCLIEnv(ctx)
	if err != nil {
		return nil, err
	}
	for _, agent := range cliAgents {
		out[agent] = toCLIEnvViews(all[agent])
	}
	return out, nil
}

// Save validates and atomically replaces the variable list for agent,
// preserving untouched secrets and refreshing the in-memory spawn cache.
func (s *CLIEnvSettings) Save(ctx context.Context, agent domain.AgentKind, vars []CLIEnvVarInput) ([]CLIEnvVarView, error) {
	if !agent.IsCLI() {
		return nil, fmt.Errorf("%w: unsupported CLI agent %q", ErrInvalidCLIEnv, agent)
	}
	if len(vars) > maxCLIEnvVarsPerAgent {
		return nil, fmt.Errorf("%w: at most %d environment variables are allowed per agent", ErrInvalidCLIEnv, maxCLIEnvVarsPerAgent)
	}
	if s == nil || s.repo == nil {
		return nil, errors.New("CLI environment storage unavailable")
	}

	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	existingList, err := s.repo.LoadCLIEnv(ctx, agent)
	if err != nil {
		return nil, err
	}
	existingByName := make(map[string]CLIEnvStored, len(existingList))
	for _, item := range existingList {
		existingByName[item.Name] = item
	}

	seen := make(map[string]bool, len(vars))
	stored := make([]CLIEnvStored, 0, len(vars))
	for _, in := range vars {
		name := strings.TrimSpace(in.Name)
		if !cliEnvNamePattern.MatchString(name) {
			return nil, fmt.Errorf("%w: invalid variable name %q (use letters, digits, and underscores, starting with a letter or underscore)", ErrInvalidCLIEnv, name)
		}
		if seen[name] {
			return nil, fmt.Errorf("%w: duplicate variable %q", ErrInvalidCLIEnv, name)
		}
		if agent == domain.AgentOpenCode && (name == "OPENCODE_SERVER_USERNAME" || name == "OPENCODE_SERVER_PASSWORD") {
			return nil, fmt.Errorf("%w: %s is managed internally by go-chamber", ErrInvalidCLIEnv, name)
		}
		seen[name] = true

		prev, hadPrev := existingByName[name]
		var val string
		if in.Secret {
			if in.Value != nil {
				if *in.Value == "" {
					return nil, fmt.Errorf("%w: secret variable %q value must not be empty", ErrInvalidCLIEnv, name)
				}
				val = *in.Value
			} else {
				if !hadPrev || !prev.Secret || prev.Value == "" {
					return nil, fmt.Errorf("%w: secret variable %q requires a value", ErrInvalidCLIEnv, name)
				}
				val = prev.Value
			}
		} else {
			if in.Value == nil {
				if hadPrev && prev.Secret {
					return nil, fmt.Errorf("%w: cannot unmark secret variable %q without entering a new value", ErrInvalidCLIEnv, name)
				}
				val = ""
			} else {
				val = *in.Value
			}
		}
		if len(val) > maxCLIEnvValueBytes {
			return nil, fmt.Errorf("%w: variable %q exceeds maximum value size (%d bytes)", ErrInvalidCLIEnv, name, maxCLIEnvValueBytes)
		}
		if strings.ContainsRune(val, 0) {
			return nil, fmt.Errorf("%w: variable %q contains NUL byte", ErrInvalidCLIEnv, name)
		}
		stored = append(stored, CLIEnvStored{Name: name, Value: val, Secret: in.Secret})
	}

	if err := s.repo.SaveCLIEnv(ctx, agent, stored); err != nil {
		return nil, err
	}

	pairs := formatCLIEnvPairs(stored)
	s.cacheMu.Lock()
	if len(pairs) == 0 {
		delete(s.cached, agent)
	} else {
		s.cached[agent] = pairs
	}
	s.cacheMu.Unlock()

	if s.onChange != nil {
		s.onChange(agent)
	}
	return toCLIEnvViews(stored), nil
}

func formatCLIEnvPairs(entries []CLIEnvStored) []string {
	if len(entries) == 0 {
		return nil
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Name+"="+e.Value)
	}
	return out
}

func toCLIEnvViews(entries []CLIEnvStored) []CLIEnvVarView {
	out := make([]CLIEnvVarView, 0, len(entries))
	for _, e := range entries {
		if e.Secret {
			out = append(out, CLIEnvVarView{
				Name:     e.Name,
				Secret:   true,
				HasValue: e.Value != "",
			})
		} else {
			out = append(out, CLIEnvVarView{
				Name:  e.Name,
				Value: e.Value,
			})
		}
	}
	return out
}
