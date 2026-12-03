package office

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"
)

type relationship struct {
	ID         string `xml:"Id,attr"`
	Target     string `xml:"Target,attr"`
	TargetMode string `xml:"TargetMode,attr"`
}

func extractOrderedParts(a *archive, ext string, main []byte, out *output) error {
	part := mainPart[ext]
	rels, err := a.part(path.Join(path.Dir(part), "_rels", path.Base(part)+".rels"))
	if err != nil {
		return err
	}
	var links struct {
		Items []relationship `xml:"Relationship"`
	}
	if err := xml.Unmarshal(rels, &links); err != nil {
		return err
	}
	targets := make(map[string]string, len(links.Items))
	for _, link := range links.Items {
		if link.TargetMode == "External" || strings.ContainsAny(link.Target, ":\\") {
			continue
		}
		target := link.Target
		if !strings.HasPrefix(target, "/") {
			target = path.Join(path.Dir(part), target)
		}
		target = strings.TrimPrefix(path.Clean(target), "/")
		if a.files[target] != nil && strings.HasPrefix(target, path.Dir(part)+"/") {
			targets[link.ID] = target
		}
	}
	var shared []richText
	if ext == ".xlsx" && a.files["xl/sharedStrings.xml"] != nil {
		data, err := a.part("xl/sharedStrings.xml")
		if err != nil {
			return err
		}
		var table struct {
			Items []richText `xml:"si"`
		}
		if err := xml.Unmarshal(data, &table); err != nil {
			return err
		}
		shared = table.Items
	}
	dec := xml.NewDecoder(bytes.NewReader(main))
	index := 0
	for out.err == nil {
		token, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		start, ok := token.(xml.StartElement)
		if !ok || (ext == ".pptx" && start.Name.Local != "sldId") || (ext == ".xlsx" && start.Name.Local != "sheet") {
			continue
		}
		id := ""
		for _, a := range start.Attr {
			if a.Name.Local == "id" && strings.HasSuffix(a.Name.Space, "/relationships") {
				id = a.Value
			}
		}
		target := targets[id]
		if target == "" {
			return errors.New("office document references an unavailable part")
		}
		data, err := a.part(target)
		if err != nil {
			return err
		}
		index++
		if ext == ".pptx" {
			out.add(fmt.Sprintf("Slide %d\n", index))
			err = extractProse(data, out)
		} else {
			out.add("Sheet: " + attr(start, "", "name") + "\n")
			err = extractSheet(data, shared, out)
		}
		if err != nil {
			return err
		}
		out.add("\n")
	}
	return out.err
}

type richText struct {
	Text string `xml:"t"`
	Runs []struct {
		Text string `xml:"t"`
	} `xml:"r"`
}

func (t richText) value() string {
	var out strings.Builder
	out.WriteString(t.Text)
	for _, r := range t.Runs {
		out.WriteString(r.Text)
	}
	return out.String()
}

func extractSheet(data []byte, shared []richText, out *output) error {
	dec := xml.NewDecoder(bytes.NewReader(data))
	for out.err == nil {
		token, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		start, ok := token.(xml.StartElement)
		if !ok || start.Name.Local != "c" {
			continue
		}
		var cell struct {
			Address string   `xml:"r,attr"`
			Type    string   `xml:"t,attr"`
			Value   string   `xml:"v"`
			Inline  richText `xml:"is"`
		}
		if err := dec.DecodeElement(&cell, &start); err != nil {
			return err
		}
		value := cell.Value
		switch cell.Type {
		case "inlineStr":
			value = cell.Inline.value()
		case "s":
			i, err := strconv.Atoi(value)
			if err != nil || i < 0 || i >= len(shared) {
				return errors.New("invalid shared string index")
			}
			value = shared[i].value()
		}
		if value != "" {
			out.add(cell.Address + ": " + value + "\n")
		}
	}
	return out.err
}
