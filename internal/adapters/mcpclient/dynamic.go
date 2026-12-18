package mcpclient

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type binding struct {
	config Config
	tools  *Tools
}

// Dynamic resolves settings once per turn. The runtime owns these
// connections and closes them after its last turn has returned.
type Dynamic struct {
	base     app.NativeTools
	cwd      string
	load     func(context.Context) ([]Config, error)
	oauth    *OAuthManager
	bindings map[string]binding
	remote   map[string]*Tools
	catalog  []domain.ModelTool
}

func NewDynamic(base app.NativeTools, cwd string, load func(context.Context) ([]Config, error)) *Dynamic {
	return &Dynamic{base: base, cwd: cwd, load: load}
}

func (t *Dynamic) WithOAuth(oauth *OAuthManager) *Dynamic {
	t.oauth = oauth
	return t
}

// Prepare returns the names of tools whose bindings changed. In particular,
// an approval for an old endpoint cannot authorize its replacement.
func (t *Dynamic) Prepare(ctx context.Context) ([]string, error) {
	configs, err := t.load(ctx)
	if err != nil {
		configs = nil
	}
	var failures []error
	if err != nil {
		failures = append(failures, errors.New("could not load Native MCP settings"))
	}
	bindings := make(map[string]binding, len(configs))
	remote := make(map[string]*Tools)
	var catalog []domain.ModelTool
	for _, cfg := range configs {
		current := t.bindings[cfg.Name]
		if current.tools == nil || !reflect.DeepEqual(current.config, cfg) {
			tools, err := ConnectWithOAuth(ctx, t.base, []Config{cfg}, t.cwd, t.oauth)
			if err != nil {
				failures = append(failures, err)
				continue
			}
			current = binding{config: cfg, tools: tools}
		}
		bindings[cfg.Name] = current
		for _, tool := range current.tools.definitions {
			if remote[tool.Name] != nil || len(remote) >= 256 {
				failures = append(failures, fmt.Errorf("MCP tool %s is duplicated or exceeds the catalogue limit", tool.Name))
				continue
			}
			remote[tool.Name] = current.tools
			catalog = append(catalog, tool)
		}
	}
	var changed []string
	for name, old := range t.remote {
		if remote[name] != old {
			changed = append(changed, name)
		}
	}
	for name := range remote {
		if t.remote[name] == nil {
			changed = append(changed, name)
		}
	}
	slices.Sort(changed)
	for name, old := range t.bindings {
		if bindings[name].tools != old.tools {
			_ = old.tools.Close()
		}
	}
	t.bindings, t.remote, t.catalog = bindings, remote, catalog
	return changed, errors.Join(failures...)
}

func (t *Dynamic) Definitions() []domain.ModelTool {
	return append(t.base.Definitions(), t.catalog...)
}

func (t *Dynamic) NeedsApproval(call domain.ModelToolCall) bool {
	return t.remote[call.Name] != nil || t.base.NeedsApproval(call)
}

func (t *Dynamic) Execute(ctx context.Context, call domain.ModelToolCall) (string, error) {
	if remote := t.remote[call.Name]; remote != nil {
		return remote.Execute(ctx, call)
	}
	return t.base.Execute(ctx, call)
}

func (t *Dynamic) ReadOnlyShell() app.NativeReadOnlyShell {
	if shell, ok := t.base.(interface {
		ExecuteReadOnlyShell(context.Context, domain.ModelToolCall) (string, error)
	}); ok {
		return shell.ExecuteReadOnlyShell
	}
	return nil
}

func (t *Dynamic) Close() error {
	for _, binding := range t.bindings {
		_ = binding.tools.Close()
	}
	return nil
}
