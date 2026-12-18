package nativecore

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type handoffOfficeFile struct {
	id     string
	marker string
	path   string
	name   string
}

func (h *NativeHandoffs) transferOffice(ctx context.Context, from, to domain.SessionID, item *domain.Item, assignment string) (string, string, error) {
	if h.copyOffice == nil || h.sessions.EventHistory() == nil || item.TurnID == "" {
		return assignment, "", nil
	}
	files := handoffOfficeFiles(h.sessions.EventHistory().History(from, 0), item, filepath.Join(h.officeDir, string(from)), assignment)
	if len(files) == 0 {
		return assignment, "", nil
	}
	ids := make([]string, 0, len(files))
	for _, file := range files {
		ids = append(ids, file.id)
	}
	copied, err := h.copyOffice(ctx, from, to, ids)
	if err != nil {
		return assignment, "", fmt.Errorf("copy Office originals for handoff: %w", err)
	}
	available := make(map[string]bool, len(copied))
	for _, id := range copied {
		available[id] = true
	}
	var markers []string
	var names []string
	for _, file := range files {
		if available[file.id] {
			markers = append(markers, file.marker)
			names = append(names, strconv.Quote(file.path), strconv.Quote(file.name), file.path, file.name, file.marker, file.name)
		}
	}
	if len(markers) == 0 {
		return assignment, "", nil
	}
	return strings.NewReplacer(names...).Replace(assignment), "\n\nOffice originals from the source chat:\n" + strings.Join(markers, "\n"), nil
}

// Find the user files that preceded this snapshot of the selected item. A
// document from another turn is relevant only if the assignment references it.
func handoffOfficeFiles(events []domain.Event, selected *domain.Item, dir, assignment string) []handoffOfficeFile {
	end := len(events) - 1
	for end >= 0 && (events[end].Item == nil || events[end].Item.ID != selected.ID) {
		end--
	}
	if end < 0 {
		return nil
	}
	referenced := make(map[string]bool)
	for _, id := range app.OfficeAttachmentIDs(assignment) {
		referenced[id] = true
	}
	var files []handoffOfficeFile
	seen := make(map[string]bool)
	var turn domain.TurnID
	for _, event := range events[:end] {
		if event.Type == domain.EventTurnStarted || event.Type == domain.EventTurnEnded {
			turn = ""
		}
		item := event.Item
		if item == nil || item.Kind != domain.ItemUserMessage {
			continue
		}
		if item.TurnID != "" {
			turn = item.TurnID
		}
		for _, marker := range app.OfficePromptMarkers(item.Text) {
			id, name, ok := app.ParseOfficeAttachmentMarker(marker)
			if !ok {
				continue
			}
			path := filepath.Join(dir, id)
			if seen[id] || (turn != selected.TurnID && !referenced[id] && !strings.Contains(assignment, path) && !strings.Contains(assignment, strconv.Quote(path))) {
				continue
			}
			seen[id] = true
			files = append(files, handoffOfficeFile{id: id, marker: marker, path: path, name: name})
		}
	}
	return files
}
