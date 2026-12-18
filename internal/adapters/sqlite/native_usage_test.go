package sqlite

import (
	"context"
	"errors"
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app/nativecore"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type meteredProvider func(context.Context, domain.ModelRequest, func(domain.ModelDelta) error) (domain.ModelResult, error)

func (p meteredProvider) Stream(ctx context.Context, req domain.ModelRequest, emit func(domain.ModelDelta) error) (domain.ModelResult, error) {
	return p(ctx, req, emit)
}

func TestNativeUsagePersistsProviderModelAndUTCDateOfEachRequest(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "usage.db")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Sessions().Save(ctx, domain.SessionSnapshot{
		ID: "old", Agent: domain.AgentNative, Cwd: "/old",
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Conversations().SaveConversation(ctx, domain.Conversation{ID: "legacy", Usage: domain.NativeAccounting{
		Requests: 99, InputTokens: 99999, CostUSD: 18, CostReports: 40,
	}}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 4, 0, 10, 0, 0, time.FixedZone("UTC+3", 3*60*60))
	settings := func(db *Store) *nativecore.NativeUsage {
		return nativecore.NewNativeUsage(db.NativeUsage(), func() time.Time { return now }, nil)
	}
	usage := settings(store)
	cost, zero := 0.0025, 0.0
	failed := errors.New("provider interrupted")
	for _, step := range []struct {
		model   string
		delay   time.Duration
		usage   domain.ModelUsage
		failure error
		cancel  bool
	}{
		{"router:a/vendor:model", 0, domain.ModelUsage{Input: 20, Output: 5, CachedInput: 6, Reasoning: 1, CostUSD: &cost}, nil, false},
		{"router:a/vendor:model", 0, domain.ModelUsage{Input: 10, Output: 3}, nil, false},
		{"codex:b", 3 * time.Hour, domain.ModelUsage{Input: 7, Output: 2, CostUSD: &zero}, failed, true},
		{"codex:b", 0, domain.ModelUsage{}, failed, false},
	} {
		now = now.Add(step.delay)
		callCtx, cancel := context.WithCancel(ctx)
		client := usage.Meter(meteredProvider(func(_ context.Context, request domain.ModelRequest, _ func(domain.ModelDelta) error) (domain.ModelResult, error) {
			if request.Model != step.model {
				t.Fatalf("model = %q, want %q", request.Model, step.model)
			}
			if step.cancel {
				cancel()
			}
			return domain.ModelResult{Usage: step.usage}, step.failure
		}))
		result, err := client.Stream(callCtx, domain.ModelRequest{Model: step.model}, nil)
		cancel()
		if !errors.Is(err, step.failure) || result.Usage != step.usage {
			t.Fatalf("meter changed inference result: %+v, %v", result, err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	report, err := settings(store).Report(ctx, 7)
	if err != nil {
		t.Fatal(err)
	}
	if report.Start != "2026-11-28" || report.End != "2026-12-04" || len(report.Daily) != 7 ||
		report.Daily[5].Day != "2026-12-03" || report.Daily[5].Requests != 2 || report.Daily[6].Requests != 1 {
		t.Fatalf("daily range = %+v", report)
	}
	if report.Total.Requests != 3 || report.Total.InputTokens != 37 || report.Total.OutputTokens != 10 || report.Total.CachedInput != 6 ||
		report.Total.Reasoning != 1 || report.Total.CostReports != 2 || math.Abs(report.Total.CostUSD-cost) > 1e-10 {
		t.Fatalf("totals = %+v", report.Total)
	}
	if len(report.Providers) != 2 || report.Providers[0].Provider != "codex" || report.Providers[0].CostReports != 1 || report.Providers[0].CostUSD != 0 ||
		len(report.Models) != 2 || report.Models[1].Provider != "router" || report.Models[1].Model != "a/vendor:model" || report.Models[1].CostReports != 1 {
		t.Fatalf("grouped totals = %+v, %+v", report.Providers, report.Models)
	}
	report, err = settings(store).Report(ctx, 1)
	if err != nil || report.Total.Requests != 1 || report.Total.CostUSD != 0 {
		t.Fatalf("one-day range = %+v, %v", report, err)
	}
}
