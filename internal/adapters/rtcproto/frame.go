// Package rtcproto defines the shared wire framing and JSON envelopes used over
// WebRTC DataChannels between go-chamber servers and remote CLI clients.
package rtcproto

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
)

const (
	// DataChannel labels negotiated between remote CLI client and server.
	ChannelAPI    = "chamber-api-v1"
	ChannelEvents = "chamber-events-v1"

	HeaderSize   = 10
	MaxChunkSize = 16 << 10
	MaxReqBytes  = 1 << 20
	MaxRespBytes = 16 << 20
	MaxStreams   = 256
)

type FrameType uint8

const (
	FrameRequest  FrameType = 1
	FrameResponse FrameType = 2
	FrameCancel   FrameType = 3
)

const FlagEOF uint8 = 1 << 0

var (
	ErrMalformedFrame = errors.New("malformed RTC frame")
	ErrPayloadTooBig  = errors.New("RTC payload exceeds limit")
	ErrTooManyStreams = errors.New("too many concurrent RTC streams")
)

// APIRequest is the serialized HTTP-equivalent request carried inside FrameRequest.
type APIRequest struct {
	Method  string            `json:"method"`
	Path    string            `json:"path"`
	Query   string            `json:"query,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    []byte            `json:"body,omitempty"`
}

// APIResponse is the serialized HTTP-equivalent response carried inside FrameResponse.
type APIResponse struct {
	Status  int               `json:"status"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    []byte            `json:"body,omitempty"`
	Error   string            `json:"error,omitempty"`
}

// ControlMessage is sent on chamber-events-v1 (client -> server or server -> client).
type ControlMessage struct {
	Type      string `json:"type"`
	Token     string `json:"token,omitempty"`
	Version   string `json:"version,omitempty"`
	SessionID string `json:"sessionId,omitempty"`
	Client    string `json:"client,omitempty"`
	Visible   bool   `json:"visible,omitempty"`
	Focused   bool   `json:"focused,omitempty"`
	Active    string `json:"active,omitempty"`
}

// Chunk splits payload into bounded binary frames ready for DataChannel.Send.
// An empty payload still produces one EOF frame.
func Chunk(streamID uint32, ftype FrameType, payload []byte) [][]byte {
	if len(payload) == 0 {
		frame := make([]byte, HeaderSize)
		frame[0] = byte(ftype)
		frame[1] = FlagEOF
		binary.BigEndian.PutUint32(frame[2:6], streamID)
		binary.BigEndian.PutUint32(frame[6:10], 0)
		return [][]byte{frame}
	}
	count := (len(payload) + MaxChunkSize - 1) / MaxChunkSize
	out := make([][]byte, 0, count)
	for off := 0; off < len(payload); off += MaxChunkSize {
		end := min(off+MaxChunkSize, len(payload))
		chunk := payload[off:end]
		frame := make([]byte, HeaderSize+len(chunk))
		frame[0] = byte(ftype)
		if end == len(payload) {
			frame[1] = FlagEOF
		}
		binary.BigEndian.PutUint32(frame[2:6], streamID)
		binary.BigEndian.PutUint32(frame[6:10], uint32(len(chunk)))
		copy(frame[HeaderSize:], chunk)
		out = append(out, frame)
	}
	return out
}

// CancelFrame builds a single cancellation control frame for streamID.
func CancelFrame(streamID uint32) []byte {
	return Chunk(streamID, FrameCancel, nil)[0]
}

// Message is a fully reassembled payload for a stream.
type Message struct {
	StreamID uint32
	Type     FrameType
	Payload  []byte
}

type streamBuf struct {
	ftype FrameType
	data  []byte
}

// Assembler reassembles chunked binary frames for concurrent streamIDs.
type Assembler struct {
	mu       sync.Mutex
	maxBytes int
	streams  map[uint32]*streamBuf
}

func NewAssembler(maxBytes int) *Assembler {
	if maxBytes <= 0 {
		maxBytes = MaxReqBytes
	}
	return &Assembler{
		maxBytes: maxBytes,
		streams:  make(map[uint32]*streamBuf),
	}
}

// Feed consumes one raw DataChannel binary frame. When the final EOF chunk for a
// stream arrives (or a FrameCancel arrives), it returns (msg, true, nil).
func (a *Assembler) Feed(raw []byte) (Message, bool, error) {
	if len(raw) < HeaderSize {
		return Message{}, false, fmt.Errorf("%w: short header (%d bytes)", ErrMalformedFrame, len(raw))
	}
	ftype := FrameType(raw[0])
	flags := raw[1]
	streamID := binary.BigEndian.Uint32(raw[2:6])
	length := binary.BigEndian.Uint32(raw[6:10])
	if int(length) != len(raw)-HeaderSize || int(length) > MaxChunkSize {
		return Message{}, false, fmt.Errorf("%w: invalid payload length %d", ErrMalformedFrame, length)
	}
	if ftype != FrameRequest && ftype != FrameResponse && ftype != FrameCancel {
		return Message{}, false, fmt.Errorf("%w: unknown frame type %d", ErrMalformedFrame, ftype)
	}
	payload := raw[HeaderSize:]

	a.mu.Lock()
	defer a.mu.Unlock()

	if ftype == FrameCancel {
		delete(a.streams, streamID)
		return Message{StreamID: streamID, Type: FrameCancel}, true, nil
	}

	buf, ok := a.streams[streamID]
	if !ok {
		if len(a.streams) >= MaxStreams {
			return Message{}, false, ErrTooManyStreams
		}
		buf = &streamBuf{ftype: ftype}
		a.streams[streamID] = buf
	} else if buf.ftype != ftype {
		delete(a.streams, streamID)
		return Message{}, false, fmt.Errorf("%w: mismatched frame type on stream %d", ErrMalformedFrame, streamID)
	}

	if len(buf.data)+len(payload) > a.maxBytes {
		delete(a.streams, streamID)
		return Message{}, false, fmt.Errorf("%w: stream %d > %d bytes", ErrPayloadTooBig, streamID, a.maxBytes)
	}
	buf.data = append(buf.data, payload...)
	if flags&FlagEOF == 0 {
		return Message{}, false, nil
	}
	delete(a.streams, streamID)
	return Message{StreamID: streamID, Type: ftype, Payload: buf.data}, true, nil
}

// Drop discards any partially buffered state for streamID.
func (a *Assembler) Drop(streamID uint32) {
	a.mu.Lock()
	delete(a.streams, streamID)
	a.mu.Unlock()
}

// MarshalJSON encodes v to JSON bytes.
func MarshalJSON(v any) ([]byte, error) { return json.Marshal(v) }

// UnmarshalJSON decodes JSON bytes into v.
func UnmarshalJSON(data []byte, v any) error { return json.Unmarshal(data, v) }
