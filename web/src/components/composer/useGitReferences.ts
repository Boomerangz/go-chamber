import { useEffect, useState } from 'react'
import { gitReference, type GitBoardItem } from '../../lib/api'
import { findGitReferences, MAX_GIT_REFERENCES, type GitReferenceSnapshot } from '../../lib/git-references'
import { describeError } from '../../stores/notices'

type Lookup = { item: GitBoardItem } | { error: string }
const EMPTY: Record<string, Lookup> = {}

export function useGitReferences(session: string | undefined, text: string, snapshots: GitReferenceSnapshot[]) {
  const [lookups, setLookups] = useState<{ session: string; entries: Record<string, Lookup> }>()
  const urls = session ? findGitReferences(text) : []
  const pinned = new Map(snapshots.filter((item) => item.diff).map((item) => [item.url, item]))
  const preferred = [...urls.filter((url) => pinned.has(url)), ...urls.filter((url) => !pinned.has(url))]
  const candidates = preferred.slice(0, MAX_GIT_REFERENCES)
  const entries = lookups?.session === session ? (lookups?.entries ?? EMPTY) : EMPTY
  const pending = candidates.filter((url) => !pinned.has(url) && !entries[url]).join('\n')
  useEffect(() => {
    if (!session || !pending) return
    const controller = new AbortController()
    const timer = setTimeout(() => {
      void Promise.all(pending.split('\n').map(async (url): Promise<[string, Lookup]> => {
        try {
          return [url, { item: await gitReference(session, url, controller.signal) }]
        } catch (error) {
          return [url, { error: describeError(error) }]
        }
      })).then((results) => {
        if (controller.signal.aborted) return
        setLookups((current) => {
          const merged = { ...(current?.session === session ? current.entries : EMPTY), ...Object.fromEntries(results) }
          return { session, entries: Object.fromEntries(Object.entries(merged).slice(-30)) }
        })
      })
    }, 180)
    return () => {
      clearTimeout(timer)
      controller.abort()
    }
  }, [session, pending])

  return {
    items: candidates.flatMap((url): GitReferenceSnapshot[] => {
      const captured = pinned.get(url)
      if (captured) return [captured]
      const entry = entries[url]
      return entry && 'item' in entry ? [entry.item] : []
    }),
    errors: candidates.flatMap((url) => {
      const entry = entries[url]
      return !pinned.has(url) && entry && 'error' in entry ? [{ url, message: entry.error }] : []
    }),
    loading: pending !== '',
    extra: urls.length - candidates.length,
  }
}
