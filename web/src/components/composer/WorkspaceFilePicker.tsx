import { useEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { completeFiles, type FileMatch } from '../../lib/complete'
import { describeError } from '../../stores/notices'
import './WorkspaceFilePicker.css'

export default function WorkspaceFilePicker({ sessionId, onAttach, onClose }: {
  sessionId: string
  onAttach: (path: string) => void
  onClose: () => void
}) {
  const dialog = useRef<HTMLDialogElement>(null)
  const [query, setQuery] = useState('')
  const [result, setResult] = useState<{ query: string; files?: FileMatch[]; error?: string }>()
  const current = result?.query === query ? result : undefined
  useEffect(() => { dialog.current?.showModal() }, [])
  useEffect(() => {
    const controller = new AbortController()
    const timer = setTimeout(() => {
      void completeFiles(sessionId, query.trim(), controller.signal).then(
        (files) => { if (!controller.signal.aborted) setResult({ query, files: files.filter((file) => !file.dir) }) },
        (error: unknown) => { if (!controller.signal.aborted) setResult({ query, error: describeError(error) }) },
      )
    }, 80)
    return () => {
      clearTimeout(timer)
      controller.abort()
    }
  }, [sessionId, query])
  return createPortal(<dialog ref={dialog} className="fork-dialog workspace-file-picker" aria-label="Attach project file"
    onCancel={(event) => { event.preventDefault(); onClose() }}>
    <h3>Attach project file</h3>
    <label>Search project files<input className="field" type="search" autoFocus maxLength={512}
      value={query} onChange={(event) => setQuery(event.target.value)} /></label>
    {!current && <p role="status">Searching…</p>}
    {current?.error && <p role="alert">{current.error}</p>}
    {current?.files?.length === 0 && <p>No matching files.</p>}
    {!!current?.files?.length && <ul className="workspace-file-results">
      {current.files.map(({ path }) => <li key={path}>
        <button type="button" className="btn btn-ghost" onClick={() => onAttach(path)}>{path}</button>
      </li>)}
    </ul>}
    <div className="fork-dialog-actions">
      <button type="button" className="btn btn-ghost" onClick={onClose}>Cancel</button>
    </div>
  </dialog>, document.body)
}
