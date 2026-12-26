package office

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/igorzygin/dsx/internal/adapters/procgroup"
	"github.com/igorzygin/dsx/internal/app/sessionio"
)

const renderTimeout = 60 * time.Second

// SofficeEngine wraps an optional system LibreOffice binary for headless conversions.
type SofficeEngine struct {
	bin     string
	version string
	sem     chan struct{}
	once    sync.Once
}

func NewSofficeEngine(explicitBin string) *SofficeEngine {
	return &SofficeEngine{
		bin: explicitBin,
		sem: make(chan struct{}, 1),
	}
}

func (e *SofficeEngine) init() {
	e.once.Do(func() {
		if e.bin == "" {
			e.bin = os.Getenv("DSX_SOFFICE")
		}
		if e.bin == "" {
			if p, err := exec.LookPath("soffice"); err == nil {
				e.bin = p
			} else if p, err := exec.LookPath("libreoffice"); err == nil {
				e.bin = p
			}
		}
		if e.bin == "" {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, e.bin, "--version").Output()
		if err == nil {
			e.version = strings.TrimSpace(string(out))
		}
	})
}

func (e *SofficeEngine) Available() bool {
	e.init()
	return e.bin != ""
}

func (e *SofficeEngine) Version() string {
	e.init()
	return e.version
}

func (e *SofficeEngine) Render(ctx context.Context, input []byte, inExt, outFormat string) ([]byte, error) {
	if !e.Available() {
		return nil, sessionio.ErrOfficeUnavailable
	}
	select {
	case e.sem <- struct{}{}:
		defer func() { <-e.sem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	tmpDir, err := os.MkdirTemp("", "dsx-office-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()
	_ = os.Chmod(tmpDir, 0o700)

	profileDir := filepath.Join(tmpDir, "profile")
	outDir := filepath.Join(tmpDir, "out")
	if err := os.MkdirAll(profileDir, 0o700); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(outDir, 0o700); err != nil {
		return nil, err
	}

	inPath := filepath.Join(tmpDir, "input"+inExt)
	if err := os.WriteFile(inPath, input, 0o600); err != nil {
		return nil, err
	}

	rctx, cancel := context.WithTimeout(ctx, renderTimeout)
	defer cancel()

	cmd := exec.CommandContext(rctx, e.bin,
		"--headless",
		"--norestore",
		"--nolockcheck",
		"--nodefault",
		"--nofirststartwizard",
		"-env:UserInstallation="+(&url.URL{Scheme: "file", Path: filepath.ToSlash(profileDir)}).String(),
		"--convert-to", outFormat,
		"--outdir", outDir,
		inPath,
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		return procgroup.Kill(cmd.Process, syscall.SIGKILL)
	}

	stderr := limitedBuffer{limit: maxOfficeStderrBytes}
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if rctx.Err() != nil {
			return nil, rctx.Err()
		}
		return nil, fmt.Errorf("%w: %v", sessionio.ErrOfficeFailed, strings.TrimSpace(stderr.String()))
	}

	outPath := filepath.Join(outDir, "input."+strings.TrimPrefix(outFormat, "."))
	info, err := os.Stat(outPath)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return nil, fmt.Errorf("%w: missing output file", sessionio.ErrOfficeFailed)
	}
	if info.Size() > sessionio.MaxOfficeOutputBytes {
		return nil, sessionio.ErrOfficeTooLarge
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		return nil, err
	}
	if strings.EqualFold(outFormat, "pdf") && !bytes.HasPrefix(data, []byte("%PDF-")) {
		return nil, fmt.Errorf("%w: invalid PDF output", sessionio.ErrOfficeFailed)
	}
	return data, nil
}

// TextExtractor adapts package-level OOXML/ODF text extraction to sessionio.OfficeTextExtractor.
type TextExtractor struct{}

func (TextExtractor) Supports(ext string) bool { return Supports(ext) }
func (TextExtractor) Extract(data []byte, ext string, maxBytes int) (string, error) {
	return Extract(data, ext, maxBytes)
}

const maxOfficeStderrBytes = 64 << 10

type limitedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	remaining := b.limit - b.buf.Len()
	if remaining > 0 {
		if len(p) > remaining {
			_, _ = b.buf.Write(p[:remaining])
		} else {
			_, _ = b.buf.Write(p)
		}
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string {
	return b.buf.String()
}
