import { useEffect, useRef, useState } from 'react'
import { gitReferenceDiff } from '../../lib/api'
import {
  findGitReferences, gitReferenceDiffBytes, MAX_GIT_REFERENCE_DIFF_BYTES, messageWithGitReferences, splitGitReferences, type GitReferenceSnapshot,
} from '../../lib/git-references'
import { loadDraft, saveDraft } from '../../stores/drafts'
import { describeError } from '../../stores/notices'

interface DiffState { pending?: boolean; error?: string }
const EMPTY: Record<string, DiffState> = {}

export function useGitReferenceDiffs(session: string | undefined, text: string) {
  const requests = useRef(new Map<string, AbortController>())
  const [status, setStatus] = useState<{ session: string; byURL: Record<string, DiffState> }>()
  const byURL = status?.session === session ? (status?.byURL ?? EMPTY) : EMPTY
  const links = session ? findGitReferences(text).join('\n') : ''

  useEffect(() => {
    const pending = requests.current
    return () => {
      for (const controller of pending.values()) controller.abort()
      pending.clear()
    }
  }, [session])

  useEffect(() => {
    const retained = new Set(links.split('\n'))
    for (const [url, controller] of requests.current) {
      if (!retained.has(url)) controller.abort()
    }
  }, [links])

  const update = (url: string, next: DiffState) => {
    if (!session) return
    setStatus((previous) => ({
      session, byURL: { ...(previous?.session === session ? previous.byURL : EMPTY), [url]: next },
    }))
  }

  const include = async (item: GitReferenceSnapshot) => {
    if (!session || item.kind !== 'pull-request' || requests.current.has(item.url)) return
    const controller = new AbortController()
    const { signal } = controller
    requests.current.set(item.url, controller)
    update(item.url, { pending: true })
    try {
      const { url, baseBranch, headBranch, base, head, snapshot, files } = await gitReferenceDiff(session, item.url, signal)
      if (signal.aborted) return
      if (url !== item.url) throw new Error('The Git host returned a diff for a different item.')
      const draft = splitGitReferences(loadDraft(session))
      if (!findGitReferences(draft.text).includes(url)) {
        update(url, {})
        return
      }
      const attached = draft.references.filter((entry) => entry.diff && entry.url !== url)
      attached.push({ ...item, baseBranch, headBranch, head, diff: { base, head, snapshot, files } })
      if (gitReferenceDiffBytes(attached) > MAX_GIT_REFERENCE_DIFF_BYTES) {
        throw new Error('The selected diffs exceed 96 KiB. Remove an attached diff or send this link on its own.')
      }
      saveDraft(session, messageWithGitReferences(draft.text, attached))
      update(url, {})
    } catch (error) {
      if (!signal.aborted) update(item.url, { error: describeError(error) })
    } finally {
      if (requests.current.get(item.url) === controller) {
        requests.current.delete(item.url)
        if (signal.aborted) update(item.url, {})
      }
    }
  }

  const remove = (url: string) => {
    if (!session) return
    requests.current.get(url)?.abort()
    requests.current.delete(url)
    const draft = splitGitReferences(loadDraft(session))
    saveDraft(session, messageWithGitReferences(draft.text, draft.references.filter((item) => item.diff && item.url !== url)))
    update(url, {})
  }

  return { byURL, loading: links.split('\n').some((url) => byURL[url]?.pending), include, remove }
}
