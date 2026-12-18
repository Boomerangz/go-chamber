package sqlite

import (
	"context"
	"database/sql"

	"github.com/igorzygin/go-chamber/internal/app/nativecore"
)

type nativeUsageRepo struct{ db, read *sql.DB }

func (s *Store) NativeUsage() nativecore.NativeUsageRepo { return nativeUsageRepo{s.db, s.read} }

func (r nativeUsageRepo) RecordNativeUsage(ctx context.Context, row nativecore.NativeUsageBucket) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO native_usage_daily
		(day, provider, model, input_tokens, output_tokens, cached_input, reasoning, requests, cost_reports, cost_usd)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(day, provider, model) DO UPDATE SET
			input_tokens = input_tokens + excluded.input_tokens,
			output_tokens = output_tokens + excluded.output_tokens,
			cached_input = cached_input + excluded.cached_input,
			reasoning = reasoning + excluded.reasoning,
			requests = requests + excluded.requests,
			cost_reports = cost_reports + excluded.cost_reports,
			cost_usd = cost_usd + excluded.cost_usd`,
		row.Day, row.Provider, row.Model, row.InputTokens, row.OutputTokens, row.CachedInput,
		row.Reasoning, row.Requests, row.CostReports, row.CostUSD)
	return err
}

func (r nativeUsageRepo) ListNativeUsage(ctx context.Context, start, end string) ([]nativecore.NativeUsageBucket, error) {
	rows, err := r.read.QueryContext(ctx, `SELECT day, provider, model, input_tokens, output_tokens,
		cached_input, reasoning, requests, cost_reports, cost_usd FROM native_usage_daily
		WHERE day BETWEEN ? AND ? ORDER BY day, provider, model`, start, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var buckets []nativecore.NativeUsageBucket
	for rows.Next() {
		var row nativecore.NativeUsageBucket
		if err := rows.Scan(&row.Day, &row.Provider, &row.Model, &row.InputTokens, &row.OutputTokens,
			&row.CachedInput, &row.Reasoning, &row.Requests, &row.CostReports, &row.CostUSD); err != nil {
			return nil, err
		}
		buckets = append(buckets, row)
	}
	return buckets, rows.Err()
}
