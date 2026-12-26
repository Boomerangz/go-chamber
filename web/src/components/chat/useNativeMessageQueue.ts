import { useCallback, useEffect, useState } from 'react'
import { listQueuedMessages, type QueuedMessage } from '../../lib/api'
import { useSessionStore } from '../../stores/session'
import { useLiveDropped } from './useLiveDropped'

const EMPTY_QUEUE: QueuedMessage[] = []

export function useNativeMessageQueue(sessionId?: string) {
  const revision = useSessionStore((s) => s.workflowRevision)
  const dropped = useLiveDropped()
  const [localRevision, setLocalRevision] = useState(0)
  const [result, setResult] = useState<{ sessionId: string; messages: QueuedMessage[] }>()
  useEffect(() => {
    if (!sessionId || dropped) return
    const controller = new AbortController()
    void listQueuedMessages(sessionId, controller.signal)
      .then((messages) => {
        if (!controller.signal.aborted) setResult({ sessionId, messages })
      })
      .catch((err: unknown) => {
        if (!controller.signal.aborted) console.warn('Failed to refresh queued messages', err)
      })
    return () => controller.abort()
  }, [sessionId, revision, localRevision, dropped])
  const refresh = useCallback(() => setLocalRevision((value) => value + 1), [])
  return { messages: result && result.sessionId === sessionId ? result.messages : EMPTY_QUEUE, refresh }
}
