package hostmonitor

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestMonitorSamplesAndCaches(t *testing.T) {
	now := time.Unix(100, 0)
	calls := 0
	m := New()
	m.now = func() time.Time { return now }
	m.read = func(context.Context) (sample, error) {
		calls++
		return sample{cores: 4, total: float64(calls) * 20, idle: float64(calls) * 15, memoryTotal: 1000, memoryUsed: 400, load: [3]float64{1, 2, 3}, processes: []processSample{{pid: 42, name: "worker", created: 1, seconds: float64(calls) * 2, rss: 200}}}, nil
	}
	first, err := m.Snapshot(context.Background())
	if err != nil || first.CPUPercent != nil || first.Processes[0].CPUPercent != nil {
		t.Fatalf("first: %+v %v", first, err)
	}
	_, _ = m.Snapshot(context.Background())
	if calls != 1 {
		t.Fatal("not cached")
	}
	now = now.Add(5 * time.Second)
	next, err := m.Snapshot(context.Background())
	if err != nil || next.CPUPercent == nil || *next.CPUPercent != 25 || *next.Processes[0].CPUPercent != 40 || next.MemoryUsed != 400 || next.Load != [3]float64{1, 2, 3} || next.Cores != 4 {
		t.Fatalf("next: %+v %v", next, err)
	}
	now = now.Add(5 * time.Second)
	m.read = func(context.Context) (sample, error) { return sample{}, errors.New("failed") }
	if _, err := m.Snapshot(context.Background()); err == nil {
		t.Fatal("hidden failure")
	}
}

func TestProcessRestartAndCounterReset(t *testing.T) {
	now := time.Unix(100, 0)
	m := New()
	m.now = func() time.Time { return now }
	raw := sample{total: 100, idle: 50, processes: []processSample{{pid: 1, created: 1, seconds: 100}}}
	m.read = func(context.Context) (sample, error) { return raw, nil }
	_, _ = m.Snapshot(context.Background())
	now = now.Add(5 * time.Second)
	raw.total = 50
	raw.processes = []processSample{{pid: 1, created: 2, seconds: 100}}
	next, _ := m.Snapshot(context.Background())
	if next.CPUPercent != nil || next.Processes[0].CPUPercent != nil {
		t.Fatal("reset produced false CPU")
	}
}

func TestReadHost(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, err := readHost(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if s.cores < 1 || s.memoryTotal == 0 || s.total <= 0 || len(s.processes) == 0 {
		t.Fatalf("invalid host sample: %+v", s)
	}
}
