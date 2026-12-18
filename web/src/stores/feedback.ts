import { create } from 'zustand'
import {
  deleteMessageFeedback,
  deleteSessionFeedback,
  getFeedback,
  putMessageFeedback,
  putSessionFeedback,
  type FeedbackEntry,
  type FeedbackRating,
} from '../lib/api'

interface SessionFeedbackState {
  messages: Record<string, FeedbackEntry>
  session?: FeedbackEntry
  loading: boolean
  error?: string
}

interface FeedbackStore {
  bySession: Record<string, SessionFeedbackState>
  load: (sessionId: string) => Promise<void>
  saveMessage: (sessionId: string, itemId: string, rating: 'up' | 'down', note?: string) => Promise<FeedbackEntry>
  removeMessage: (sessionId: string, itemId: string) => Promise<void>
  saveSession: (sessionId: string, rating: FeedbackRating, note?: string) => Promise<FeedbackEntry>
  removeSession: (sessionId: string) => Promise<void>
}

export const useFeedbackStore = create<FeedbackStore>((set) => ({
  bySession: {},

  load: async (sessionId) => {
    set((s) => ({
      bySession: {
        ...s.bySession,
        [sessionId]: { messages: s.bySession[sessionId]?.messages ?? {}, session: s.bySession[sessionId]?.session, loading: true },
      },
    }))
    try {
      const bundle = await getFeedback(sessionId)
      const map: Record<string, FeedbackEntry> = {}
      for (const m of Array.isArray(bundle?.messages) ? bundle.messages : []) {
        if (m.itemId) map[m.itemId] = m
      }
      set((s) => ({
        bySession: {
          ...s.bySession,
          [sessionId]: { messages: map, session: bundle.session, loading: false },
        },
      }))
    } catch (err) {
      set((s) => ({
        bySession: {
          ...s.bySession,
          [sessionId]: {
            messages: s.bySession[sessionId]?.messages ?? {},
            session: s.bySession[sessionId]?.session,
            loading: false,
            error: err instanceof Error ? err.message : 'Failed to load feedback',
          },
        },
      }))
    }
  },

  saveMessage: async (sessionId, itemId, rating, note = '') => {
    const entry = await putMessageFeedback(sessionId, itemId, rating, note)
    set((s) => {
      const cur = s.bySession[sessionId] ?? { messages: {}, loading: false }
      return {
        bySession: {
          ...s.bySession,
          [sessionId]: {
            ...cur,
            messages: { ...cur.messages, [itemId]: entry },
          },
        },
      }
    })
    return entry
  },

  removeMessage: async (sessionId, itemId) => {
    await deleteMessageFeedback(sessionId, itemId)
    set((s) => {
      const cur = s.bySession[sessionId] ?? { messages: {}, loading: false }
      const next = { ...cur.messages }
      delete next[itemId]
      return {
        bySession: {
          ...s.bySession,
          [sessionId]: { ...cur, messages: next },
        },
      }
    })
  },

  saveSession: async (sessionId, rating, note = '') => {
    const entry = await putSessionFeedback(sessionId, rating, note)
    set((s) => {
      const cur = s.bySession[sessionId] ?? { messages: {}, loading: false }
      return {
        bySession: {
          ...s.bySession,
          [sessionId]: { ...cur, session: entry },
        },
      }
    })
    return entry
  },

  removeSession: async (sessionId) => {
    await deleteSessionFeedback(sessionId)
    set((s) => {
      const cur = s.bySession[sessionId] ?? { messages: {}, loading: false }
      return {
        bySession: {
          ...s.bySession,
          [sessionId]: { ...cur, session: undefined },
        },
      }
    })
  },
}))
