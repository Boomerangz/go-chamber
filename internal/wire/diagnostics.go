package wire

import (
	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type DeliveryStats struct {
	Published      uint64  `json:"published"`
	PersistCalls   uint64  `json:"persistCalls"`
	PersistErrors  uint64  `json:"persistErrors"`
	PersistMeanMs  float64 `json:"persistMeanMs"`
	PersistMaxMs   float64 `json:"persistMaxMs"`
	LockWaitMeanMs float64 `json:"lockWaitMeanMs"`
	LockWaitMaxMs  float64 `json:"lockWaitMaxMs"`
}

type ICECheckCounters struct {
	Total             int    `json:"total"`
	Succeeded         int    `json:"succeeded"`
	RequestsSent      uint64 `json:"requestsSent"`
	ResponsesReceived uint64 `json:"responsesReceived"`
	RequestsReceived  uint64 `json:"requestsReceived"`
	ResponsesSent     uint64 `json:"responsesSent"`
}

type RTCDiagnostic struct {
	ID             domain.TerminalID `json:"id"`
	Active         bool              `json:"active"`
	Connection     string            `json:"connectionState"`
	ICE            string            `json:"iceState"`
	CandidatePairs ICECheckCounters  `json:"candidatePairs"`
}

type Diagnostics struct {
	UptimeSeconds float64                  `json:"uptimeSeconds"`
	Goroutines    int                      `json:"goroutines"`
	HeapBytes     uint64                   `json:"heapBytes"`
	Events        DeliveryStats            `json:"events"`
	Terminals     []app.TerminalDiagnostic `json:"terminals"`
	CLIs          []app.CLIStatus          `json:"clis"`
	RTC           []RTCDiagnostic          `json:"rtc,omitempty"`
}
