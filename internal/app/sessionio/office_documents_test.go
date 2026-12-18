package sessionio

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type fakeOfficeEngine struct {
	available bool
	calls     atomic.Int32
}

func (f *fakeOfficeEngine) Available() bool { return f.available }
func (f *fakeOfficeEngine) Version() string { return "LibreOffice 24.8" }
func (f *fakeOfficeEngine) Render(_ context.Context, input []byte, inExt, outFormat string) ([]byte, error) {
	f.calls.Add(1)
	if outFormat == "pdf" {
		return []byte("%PDF-1.4\n" + string(input)), nil
	}
	return []byte("CONVERTED:" + outFormat), nil
}

type fakeOfficeCache struct {
	pdfs map[string][]byte
}

func (c *fakeOfficeCache) GetPDF(session domain.SessionID, key string) ([]byte, bool) {
	b, ok := c.pdfs[string(session)+"/"+key]
	return b, ok
}
func (c *fakeOfficeCache) PutPDF(session domain.SessionID, key string, data []byte) error {
	c.pdfs[string(session)+"/"+key] = data
	return nil
}
func (c *fakeOfficeCache) SaveArtifact(session domain.SessionID, baseName, ext string, _ []byte) (string, error) {
	return "/outputs/" + string(session) + "/documents/" + baseName + "." + ext, nil
}

func TestOfficeDocumentsPDFCacheConvertAndUnavailable(t *testing.T) {
	eng := &fakeOfficeEngine{available: false}
	cache := &fakeOfficeCache{pdfs: map[string][]byte{}}
	docs := NewOfficeDocuments(eng, cache)

	if _, err := docs.PDF(context.Background(), "s1", []byte("doc"), ".docx"); !errors.Is(err, ErrOfficeUnavailable) {
		t.Fatalf("expected ErrOfficeUnavailable, got %v", err)
	}

	eng.available = true
	pdf1, err := docs.PDF(context.Background(), "s1", []byte("doc"), ".docx")
	if err != nil || len(pdf1) == 0 {
		t.Fatalf("PDF 1: %v", err)
	}
	// Second call hits cache without invoking engine.
	pdf2, err := docs.PDF(context.Background(), "s1", []byte("doc"), ".docx")
	if err != nil || string(pdf2) != string(pdf1) || eng.calls.Load() != 1 {
		t.Fatalf("PDF cache miss: calls=%d err=%v", eng.calls.Load(), err)
	}

	// Unsupported conversion
	if _, _, err := docs.Convert(context.Background(), "s1", []byte("x"), ".docx", "xlsx", "f"); !errors.Is(err, ErrOfficeUnsupported) {
		t.Fatalf("expected ErrOfficeUnsupported, got %v", err)
	}

	// Valid conversion & recalculate
	outPath, n, err := docs.Convert(context.Background(), "s1", []byte("x"), ".docx", "pdf", "report")
	if err != nil || n == 0 || outPath == "" {
		t.Fatalf("Convert failed: path=%q n=%d err=%v", outPath, n, err)
	}
	outPath, n, err = docs.Recalculate(context.Background(), "s1", []byte("x"), ".xlsx", "xlsx", "sheet")
	if err != nil || n == 0 || outPath == "" {
		t.Fatalf("Recalculate failed: path=%q n=%d err=%v", outPath, n, err)
	}
}
