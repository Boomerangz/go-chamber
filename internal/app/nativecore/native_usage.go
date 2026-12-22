package nativecore

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

var ErrNativeUsagePeriod = errors.New("usage period must be between 1 and 90 days")

type NativeUsageTotals struct {
	InputTokens  int64   `json:"inputTokens"`
	OutputTokens int64   `json:"outputTokens"`
	CachedInput  int64   `json:"cachedInput"`
	Reasoning    int64   `json:"reasoning"`
	Requests     int64   `json:"requests"`
	CostReports  int64   `json:"costReports"`
	CostUSD      float64 `json:"costUsd"`
}

func (u NativeUsageTotals) add(other NativeUsageTotals) NativeUsageTotals {
	u.InputTokens += other.InputTokens
	u.OutputTokens += other.OutputTokens
	u.CachedInput += other.CachedInput
	u.Reasoning += other.Reasoning
	u.Requests += other.Requests
	u.CostReports += other.CostReports
	u.CostUSD += other.CostUSD
	return u
}

type NativeUsageBucket struct {
	Day      string `json:"day,omitempty"`
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model,omitempty"`
	NativeUsageTotals
}

type NativeUsageReport struct {
	Start     string              `json:"start"`
	End       string              `json:"end"`
	Total     NativeUsageTotals   `json:"total"`
	Daily     []NativeUsageBucket `json:"daily"`
	Providers []NativeUsageBucket `json:"providers"`
	Models    []NativeUsageBucket `json:"models"`
}

type NativeUsageRepo interface {
	RecordNativeUsage(context.Context, NativeUsageBucket) error
	ListNativeUsage(context.Context, string, string) ([]NativeUsageBucket, error)
}

type NativeUsage struct {
	repo NativeUsageRepo
	now  func() time.Time
	log  func(error)
}

func NewNativeUsage(repo NativeUsageRepo, now func() time.Time, log func(error)) *NativeUsage {
	return &NativeUsage{repo: repo, now: now, log: log}
}

func (u *NativeUsage) Meter(client app.ModelClient) app.ModelClient {
	return nativeUsageMeter{client: client, usage: u}
}

type nativeUsageMeter struct {
	client app.ModelClient
	usage  *NativeUsage
}

func (m nativeUsageMeter) Stream(ctx context.Context, request domain.ModelRequest, emit func(domain.ModelDelta) error) (domain.ModelResult, error) {
	result, err := m.client.Stream(ctx, request, func(delta domain.ModelDelta) error {
		if emit != nil {
			if err := emit(delta); err != nil {
				return err
			}
		}
		if delta.Retry != nil && *delta.Retry != (domain.ModelUsage{}) {
			m.record(ctx, request.Model, *delta.Retry)
		}
		return nil
	})
	if err == nil || result.Usage != (domain.ModelUsage{}) {
		m.record(ctx, request.Model, result.Usage)
	}
	return result, err
}

func (m nativeUsageMeter) record(ctx context.Context, name string, used domain.ModelUsage) {
	provider, model, ok := strings.Cut(name, ":")
	if !ok || provider == "" || model == "" {
		return
	}
	entry := NativeUsageBucket{
		Day: m.usage.now().UTC().Format(time.DateOnly), Provider: provider, Model: model,
		NativeUsageTotals: NativeUsageTotals{InputTokens: used.Input, OutputTokens: used.Output,
			CachedInput: used.CachedInput, Reasoning: used.Reasoning, Requests: 1},
	}
	if used.CostUSD != nil {
		entry.CostUSD = *used.CostUSD
		entry.CostReports = 1
	}
	// The provider may already have charged a cancelled request.
	persist, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if saveErr := m.usage.repo.RecordNativeUsage(persist, entry); saveErr != nil && m.usage.log != nil {
		m.usage.log(saveErr)
	}
}

func (u *NativeUsage) Report(ctx context.Context, days int) (NativeUsageReport, error) {
	if days < 1 || days > 90 {
		return NativeUsageReport{}, ErrNativeUsagePeriod
	}
	now := u.now().UTC()
	first := now.AddDate(0, 0, 1-days)
	report := NativeUsageReport{Start: first.Format(time.DateOnly), End: now.Format(time.DateOnly),
		Daily: make([]NativeUsageBucket, days), Providers: []NativeUsageBucket{}, Models: []NativeUsageBucket{}}
	entries, err := u.repo.ListNativeUsage(ctx, report.Start, report.End)
	if err != nil {
		return NativeUsageReport{}, err
	}
	index := make(map[string]int, days)
	for i := range report.Daily {
		day := first.AddDate(0, 0, i).Format(time.DateOnly)
		report.Daily[i].Day, index[day] = day, i
	}
	type modelKey struct{ provider, model string }
	providers := map[string]NativeUsageTotals{}
	models := map[modelKey]NativeUsageTotals{}
	for _, entry := range entries {
		i := index[entry.Day]
		used := entry.NativeUsageTotals
		report.Daily[i].NativeUsageTotals = report.Daily[i].add(used)
		report.Total = report.Total.add(used)
		providers[entry.Provider] = providers[entry.Provider].add(used)
		key := modelKey{entry.Provider, entry.Model}
		models[key] = models[key].add(used)
	}
	for provider, totals := range providers {
		report.Providers = append(report.Providers, NativeUsageBucket{Provider: provider, NativeUsageTotals: totals})
	}
	for key, totals := range models {
		report.Models = append(report.Models, NativeUsageBucket{Provider: key.provider, Model: key.model, NativeUsageTotals: totals})
	}
	slices.SortFunc(report.Providers, compareUsageBucket)
	slices.SortFunc(report.Models, compareUsageBucket)
	return report, nil
}

func compareUsageBucket(a, b NativeUsageBucket) int {
	return cmp.Or(strings.Compare(a.Provider, b.Provider), strings.Compare(a.Model, b.Model))
}
