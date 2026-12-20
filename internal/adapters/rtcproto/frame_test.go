package rtcproto

import (
	"bytes"
	"errors"
	"testing"
)

func TestChunkAndAssembleRoundTrip(t *testing.T) {
	asm := NewAssembler(1 << 20)
	sizes := []int{0, 1, 17, MaxChunkSize, MaxChunkSize + 1, MaxChunkSize*3 + 123}
	for i, sz := range sizes {
		payload := bytes.Repeat([]byte{byte('a' + i)}, sz)
		frames := Chunk(uint32(i+1), FrameResponse, payload)
		var got Message
		var done bool
		for j, f := range frames {
			var err error
			got, done, err = asm.Feed(f)
			if err != nil {
				t.Fatalf("size %d frame %d: %v", sz, j, err)
			}
			if j < len(frames)-1 && done {
				t.Fatalf("size %d frame %d: completed early", sz, j)
			}
		}
		if !done {
			t.Fatalf("size %d: did not complete", sz)
		}
		if got.StreamID != uint32(i+1) || got.Type != FrameResponse || !bytes.Equal(got.Payload, payload) {
			t.Fatalf("size %d: mismatch stream=%d type=%d len=%d", sz, got.StreamID, got.Type, len(got.Payload))
		}
	}
}

func TestAssemblerInterleavedAndCancel(t *testing.T) {
	asm := NewAssembler(1 << 20)
	p1 := bytes.Repeat([]byte("A"), MaxChunkSize+500)
	p2 := bytes.Repeat([]byte("B"), MaxChunkSize+700)
	f1 := Chunk(10, FrameRequest, p1)
	f2 := Chunk(20, FrameRequest, p2)

	if _, done, err := asm.Feed(f1[0]); err != nil || done {
		t.Fatalf("f1[0]: done=%v err=%v", done, err)
	}
	if _, done, err := asm.Feed(f2[0]); err != nil || done {
		t.Fatalf("f2[0]: done=%v err=%v", done, err)
	}
	// Cancel stream 10 mid-flight.
	msg, done, err := asm.Feed(CancelFrame(10))
	if err != nil || !done || msg.Type != FrameCancel || msg.StreamID != 10 {
		t.Fatalf("cancel: msg=%+v done=%v err=%v", msg, done, err)
	}
	// Finish stream 20 cleanly.
	msg, done, err = asm.Feed(f2[1])
	if err != nil || !done || !bytes.Equal(msg.Payload, p2) {
		t.Fatalf("f2[1]: done=%v err=%v len=%d", done, err, len(msg.Payload))
	}
}

func TestAssemblerErrors(t *testing.T) {
	asm := NewAssembler(100)
	if _, _, err := asm.Feed([]byte{1, 2}); !errors.Is(err, ErrMalformedFrame) {
		t.Fatalf("short frame: got %v", err)
	}
	badLen := make([]byte, HeaderSize+4)
	badLen[0] = byte(FrameRequest)
	badLen[9] = 99
	if _, _, err := asm.Feed(badLen); !errors.Is(err, ErrMalformedFrame) {
		t.Fatalf("bad length: got %v", err)
	}
	badType := make([]byte, HeaderSize)
	badType[0] = 99
	if _, _, err := asm.Feed(badType); !errors.Is(err, ErrMalformedFrame) {
		t.Fatalf("bad type: got %v", err)
	}
	tooBig := Chunk(1, FrameRequest, bytes.Repeat([]byte("x"), 150))
	if _, _, err := asm.Feed(tooBig[0]); !errors.Is(err, ErrPayloadTooBig) {
		t.Fatalf("too big: got %v", err)
	}

	// Mismatched type on same stream.
	asm2 := NewAssembler(1 << 20)
	f1 := Chunk(5, FrameRequest, bytes.Repeat([]byte("a"), MaxChunkSize+1))
	f2 := Chunk(5, FrameResponse, []byte("b"))
	_, _, _ = asm2.Feed(f1[0])
	if _, _, err := asm2.Feed(f2[0]); !errors.Is(err, ErrMalformedFrame) {
		t.Fatalf("mismatched type: got %v", err)
	}

	// Stream cap.
	asm3 := NewAssembler(1 << 20)
	for i := range MaxStreams {
		fr := Chunk(uint32(i+1), FrameRequest, bytes.Repeat([]byte("a"), MaxChunkSize+1))
		if _, _, err := asm3.Feed(fr[0]); err != nil {
			t.Fatalf("stream %d: %v", i, err)
		}
	}
	extra := Chunk(9999, FrameRequest, []byte("x"))
	if _, _, err := asm3.Feed(extra[0]); !errors.Is(err, ErrTooManyStreams) {
		t.Fatalf("too many streams: got %v", err)
	}
	asm3.Drop(1)
	if _, done, err := asm3.Feed(extra[0]); err != nil || !done {
		t.Fatalf("after drop: done=%v err=%v", done, err)
	}
}

func TestJSONHelpers(t *testing.T) {
	in := APIRequest{Method: "GET", Path: "/api/health"}
	b, err := MarshalJSON(in)
	if err != nil {
		t.Fatal(err)
	}
	var out APIRequest
	if err := UnmarshalJSON(b, &out); err != nil || out.Path != in.Path {
		t.Fatalf("roundtrip: out=%+v err=%v", out, err)
	}
}
