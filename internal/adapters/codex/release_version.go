package codex

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"sync"
	"time"
)

const publishedCodexVersionURL = "https://registry.npmjs.org/@openai%2fcodex/latest"

var stableReleaseVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

// PublishedVersion reads the stable Codex package version without installing
// the CLI. Its zero value uses the public npm registry.
type PublishedVersion struct {
	endpoint string
	mu       sync.Mutex
	last     string
}

// Version checks for a new release and keeps the last valid result if the
// registry is unavailable. Native's model catalog cache paces these lookups.
func (s *PublishedVersion) Version(ctx context.Context) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if latest := s.lookup(ctx); latest != "" {
		s.last = latest
	}
	return s.last
}

func (s *PublishedVersion) lookup(ctx context.Context) string {
	endpoint := s.endpoint
	if endpoint == "" {
		endpoint = publishedCodexVersionURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, http.NoBody)
	if err != nil {
		return ""
	}
	req.Header.Set("Accept", "application/json")
	client := http.Client{
		Timeout:       2 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	res, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer res.Body.Close() //nolint:errcheck // Read-only response body.
	if res.StatusCode != http.StatusOK {
		return ""
	}
	const maxMetadataBytes = 64 << 10
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxMetadataBytes+1))
	if err != nil || len(raw) > maxMetadataBytes {
		return ""
	}
	var release struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	}
	if json.Unmarshal(raw, &release) != nil || release.Name != "@openai/codex" || !stableReleaseVersion.MatchString(release.Version) {
		return ""
	}
	return release.Version
}
