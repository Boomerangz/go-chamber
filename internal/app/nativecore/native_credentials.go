package nativecore

import (
	"context"
	"errors"
)

var (
	ErrInvalidCredential             = errors.New("invalid OpenRouter API key")
	ErrNoLegacyCredential            = errors.New("no legacy OpenRouter credential to import")
	ErrInvalidCodexGatewayURL        = errors.New("gateway base URL must be an HTTPS URL without credentials, a query, or a fragment")
	ErrInvalidCodexGatewayToken      = errors.New("enter a valid X-Proxy-Token without spaces")
	ErrCodexGatewayImportUnavailable = errors.New("no matching Codex gateway in the current Codex config; reload settings or enter it manually")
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
	OpenRouter   OpenRouterCredentialStatus `json:"openrouter"`
	Codex        CodexCredentialStatus      `json:"codex"`
	CodexGateway *CodexGatewayStatus        `json:"codexGateway,omitempty"`
}

type CodexGatewayStatus struct {
	BaseURL       string `json:"baseUrl,omitempty"`
	ImportBaseURL string `json:"importBaseUrl,omitempty"`
	Unreadable    bool   `json:"unreadable,omitempty"`
}

type CodexGatewaySettings interface {
	BaseURL(context.Context) (string, error)
	ImportBaseURL(context.Context) string
	Save(ctx context.Context, baseURL, token string) error
	Import(ctx context.Context, baseURL string) error
	Clear(context.Context) error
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
	gateway    CodexGatewaySettings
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

func (c *NativeCredentials) WithCodexGateway(gateway CodexGatewaySettings) *NativeCredentials {
	c.gateway = gateway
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
	if c.gateway != nil {
		baseURL, err := c.gateway.BaseURL(ctx)
		state.CodexGateway = &CodexGatewayStatus{BaseURL: baseURL, ImportBaseURL: c.gateway.ImportBaseURL(ctx), Unreadable: err != nil}
	}
	return state
}

func (c *NativeCredentials) SaveCodexGateway(ctx context.Context, baseURL, token string) (NativeCredentialState, error) {
	return c.changeCodexGateway(ctx, func(s CodexGatewaySettings) error { return s.Save(ctx, baseURL, token) })
}

func (c *NativeCredentials) ImportCodexGateway(ctx context.Context, baseURL string) (NativeCredentialState, error) {
	return c.changeCodexGateway(ctx, func(s CodexGatewaySettings) error { return s.Import(ctx, baseURL) })
}

func (c *NativeCredentials) ClearCodexGateway(ctx context.Context) (NativeCredentialState, error) {
	return c.changeCodexGateway(ctx, func(s CodexGatewaySettings) error { return s.Clear(ctx) })
}

func (c *NativeCredentials) changeCodexGateway(ctx context.Context, change func(CodexGatewaySettings) error) (NativeCredentialState, error) {
	if c.gateway == nil {
		return NativeCredentialState{}, ErrCodexGatewayImportUnavailable
	}
	if err := change(c.gateway); err != nil {
		return NativeCredentialState{}, err
	}
	if c.onChange != nil {
		c.onChange()
	}
	return c.Status(ctx), nil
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
