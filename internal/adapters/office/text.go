// Package office reads the text parts of Open XML and OpenDocument packages.
package office

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"
)

const MaxDocumentBytes = 10 << 20

const (
	maxXMLBytes = 16 << 20
	wordNS      = "wordprocessingml"
	drawingNS   = "drawingml"
	odfText     = "urn:oasis:names:tc:opendocument:xmlns:text:1.0"
	odfDraw     = "urn:oasis:names:tc:opendocument:xmlns:drawing:1.0"
	odfTable    = "urn:oasis:names:tc:opendocument:xmlns:table:1.0"
	odfOffice   = "urn:oasis:names:tc:opendocument:xmlns:office:1.0"
)

var ErrTextTooLarge = errors.New("office document text exceeds the attachment size limit")

var mainPart = map[string]string{
	".docx": "word/document.xml", ".pptx": "ppt/presentation.xml", ".xlsx": "xl/workbook.xml",
	".odt": "content.xml", ".odp": "content.xml", ".ods": "content.xml",
}

func Supports(name string) bool { return mainPart[extension(name)] != "" }

func extension(name string) string { return strings.ToLower(path.Ext(name)) }

type archive struct {
	files map[string]*zip.File
	left  int
}

func open(data []byte, ext string) (*archive, error) {
	if mainPart[ext] == "" {
		return nil, errors.New("unsupported office document")
	}
	if len(data) > MaxDocumentBytes {
		return nil, errors.New("office document exceeds 10 MiB")
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(z.File) > 4096 {
		return nil, errors.New("invalid office document package")
	}
	a := &archive{files: make(map[string]*zip.File, len(z.File)), left: maxXMLBytes}
	for _, f := range z.File {
		if _, duplicate := a.files[f.Name]; duplicate {
			return nil, errors.New("duplicate office document part")
		}
		a.files[f.Name] = f
	}
	if a.files[mainPart[ext]] == nil {
		return nil, errors.New("office document is missing its main part")
	}
	return a, nil
}

func Validate(data []byte, name string) error {
	_, err := open(data, extension(name))
	return err
}

func (a *archive) part(name string) ([]byte, error) {
	f := a.files[name]
	if f == nil {
		return nil, fmt.Errorf("missing office document part %q", name)
	}
	if f.UncompressedSize64 > uint64(a.left) {
		return nil, errors.New("office document XML exceeds the read limit")
	}
	r, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close() //nolint:errcheck // Read-only part.
	data, err := io.ReadAll(io.LimitReader(r, int64(a.left)+1))
	if err != nil {
		return nil, err
	}
	a.left -= len(data)
	if a.left < 0 {
		return nil, errors.New("office document XML exceeds the read limit")
	}
	return data, nil
}

type output struct {
	strings.Builder
	limit int
	err   error
}

func (o *output) add(value string) {
	if o.err != nil {
		return
	}
	if len(value) > o.limit-o.Len() {
		o.err = ErrTextTooLarge
		return
	}
	o.WriteString(value)
}

// Extract reads only the document parts needed for visible text. It never
// expands a package onto the filesystem or follows external relationships.
func Extract(data []byte, name string, limit int) (string, error) {
	ext := extension(name)
	a, err := open(data, ext)
	if err != nil {
		return "", err
	}
	main, err := a.part(mainPart[ext])
	if err != nil {
		return "", err
	}
	out := &output{limit: limit}
	switch ext {
	case ".pptx", ".xlsx":
		err = extractOrderedParts(a, ext, main, out)
	default:
		err = extractProse(main, out)
	}
	if err != nil {
		return "", err
	}
	if out.err != nil {
		return "", out.err
	}
	result := strings.TrimSpace(out.String())
	if result == "" {
		return "", errors.New("no readable text in this office document")
	}
	return result, nil
}

func attr(element xml.StartElement, space, name string) string {
	for _, a := range element.Attr {
		if a.Name.Local == name && (space == "" || a.Name.Space == space) {
			return a.Value
		}
	}
	return ""
}

func proseNamespace(ns string) bool {
	return strings.Contains(ns, "/"+wordNS+"/") || strings.Contains(ns, "/"+drawingNS+"/")
}

func extractProse(data []byte, out *output) error {
	dec := xml.NewDecoder(bytes.NewReader(data))
	paragraph := 0
	cellStart, value := 0, ""
	for out.err == nil {
		token, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		switch e := token.(type) {
		case xml.StartElement:
			ns, name := e.Name.Space, e.Name.Local
			switch {
			case proseNamespace(ns):
				switch name {
				case "t":
					var s string
					if err := dec.DecodeElement(&s, &e); err != nil {
						return err
					}
					out.add(s)
				case "tab":
					out.add("\t")
				case "br", "cr":
					out.add("\n")
				}
			case ns == odfText:
				switch name {
				case "p", "h":
					paragraph++
				case "s":
					n, _ := strconv.Atoi(attr(e, odfText, "c"))
					n = max(n, 1)
					if n > out.limit-out.Len() {
						return ErrTextTooLarge
					}
					out.add(strings.Repeat(" ", n))
				case "tab":
					out.add("\t")
				case "line-break":
					out.add("\n")
				}
			case (ns == odfTable && name == "table") || (ns == odfDraw && name == "page"):
				if label := attr(e, ns, "name"); label != "" {
					out.add(label + "\n")
				}
			case ns == odfTable && name == "table-cell":
				cellStart = out.Len()
				value = attr(e, odfOffice, "value")
				if value == "" {
					value = attr(e, odfOffice, "string-value")
				}
			}
		case xml.CharData:
			if paragraph > 0 {
				out.add(string(e))
			}
		case xml.EndElement:
			ns, name := e.Name.Space, e.Name.Local
			switch {
			case ns == odfText && (name == "p" || name == "h"):
				paragraph--
				out.add("\n")
			case proseNamespace(ns) && name == "p", ns == odfTable && name == "table-row":
				out.add("\n")
			case ns == odfTable && name == "table-cell":
				if out.Len() == cellStart {
					out.add(value)
				}
				out.add("\t")
			}
		}
	}
	return out.err
}
