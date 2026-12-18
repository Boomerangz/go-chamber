package nativecore

import (
	"context"
	"errors"
)

var (
	ErrInvalidCredential  = errors.New("invalid OpenRouter API key")
	ErrNoLegacyCredential = errors.New("no legacy OpenRouter credential to import")
)

type OpenRouterCredentialStatus struct {
	Configured bool   `json:"configured"`
	Source     string `json:"source"` // managed | file | env | none
	Managed    bool   `json:"managed"`
	CanImport  bool   `json:"canImport"`
}

type CodexCredentialStatus struct {
	Configured bool   `json:"configured"`
	Source     string `json:"source"` // managed | none
}

type NativeCredentialState struct {
	OpenRouter OpenRouterCredentialStatus `json:"openrouter"`
	Codex      CodexCredentialStatus      `json:"codex"`
}

type OpenRouterCredentialStore interface {
	Status(ctx context.Context) OpenRouterCredentialStatus
	Save(ctx context.Context, key string) error
	Clear(ctx context.Context) error
	Import(ctx context.Context) error
}

type CodexCredentialStore interface {
	Status(ctx context.Context) (configured bool, source string)
	Logout(ctx context.Context) error
}

type NativeCredentials struct {
	openrouter OpenRouterCredentialStore
	codex      CodexCredentialStore
	onChange   func()
	onLogout   func()
}

func NewNativeCredentials(openrouter OpenRouterCredentialStore, codex CodexCredentialStore, onChange func()) *NativeCredentials {
	return &NativeCredentials{openrouter: openrouter, codex: codex, onChange: onChange}
}

func (c *NativeCredentials) WithOnCodexLogout(fn func()) *NativeCredentials {
	c.onLogout = fn
	return c
}

func (c *NativeCredentials) Status(ctx context.Context) NativeCredentialState {
	var state NativeCredentialState
	if c.openrouter != nil {
		state.OpenRouter = c.openrouter.Status(ctx)
	} else {
		state.OpenRouter = OpenRouterCredentialStatus{Source: "none"}
	}
	if c.codex != nil {
		ok, src := c.codex.Status(ctx)
		state.Codex = CodexCredentialStatus{Configured: ok, Source: src}
	} else {
		state.Codex = CodexCredentialStatus{Source: "none"}
	}
	return state
}

func (c *NativeCredentials) SaveOpenRouter(ctx context.Context, key string) (NativeCredentialState, error) {
	if c.openrouter == nil {
		return NativeCredentialState{}, ErrInvalidCredential
	}
	if err := c.openrouter.Save(ctx, key); err != nil {
		return NativeCredentialState{}, err
	}
	if c.onChange != nil {
		c.onChange()
	}
	return c.Status(ctx), nil
}

func (c *NativeCredentials) ClearOpenRouter(ctx context.Context) (NativeCredentialState, error) {
	if c.openrouter != nil {
		if err := c.openrouter.Clear(ctx); err != nil {
			return NativeCredentialState{}, err
		}
	}
	if c.onChange != nil {
		c.onChange()
	}
	return c.Status(ctx), nil
}

func (c *NativeCredentials) ImportOpenRouter(ctx context.Context) (NativeCredentialState, error) {
	if c.openrouter == nil {
		return NativeCredentialState{}, ErrNoLegacyCredential
	}
	if err := c.openrouter.Import(ctx); err != nil {
		return NativeCredentialState{}, err
	}
	if c.onChange != nil {
		c.onChange()
	}
	return c.Status(ctx), nil
}

func (c *NativeCredentials) DisconnectCodex(ctx context.Context) (NativeCredentialState, error) {
	if c.onLogout != nil {
		c.onLogout()
	}
	if c.codex != nil {
		if err := c.codex.Logout(ctx); err != nil {
			return NativeCredentialState{}, err
		}
	}
	if c.onChange != nil {
		c.onChange()
	}
	return c.Status(ctx), nil
}
