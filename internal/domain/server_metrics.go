package domain

import "time"

type ServerMetrics struct {
	SampledAt        time.Time        `json:"sampledAt"`
	Cores            int              `json:"cores"`
	CPUPercent       *float64         `json:"cpuPercent"`
	MemoryTotal      uint64           `json:"memoryTotal"`
	MemoryUsed       uint64           `json:"memoryUsed"`
	Load             [3]float64       `json:"load"`
	Processes        []ProcessMetrics `json:"processes"`
	ProcessesPartial bool             `json:"processesPartial"`
}

type ProcessMetrics struct {
	SessionIDs  []SessionID `json:"sessionIds,omitempty"`
	PID         int32       `json:"pid"`
	Name        string      `json:"name"`
	CPUPercent  *float64    `json:"cpuPercent"`
	MemoryBytes uint64      `json:"memoryBytes"`
}
