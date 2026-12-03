package httpapi

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestOfficeAttachmentConvertsAndKeepsTheOriginalInItsSession(t *testing.T) {
	var data bytes.Buffer
	z := zip.NewWriter(&data)
	part, err := z.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write([]byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:t>Office content</w:t></w:p></w:body></w:document>`)); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	f := &fakeSessions{sessions: []domain.SessionSnapshot{{ID: "a"}, {ID: "b"}}}
	h := NewServer(Config{Token: testToken, Sessions: f, OfficeDir: t.TempDir()})
	create := "/api/sessions/a/office?name=" + url.QueryEscape("Quarterly plan.DOCX")
	converted := do(h, authed("POST", create+"&mode=text", data.String()))
	if converted.Code != http.StatusOK || !strings.Contains(converted.Body.String(), "Office content") {
		t.Fatalf("convert = %d %s", converted.Code, converted.Body.String())
	}
	stored := do(h, authed("POST", create+"&mode=original", data.String()))
	var result struct{ ID string }
	if stored.Code != http.StatusCreated || json.Unmarshal(stored.Body.Bytes(), &result) != nil || result.ID == "" {
		t.Fatalf("store = %d %s", stored.Code, stored.Body.String())
	}
	base := "/api/sessions/a/office/" + result.ID
	download := do(h, authed("GET", base+"?name="+url.QueryEscape("Quarterly plan.DOCX"), ""))
	if download.Code != http.StatusOK || !bytes.Equal(download.Body.Bytes(), data.Bytes()) ||
		!strings.Contains(download.Header().Get("Content-Disposition"), "Quarterly plan.DOCX") {
		t.Fatalf("download = %d %s", download.Code, download.Header().Get("Content-Disposition"))
	}
	preview := do(h, authed("GET", base+"/text", ""))
	if preview.Code != http.StatusOK || preview.Body.String() != "Office content" {
		t.Fatalf("preview = %d %s", preview.Code, preview.Body.String())
	}
	for _, uri := range []string{"/api/sessions/b/office/" + result.ID, "/api/sessions/a/office/..%2F" + result.ID} {
		if got := do(h, authed("GET", uri, "")); got.Code != http.StatusNotFound {
			t.Errorf("outside owning session = %d for %s", got.Code, uri)
		}
	}
}
