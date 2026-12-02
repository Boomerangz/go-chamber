package app

import (
	"context"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type ServerMonitor interface {
	Snapshot(context.Context) (domain.ServerMetrics, error)
}
