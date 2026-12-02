import { useCallback } from 'react'
import { create } from 'zustand'

// Half-filled answers to agent requests (a chosen option, typed text, a deny
// reason), kept per request for the life of the page: switching sessions
// unmounts a request's card, but coming back finds the answer as it was.

type Fields = Record<string, unknown>

const useAnswers = create<{ drafts: Record<string, Fields> }>(() => ({ drafts: {} }))

// answerKey names a request: its id is unique only within its session.
export const answerKey = (r: { sessionId: string; id: string }) => `${r.sessionId}/${r.id}`

// useAnswerDraft is useState for one field of a request's answer.
export function useAnswerDraft<T>(key: string, field: string, initial: T): [T, (next: T | ((prev: T) => T)) => void] {
  const stored = useAnswers((s) => s.drafts[key]?.[field]) as T | undefined
  const value = stored === undefined ? initial : stored
  const set = useCallback(
    (next: T | ((prev: T) => T)) => {
      const drafts = useAnswers.getState().drafts
      const before = drafts[key]?.[field] as T | undefined
      const prev = before === undefined ? initial : before
      const v = typeof next === 'function' ? (next as (prev: T) => T)(prev) : next
      useAnswers.setState({ drafts: { ...drafts, [key]: { ...drafts[key], [field]: v } } })
    },
    // initial is a fresh literal each render; only its value at the first
    // write matters.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [key, field],
  )
  return [value, set]
}

// forgetAnswer drops a resolved request's answer.
export function forgetAnswer(key: string): void {
  const drafts = useAnswers.getState().drafts
  if (!(key in drafts)) return
  const { [key]: _, ...rest } = drafts
  useAnswers.setState({ drafts: rest })
}

// forgetSessionAnswers drops the answers of a removed session's requests.
export function forgetSessionAnswers(sessionId: string): void {
  const drafts = useAnswers.getState().drafts
  const prefix = `${sessionId}/`
  const rest = Object.fromEntries(Object.entries(drafts).filter(([key]) => !key.startsWith(prefix)))
  if (Object.keys(rest).length !== Object.keys(drafts).length) useAnswers.setState({ drafts: rest })
}

// resetAnswers empties the store; used by tests.
export function resetAnswers(): void {
  useAnswers.setState({ drafts: {} })
}
