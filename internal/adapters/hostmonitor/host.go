package hostmonitor

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/load"
	"github.com/shirou/gopsutil/v4/mem"
	"github.com/shirou/gopsutil/v4/process"
)

func readHost(ctx context.Context) (sample, error) {
	times, err := cpu.TimesWithContext(ctx, false)
	if err != nil {
		return sample{}, fmt.Errorf("CPU: %w", err)
	}
	if len(times) == 0 {
		return sample{}, fmt.Errorf("CPU counters unavailable")
	}
	memory, err := mem.VirtualMemoryWithContext(ctx)
	if err != nil {
		return sample{}, fmt.Errorf("memory: %w", err)
	}
	avg, err := load.AvgWithContext(ctx)
	if err != nil {
		return sample{}, fmt.Errorf("load average: %w", err)
	}
	c := times[0]
	s := sample{cores: runtime.NumCPU(), total: c.User + c.System + c.Idle + c.Nice + c.Iowait + c.Irq + c.Softirq + c.Steal, idle: c.Idle + c.Iowait, memoryTotal: memory.Total, memoryUsed: memory.Total - memory.Available, load: [3]float64{avg.Load1, avg.Load5, avg.Load15}}
	processes, err := process.ProcessesWithContext(ctx)
	if err != nil {
		s.partial = true
		return s, nil
	}
	for _, p := range processes {
		if ctx.Err() != nil {
			s.partial = true
			break
		}
		executable, e1 := p.ExeWithContext(ctx)
		created, e2 := p.CreateTimeWithContext(ctx)
		times, e3 := p.TimesWithContext(ctx)
		memory, e4 := p.MemoryInfoWithContext(ctx)
		if e1 != nil || e2 != nil || e3 != nil || e4 != nil {
			s.partial = true
			continue
		}
		s.processes = append(s.processes, processSample{pid: p.Pid, name: filepath.Base(executable), created: created, seconds: times.User + times.System, rss: memory.RSS})
	}
	return s, nil
}
