package hostmonitor

import (
	"context"
	"sync"
	"time"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type processSample struct {
	pid     int32
	name    string
	created int64
	seconds float64
	rss     uint64
}

type sample struct {
	cores                   int
	total, idle             float64
	memoryTotal, memoryUsed uint64
	load                    [3]float64
	processes               []processSample
	partial                 bool
}

type Monitor struct {
	mu       sync.Mutex
	now      func() time.Time
	read     func(context.Context) (sample, error)
	previous sample
	cached   domain.ServerMetrics
}

func New() *Monitor { return &Monitor{now: time.Now, read: readHost} }

func (m *Monitor) Snapshot(ctx context.Context) (domain.ServerMetrics, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.cached.SampledAt.IsZero() && m.now().Sub(m.cached.SampledAt) < 5*time.Second {
		return m.cached, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	raw, err := m.read(ctx)
	if err != nil {
		return domain.ServerMetrics{}, err
	}
	now := m.now()
	result := domain.ServerMetrics{SampledAt: now, Cores: raw.cores, MemoryTotal: raw.memoryTotal, MemoryUsed: raw.memoryUsed, Load: raw.load, Processes: make([]domain.ProcessMetrics, 0, len(raw.processes)), ProcessesPartial: raw.partial}
	elapsed := now.Sub(m.cached.SampledAt).Seconds()
	if !m.cached.SampledAt.IsZero() && raw.total > m.previous.total && raw.idle >= m.previous.idle {
		value := max(0, min(100, 100*(1-(raw.idle-m.previous.idle)/(raw.total-m.previous.total))))
		result.CPUPercent = &value
	}
	previous := make(map[int32]processSample, len(m.previous.processes))
	for _, p := range m.previous.processes {
		previous[p.pid] = p
	}
	for _, p := range raw.processes {
		metric := domain.ProcessMetrics{PID: p.pid, Name: p.name, MemoryBytes: p.rss}
		if old, ok := previous[p.pid]; ok && old.created == p.created && p.seconds >= old.seconds && elapsed > 0 {
			value := 100 * (p.seconds - old.seconds) / elapsed
			metric.CPUPercent = &value
		}
		result.Processes = append(result.Processes, metric)
	}
	m.previous, m.cached = raw, result
	return result, nil
}
