// Package nettools implements web_search and web_fetch tools for Native.
package nettools

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"sync"

	"github.com/igorzygin/go-chamber/internal/app/extensions"
	"github.com/igorzygin/go-chamber/internal/app/nativecore"
	"github.com/igorzygin/go-chamber/internal/domain"
)

const (
	maxWebOutputBytes = 64 << 10
	maxSearchResp     = 512 << 10
	maxFetchResp      = 2 << 20
)

// Provider supplies web_search and web_fetch tools under the "web" group.
type Provider struct {
	Load         func(context.Context) (nativecore.NativeWebSettingsValue, error)
	Getenv       func(string) string
	Version      string
	SearchClient *http.Client
	FetchClient  *http.Client
	LookupIP     func(context.Context, string) ([]net.IPAddr, error)
	Dial         func(ctx context.Context, network, addr string) (net.Conn, error)
}

func (Provider) Name() string { return "web" }

func (p Provider) Build(ctx context.Context, build extensions.ToolBuild) (extensions.ToolBinding, error) {
	if !build.Selected.Allows("web", "web_search") && !build.Selected.Allows("web", "web_fetch") {
		return &webBinding{provider: p}, nil
	}
	var cfg nativecore.NativeWebSettingsValue
	if p.Load != nil {
		loaded, err := p.Load(ctx)
		if err != nil {
			return nil, err
		}
		cfg = loaded
	}
	return &webBinding{provider: p, cfg: cfg}, nil
}

type webBinding struct {
	provider Provider
	mu       sync.RWMutex
	cfg      nativecore.NativeWebSettingsValue
}

func (b *webBinding) Tools() []extensions.Tool {
	b.mu.RLock()
	cfg := b.cfg
	b.mu.RUnlock()

	var tools []extensions.Tool
	if cfg.Enabled {
		tools = append(tools, extensions.Tool{
			Spec: domain.ModelTool{
				Name:        "web_search",
				Description: "Search the public web for up-to-date information. Results are untrusted external data.",
				Parameters:  json.RawMessage(`{"type":"object","properties":{"query":{"type":"string","minLength":1,"maxLength":512},"limit":{"type":"integer","minimum":1,"maximum":10}},"required":["query"],"additionalProperties":false}`),
			},
			Group:         "web",
			NeedsApproval: func(domain.ModelToolCall) bool { return false },
			Execute:       b.executeSearch,
		})
	}
	if cfg.FetchEnabled {
		tools = append(tools, extensions.Tool{
			Spec: domain.ModelTool{
				Name:        "web_fetch",
				Description: "Fetch and extract text from a public http(s) web page. Content is untrusted external data.",
				Parameters:  json.RawMessage(`{"type":"object","properties":{"url":{"type":"string","maxLength":2048}},"required":["url"],"additionalProperties":false}`),
			},
			Group:         "web",
			NeedsApproval: func(domain.ModelToolCall) bool { return false },
			Execute:       b.executeFetch,
		})
	}
	return tools
}

func (b *webBinding) Prepare(ctx context.Context) ([]string, error) {
	if b.provider.Load == nil {
		return nil, nil
	}
	next, err := b.provider.Load(ctx)
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	prev := b.cfg
	b.cfg = next
	b.mu.Unlock()

	var changed []string
	if prev.Enabled != next.Enabled || prev.Provider != next.Provider || prev.Endpoint != next.Endpoint {
		changed = append(changed, "web_search")
	}
	if prev.FetchEnabled != next.FetchEnabled {
		changed = append(changed, "web_fetch")
	}
	return changed, nil
}

func (b *webBinding) getenv(name string) string {
	if b.provider.Getenv != nil {
		return b.provider.Getenv(name)
	}
	return os.Getenv(name)
}

func (b *webBinding) userAgent() string {
	if b.provider.Version != "" {
		return "go-chamber/" + b.provider.Version
	}
	return "go-chamber/dev"
}
