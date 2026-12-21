package mcpclient

import (
	"context"
	"sort"
	"time"
)

const inspectTimeout = 15 * time.Second

// InspectTool describes one tool exposed by an MCP server during inspection.
type InspectTool struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// InspectResult summarizes a live connectivity and tool-discovery check for one MCP server.
type InspectResult struct {
	OK         bool          `json:"ok"`
	ServerName string        `json:"serverName"`
	DurationMs int64         `json:"durationMs"`
	Tools      []InspectTool `json:"tools"`
	Error      string        `json:"error,omitempty"`
}

// Inspect connects to a single MCP server, lists its tools, and closes the connection.
func Inspect(ctx context.Context, cfg Config, cwd string, oauth *OAuthManager) InspectResult {
	res := InspectResult{
		ServerName: cfg.Name,
		Tools:      []InspectTool{},
	}
	runCtx, cancel := context.WithTimeout(ctx, inspectTimeout)
	defer cancel()
	start := time.Now()
	tools, err := ConnectWithOAuth(runCtx, providerBaseTools{}, []Config{cfg}, cwd, oauth)
	res.DurationMs = time.Since(start).Milliseconds()
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer func() { _ = tools.Close() }()
	defs := make([]InspectTool, 0, len(tools.definitions))
	for _, d := range tools.definitions {
		defs = append(defs, InspectTool{
			Name:        d.Name,
			Description: d.Description,
		})
	}
	sort.Slice(defs, func(i, j int) bool { return defs[i].Name < defs[j].Name })
	res.OK = true
	res.Tools = defs
	return res
}
