package app

import (
	"context"

	"github.com/igorzygin/dsx/internal/domain"
)

// Quotas returns every cached quota snapshot.
func (m *Manager) Quotas(ctx context.Context) ([]domain.QuotaSnapshot, error) {
	if m.cfg.Quotas == nil {
		return nil, nil
	}
	return m.cfg.Quotas.ListQuotas(ctx)
}

// RefreshQuota fetches and caches live rate limits for an agent.
func (m *Manager) RefreshQuota(ctx context.Context, agent domain.AgentKind) (domain.QuotaSnapshot, error) {
	if m.cfg.QuotaProvider == nil {
		return domain.QuotaSnapshot{}, ErrQuotasUnsupported
	}
	if err := m.checkCLI(agent); err != nil {
		return domain.QuotaSnapshot{}, err
	}
	q, err := m.cfg.QuotaProvider.RateLimits(ctx, agent)
	if err != nil {
		return domain.QuotaSnapshot{}, err
	}
	return *m.cacheQuota(ctx, q), nil
}

// cacheQuota serializes read-merge-save across runtime reports and refreshes,
// so a partial report cannot erase another window.
func (m *Manager) cacheQuota(ctx context.Context, q domain.QuotaSnapshot) *domain.QuotaSnapshot {
	m.quotaMu.Lock()
	defer m.quotaMu.Unlock()
	if m.cfg.Quotas != nil {
		if prev, ok, err := m.cfg.Quotas.GetQuota(ctx, q.Agent); err == nil && ok {
			q = prev.Merge(q)
		}
		if err := m.cfg.Quotas.SaveQuota(ctx, q); err != nil && m.cfg.Logf != nil {
			m.cfg.Logf("quota %s: save failed: %v", q.Agent, err)
		}
	}
	return &q
}
