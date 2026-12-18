package app

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/igorzygin/go-chamber/internal/domain"
)

const officeSuffix = `\.(?:docx|xlsx|pptx|odt|ods|odp)`

var officeExtension = regexp.MustCompile(officeSuffix + "$")
var officeAttachmentID = regexp.MustCompile(`^[a-f0-9]{32}` + officeSuffix + "$")
var officeAttachmentMarker = regexp.MustCompile(`@office\(([a-f0-9]{32}` + officeSuffix + `),([A-Za-z0-9+/=]+)\)`)

func OfficeExtension(name string) string     { return officeExtension.FindString(strings.ToLower(name)) }
func ValidOfficeAttachmentID(id string) bool { return officeAttachmentID.MatchString(id) }

// OfficeAttachmentIDs extracts unique office attachment IDs from a user message text.
func OfficeAttachmentIDs(text string) []string { return officeAttachmentIDs(text) }

func officeAttachmentIDs(text string) []string {
	markers := officePromptMarkers(text)
	ids := make([]string, 0, len(markers))
	for _, marker := range markers {
		ids = append(ids, officeAttachmentMarker.FindStringSubmatch(marker)[1])
	}
	return ids
}

// OfficeIDsInUserItems returns deduplicated office attachment IDs referenced by user messages.
func OfficeIDsInUserItems(items []domain.Item) []string { return officeIDsInUserItems(items) }

func officeIDsInUserItems(items []domain.Item) []string {
	var ids []string
	for _, item := range items {
		if item.Kind == domain.ItemUserMessage {
			ids = append(ids, officeAttachmentIDs(item.Text)...)
		}
	}
	return ids
}

func officePromptMarkers(text string) []string {
	if !strings.Contains(text, "@office(") {
		return nil
	}
	prompt, _ := splitAttachmentPrompt(text)
	seen := make(map[string]bool)
	var markers []string
	for _, marker := range nativeAttachmentMarker.FindAllString(prompt, -1) {
		if !strings.HasPrefix(marker, "@office(") {
			continue
		}
		id := officeAttachmentMarker.FindStringSubmatch(marker)[1]
		if !seen[id] {
			seen[id] = true
			markers = append(markers, marker)
		}
	}
	return markers
}

// formatOfficeFileReference expands an @office(...) marker into a model-readable file reference.
func formatOfficeFileReference(officeDir, marker string) string {
	fields := officeAttachmentMarker.FindStringSubmatch(marker)
	name := localTextFilename(fields[2])
	if officeDir == "" {
		return "[Office document unavailable: " + name + "]"
	}
	p := filepath.Join(officeDir, fields[1])
	return fmt.Sprintf("[Office document: %s. Use read on %q.]", name, p)
}

// HasOfficeAttachmentMarker reports whether text contains an inline @office(...) marker.
func HasOfficeAttachmentMarker(text string) bool { return officeAttachmentMarker.MatchString(text) }

// OfficePromptMarkers returns deduplicated @office(...) markers in text.
func OfficePromptMarkers(text string) []string { return officePromptMarkers(text) }

// ParseOfficeAttachmentMarker extracts attachment id and decoded filename from an @office(...) marker.
func ParseOfficeAttachmentMarker(marker string) (id, name string, ok bool) {
	fields := officeAttachmentMarker.FindStringSubmatch(marker)
	if len(fields) < 3 {
		return "", "", false
	}
	return fields[1], localTextFilename(fields[2]), true
}
