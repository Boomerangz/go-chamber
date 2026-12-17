import { useEffect, useRef, useState } from 'react'
import { ThumbsDown, ThumbsUp, X } from 'lucide-react'
import { icon } from '../icon'
import type { FeedbackRating } from '../../lib/api'
import { useFeedbackStore } from '../../stores/feedback'
import { notify } from '../../stores/notices'

const MAX_NOTE_BYTES = 8192

interface Props {
  sessionId: string
  itemId?: string
  initialRating?: FeedbackRating
  initialNote?: string
  onClose: () => void
}

export default function FeedbackDialog({ sessionId, itemId, initialRating = '', initialNote = '', onClose }: Props) {
  const ref = useRef<HTMLDialogElement>(null)
  const [rating, setRating] = useState<FeedbackRating>(initialRating)
  const [note, setNote] = useState(initialNote)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const saveMessage = useFeedbackStore((s) => s.saveMessage)
  const saveSession = useFeedbackStore((s) => s.saveSession)
  const removeSession = useFeedbackStore((s) => s.removeSession)

  useEffect(() => {
    const el = ref.current
    if (!el || el.open) return
    el.showModal()
  }, [])

  const noteBytes = new TextEncoder().encode(note.trim()).length

  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (noteBytes > MAX_NOTE_BYTES) {
      setError(`Comment exceeds ${MAX_NOTE_BYTES} bytes`)
      return
    }
    if (itemId && rating !== 'up' && rating !== 'down') {
      setError('Select Like or Dislike')
      return
    }
    if (!itemId && rating === '' && note.trim() === '') {
      setError('Select a rating or enter a comment')
      return
    }
    setSaving(true)
    setError(null)
    try {
      if (itemId) {
        await saveMessage(sessionId, itemId, rating as 'up' | 'down', note)
      } else {
        await saveSession(sessionId, rating, note)
      }
      notify({ kind: 'info', text: 'Feedback saved' })
      onClose()
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to save feedback')
    } finally {
      setSaving(false)
    }
  }

  return (
    <dialog
      ref={ref}
      className="fork-dialog"
      aria-labelledby="feedback-dialog-title"
      onCancel={(e) => {
        e.preventDefault()
        onClose()
      }}
    >
      <form onSubmit={(e) => void submit(e)}>
        <header className="fork-dialog-head">
          <h3 id="feedback-dialog-title">{itemId ? 'Answer feedback' : 'Session feedback'}</h3>
          <button type="button" className="btn btn-ghost btn-icon" aria-label="Close" onClick={onClose}>
            <X {...icon(16)} />
          </button>
        </header>
        <div className="fork-dialog-body" style={{ display: 'flex', flexDirection: 'column', gap: '12px' }}>
          <div style={{ display: 'flex', gap: '8px' }}>
            <button
              type="button"
              className="btn btn-ghost"
              aria-pressed={rating === 'up'}
              onClick={() => setRating(!itemId && rating === 'up' ? '' : 'up')}
            >
              <ThumbsUp {...icon(14)} /> Like
            </button>
            <button
              type="button"
              className="btn btn-ghost"
              aria-pressed={rating === 'down'}
              onClick={() => setRating(!itemId && rating === 'down' ? '' : 'down')}
            >
              <ThumbsDown {...icon(14)} /> Dislike
            </button>
          </div>
          <label style={{ display: 'flex', flexDirection: 'column', gap: '4px' }}>
            <span>Comment (optional)</span>
            <textarea
              rows={3}
              value={note}
              onChange={(e) => setNote(e.target.value)}
              placeholder="Share what worked or what missed the mark…"
            />
            <span style={{ fontSize: '12px', color: noteBytes > MAX_NOTE_BYTES ? 'var(--bad)' : 'var(--ink-3)' }}>
              {noteBytes} / {MAX_NOTE_BYTES} bytes
            </span>
          </label>
          {error && <div role="alert" style={{ color: 'var(--bad)' }}>{error}</div>}
        </div>
        <footer className="fork-dialog-foot" style={{ display: 'flex', gap: '8px', justifyContent: 'flex-end', marginTop: '12px' }}>
          {!itemId && (initialRating || initialNote) && (
            <button
              type="button"
              className="btn btn-ghost"
              disabled={saving}
              onClick={() => {
                setSaving(true)
                setError(null)
                void removeSession(sessionId)
                  .then(() => {
                    notify({ kind: 'info', text: 'Feedback removed' })
                    onClose()
                  })
                  .catch((err: unknown) => setError(err instanceof Error ? err.message : 'Failed to remove feedback'))
                  .finally(() => setSaving(false))
              }}
            >
              Remove
            </button>
          )}
          <button type="button" className="btn btn-ghost" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="btn btn-act" disabled={saving}>
            {saving ? 'Saving…' : 'Save'}
          </button>
        </footer>
      </form>
    </dialog>
  )
}
