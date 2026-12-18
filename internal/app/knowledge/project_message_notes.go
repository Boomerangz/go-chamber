package knowledge

import (
	"context"
	"errors"
	"strings"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

var ErrProjectNoteMessage = errors.New("choose a finished text message from a Native session in a project")

func (k *ProjectKnowledge) WithMessageSources(messages app.HandoffSourceReader) *ProjectKnowledge {
	k.messages = messages
	return k
}

func (k *ProjectKnowledge) SaveMessageNote(ctx context.Context, sessionID domain.SessionID, itemID domain.ItemID) (domain.ProjectEntry, ProjectKnowledgeScope, error) {
	if k.sessions == nil || k.messages == nil {
		return domain.ProjectEntry{}, ProjectKnowledgeScope{}, ErrProjectNoteMessage
	}
	session, err := k.sessions.Get(ctx, sessionID)
	if err != nil {
		return domain.ProjectEntry{}, ProjectKnowledgeScope{}, err
	}
	if session.Agent != domain.AgentNative || session.ChatWorkspace != "" {
		return domain.ProjectEntry{}, ProjectKnowledgeScope{}, ErrProjectNoteMessage
	}
	folder := session.Cwd
	if session.Worktree != nil {
		folder = session.Worktree.Repo
	}
	scope, err := k.Resolve(ctx, folder)
	if err != nil {
		return domain.ProjectEntry{}, scope, err
	}
	item, err := k.messages.HandoffItem(ctx, sessionID, itemID)
	if err != nil {
		return domain.ProjectEntry{}, scope, err
	}
	if item == nil || item.ParentItemID != "" || item.Status != domain.ItemCompleted ||
		(item.Kind != domain.ItemAssistantMessage && item.Kind != domain.ItemUserMessage) || strings.TrimSpace(item.Text) == "" {
		return domain.ProjectEntry{}, scope, ErrProjectNoteMessage
	}
	body := item.Text
	if item.Kind == domain.ItemUserMessage {
		body, _ = app.SplitAttachmentPrompt(body)
		body = app.NativeLocalFileNames(body)
	}
	if strings.TrimSpace(body) == "" {
		return domain.ProjectEntry{}, scope, ErrProjectNoteMessage
	}
	firstLine, _, _ := strings.Cut(strings.TrimSpace(body), "\n")
	if heading, content, ok := strings.Cut(firstLine, " "); ok && len(heading) <= 6 && strings.Trim(heading, "#") == "" {
		firstLine = content
	}
	title := []rune(strings.TrimSpace(firstLine))
	saved, err := k.Save(ctx, scope, domain.ProjectEntry{
		Kind: domain.ProjectNote, Title: string(title[:min(len(title), 120)]), Body: body,
		Source: &domain.MessageSource{SessionID: sessionID, ItemID: itemID},
	}, false)
	return saved, scope, err
}
