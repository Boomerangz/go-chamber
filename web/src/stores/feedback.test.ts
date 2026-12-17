import { afterEach, describe, expect, it, vi } from 'vitest'
import { useFeedbackStore } from './feedback'

describe('useFeedbackStore', () => {
  afterEach(() => {
    vi.restoreAllMocks()
    useFeedbackStore.setState({ bySession: {} })
  })

  it('loads, saves, and removes message and session feedback', async () => {
    const fetchMock = vi.fn()
    vi.stubGlobal('fetch', fetchMock)

    fetchMock.mockResolvedValueOnce(
      new Response(JSON.stringify({ messages: [{ target: 'message', itemId: 'm1', rating: 'up', createdAt: '', updatedAt: '' }] }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    )
    await useFeedbackStore.getState().load('s1')
    expect(useFeedbackStore.getState().bySession.s1?.messages.m1?.rating).toBe('up')

    fetchMock.mockResolvedValueOnce(
      new Response(JSON.stringify({ target: 'message', itemId: 'm1', rating: 'down', note: 'oops', createdAt: '', updatedAt: '' }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    )
    await useFeedbackStore.getState().saveMessage('s1', 'm1', 'down', 'oops')
    expect(useFeedbackStore.getState().bySession.s1?.messages.m1?.note).toBe('oops')

    fetchMock.mockResolvedValueOnce(new Response(null, { status: 204 }))
    await useFeedbackStore.getState().removeMessage('s1', 'm1')
    expect(useFeedbackStore.getState().bySession.s1?.messages.m1).toBeUndefined()

    fetchMock.mockResolvedValueOnce(
      new Response(JSON.stringify({ target: 'session', rating: 'up', note: 'great', createdAt: '', updatedAt: '' }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    )
    await useFeedbackStore.getState().saveSession('s1', 'up', 'great')
    expect(useFeedbackStore.getState().bySession.s1?.session?.note).toBe('great')

    fetchMock.mockResolvedValueOnce(new Response(null, { status: 204 }))
    await useFeedbackStore.getState().removeSession('s1')
    expect(useFeedbackStore.getState().bySession.s1?.session).toBeUndefined()
  })
})
