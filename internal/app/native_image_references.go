package app

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

var nativeImageMarker = regexp.MustCompile(`@image\(([0-9a-f]{32}\.(?:png|jpg|gif|webp)),("(?:[^"\\\r\n]|\\.)*")\)`)

// Images travel through the provider's multimodal input. The text names
// their positions so the model can relate each part to the words around it.
// NativeImageReferences replaces @image(...) markers in text with readable labels.
func NativeImageReferences(text string, images []Image) string {
	return nativeImageReferences(text, images)
}

func nativeImageReferences(text string, images []Image) string {
	if !strings.Contains(text, "@image(") {
		return text
	}
	positions := make(map[string]int, len(images))
	for i, image := range images {
		if positions[image.ID] == 0 {
			positions[image.ID] = i + 1
		}
	}
	return nativeImageMarker.ReplaceAllStringFunc(text, func(marker string) string {
		match := nativeImageMarker.FindStringSubmatch(marker)
		var label string
		if json.Unmarshal([]byte(match[2]), &label) != nil {
			return marker
		}
		label = strings.Join(strings.Fields(label), " ")
		if index, ok := positions[match[1]]; ok {
			return fmt.Sprintf("[Image %d: %s]", index, label)
		}
		return "[Image unavailable: " + label + "]"
	})
}
