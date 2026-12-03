import { useState } from 'react'
import { takeQueuedMessage, type QueuedMessage } from '../../lib/api'
import { splitGitReferences } from '../../lib/git-references'
import { inlineAttachmentNames } from '../../lib/inline-attachments'
import { fail } from '../../stores/notices'

export default function NativeMessageQueue({ sessionId, messages, onEdit, refresh }: {
  sessionId: string
  messages: QueuedMessage[]
  onEdit: (message: QueuedMessage) => void
  refresh: () => void
}) {
  const [taking, setTaking] = useState('')
  if (!messages.length) return null

  const take = async (key: string, edit: boolean) => {
    setTaking(key)
    try {
      const message = await takeQueuedMessage(sessionId, key)
      if (edit) onEdit(message)
    } catch (err) {
      fail(edit ? "Couldn't edit queued message" : "Couldn't remove queued message", err, sessionId)
    } finally {
      refresh()
      setTaking('')
    }
  }

  return <section className="native-message-queue" aria-label="Queued messages">
    <h3>Queued messages</h3>
    <ol>
      {messages.map((message) => <li key={message.id}>
        <span className="queued-message-text">{inlineAttachmentNames(splitGitReferences(message.text || '').text) || 'Image message'}</span>
        {message.images?.length ? <span>{message.images.length} {message.images.length === 1 ? 'image' : 'images'}</span> : null}
        {message.state === 'sending' ? <span>Sending…</span> : <div className="queue-message-actions">
          <button type="button" className="btn btn-ghost btn-xs" disabled={taking !== ''} onClick={() => void take(message.id, true)}>Edit</button>
          <button type="button" className="btn btn-ghost btn-xs" disabled={taking !== ''} onClick={() => void take(message.id, false)}>Remove</button>
        </div>}
        {message.error && <p role="alert">{message.error}</p>}
      </li>)}
    </ol>
  </section>
}
