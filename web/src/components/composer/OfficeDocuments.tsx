import { useEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { loadOfficeMode, saveOfficeMode, type OfficeChoice, type OfficeMode } from '../../lib/inline-office-files'

export default function OfficeDocuments({ names, onChoose, onClose }: {
  names: string[]
  onChoose: (mode: OfficeChoice) => void
  onClose: () => void
}) {
  const dialog = useRef<HTMLDialogElement>(null)
  const [remember, setRemember] = useState(false)
  useEffect(() => { dialog.current?.showModal() }, [])
  const choose = (mode: OfficeChoice) => {
    if (remember) saveOfficeMode(mode)
    onChoose(mode)
  }
  return createPortal(<dialog ref={dialog} className="fork-dialog" aria-label="Office documents"
    onCancel={(event) => { event.preventDefault(); onClose() }}>
    <form onSubmit={(event) => event.preventDefault()}>
      <h3>Office documents</h3>
      <p>{names.join(', ')}</p>
      <label className="settings-check">
        <input type="checkbox" checked={remember} onChange={(event) => setRemember(event.target.checked)} />
        Remember for Office documents
      </label>
      <div className="fork-dialog-actions">
        <button type="button" className="btn btn-ghost" onClick={onClose}>Cancel</button>
        <button type="button" className="btn" onClick={() => choose('original')}>Attach original</button>
        <button type="button" className="btn btn-primary" onClick={() => choose('text')}>Convert to text</button>
      </div>
    </form>
  </dialog>, document.body)
}

export function OfficeDefaults() {
  const [mode, setMode] = useState<OfficeMode>(loadOfficeMode)
  return <section aria-label="Chat attachments">
    <h4 className="section-title">Chat attachments</h4>
    <label className="settings-row" data-setting="office-documents">
      <span className="settings-label">Office documents</span>
      <select className="field" value={mode} onChange={(event) => {
        const selected = event.target.value as OfficeMode
        setMode(selected)
        saveOfficeMode(selected)
      }}>
        <option value="ask">Ask before attaching</option>
        <option value="original">Attach original</option>
        <option value="text">Convert to text</option>
      </select>
    </label>
  </section>
}
