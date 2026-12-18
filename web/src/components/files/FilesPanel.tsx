import { useCallback, useEffect, useRef, useState } from 'react'
import { ChevronDown, ChevronRight, FileText, Folder, RefreshCw } from 'lucide-react'
import { icon } from '../icon'
import { listWorkspaceFiles, type WorkspaceEntry } from '../../lib/api'
import { completeFiles, type FileMatch } from '../../lib/complete'
import { FileViewer } from '../markdown/FileLink'
import PathText from '../ui/PathText'

interface Props {
  sessionId: string
  cwd: string
}

export default function FilesPanel({ sessionId, cwd }: Props) {
  const [hidden, setHidden] = useState(false)
  const [expanded, setExpanded] = useState<Record<string, WorkspaceEntry[]>>({})
  const [truncatedDirs, setTruncatedDirs] = useState<Record<string, boolean>>({})
  const [openDirs, setOpenDirs] = useState<Record<string, boolean>>({ '': true })
  const [errors, setErrors] = useState<Record<string, string>>({})
  const [loading, setLoading] = useState<Record<string, boolean>>({})
  const [query, setQuery] = useState('')
  const [matches, setMatches] = useState<FileMatch[]>([])
  const [selectedFile, setSelectedFile] = useState<string | null>(null)
  const genRef = useRef(0)
  const controllersRef = useRef<Map<string, AbortController>>(new Map())

  const abortAll = useCallback(() => {
    for (const c of controllersRef.current.values()) {
      c.abort()
    }
    controllersRef.current.clear()
  }, [])

  const loadDir = useCallback(
    async (rel: string) => {
      const gen = genRef.current
      controllersRef.current.get(rel)?.abort()
      const controller = new AbortController()
      controllersRef.current.set(rel, controller)
      setLoading((prev) => ({ ...prev, [rel]: true }))
      setErrors((prev) => {
        const next = { ...prev }
        delete next[rel]
        return next
      })
      try {
        const res = await listWorkspaceFiles(sessionId, rel, hidden, controller.signal)
        if (controller.signal.aborted || genRef.current !== gen) return
        setExpanded((prev) => ({ ...prev, [rel]: res.entries }))
        setTruncatedDirs((prev) => ({ ...prev, [rel]: res.truncated }))
      } catch (err) {
        if (controller.signal.aborted || genRef.current !== gen) return
        setErrors((prev) => ({ ...prev, [rel]: err instanceof Error ? err.message : 'Failed to list directory' }))
      } finally {
        if (controllersRef.current.get(rel) === controller) {
          controllersRef.current.delete(rel)
        }
        if (genRef.current === gen) {
          setLoading((prev) => ({ ...prev, [rel]: false }))
        }
      }
    },
    [sessionId, hidden],
  )

  useEffect(() => {
    setSelectedFile(null)
    setQuery('')
    setMatches([])
  }, [sessionId])

  useEffect(() => {
    genRef.current += 1
    abortAll()
    setExpanded({})
    setTruncatedDirs({})
    setOpenDirs({ '': true })
    setErrors({})
    setLoading({})
    void loadDir('')
    return () => {
      genRef.current += 1
      abortAll()
    }
  }, [loadDir, abortAll])

  useEffect(() => {
    const q = query.trim()
    if (!q) {
      setMatches([])
      return
    }
    const controller = new AbortController()
    const timer = setTimeout(() => {
      void completeFiles(sessionId, q)
        .then((res) => !controller.signal.aborted && setMatches(res.slice(0, 50)))
        .catch(() => !controller.signal.aborted && setMatches([]))
    }, 80)
    return () => {
      controller.abort()
      clearTimeout(timer)
    }
  }, [sessionId, query])

  const toggleDir = (rel: string) => {
    const nextOpen = !openDirs[rel]
    setOpenDirs((prev) => ({ ...prev, [rel]: nextOpen }))
    if (nextOpen && !expanded[rel]) {
      void loadDir(rel)
    }
  }

  const renderDir = (rel: string, depth: number) => {
    const items = expanded[rel]
    const err = errors[rel]
    if (loading[rel] && !items) {
      return <div style={{ paddingLeft: `${depth * 14 + 8}px`, color: 'var(--ink-3)' }}>Loading…</div>
    }
    if (err) {
      return <div style={{ paddingLeft: `${depth * 14 + 8}px`, color: 'var(--bad)' }}>{err}</div>
    }
    if (!items || items.length === 0) {
      return <div style={{ paddingLeft: `${depth * 14 + 8}px`, color: 'var(--ink-3)' }}>Empty</div>
    }
    return (
      <>
        {items.map((entry) => {
          if (entry.kind === 'dir') {
            const isOpen = !!openDirs[entry.path]
            return (
              <div key={entry.path}>
                <button
                  type="button"
                  className="btn btn-ghost"
                  style={{ width: '100%', justifyContent: 'flex-start', paddingLeft: `${depth * 14 + 6}px` }}
                  onClick={() => toggleDir(entry.path)}
                >
                  {isOpen ? <ChevronDown {...icon(14)} /> : <ChevronRight {...icon(14)} />}
                  <Folder {...icon(14)} />
                  <span>{entry.name}</span>
                </button>
                {isOpen && renderDir(entry.path, depth + 1)}
              </div>
            )
          }
          return (
            <button
              key={entry.path}
              type="button"
              className="btn btn-ghost"
              aria-current={selectedFile === entry.path ? 'true' : undefined}
              disabled={entry.kind === 'other'}
              style={{ width: '100%', justifyContent: 'flex-start', paddingLeft: `${depth * 14 + 22}px` }}
              onClick={() => entry.kind === 'file' && setSelectedFile(entry.path)}
            >
              <FileText {...icon(14)} />
              <span className="mono">{entry.name}</span>
            </button>
          )
        })}
        {truncatedDirs[rel] && (
          <div style={{ paddingLeft: `${depth * 14 + 22}px`, color: 'var(--ink-3)', fontSize: '12px' }}>
            More entries not shown
          </div>
        )}
      </>
    )
  }

  return (
    <section className="files-panel" aria-label="Workspace files" style={{ display: 'flex', flexDirection: 'column', height: '100%' }}>
      <header style={{ display: 'flex', alignItems: 'center', gap: '6px', padding: '8px 10px', borderBottom: '1px solid var(--rule)' }}>
        <PathText path={cwd} />
        <button
          type="button"
          className="btn btn-ghost btn-icon"
          aria-label="Refresh files"
          onClick={() => {
            setExpanded({})
            setTruncatedDirs({})
            setOpenDirs({ '': true })
            void loadDir('')
          }}
        >
          <RefreshCw {...icon(14)} />
        </button>
        <button type="button" className="btn btn-ghost" aria-pressed={hidden} onClick={() => setHidden(!hidden)}>
          Show hidden
        </button>
      </header>
      <div style={{ padding: '6px 10px', borderBottom: '1px solid var(--rule)' }}>
        <input
          type="search"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          placeholder="Find file…"
          aria-label="Find file"
          style={{ width: '100%' }}
        />
      </div>
      <div style={{ flex: 1, overflow: 'auto', padding: '6px 4px' }}>
        {query.trim() ? (
          matches.length === 0 ? (
            <div style={{ padding: '8px 12px', color: 'var(--ink-3)' }}>No matching files</div>
          ) : (
            matches.map((m) => (
              <button
                key={m.path}
                type="button"
                className="btn btn-ghost"
                style={{ width: '100%', justifyContent: 'flex-start' }}
                onClick={() => !m.dir && setSelectedFile(m.path)}
              >
                <FileText {...icon(14)} />
                <span className="mono">{m.path}</span>
              </button>
            ))
          )
        ) : (
          renderDir('', 0)
        )}
      </div>
      {selectedFile && <FileViewer sessionId={sessionId} path={selectedFile} onClose={() => setSelectedFile(null)} />}
    </section>
  )
}
