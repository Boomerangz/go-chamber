package sessionio

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/igorzygin/go-chamber/internal/domain"
)

const (
	MaxOfficeInputBytes  = 10 << 20 // 10 MiB
	MaxOfficeOutputBytes = 50 << 20 // 50 MiB
)

var (
	ErrOfficeUnavailable = errors.New("LibreOffice engine is unavailable")
	ErrOfficeUnsupported = errors.New("unsupported office document format or conversion")
	ErrOfficeInvalid     = errors.New("invalid office document")
	ErrOfficeTooLarge    = errors.New("office document exceeds size limit")
	ErrOfficeFailed      = errors.New("office document conversion failed")
)

type OfficeEngine interface {
	Available() bool
	Version() string
	Render(ctx context.Context, input []byte, inExt, outFormat string) ([]byte, error)
}

type OfficeCache interface {
	GetPDF(session domain.SessionID, key string) ([]byte, bool)
	PutPDF(session domain.SessionID, key string, data []byte) error
	SaveArtifact(session domain.SessionID, baseName, ext string, data []byte) (string, error)
}

type OfficeTextExtractor interface {
	Supports(ext string) bool
	Extract(data []byte, ext string, maxBytes int) (string, error)
}

type OfficeDocuments struct {
	engine OfficeEngine
	cache  OfficeCache
	text   OfficeTextExtractor

	mu       sync.Mutex
	inflight map[string]*inflightRender
}

type inflightRender struct {
	done    chan struct{}
	waiters int
	cancel  context.CancelFunc
	data    []byte
	err     error
}

func NewOfficeDocuments(engine OfficeEngine, cache OfficeCache) *OfficeDocuments {
	return &OfficeDocuments{
		engine:   engine,
		cache:    cache,
		inflight: make(map[string]*inflightRender),
	}
}

func (o *OfficeDocuments) WithTextExtractor(ext OfficeTextExtractor) *OfficeDocuments {
	o.text = ext
	return o
}

func (o *OfficeDocuments) SupportsText(ext string) bool {
	return o != nil && o.text != nil && o.text.Supports(ext)
}

func (o *OfficeDocuments) ExtractText(data []byte, ext string, maxBytes int) (string, error) {
	if o == nil || o.text == nil {
		return "", ErrOfficeUnavailable
	}
	return o.text.Extract(data, ext, maxBytes)
}

func (o *OfficeDocuments) Available() bool {
	return o != nil && o.engine != nil && o.engine.Available()
}

func SupportsOfficeExt(ext string) bool {
	switch strings.ToLower(ext) {
	case ".doc", ".docx", ".xls", ".xlsx", ".ppt", ".pptx", ".odt", ".ods", ".odp":
		return true
	}
	return false
}

func SupportsConversion(inExt, outFmt string) bool {
	in := strings.ToLower(inExt)
	out := strings.ToLower(strings.TrimPrefix(outFmt, "."))
	switch in {
	case ".doc", ".docx", ".odt":
		return slices.Contains([]string{"pdf", "docx", "odt", "txt"}, out)
	case ".xls", ".xlsx", ".ods":
		return slices.Contains([]string{"pdf", "xlsx", "ods"}, out)
	case ".ppt", ".pptx", ".odp":
		return slices.Contains([]string{"pdf", "pptx", "odp"}, out)
	default:
		return false
	}
}

func (o *OfficeDocuments) PDF(ctx context.Context, session domain.SessionID, input []byte, ext string) ([]byte, error) {
	if !o.Available() {
		return nil, ErrOfficeUnavailable
	}
	if !SupportsOfficeExt(ext) {
		return nil, ErrOfficeUnsupported
	}
	if len(input) == 0 {
		return nil, ErrOfficeInvalid
	}
	if len(input) > MaxOfficeInputBytes {
		return nil, ErrOfficeTooLarge
	}

	sum := sha256.Sum256(append([]byte(ext+"|"+o.engine.Version()+"|"), input...))
	key := hex.EncodeToString(sum[:])

	if o.cache != nil {
		if cached, ok := o.cache.GetPDF(session, key); ok {
			return cached, nil
		}
	}

	flightKey := string(session) + ":" + key
	o.mu.Lock()
	cur, ok := o.inflight[flightKey]
	if !ok {
		rctx, cancel := context.WithCancel(context.Background())
		cur = &inflightRender{done: make(chan struct{}), waiters: 1, cancel: cancel}
		o.inflight[flightKey] = cur
		o.mu.Unlock()
		go func() {
			data, err := o.engine.Render(rctx, input, ext, "pdf")
			if err == nil && o.cache != nil {
				_ = o.cache.PutPDF(session, key, data)
			}
			o.mu.Lock()
			cur.data = data
			cur.err = err
			close(cur.done)
			delete(o.inflight, flightKey)
			o.mu.Unlock()
			cancel()
		}()
	} else {
		cur.waiters++
		o.mu.Unlock()
	}

	select {
	case <-ctx.Done():
		o.mu.Lock()
		cur.waiters--
		if cur.waiters == 0 {
			cur.cancel()
		}
		o.mu.Unlock()
		return nil, ctx.Err()
	case <-cur.done:
		return cur.data, cur.err
	}
}

func (o *OfficeDocuments) Convert(ctx context.Context, session domain.SessionID, input []byte, inExt, outFmt, baseName string) (string, int64, error) {
	if !o.Available() {
		return "", 0, ErrOfficeUnavailable
	}
	outFmt = strings.ToLower(strings.TrimPrefix(outFmt, "."))
	if !SupportsConversion(inExt, outFmt) {
		return "", 0, fmt.Errorf("%w: %s -> %s", ErrOfficeUnsupported, inExt, outFmt)
	}
	if len(input) == 0 {
		return "", 0, ErrOfficeInvalid
	}
	if len(input) > MaxOfficeInputBytes {
		return "", 0, ErrOfficeTooLarge
	}
	out, err := o.engine.Render(ctx, input, inExt, outFmt)
	if err != nil {
		return "", 0, err
	}
	if o.cache == nil {
		return "", 0, ErrOfficeFailed
	}
	outPath, err := o.cache.SaveArtifact(session, baseName, outFmt, out)
	if err != nil {
		return "", 0, err
	}
	return outPath, int64(len(out)), nil
}

func (o *OfficeDocuments) Recalculate(ctx context.Context, session domain.SessionID, input []byte, inExt, outFmt, baseName string) (string, int64, error) {
	in := strings.ToLower(inExt)
	out := strings.ToLower(strings.TrimPrefix(outFmt, "."))
	if (in != ".xls" && in != ".xlsx" && in != ".ods") || (out != "xlsx" && out != "ods") {
		return "", 0, ErrOfficeUnsupported
	}
	return o.Convert(ctx, session, input, inExt, out, baseName)
}
