package sessionio

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/igorzygin/go-chamber/internal/domain"
)

const (
	SessionLogFormat  = "go-chamber-session"
	SessionLogVersion = 1

	maxSessionLogLineBytes  = 8 << 20   // 8 MiB per event line
	maxSessionLogTotalBytes = 256 << 20 // 256 MiB total stream
)

var (
	ErrUnsupportedLogVersion = errors.New("unsupported session log version")
	ErrInvalidSessionLog     = errors.New("invalid session log")
)

type SessionLogHeader struct {
	Type       string                 `json:"type"`
	Format     string                 `json:"format"`
	Version    int                    `json:"version"`
	ExportedAt time.Time              `json:"exportedAt"`
	EventCount int                    `json:"eventCount"`
	Session    domain.SessionSnapshot `json:"session"`
	Feedback   []domain.FeedbackEntry `json:"feedback,omitempty"`
}

type SessionLog struct {
	Header SessionLogHeader
	Events []domain.Event
}

// EncodeSessionLog writes a canonical v1 JSONL session log to w.
func EncodeSessionLog(w io.Writer, snap domain.SessionSnapshot, events []domain.Event, exportedAt time.Time, feedback ...domain.FeedbackEntry) error {
	hdr := SessionLogHeader{
		Type:       "session",
		Format:     SessionLogFormat,
		Version:    SessionLogVersion,
		ExportedAt: exportedAt.UTC(),
		EventCount: len(events),
		Session:    snap,
		Feedback:   feedback,
	}
	if err := writeJSONLine(w, hdr); err != nil {
		return err
	}
	for _, ev := range events {
		if err := writeJSONLine(w, ev); err != nil {
			return err
		}
	}
	return nil
}

func writeJSONLine(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	_, err = w.Write(b)
	return err
}

var sessionLogHeaderMigrations = map[int]func(json.RawMessage) (json.RawMessage, error){
	0: func(raw json.RawMessage) (json.RawMessage, error) {
		var legacy struct {
			Type       string           `json:"type"`
			Format     string           `json:"format"`
			Version    int              `json:"version"`
			ExportedAt time.Time        `json:"exportedAt"`
			EventCount int              `json:"eventCount"`
			SessionID  domain.SessionID `json:"sessionId"`
			Agent      domain.AgentKind `json:"agent"`
			Cwd        string           `json:"cwd"`
		}
		if err := json.Unmarshal(raw, &legacy); err != nil {
			return nil, err
		}
		hdr := SessionLogHeader{
			Type:       legacy.Type,
			Format:     legacy.Format,
			Version:    1,
			ExportedAt: legacy.ExportedAt,
			EventCount: legacy.EventCount,
			Session: domain.SessionSnapshot{
				ID:    legacy.SessionID,
				Agent: legacy.Agent,
				Cwd:   legacy.Cwd,
			},
		}
		return json.Marshal(hdr)
	},
}

// DecodeSessionLog reads and validates a JSONL session log, applying header migrations if needed.
func DecodeSessionLog(r io.Reader) (SessionLog, error) {
	limited := io.LimitReader(r, maxSessionLogTotalBytes+1)
	reader := bufio.NewReaderSize(limited, 64<<10)

	var total int64
	readLine := func() ([]byte, error) {
		var buf []byte
		for {
			frag, err := reader.ReadSlice('\n')
			buf = append(buf, frag...)
			total += int64(len(frag))
			if len(buf) > maxSessionLogLineBytes || total > maxSessionLogTotalBytes {
				return nil, fmt.Errorf("%w: size limit exceeded", ErrInvalidSessionLog)
			}
			if !errors.Is(err, bufio.ErrBufferFull) {
				return bytes.TrimSpace(buf), err
			}
		}
	}

	var hdrLine []byte
	for {
		line, err := readLine()
		if len(line) > 0 {
			hdrLine = line
			break
		}
		if err != nil {
			return SessionLog{}, fmt.Errorf("%w: missing header", ErrInvalidSessionLog)
		}
	}

	var probe struct {
		Type    string `json:"type"`
		Format  string `json:"format"`
		Version int    `json:"version"`
	}
	if err := json.Unmarshal(hdrLine, &probe); err != nil {
		return SessionLog{}, fmt.Errorf("%w: %v", ErrInvalidSessionLog, err)
	}
	if probe.Type != "session" || probe.Format != SessionLogFormat {
		return SessionLog{}, fmt.Errorf("%w: unexpected header format", ErrInvalidSessionLog)
	}
	if probe.Version > SessionLogVersion || probe.Version < 0 {
		return SessionLog{}, fmt.Errorf("%w: %d", ErrUnsupportedLogVersion, probe.Version)
	}

	curRaw := json.RawMessage(hdrLine)
	for v := probe.Version; v < SessionLogVersion; v++ {
		mig, ok := sessionLogHeaderMigrations[v]
		if !ok {
			return SessionLog{}, fmt.Errorf("%w: %d", ErrUnsupportedLogVersion, v)
		}
		var err error
		curRaw, err = mig(curRaw)
		if err != nil {
			return SessionLog{}, fmt.Errorf("%w: migrate v%d: %v", ErrInvalidSessionLog, v, err)
		}
	}

	var hdr SessionLogHeader
	if err := json.Unmarshal(curRaw, &hdr); err != nil {
		return SessionLog{}, fmt.Errorf("%w: %v", ErrInvalidSessionLog, err)
	}

	var events []domain.Event
	for {
		line, err := readLine()
		if len(line) > 0 {
			var ev domain.Event
			if uerr := json.Unmarshal(line, &ev); uerr != nil {
				return SessionLog{}, fmt.Errorf("%w: event: %v", ErrInvalidSessionLog, uerr)
			}
			if ev.Seq <= 0 || ev.SessionID == "" || ev.Type == "" {
				return SessionLog{}, fmt.Errorf("%w: incomplete event envelope", ErrInvalidSessionLog)
			}
			events = append(events, ev)
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return SessionLog{}, err
		}
	}
	return SessionLog{Header: hdr, Events: events}, nil
}
