import { json, request } from './http'

export type FeedbackRating = '' | 'up' | 'down'

export interface FeedbackEntry {
  target: 'message' | 'session'
  itemId?: string
  rating?: FeedbackRating
  note?: string
  createdAt: string
  updatedAt: string
}

export interface FeedbackBundle {
  messages: FeedbackEntry[]
  session?: FeedbackEntry
}

export function getFeedback(id: string): Promise<FeedbackBundle> {
  return request<FeedbackBundle>(`/api/sessions/${encodeURIComponent(id)}/feedback`)
}

export function putMessageFeedback(id: string, itemId: string, rating: 'up' | 'down', note = ''): Promise<FeedbackEntry> {
  return request<FeedbackEntry>(`/api/sessions/${encodeURIComponent(id)}/feedback/messages/${encodeURIComponent(itemId)}`, {
    ...json({ rating, note }),
    method: 'PUT',
  })
}

export function deleteMessageFeedback(id: string, itemId: string): Promise<void> {
  return request<void>(`/api/sessions/${encodeURIComponent(id)}/feedback/messages/${encodeURIComponent(itemId)}`, {
    method: 'DELETE',
  })
}

export function putSessionFeedback(id: string, rating: FeedbackRating, note = ''): Promise<FeedbackEntry> {
  return request<FeedbackEntry>(`/api/sessions/${encodeURIComponent(id)}/feedback`, {
    ...json({ rating, note }),
    method: 'PUT',
  })
}

export function deleteSessionFeedback(id: string): Promise<void> {
  return request<void>(`/api/sessions/${encodeURIComponent(id)}/feedback`, {
    method: 'DELETE',
  })
}

