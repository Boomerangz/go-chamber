import { useEffect, useRef, useState } from 'react'
import { Paperclip, Plus, X } from 'lucide-react'
import { icon } from '../icon'
import { imageUrl } from '../../lib/api'
import type { useAttachments } from './useAttachments'
import OfficeDocuments from './OfficeDocuments'
import './Attachments.css'

// Attachments shows the attach button, the images waiting to be sent, the
// ones still uploading and the ones that failed. locked: a running turn only
// takes text, so images wait for the next message.
export default function Attachments({ state, locked = false, images = true, localFiles = false, onGitReference, onProjectFile }: {
  state: ReturnType<typeof useAttachments>; locked?: boolean; images?: boolean; localFiles?: boolean
  onGitReference?: () => void; onProjectFile?: () => void
}) {
  const input = useRef<HTMLInputElement>(null)
  const local = useRef<HTMLInputElement>(null)
  const trigger = useRef<HTMLButtonElement>(null)
  const [menu, setMenu] = useState(false)
  // A tap on Attach while it is locked says why, next to it.
  const [note, setNote] = useState(false)
  if (note && !locked) setNote(false)
  return (
    <div className="attachments">
      {state.officeChoice && <OfficeDocuments names={state.officeChoice.names} onChoose={state.officeChoice.apply} onClose={state.closeOfficeChoice} />}
      <input
        ref={input}
        type="file"
        accept="image/png,image/jpeg,image/gif,image/webp"
        multiple
        hidden
        aria-label="Attach images"
        onChange={(e) => {
          if (e.target.files) void state.add(e.target.files)
          e.target.value = ''
        }}
      />
      {localFiles && <input ref={local} type="file" multiple hidden aria-label="Attach local files" onChange={(event) => {
        if (event.target.files) void state.add(event.target.files)
        event.target.value = ''
      }} />}
      {onGitReference || onProjectFile || localFiles ? <div className="composer-attach-picker" onBlur={(event) => {
        if (!event.currentTarget.contains(event.relatedTarget)) setMenu(false)
      }} onKeyDown={(event) => {
        if (event.key === 'Escape' && menu) {
          event.stopPropagation()
          setMenu(false)
          trigger.current?.focus()
        }
      }}>
        <button type="button" ref={trigger} className="btn btn-ghost" aria-expanded={menu}
          aria-label="Attach" title="Attach context" onClick={() => setMenu(!menu)}>
          <Plus {...icon(18)} className="btn-glyph" />
        </button>
        {menu && <div className="composer-attach-options" role="group" aria-label="Attach context">
          {images && <button type="button" className="btn btn-ghost" disabled={locked} onClick={() => {
            setMenu(false)
            input.current?.click()
          }}>Upload images</button>}
          {localFiles && <button type="button" className="btn btn-ghost" onClick={() => {
            setMenu(false)
            local.current?.click()
          }}>Attach file from computer</button>}
          {onProjectFile && <button type="button" className="btn btn-ghost" onClick={() => { setMenu(false); onProjectFile() }}>
            Attach project file
          </button>}
          {onGitReference && <button type="button" className="btn btn-ghost" aria-haspopup="dialog" onClick={() => { setMenu(false); onGitReference() }}>
            Link issue or pull request
          </button>}
        </div>}
      </div> : <button
        type="button"
        className="btn btn-ghost attach"
        disabled={!state.sessionId}
        aria-disabled={locked || undefined}
        onClick={() => (locked ? setNote(true) : input.current?.click())}
        title={locked ? 'Images go with the next message' : 'Attach images (or paste / drop them)'}
      >
        <span className="btn-label">Attach</span>
        <Paperclip {...icon(18)} className="btn-glyph" />
      </button>}
      {note && (
        <span className="composer-note attach-note" role="status">
          images go with the next message
        </span>
      )}
      {state.dragging && <span className="attachment-drop">{localFiles ? 'Drop files to attach' : 'Drop images to attach'}</span>}
      {state.items.map((a) => (
        <span key={a.id} className="attachment">
          <img src={imageUrl(state.sessionId ?? '', a.id)} alt={a.name} />
          <button type="button" className="attachment-remove" aria-label={`Remove ${a.name}`} onClick={() => state.remove(a.id)}>
            <X {...icon(12)} />
          </button>
        </span>
      ))}
      {state.uploads.map((u) => (
        <span key={u.key} className="attachment attachment-pending" title={u.name} role="status" aria-label={`Uploading ${u.name}`}>
          {u.file && <Preview file={u.file} />}
          <span className="busy-mark" aria-hidden="true" />
        </span>
      ))}
      {state.errors.map((e) => (
        <span key={e.key} className="attachment-error" role="alert">
          <span>{e.message.includes(e.name) ? e.message : `${e.name}: ${e.message}`}</span>
          {e.file && (
            <button type="button" className="btn btn-xs" aria-label={`Retry ${e.name}`} onClick={() => state.retry(e.key)}>
              Retry
            </button>
          )}
          <button type="button" className="btn btn-icon btn-ghost" aria-label={`Dismiss ${e.name}`} onClick={() => state.dismiss(e.key)}>
            <X {...icon(12)} />
          </button>
        </span>
      ))}
    </div>
  )
}

// Preview shows a picked image before the server has it, from the local file.
function Preview({ file }: { file: File }) {
  const [url, setUrl] = useState<string | null>(null)
  useEffect(() => {
    let next: string
    try {
      next = URL.createObjectURL(file)
    } catch {
      // No preview where the file can't be read locally; the mark still shows.
      return
    }
    // The object URL exists only once created here; it is released on cleanup.
    // eslint-disable-next-line react/set-state-in-effect
    setUrl(next)
    return () => URL.revokeObjectURL(next)
  }, [file])
  return url ? <img src={url} alt="" /> : null
}
