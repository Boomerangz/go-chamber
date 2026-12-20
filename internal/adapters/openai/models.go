package openai

import (
	"context"
	"encoding/json"
	"errors"
	"go/version"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
)

// Codex filters models by client version. Keep a tested baseline in case
// version discovery is unavailable.
const defaultCatalogClientVersion = "0.177.3"

var _ app.InferenceModelCatalog = (*Client)(nil)

func (c *Client) ListModels(ctx context.Context) ([]app.ModelInfo, error) {
	endpoint, proxyToken, err := c.modelEndpoint()
	if err != nil {
		return nil, err
	}
	if c.chat() {
		endpoint = strings.TrimSuffix(endpoint, "/chat/completions")
	} else {
		endpoint = strings.TrimSuffix(endpoint, "/responses")
	}
	endpoint += "/models"
	var auth StaticCredentials
	if c.Credentials != nil {
		auth, err = c.Credentials.Credential(ctx)
		if err != nil {
			return nil, err
		}
	}
	if c.Wire == Codex && (auth.Token == "" || auth.AccountID == "") {
		return nil, errors.New("codex subscription login required")
	}
	if c.Wire == OpenRouter && auth.Token == "" {
		return nil, errors.New("openrouter API key required")
	}
	if c.Wire == Codex {
		endpoint += "?" + url.Values{"client_version": {c.catalogVersion(ctx)}}.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, errors.New("invalid catalog endpoint")
	}
	req.Header.Set("Accept", "application/json")
	if proxyToken != "" {
		req.Header.Set(codexGatewayHeader, proxyToken)
	}
	if auth.Token != "" {
		req.Header.Set("Authorization", "Bearer "+auth.Token)
	}
	if c.Wire == Codex {
		req.Header.Set("ChatGPT-Account-ID", auth.AccountID)
		req.Header.Set("originator", "go-chamber")
	}
	client := http.Client{Timeout: 30 * time.Second}
	if c.HTTP != nil {
		client = *c.HTTP
		if client.Timeout == 0 {
			client.Timeout = 30 * time.Second
		}
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("model catalog transport failed")
	}
	defer response.Body.Close() //nolint:errcheck // Read-only response body.
	if response.StatusCode != http.StatusOK {
		return nil, &HTTPError{Status: response.StatusCode}
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxEventBytes+1))
	if err != nil || len(raw) > maxEventBytes {
		return nil, errors.New("invalid model catalog body")
	}
	return decodeModels(raw, c.Wire, proxyToken != "")
}

func (c *Client) catalogVersion(ctx context.Context) string {
	if c.CatalogClientVersion != "" {
		return c.CatalogClientVersion
	}
	latest := defaultCatalogClientVersion
	for _, source := range []func(context.Context) string{c.CodexCLIVersion, c.CodexReleaseVersion} {
		if source == nil {
			continue
		}
		candidate := source(ctx)
		if version.Compare("go"+candidate, "go"+latest) > 0 {
			latest = candidate
		}
	}
	return latest
}

type catalogModel struct {
	ContextWindow   int      `json:"context_window"`
	ContextLength   int      `json:"context_length"`
	ID              string   `json:"id"`
	Slug            string   `json:"slug"`
	Name            string   `json:"name"`
	DisplayName     string   `json:"display_name"`
	Description     string   `json:"description"`
	Visibility      string   `json:"visibility"`
	InputModalities []string `json:"input_modalities"`
	Parameters      []string `json:"supported_parameters"`
	DefaultEffort   string   `json:"default_reasoning_level"`
	Efforts         []struct {
		Effort string `json:"effort"`
	} `json:"supported_reasoning_levels"`
	Reasoning    *routerReasoningOptions `json:"reasoning"`
	Architecture struct {
		InputModalities []string `json:"input_modalities"`
	} `json:"architecture"`
}

type routerReasoningOptions struct {
	Supported json.RawMessage `json:"supported_efforts"`
	Default   string          `json:"default_effort"`
	Mandatory bool            `json:"mandatory"`
}

func (options routerReasoningOptions) apply(info *app.ModelInfo) {
	var efforts []string
	switch string(options.Supported) {
	case "":
	case "null":
		efforts = []string{"max", "xhigh", "high", "medium", "low", "minimal", "none"}
	default:
		if err := json.Unmarshal(options.Supported, &efforts); err != nil {
			return
		}
	}
	info.Efforts = slices.DeleteFunc(efforts, func(effort string) bool {
		return effort == "" || options.Mandatory && effort == "none"
	})
	info.DefaultEffort = ""
	if options.Default != "none" && slices.Contains(info.Efforts, options.Default) {
		info.DefaultEffort = options.Default
	}
}

func decodeModels(raw []byte, wire Wire, gateway bool) ([]app.ModelInfo, error) {
	var envelope struct {
		Models []catalogModel `json:"models"`
		Data   []catalogModel `json:"data"`
	}
	if json.Unmarshal(raw, &envelope) != nil {
		return nil, errors.New("invalid model catalog JSON")
	}
	models := envelope.Data
	codexCatalog := wire == Codex && (!gateway || envelope.Models != nil)
	if codexCatalog {
		models = envelope.Models
	}
	if models == nil {
		return nil, errors.New("model catalog missing list")
	}
	result := make([]app.ModelInfo, 0, len(models))
	seen := map[string]bool{}
	for _, m := range models {
		id, name, modalities := m.ID, m.Name, m.Architecture.InputModalities
		provider := "openai-compatible"
		if wire == OpenRouter {
			provider, _, _ = strings.Cut(id, "/")
		}
		if codexCatalog {
			if m.Visibility != "list" {
				continue
			}
			id, name, modalities, provider = m.Slug, m.DisplayName, m.InputModalities, "openai"
		}
		if id == "" || seen[id] {
			return nil, errors.New("invalid or duplicate model ID")
		}
		seen[id] = true
		if name == "" {
			name = id
		}
		info := app.ModelInfo{ID: id, Name: name, Description: m.Description, Provider: provider, DefaultEffort: m.DefaultEffort}
		info.StructuredOutput = wire == Codex || slices.Contains(m.Parameters, "structured_outputs")
		info.ContextWindow = m.ContextLength
		if codexCatalog {
			info.ContextWindow = m.ContextWindow
		}
		for _, effort := range m.Efforts {
			if effort.Effort != "" {
				info.Efforts = append(info.Efforts, effort.Effort)
			}
		}
		if wire == OpenRouter && m.Reasoning != nil {
			m.Reasoning.apply(&info)
		}
		if modalities != nil {
			images := false
			for _, modality := range modalities {
				if modality == "image" {
					images = true
				}
			}
			info.Images = &images
		}
		result = append(result, info)
	}
	return result, nil
}
