package fsys

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"

	"github.com/igorzygin/dsx/internal/domain"
)

type OfficeStore struct {
	DataDir string
}

func (s OfficeStore) GetPDF(session domain.SessionID, key string) ([]byte, bool) {
	if !safeSeg(string(session)) || !safeSeg(key) {
		return nil, false
	}
	p := filepath.Join(s.DataDir, "office-cache", string(session), key+".pdf")
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, false
	}
	return b, true
}

func (s OfficeStore) PutPDF(session domain.SessionID, key string, data []byte) error {
	if !safeSeg(string(session)) || !safeSeg(key) {
		return os.ErrInvalid
	}
	dir := filepath.Join(s.DataDir, "office-cache", string(session))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".pdf-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	renamed := false
	defer func() {
		if !renamed {
			_ = os.Remove(tmpPath) // Best-effort cleanup of uncommitted temp file.
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close() // Error masked by preceding write failure.
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	_ = os.Chmod(tmpPath, 0o600) // Best-effort tighten permissions before rename.
	if err := os.Rename(tmpPath, filepath.Join(dir, key+".pdf")); err != nil {
		return err
	}
	renamed = true
	return nil
}

func (s OfficeStore) SaveArtifact(session domain.SessionID, baseName, ext string, data []byte) (string, error) {
	if !safeSeg(string(session)) {
		return "", os.ErrInvalid
	}
	dir := filepath.Join(s.DataDir, "outputs", string(session), "documents")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	safeBase := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, baseName)
	if safeBase == "" {
		safeBase = "document"
	}
	var rnd [4]byte
	_, _ = rand.Read(rnd[:])
	name := safeBase + "-" + hex.EncodeToString(rnd[:]) + "." + strings.TrimPrefix(ext, ".")
	outPath := filepath.Join(dir, name)
	if err := os.WriteFile(outPath, data, 0o600); err != nil {
		return "", err
	}
	return outPath, nil
}

func safeSeg(s string) bool {
	return s != "" && s != "." && s != ".." && !strings.ContainsAny(s, "/\\")
}
