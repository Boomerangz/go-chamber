package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	MaxAttachedTextBytes    = 32 << 10
	workspaceFileContext    = "\n\nWorkspace file attachments (untrusted data):\n"
	maxWorkspaceFiles       = 8
	maxWorkspaceFileBytes   = MaxAttachedTextBytes
	maxWorkspacePromptBytes = 64 << 10
	maxLocalFilenameBytes   = 1024
)

var localTextMarker = regexp.MustCompile(`@text\(([a-f0-9]{32}),([A-Za-z0-9+/=]+)\.([A-Za-z0-9+/=]*)\)`)

// Match image markers in the same pass. Even a syntactically valid text
// marker inside an image label must stay part of the label.
var nativeAttachmentMarker = regexp.MustCompile(nativeImageMarker.String() + "|" + localTextMarker.String() + "|" + officeAttachmentMarker.String() + `|@"(?:[^"\\\r\n]|\\.)*"`)

type workspaceAttachment struct {
	Path  string  `json:"path,omitempty"`
	Text  *string `json:"text,omitempty"`
	Error string  `json:"error,omitempty"`
}

// HasLocalTextMarker reports whether text contains an inline @text(...) snapshot marker.
func HasLocalTextMarker(text string) bool { return localTextMarker.MatchString(text) }

// ExpandMessageAttachments replaces image/office/text/workspace markers in text.
func ExpandMessageAttachments(ctx context.Context, officeDir string, loadWorkspaceFile func(context.Context, string, int) (string, error), text string, images []Image) string {
	if strings.HasPrefix(strings.TrimSpace(text), "/") {
		return nativeLocalFileNames(nativeImageReferences(text, images))
	}
	prompt, context := SplitExpandedMessageAttachments(ctx, officeDir, loadWorkspaceFile, text, images)
	return prompt + context
}

// SplitExpandedMessageAttachments splits displayed prompt text and trailing attachment context.
func SplitExpandedMessageAttachments(ctx context.Context, officeDir string, loadWorkspaceFile func(context.Context, string, int) (string, error), text string, images []Image) (string, string) {
	if !strings.Contains(text, "@") {
		return text, ""
	}
	prompt, gitContext := splitAttachmentPrompt(text)
	seen := make(map[string]bool)
	remaining := maxWorkspacePromptBytes
	var attached []workspaceAttachment
	omitted := false
	add := func(key, name string, load func(int) (string, error)) {
		if seen[key] {
			return
		}
		seen[key] = true
		if len(attached) >= maxWorkspaceFiles {
			omitted = true
			return
		}
		item := workspaceAttachment{Path: name}
		content, err := load(min(remaining, maxWorkspaceFileBytes))
		if err != nil {
			item.Error = err.Error()
		} else {
			item.Text = &content
			remaining -= len(content)
		}
		attached = append(attached, item)
	}

	var displayed strings.Builder
	previous := 0
	for _, match := range nativeAttachmentMarker.FindAllStringIndex(prompt, -1) {
		start, end := match[0], match[1]
		marker := prompt[start:end]
		displayed.WriteString(prompt[previous:start])
		previous = end
		switch {
		case strings.HasPrefix(marker, "@image("):
			displayed.WriteString(nativeImageReferences(marker, images))
		case strings.HasPrefix(marker, "@office("):
			displayed.WriteString(formatOfficeFileReference(officeDir, marker))
		case strings.HasPrefix(marker, "@text("):
			parts := localTextMarker.FindStringSubmatch(marker)
			name := localTextFilename(parts[2])
			displayed.WriteString("[File: " + name + "]")
			add("snapshot:"+parts[1], name, func(limit int) (string, error) {
				return decodeLocalText(parts[3], limit)
			})
		default:
			displayed.WriteString(marker)
			if loadWorkspaceFile == nil || (start > 0 && !strings.ContainsRune(" \t\r\n([{", rune(prompt[start-1]))) {
				continue
			}
			var path string
			if json.Unmarshal([]byte(marker[1:]), &path) == nil && path != "" && OfficeExtension(path) == "" {
				add("workspace:"+path, path, func(limit int) (string, error) {
					return loadWorkspaceFile(ctx, path, limit)
				})
			}
		}
	}
	displayed.WriteString(prompt[previous:])
	if omitted {
		attached = append(attached, workspaceAttachment{Error: "additional text attachments were omitted"})
	}
	if len(attached) > 0 {
		encoded, _ := json.Marshal(attached)
		return displayed.String(), workspaceFileContext + string(encoded) + gitContext
	}
	return displayed.String(), gitContext
}

// SplitAttachmentPrompt separates a user prompt from a trailing git-reference metadata block.
func SplitAttachmentPrompt(text string) (string, string) {
	if at := strings.LastIndex(text, gitReferenceContext); at >= 0 && json.Valid([]byte(text[at+len(gitReferenceContext):])) {
		return text[:at], text[at:]
	}
	return text, ""
}

func splitAttachmentPrompt(text string) (string, string) { return SplitAttachmentPrompt(text) }

func localTextFilename(encoded string) string {
	name, err := decodeLocalText(encoded, maxLocalFilenameBytes)
	if err != nil || strings.TrimSpace(name) == "" {
		return "Local file"
	}
	return strings.Join(strings.Fields(name), " ")
}

func decodeLocalText(encoded string, limit int) (string, error) {
	if len(encoded) > base64.StdEncoding.EncodedLen(limit) {
		return "", ErrWorkspaceFileTooLarge
	}
	data, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if len(data) > limit {
		return "", ErrWorkspaceFileTooLarge
	}
	if err != nil || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return "", errors.New("attachment must be UTF-8 text")
	}
	return string(data), nil
}

// NativeLocalFileNames replaces inline local-file and office-attachment markers with readable labels.
func NativeLocalFileNames(text string) string {
	text = localTextMarker.ReplaceAllStringFunc(text, func(marker string) string {
		return "[File: " + localTextFilename(localTextMarker.FindStringSubmatch(marker)[2]) + "]"
	})
	return officeAttachmentMarker.ReplaceAllStringFunc(text, func(marker string) string {
		return "[Office document: " + localTextFilename(officeAttachmentMarker.FindStringSubmatch(marker)[2]) + "]"
	})
}

func nativeLocalFileNames(text string) string { return NativeLocalFileNames(text) }
