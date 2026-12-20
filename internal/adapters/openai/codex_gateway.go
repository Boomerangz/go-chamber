package openai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/igorzygin/go-chamber/internal/app/nativecore"
)

const codexGatewayHeader = "X-Proxy-Token"

type CodexGatewayStore struct {
	Path       string
	ImportPath string
}

type codexGateway struct {
	BaseURL string `json:"baseUrl"`
	Token   string `json:"token"`
}

func (s *CodexGatewayStore) BaseURL(context.Context) (string, error) {
	settings, err := s.load()
	return settings.BaseURL, err
}

func (s *CodexGatewayStore) Save(_ context.Context, baseURL, token string) error {
	settings, err := validateCodexGateway(baseURL, token)
	if err != nil {
		return err
	}
	if err := s.write(settings); err != nil {
		return errors.New("cannot save Native Codex gateway settings")
	}
	return nil
}

func (s *CodexGatewayStore) Clear(context.Context) error {
	if err := os.Remove(s.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return errors.New("cannot remove Native Codex gateway settings")
	}
	return nil
}

func (s *CodexGatewayStore) load() (codexGateway, error) {
	raw, err := readGatewayFile(s.Path, 64<<10)
	if errors.Is(err, os.ErrNotExist) {
		return codexGateway{}, nil
	}
	if err != nil {
		return codexGateway{}, errors.New("cannot read Native Codex gateway settings")
	}
	var settings codexGateway
	if json.Unmarshal(raw, &settings) != nil {
		return codexGateway{}, errors.New("invalid Native Codex gateway settings")
	}
	return validateCodexGateway(settings.BaseURL, settings.Token)
}

func (s *CodexGatewayStore) write(settings codexGateway) error {
	raw, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.Path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".codex-gateway-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) //nolint:errcheck // The temporary file may already have been renamed.
	if _, err = f.Write(raw); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		return errors.Join(err, closeErr)
	}
	return os.Rename(f.Name(), s.Path)
}

func (s *CodexGatewayStore) ImportBaseURL(context.Context) string {
	return s.importProfile().BaseURL
}

func (s *CodexGatewayStore) Import(ctx context.Context, expectedBaseURL string) error {
	profile := s.importProfile()
	if profile.BaseURL == "" || profile.BaseURL != expectedBaseURL {
		return nativecore.ErrCodexGatewayImportUnavailable
	}
	return s.Save(ctx, profile.BaseURL, profile.Token)
}

func (s *CodexGatewayStore) importProfile() codexGateway {
	raw, err := readGatewayFile(s.ImportPath, 1<<20)
	if err != nil {
		return codexGateway{}
	}
	var config struct {
		Provider string `toml:"model_provider"`
		Profiles map[string]struct {
			BaseURL string            `toml:"base_url"`
			WireAPI string            `toml:"wire_api"`
			OAuth   bool              `toml:"requires_openai_auth"`
			Headers map[string]string `toml:"http_headers"`
		} `toml:"model_providers"`
	}
	if err := toml.Unmarshal(raw, &config); err != nil || config.Provider == "" {
		return codexGateway{}
	}
	active := config.Profiles[config.Provider]
	if active.WireAPI != string(Responses) || !active.OAuth {
		return codexGateway{}
	}
	for name, value := range active.Headers {
		if strings.EqualFold(name, codexGatewayHeader) {
			settings, _ := validateCodexGateway(active.BaseURL, value)
			return settings
		}
	}
	return codexGateway{}
}

func validateCodexGateway(baseURL, token string) (codexGateway, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	u, err := url.Parse(baseURL)
	if err != nil || len(baseURL) > 2048 || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.ContainsAny(baseURL, "?#") {
		return codexGateway{}, nativecore.ErrInvalidCodexGatewayURL
	}
	token = strings.TrimSpace(token)
	if token == "" || len(token) > 4096 || strings.IndexFunc(token, func(r rune) bool { return r <= 0x20 || r >= 0x7f }) >= 0 {
		return codexGateway{}, nativecore.ErrInvalidCodexGatewayToken
	}
	return codexGateway{BaseURL: baseURL, Token: token}, nil
}

func readGatewayFile(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close() //nolint:errcheck // Read-only file.
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(raw)) > limit {
		return nil, errors.New("cannot read gateway configuration file")
	}
	return raw, nil
}
