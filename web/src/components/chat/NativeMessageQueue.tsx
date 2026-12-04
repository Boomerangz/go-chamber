import WorkflowDetails from './WorkflowDetails'
import { useLayoutEffect, useRef, useState } from 'react'
import { takeQueuedMessage, type QueuedMessage } from '../../lib/api'
import { splitGitReferences } from '../../lib/git-references'
import { inlineAttachmentNames } from '../../lib/inline-attachments'
import { fail } from '../../stores/notices'

export default function NativeMessageQueue({ compact, sessionId, messages, onEdit, focusComposer, refresh }: {
  compact: boolean
  sessionId: string
  messages: QueuedMessage[]
  onEdit: (message: QueuedMessage) => void
  focusComposer: () => void
  refresh: () => void
}) {
  const [taking, setTaking] = useState('')
  const list = useRef<HTMLOListElement>(null)
  const removed = useRef<{ id: string; index: number } | null>(null)
  useLayoutEffect(() => {
    const row = removed.current
    if (!row || taking || messages.some(message => message.id === row.id)) return
    removed.current = null
    if (document.activeElement !== document.body) return
    const buttons = list.current?.querySelectorAll<HTMLButtonElement>('.queue-remove')
    const next = buttons?.[Math.min(row.index, buttons.length - 1)]
    if (next?.getClientRects().length) next.focus()
    else focusComposer()
  }, [messages, taking, focusComposer])
  if (!messages.length) return null

  const take = async (key: string, edit: boolean) => {
    setTaking(key)
    try {
      const message = await takeQueuedMessage(sessionId, key)
      if (edit) {
        list.current?.closest<HTMLElement>(':popover-open')?.hidePopover()
        onEdit(message)
      } else {
        removed.current = { id: key, index: messages.findIndex(message => message.id === key) }
      }
    } catch (err) {
      fail(edit ? "Couldn't edit queued message" : "Couldn't remove queued message", err, sessionId)
    } finally {
      refresh()
      setTaking('')
    }
  }

  return <section className="native-message-queue" aria-label="Queued messages">
    <WorkflowDetails compact={compact} label={`Queued messages (${messages.length})`}>
      {!compact && <h3>Queued messages</h3>}
      <ol ref={list}>
        {messages.map((message) => <li key={message.id}>
          <span className="queued-message-text">{inlineAttachmentNames(splitGitReferences(message.text || '').text) || 'Image message'}</span>
          {message.images?.length ? <span>{message.images.length} {message.images.length === 1 ? 'image' : 'images'}</span> : null}
          {message.state === 'sending' ? <span>Sending…</span> : <div className="queue-message-actions">
            <button type="button" className="btn btn-ghost btn-xs" disabled={taking !== ''} onClick={() => void take(message.id, true)}>Edit</button>
            <button type="button" className="btn btn-ghost btn-xs queue-remove" disabled={taking !== ''} onClick={() => void take(message.id, false)}>Remove</button>
          </div>}
          {message.error && <p role="alert">{message.error}</p>}
        </li>)}
      </ol>
    </WorkflowDetails>
  </section>
}
