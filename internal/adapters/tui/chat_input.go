package tui

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/charmbracelet/bubbles/textarea"
	"github.com/igorzygin/dsx/internal/domain"
)

type chatKey struct {
	server string
	id     domain.SessionID
}

type chatDraft struct {
	composer      textarea.Model
	promptHistory []string
	historyIdx    int
	historyDraft  string
	sending       bool
	sendErr       error
}

type sendResultMsg struct {
	key  chatKey
	text string
	err  error
}

func newChatDraft() *chatDraft {
	ta := textarea.New()
	ta.Placeholder = "Ask anything…  @ files  / commands"
	ta.Prompt = "› "
	ta.CharLimit = 32000
	ta.ShowLineNumbers = false
	ta.Focus()
	return &chatDraft{composer: ta, historyIdx: -1}
}

func (m *Model) activateDraft(id domain.SessionID) {
	m.draftKey = chatKey{server: m.profile.Name, id: id}
	draft := m.drafts[m.draftKey]
	if draft == nil {
		draft = newChatDraft()
		m.drafts[m.draftKey] = draft
	}
	m.chatDraft = draft
	m.compActive = false
	m.compItems = nil
}

func (m *Model) finishSend(msg sendResultMsg) {
	draft := m.drafts[msg.key]
	if draft == nil {
		return
	}
	draft.sending = false
	draft.sendErr = msg.err
	if msg.err == nil {
		draft.resetComposer()
		if h := draft.promptHistory; len(h) == 0 || h[len(h)-1] != msg.text {
			draft.promptHistory = append(draft.promptHistory, msg.text)
			if len(draft.promptHistory) > 100 {
				draft.promptHistory = draft.promptHistory[len(draft.promptHistory)-100:]
			}
		}
	}
	if msg.key == m.draftKey && m.screen == screenChat {
		m.syncChatLayout()
	}
}

func (d *chatDraft) resetComposer() {
	d.composer.Reset()
	d.historyIdx = -1
	d.historyDraft = ""
}

func shortSendError(err error) string {
	var request *url.Error
	if errors.As(err, &request) {
		err = request.Err
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timed out"
	}
	return strings.Join(strings.Fields(err.Error()), " ")
}
