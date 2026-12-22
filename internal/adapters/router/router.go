// Package router dispatches a session's StartRequest to the AgentRuntime
// factory for its agent, keeping app and cmd free of agent-selection logic.
package router

import (
	"context"
	"fmt"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

// Router is an app.RuntimeFactory that delegates by agent kind.
type Router struct {
	Claude      app.RuntimeFactory
	Codex       app.RuntimeFactory
	OpenCode    app.RuntimeFactory
	Antigravity app.RuntimeFactory
	Native      app.RuntimeFactory
	// Accounts handles login for agents that support it (Codex). Claude
	// and Antigravity manage their own login through their CLIs.
	Accounts app.AccountManager
	// Quotas fetches live rate limits for agents that expose them (Codex).
	Quotas app.QuotaProvider
}

// RateLimits implements app.QuotaProvider.
func (r *Router) RateLimits(ctx context.Context, agent domain.AgentKind) (domain.QuotaSnapshot, error) {
	if provider, ok := r.factory(agent).(app.QuotaProvider); ok {
		return provider.RateLimits(ctx, agent)
	}
	if agent == domain.AgentCodex && r.Quotas != nil {
		return r.Quotas.RateLimits(ctx, agent)
	}
	return domain.QuotaSnapshot{}, app.ErrQuotasUnsupported
}

// Account implements app.AccountManager.
func (r *Router) Account(ctx context.Context, agent domain.AgentKind) (app.AccountInfo, error) {
	if accounts, ok := r.factory(agent).(app.AccountManager); ok {
		return accounts.Account(ctx, agent)
	}
	if agent == domain.AgentOpenCode || agent == domain.AgentNative || agent == domain.AgentAntigravity {
		return app.AccountInfo{}, app.ErrAccountsUnsupported
	}
	if agent == domain.AgentCodex {
		if r.Accounts == nil {
			return app.AccountInfo{}, app.ErrAccountsUnsupported
		}
		return r.Accounts.Account(ctx, agent)
	}
	return app.AccountInfo{Agent: agent, LoggedIn: true, AuthMode: "cli"}, nil
}

// StartLogin implements app.AccountManager.
func (r *Router) StartLogin(ctx context.Context, agent domain.AgentKind) (app.LoginChallenge, error) {
	if manager, ok := r.factory(agent).(app.AccountManager); ok {
		return manager.StartLogin(ctx, agent)
	}
	if agent == domain.AgentCodex && r.Accounts != nil {
		return r.Accounts.StartLogin(ctx, agent)
	}
	return app.LoginChallenge{}, app.ErrAccountsUnsupported
}

// Models asks the agent's runtime factory for its model catalog.
func (r *Router) Models(ctx context.Context, agent domain.AgentKind) ([]app.ModelInfo, error) {
	if catalog, ok := r.factory(agent).(app.ModelCatalog); ok {
		return catalog.Models(ctx, agent)
	}
	return nil, app.ErrModelsUnsupported
}

// Commands asks the agent's runtime factory for its composer commands.
func (r *Router) Commands(ctx context.Context, agent domain.AgentKind, cwd string) ([]app.Command, error) {
	if catalog, ok := r.factory(agent).(app.CommandCatalog); ok {
		return catalog.Commands(ctx, agent, cwd)
	}
	return nil, app.ErrCommandsUnsupported
}

// CommandsForSession forwards session-scoped command lookup when supported.
func (r *Router) CommandsForSession(ctx context.Context, session domain.SessionSnapshot) ([]app.Command, error) {
	if catalog, ok := r.factory(session.Agent).(app.SessionCommandCatalog); ok {
		return catalog.CommandsForSession(ctx, session)
	}
	return r.Commands(ctx, session.Agent, session.Cwd)
}

func (r *Router) factory(agent domain.AgentKind) app.RuntimeFactory {
	switch agent {
	case domain.AgentClaude:
		return r.Claude
	case domain.AgentCodex:
		return r.Codex
	case domain.AgentOpenCode:
		return r.OpenCode
	case domain.AgentAntigravity:
		return r.Antigravity
	case domain.AgentNative:
		return r.Native
	}
	return nil
}

func (r *Router) AgentEnabled(agent domain.AgentKind) bool {
	return r.factory(agent) != nil
}

func (r *Router) Start(ctx context.Context, req app.StartRequest) (app.AgentRuntime, error) {
	if !req.Agent.Valid() {
		return nil, fmt.Errorf("router: unknown agent %q", req.Agent)
	}
	factory := r.factory(req.Agent)
	if factory == nil {
		return nil, fmt.Errorf("router: no runtime for %s", req.Agent)
	}
	return factory.Start(ctx, req)
}

var _ app.RuntimeFactory = (*Router)(nil)
var _ app.AccountManager = (*Router)(nil)
var _ app.QuotaProvider = (*Router)(nil)
var _ app.CommandCatalog = (*Router)(nil)

func (r *Router) ModelsInFolder(ctx context.Context, agent domain.AgentKind, cwd string) ([]app.ModelInfo, error) {
	if catalog, ok := r.factory(agent).(app.FolderModelCatalog); ok {
		return catalog.ModelsInFolder(ctx, agent, cwd)
	}
	return r.Models(ctx, agent)
}

func (r *Router) RefreshModels(ctx context.Context, agent domain.AgentKind) ([]app.ModelInfo, error) {
	if c, ok := r.factory(agent).(app.RefreshableModelCatalog); ok {
		return c.RefreshModels(ctx, agent)
	}
	return r.Models(ctx, agent)
}
