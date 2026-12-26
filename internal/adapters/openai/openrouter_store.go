package openai

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/igorzygin/dsx/internal/app/nativecore"
)

const maxOpenRouterKeyFileBytes = 1 << 20 // 1 MiB

// OpenRouterKeyStore manages OpenRouter API credentials with priority:
// managed file -> legacy key file (-native-openrouter-key-file) -> OPENROUTER_API_KEY env.
type OpenRouterKeyStore struct {
	ManagedPath string
	Legacy      KeyFile
	EnvKey      string

	mu sync.Mutex
}

func (s *OpenRouterKeyStore) Credential(ctx context.Context) (StaticCredentials, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ManagedPath != "" {
		if key, ok, err := readManagedKey(s.ManagedPath); err != nil {
			return StaticCredentials{}, err
		} else if ok {
			return StaticCredentials{Token: key}, nil
		}
	}
	if s.Legacy.Path != "" {
		creds, err := s.Legacy.Credential(ctx)
		if err != nil {
			return StaticCredentials{}, err
		}
		if creds.Token != "" {
			return creds, nil
		}
	}
	if k, err := validateOpenRouterKey(s.EnvKey); err == nil {
		return StaticCredentials{Token: k}, nil
	}
	return StaticCredentials{}, nil
}

func (s *OpenRouterKeyStore) Status(ctx context.Context) nativecore.OpenRouterCredentialStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ManagedPath != "" {
		if _, ok, err := readManagedKey(s.ManagedPath); err == nil && ok {
			return nativecore.OpenRouterCredentialStatus{
				Configured: true,
				Source:     "managed",
				Managed:    true,
			}
		}
	}
	if s.Legacy.Path != "" {
		if creds, err := s.Legacy.Credential(ctx); err == nil && creds.Token != "" {
			return nativecore.OpenRouterCredentialStatus{
				Configured: true,
				Source:     "file",
				CanImport:  true,
			}
		}
	}
	if k, err := validateOpenRouterKey(s.EnvKey); err == nil && k != "" {
		return nativecore.OpenRouterCredentialStatus{
			Configured: true,
			Source:     "env",
			CanImport:  true,
		}
	}
	return nativecore.OpenRouterCredentialStatus{Source: "none"}
}

func (s *OpenRouterKeyStore) Save(_ context.Context, raw string) error {
	key, err := validateOpenRouterKey(raw)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return writeManagedKey(s.ManagedPath, key)
}

func (s *OpenRouterKeyStore) Clear(_ context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ManagedPath == "" {
		return nil
	}
	if err := os.Remove(s.ManagedPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return errors.New("cannot remove OpenRouter key")
	}
	return nil
}

func (s *OpenRouterKeyStore) Import(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ManagedPath == "" {
		return nativecore.ErrInvalidCredential
	}
	if _, ok, err := readManagedKey(s.ManagedPath); err == nil && ok {
		return nil // idempotent
	}
	var raw string
	if s.Legacy.Path != "" {
		if creds, err := s.Legacy.Credential(ctx); err == nil && creds.Token != "" {
			raw = creds.Token
		}
	}
	if raw == "" && s.EnvKey != "" {
		raw = s.EnvKey
	}
	key, err := validateOpenRouterKey(raw)
	if err != nil {
		return nativecore.ErrNoLegacyCredential
	}
	return writeManagedKey(s.ManagedPath, key)
}

func validateOpenRouterKey(raw string) (string, error) {
	k := strings.TrimSpace(raw)
	if k == "" {
		return "", nativecore.ErrInvalidCredential
	}
	if len(k) > 4096 {
		return "", nativecore.ErrInvalidCredential
	}
	for _, r := range k {
		if r <= 0x20 || r == 0x7f || r == '$' {
			return "", nativecore.ErrInvalidCredential
		}
	}
	return k, nil
}

func readManagedKey(path string) (string, bool, error) {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, errors.New("cannot read OpenRouter key")
	}
	if info.Size() > maxOpenRouterKeyFileBytes {
		return "", false, errors.New("OpenRouter key file is too large")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", false, errors.New("cannot read OpenRouter key")
	}
	key, err := validateOpenRouterKey(string(b))
	if err != nil {
		return "", false, err
	}
	return key, true, nil
}

func writeManagedKey(path, key string) error {
	if path == "" {
		return nativecore.ErrInvalidCredential
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return errors.New("cannot create OpenRouter key directory")
	}
	tmp, err := os.CreateTemp(dir, ".openrouter.key-*")
	if err != nil {
		return errors.New("cannot write OpenRouter key")
	}
	tmpPath := tmp.Name()
	saved := false
	defer func() {
		if !saved {
			_ = os.Remove(tmpPath) // Best-effort cleanup of uncommitted key temp file.
		}
	}()
	_ = tmp.Chmod(0o600) // Best-effort tighten permissions before write.
	if _, err := tmp.WriteString(key + "\n"); err != nil {
		_ = tmp.Close() // Masked by preceding write error.
		return errors.New("cannot write OpenRouter key")
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close() // Masked by preceding sync error.
		return errors.New("cannot sync OpenRouter key")
	}
	if err := tmp.Close(); err != nil {
		return errors.New("cannot close OpenRouter key")
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return errors.New("cannot save OpenRouter key")
	}
	saved = true
	return nil
}
