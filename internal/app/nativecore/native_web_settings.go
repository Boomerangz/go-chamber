package nativecore

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

var ErrInvalidNativeWebSettings = errors.New("invalid native web settings")

var webCredentialEnvPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

type NativeWebSettingsValue struct {
	Enabled             bool   `json:"enabled"`
	FetchEnabled        bool   `json:"fetchEnabled"`
	Provider            string `json:"provider"`
	Endpoint            string `json:"endpoint,omitempty"`
	CredentialEnv       string `json:"credentialEnv,omitempty"`
	TimeoutSeconds      int    `json:"timeoutSeconds"`
	FetchTimeoutSeconds int    `json:"fetchTimeoutSeconds"`
	MaxResults          int    `json:"maxResults"`
}

func DefaultNativeWebSettings() NativeWebSettingsValue {
	return NativeWebSettingsValue{
		Provider:            "brave",
		TimeoutSeconds:      15,
		FetchTimeoutSeconds: 20,
		MaxResults:          5,
	}
}

func ValidateNativeWebSettings(v NativeWebSettingsValue) (NativeWebSettingsValue, error) {
	v.Provider = strings.TrimSpace(v.Provider)
	v.Endpoint = strings.TrimSpace(v.Endpoint)
	v.CredentialEnv = strings.TrimSpace(v.CredentialEnv)

	if v.Provider == "" {
		v.Provider = "brave"
	}
	switch v.Provider {
	case "brave", "tavily", "searxng":
	default:
		return NativeWebSettingsValue{}, fmt.Errorf("%w: unsupported provider %q", ErrInvalidNativeWebSettings, v.Provider)
	}
	if v.TimeoutSeconds == 0 {
		v.TimeoutSeconds = 15
	}
	if v.TimeoutSeconds < 5 || v.TimeoutSeconds > 30 {
		return NativeWebSettingsValue{}, fmt.Errorf("%w: timeoutSeconds must be between 5 and 30", ErrInvalidNativeWebSettings)
	}
	if v.FetchTimeoutSeconds == 0 {
		v.FetchTimeoutSeconds = 20
	}
	if v.FetchTimeoutSeconds < 5 || v.FetchTimeoutSeconds > 60 {
		return NativeWebSettingsValue{}, fmt.Errorf("%w: fetchTimeoutSeconds must be between 5 and 60", ErrInvalidNativeWebSettings)
	}
	if v.MaxResults == 0 {
		v.MaxResults = 5
	}
	if v.MaxResults < 1 || v.MaxResults > 10 {
		return NativeWebSettingsValue{}, fmt.Errorf("%w: maxResults must be between 1 and 10", ErrInvalidNativeWebSettings)
	}
	if v.Endpoint != "" {
		u, err := url.Parse(v.Endpoint)
		if err != nil || !u.IsAbs() || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.Fragment != "" {
			return NativeWebSettingsValue{}, fmt.Errorf("%w: endpoint must be an http(s) URL without credentials or fragment", ErrInvalidNativeWebSettings)
		}
	}
	if v.Enabled && v.Provider == "searxng" && v.Endpoint == "" {
		return NativeWebSettingsValue{}, fmt.Errorf("%w: searxng requires an endpoint URL", ErrInvalidNativeWebSettings)
	}
	if v.CredentialEnv != "" && !webCredentialEnvPattern.MatchString(v.CredentialEnv) {
		return NativeWebSettingsValue{}, fmt.Errorf("%w: credentialEnv must be an environment variable name", ErrInvalidNativeWebSettings)
	}
	if v.Enabled && v.Provider != "searxng" && v.CredentialEnv == "" {
		return NativeWebSettingsValue{}, fmt.Errorf("%w: %s requires credentialEnv", ErrInvalidNativeWebSettings, v.Provider)
	}
	return v, nil
}

type NativeWebSettingsRepo interface {
	GetNativeWebSettings(context.Context) (NativeWebSettingsValue, error)
	SaveNativeWebSettings(context.Context, NativeWebSettingsValue) error
}

type NativeWebSettings struct {
	repo NativeWebSettingsRepo
}

func NewNativeWebSettings(repo NativeWebSettingsRepo) *NativeWebSettings {
	return &NativeWebSettings{repo: repo}
}

func (s *NativeWebSettings) Get(ctx context.Context) (NativeWebSettingsValue, error) {
	v, err := s.repo.GetNativeWebSettings(ctx)
	if err != nil {
		return NativeWebSettingsValue{}, err
	}
	if v.Provider == "" {
		v.Provider = "brave"
	}
	if v.TimeoutSeconds == 0 {
		v.TimeoutSeconds = 15
	}
	if v.FetchTimeoutSeconds == 0 {
		v.FetchTimeoutSeconds = 20
	}
	if v.MaxResults == 0 {
		v.MaxResults = 5
	}
	return v, nil
}

func (s *NativeWebSettings) Save(ctx context.Context, v NativeWebSettingsValue) (NativeWebSettingsValue, error) {
	clean, err := ValidateNativeWebSettings(v)
	if err != nil {
		return NativeWebSettingsValue{}, err
	}
	if err := s.repo.SaveNativeWebSettings(ctx, clean); err != nil {
		return NativeWebSettingsValue{}, err
	}
	return clean, nil
}
