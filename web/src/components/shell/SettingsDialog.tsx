import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { ArrowLeft, ChevronRight, Search, X } from 'lucide-react'
import { useMedia } from '../chat/useMedia'
import { icon } from '../icon'
import { openAccounts } from './overlay'
import SettingsPage from './SettingsPages'
import { pageIds, searchSettings, settingsPages, type SettingsPageId } from './settingsCatalog'
import './shell.css'
import './settings.css'

const NARROW = '(max-width: 720px)'
const FIELD = 'input:not(:disabled), select:not(:disabled), button:not(:disabled)'
const CHECKED = '[role="radio"][aria-checked="true"]'

interface Destination { page: SettingsPageId; setting?: string }

export default function SettingsDialog({ onClose }: { onClose: () => void }) {
  const dialog = useRef<HTMLDialogElement>(null)
  const pane = useRef<HTMLDivElement>(null)
  const settingsNav = useRef<HTMLElement>(null)
  const searchInput = useRef<HTMLInputElement>(null)
  const narrow = useMedia(NARROW)
  const [destination, setDestination] = useState<Destination | null>(null)
  const [visited, setVisited] = useState<SettingsPageId[]>(['appearance'])
  const [query, setQuery] = useState('')
  const page = destination?.page ?? (narrow ? null : 'appearance')
  const searching = query.trim() !== ''
  const results = searchSettings(query)

  useEffect(() => {
    const element = dialog.current
    if (element && !element.open) element.showModal()
  }, [])

  useLayoutEffect(() => {
    if (!destination) return
    const element = pane.current
    if (!element) return
    element.scrollTop = 0
    const current = element.querySelector<HTMLElement>('.settings-page:not([hidden])')
    const setting = destination.setting && current?.querySelector<HTMLElement>(`[data-setting="${destination.setting}"]`)
    const field = setting ? setting.querySelector<HTMLElement>(CHECKED) ??
      (setting.matches(FIELD) ? setting : setting.querySelector<HTMLElement>(FIELD)) ?? setting : null
    const focus = field ?? current?.querySelector<HTMLElement>('h3')
    focus?.focus({ preventScroll: true })
    if (setting) setting.scrollIntoView?.({ block: 'nearest' })
  }, [destination])

  function open(next: Destination) {
    setVisited((previous) => previous.includes(next.page) ? previous : [...previous, next.page])
    setDestination(next)
    setQuery('')
  }

  return (
    <dialog ref={dialog} className="settings settings-workspace" aria-label="Settings"
      onClose={onClose} onCancel={(event) => { event.preventDefault(); onClose() }}
      onMouseDown={(event) => { if (event.target === event.currentTarget) onClose() }}>
      <header className="shortcut-head settings-head">
        {narrow && page && <button type="button" className="btn btn-ghost btn-icon" aria-label="Back to settings categories"
          onClick={() => {
            setDestination(null)
            requestAnimationFrame(() => settingsNav.current?.querySelector<HTMLElement>(`[data-page="${page}"]`)?.focus())
          }}>
          <ArrowLeft {...icon(18)} />
        </button>}
        <h2>Settings</h2>
        <button type="button" className="btn btn-ghost btn-icon" aria-label="Close" title="Close" onClick={onClose} autoFocus>
          <X {...icon(18)} />
        </button>
      </header>
      <div className="settings-split">
        <aside className="settings-index" hidden={narrow && page !== null}>
          <form role="search" className="settings-search" onSubmit={(event) => {
            event.preventDefault()
            const first = results[0]
            if (first) open({ page: first.page, setting: first.id })
          }}>
            <div className="settings-search-box">
              <Search {...icon(14)} className="icon" />
              <input ref={searchInput} type="search" aria-label="Search settings" placeholder="Search settings…"
                value={query} onChange={(event) => setQuery(event.target.value)} />
              {query && (
                <button type="button" className="settings-search-clear" aria-label="Clear search" title="Clear search"
                  onClick={() => { setQuery(''); searchInput.current?.focus() }}>
                  <X {...icon(13)} />
                </button>
              )}
            </div>
          </form>
          {searching ? <div className="settings-results" role="region" aria-label="Search results">
            {results.length === 0 ? <p role="status">No settings found.</p> : results.map((result) => <button
              type="button" className="settings-nav-item settings-result-item" key={result.id} aria-label={result.label}
              onClick={() => open({ page: result.page, setting: result.id })}>
              <span className="settings-result-label">{result.label}</span>
              <span className="settings-result-cat">{settingsPages[result.page].title}</span>
            </button>)}
          </div> : <nav ref={settingsNav} className="settings-nav" aria-label="Settings sections">
            {pageIds.map((id) => {
              const { title, description, icon: Icon } = settingsPages[id]
              return <button type="button" className="settings-nav-item" key={id} aria-label={title}
                data-page={id} aria-current={id === page ? 'page' : undefined} onClick={() => open({ page: id })}>
                <Icon {...icon(16)} />
                <span>{title}<small className="settings-nav-desc">{description}</small></span>
                <ChevronRight {...icon(14)} className="settings-chevron" />
              </button>
            })}
          </nav>}
        </aside>
        <div className="settings-body" ref={pane} hidden={page === null}>
          {visited.map((id) => <div key={id} className="settings-page" hidden={id !== page}>
            <header className="settings-page-head">
              <div className="settings-page-title-row">
                <h3 tabIndex={-1}>{settingsPages[id].title}</h3>
                <span className="settings-scope">{settingsPages[id].scope}</span>
              </div>
              <p>{settingsPages[id].description}</p>
            </header>
            <SettingsPage page={id} onAccounts={openAccounts} />
          </div>)}
        </div>
      </div>
    </dialog>
  )
}
