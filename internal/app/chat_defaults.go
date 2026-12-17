package app

import (
	"context"
	"fmt"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type ChatDefaults struct {
	Agent     domain.AgentKind `json:"agent"`
	Model     string           `json:"model"`
	Effort    string           `json:"effort"`
	StepLimit int              `json:"stepLimit,omitempty"`
}

type ChatDefaultsRepo interface {
	LoadChatDefaults(context.Context) (ChatDefaults, error)
	SaveChatDefaults(context.Context, ChatDefaults) error
}

func (m *Manager) GetChatDefaults(ctx context.Context) (ChatDefaults, error) {
	if m.cfg.ChatDefaults == nil {
		return ChatDefaults{Agent: domain.AgentNative}, nil
	}
	defaults, err := m.cfg.ChatDefaults.LoadChatDefaults(ctx)
	if defaults.Agent == "" {
		for _, cli := range m.CLIs() {
			if cli.Found {
				defaults.Agent = cli.Agent
				break
			}
		}
	}
	return defaults, err
}

func (m *Manager) SetChatDefaults(ctx context.Context, defaults ChatDefaults) (ChatDefaults, error) {
	if m.cfg.ChatDefaults == nil {
		return ChatDefaults{}, ErrChatsUnavailable
	}
	if !defaults.Agent.Valid() {
		return ChatDefaults{}, fmt.Errorf("%w: invalid chat agent", domain.ErrInvalidSession)
	}
	if defaults.Model == "" && defaults.Effort != "" {
		return ChatDefaults{}, fmt.Errorf("%w: select a model before choosing its reasoning effort", domain.ErrInvalidModel)
	}
	if err := domain.ValidateStepLimit(defaults.StepLimit); err != nil {
		return ChatDefaults{}, err
	}
	if err := domain.ValidateModelChoice(defaults.Agent, defaults.Model, defaults.Effort); err != nil {
		return ChatDefaults{}, err
	}
	if err := m.cfg.ChatDefaults.SaveChatDefaults(ctx, defaults); err != nil {
		return ChatDefaults{}, err
	}
	return defaults, nil
}
