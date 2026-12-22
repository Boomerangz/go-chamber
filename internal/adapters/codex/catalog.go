package codex

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

var cliVersion = regexp.MustCompile(`^codex-cli ([0-9]+\.[0-9]+\.[0-9]+)(?:[-+][0-9A-Za-z.+-]+)?$`)

// ClientVersion reports the installed executable's release version, even when
// a running app-server was started from an older installation.
func (f *Factory) ClientVersion(ctx context.Context) string {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, f.binary(), "--version")
	cmd.Env = f.environ()
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	match := cliVersion.FindStringSubmatch(strings.TrimSpace(string(out)))
	if match == nil {
		return ""
	}
	return match[1]
}

func (f *Factory) Models(ctx context.Context, agent domain.AgentKind) ([]app.ModelInfo, error) {
	return f.models(ctx, agent, false)
}

func (f *Factory) RefreshModels(ctx context.Context, agent domain.AgentKind) ([]app.ModelInfo, error) {
	return f.models(ctx, agent, true)
}

func (f *Factory) modelCatalog() *app.ModelCache {
	f.catalogMu.Lock()
	defer f.catalogMu.Unlock()
	if f.catalog == nil {
		f.catalog = app.NewModelCache(f, 0, nil)
	}
	return f.catalog
}

func (f *Factory) models(ctx context.Context, agent domain.AgentKind, force bool) ([]app.ModelInfo, error) {
	if agent != domain.AgentCodex {
		return nil, fmt.Errorf("codex: unsupported agent %q", agent)
	}
	snapshot, err := f.modelCatalog().List(ctx, force)
	if err != nil && snapshot.UpdatedAt.IsZero() {
		return nil, err
	}
	for i := range snapshot.Models {
		snapshot.Models[i].Stale = snapshot.Stale
		snapshot.Models[i].CatalogUpdatedAt = snapshot.UpdatedAt
	}
	return snapshot.Models, nil
}

// ListModels queries a short-lived app-server using the current installation
// and CLI login. Catalog refreshes leave the session server and its threads alone.
func (f *Factory) ListModels(ctx context.Context) ([]app.ModelInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	srv, err := f.startServer(ctx)
	if err != nil {
		return nil, err
	}
	defer srv.Close() //nolint:errcheck // Close always returns nil.
	return srv.Models(ctx)
}
