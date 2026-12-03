import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, it, vi } from 'vitest'
import type { Session } from '../../lib/api'
import { clearDraft, loadDraft } from '../../stores/drafts'
import { resetStore, useSessionStore } from '../../stores/session'
import NewSessionDialog from './NewSessionDialog'

it('opens the created chat with the first message retained when delivery fails', async () => {
  resetStore()
  localStorage.clear()
  const chat: Session = { id: 'new-chat', agent: 'native', cwd: '/data/chats/new-chat', status: 'detached', chatWorkspace: 'new-chat' }
  const original = useSessionStore.getState()
  const createChat = vi.fn(async (prepare?: (session: Session) => void) => {
    prepare?.(chat)
    useSessionStore.setState({ sessions: [chat], activeId: chat.id })
    return true
  })
  const send = vi.fn().mockResolvedValue(false)
  const close = vi.fn()
  useSessionStore.setState({ createChat, send })
  try {
    render(<NewSessionDialog onClose={close} />)
    await userEvent.type(screen.getByLabelText('First message'), 'Keep this message')
    await userEvent.click(screen.getByRole('radio', { name: 'Chats' }))
    expect(createChat).not.toHaveBeenCalled()
    await userEvent.click(screen.getByRole('button', { name: 'Send and start' }))
    await waitFor(() => expect(close).toHaveBeenCalledOnce())
    expect(createChat).toHaveBeenCalledOnce()
    expect(send).toHaveBeenCalledWith('Keep this message')
    expect(loadDraft(chat.id)).toBe('Keep this message')
  } finally {
    useSessionStore.setState({ createChat: original.createChat, send: original.send })
    clearDraft(chat.id)
  }
})
