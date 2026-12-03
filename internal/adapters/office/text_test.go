package office

import (
	"archive/zip"
	"bytes"
	"errors"
	"strings"
	"testing"
)

func packageBytes(t *testing.T, parts map[string]string) []byte {
	t.Helper()
	var data bytes.Buffer
	w := zip.NewWriter(&data)
	for name, body := range parts {
		out, err := w.Create(name)
		if err == nil {
			_, err = out.Write([]byte(body))
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func TestExtractOfficeText(t *testing.T) {
	for _, tc := range []struct {
		name  string
		parts map[string]string
		want  []string
	}{
		{"sample.docx", map[string]string{"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>Русская </w:t><w:t>строка</w:t><w:tab/><w:t>A&amp;B</w:t></w:r></w:p><w:p><w:r><w:t>second</w:t></w:r></w:p></w:body></w:document>`}, []string{"Русская строка\tA&B\nsecond"}},
		{"sample.pptx", map[string]string{
			"ppt/presentation.xml":            `<p:presentation xmlns:p="p" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><p:sldIdLst><p:sldId r:id="r2"/><p:sldId r:id="r1"/></p:sldIdLst></p:presentation>`,
			"ppt/_rels/presentation.xml.rels": `<Relationships><Relationship Id="r1" Target="slides/slide1.xml"/><Relationship Id="r2" Target="slides/slide2.xml"/></Relationships>`,
			"ppt/slides/slide1.xml":           `<p:sld xmlns:p="p" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><a:p><a:r><a:t>Later slide</a:t></a:r></a:p></p:sld>`,
			"ppt/slides/slide2.xml":           `<p:sld xmlns:p="p" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><a:p><a:r><a:t>Opening slide</a:t></a:r></a:p></p:sld>`,
		}, []string{"Opening slide", "Later slide"}},
		{"sample.xlsx", map[string]string{
			"xl/workbook.xml":            `<workbook xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="Costs" r:id="r1"/></sheets></workbook>`,
			"xl/_rels/workbook.xml.rels": `<Relationships><Relationship Id="r1" Target="/xl/worksheets/summary.xml"/></Relationships>`,
			"xl/sharedStrings.xml":       `<sst><si><r><t>Service</t></r><r><t> cost</t></r></si></sst>`,
			"xl/worksheets/summary.xml":  `<worksheet><sheetData><row><c r="A1" t="s"><v>0</v></c><c r="C1"><v>159</v></c></row></sheetData></worksheet>`,
		}, []string{"Costs", "A1: Service cost", "C1: 159"}},
		{"sample.odt", map[string]string{"content.xml": `<o:document-content xmlns:o="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:t="urn:oasis:names:tc:opendocument:xmlns:text:1.0"><o:body><o:text><t:p>Open<t:s t:c="2"/>Document</t:p></o:text></o:body></o:document-content>`}, []string{"Open  Document"}},
		{"sample.odp", map[string]string{"content.xml": `<o:document-content xmlns:o="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:d="urn:oasis:names:tc:opendocument:xmlns:drawing:1.0" xmlns:t="urn:oasis:names:tc:opendocument:xmlns:text:1.0"><o:body><o:presentation><d:page d:name="Intro"><t:p>Presentation body</t:p></d:page></o:presentation></o:body></o:document-content>`}, []string{"Intro", "Presentation body"}},
		{"sample.ods", map[string]string{"content.xml": `<o:document-content xmlns:o="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:t="urn:oasis:names:tc:opendocument:xmlns:text:1.0" xmlns:s="urn:oasis:names:tc:opendocument:xmlns:table:1.0"><o:body><o:spreadsheet><s:table s:name="Sheet 1"><s:table-row><s:table-cell><t:p>Ledger</t:p></s:table-cell><s:table-cell o:value="19"/></s:table-row></s:table></o:spreadsheet></o:body></o:document-content>`}, []string{"Sheet 1", "Ledger", "19"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Extract(packageBytes(t, tc.parts), tc.name, 4096)
			if err != nil {
				t.Fatal(err)
			}
			from := 0
			for _, want := range tc.want {
				at := strings.Index(got[from:], want)
				if at < 0 {
					t.Fatalf("missing or out of order %q in %q", want, got)
				}
				from += at + len(want)
			}
		})
	}
}

func TestExtractRejectsMalformedOfficeAndBoundsOutput(t *testing.T) {
	if _, err := Extract([]byte("not a ZIP"), "bad.docx", 200); err == nil {
		t.Fatal("invalid package was accepted")
	}
	large := packageBytes(t, map[string]string{"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:t>` + strings.Repeat("€", 90) + `</w:t></w:p></w:body></w:document>`})
	if _, err := Extract(large, "large.docx", 64); !errors.Is(err, ErrTextTooLarge) {
		t.Fatalf("expected text size limit, got %v", err)
	}
}
