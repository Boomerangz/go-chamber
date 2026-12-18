package multirun

import (
	"errors"
	"fmt"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

// A launched member has its own prompt files and can supply them even if
// the original session no longer exists.
func promptAttachmentSources(group MultiRun, preferred, destination domain.SessionID) []domain.SessionID {
	var sources []domain.SessionID
	if preferred != "" && preferred != destination {
		sources = append(sources, preferred)
	}
	for _, member := range group.Runs {
		if member.Status == "launched" && member.SessionID != "" && member.SessionID != preferred && member.SessionID != destination {
			sources = append(sources, member.SessionID)
		}
	}
	return sources
}

func (s *MultiRuns) copyMultiRunOffice(group MultiRun, destination domain.SessionID, prompt string) error {
	ids := app.OfficeAttachmentIDs(prompt)
	if len(ids) == 0 {
		return nil
	}
	if s.office == nil {
		return errors.New("copying original Office documents is unavailable")
	}
	sources := promptAttachmentSources(group, group.OfficeSource, destination)
	if len(sources) == 0 {
		return errors.New("no comparison session can supply the Office documents")
	}
	var copyErr error
	for _, source := range sources {
		if err := s.office.CopyOfficeAttachments(s.ctx, source, destination, ids); err != nil {
			copyErr = errors.Join(copyErr, err)
			continue
		}
		return nil
	}
	return fmt.Errorf("copy original Office documents: %w", copyErr)
}

func (s *MultiRuns) sendMultiRunPrompt(group MultiRun, destination domain.SessionID, prompt string) error {
	if err := s.copyMultiRunOffice(group, destination, prompt); err != nil {
		return err
	}
	if len(group.PromptImages) == 0 {
		return s.sessions.SendMessage(s.ctx, destination, prompt)
	}
	if s.images == nil {
		return errors.New("copying prompt attachments is unavailable")
	}
	sources := promptAttachmentSources(group, group.ImageSource, destination)
	if len(sources) == 0 {
		return errors.New("no comparison session can supply the prompt images")
	}
	var copyErr error
	for _, source := range sources {
		images, err := s.images.CopyImages(s.ctx, source, destination, group.PromptImages)
		if err == nil {
			return s.sessions.SendInput(s.ctx, destination, prompt, images)
		}
		copyErr = errors.Join(copyErr, err)
	}
	return fmt.Errorf("copy original prompt images: %w", copyErr)
}
