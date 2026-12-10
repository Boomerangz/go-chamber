import { useEffect, useRef, useState } from 'react'
import { Activity, ArrowLeft, CalendarClock, GitPullRequest, Keyboard, Server, Settings, SquareTerminal, Users, X } from 'lucide-react'
import { useLayoutStore } from '../../stores/layout'
import { Accounts } from '../account/AccountPanel'
import { icon } from '../icon'
import NotifyToggle from '../notify/NotifyToggle'
import SoundToggle from '../notify/SoundToggle'
import QuotaWidget from '../quota/QuotaWidget'
import AttentionWindow from './AttentionWindow'
import { openAppMenu, openScheduledTasks, openSettings, openShortcuts, useOverlay } from './overlay'
import { SignOut } from './Shell'
import { openWorkspacePane } from './routeSync'
import './AppMenu.css'

export default function AppMenu() {
  const overlay = useOverlay((state) => state.overlay)
  const close = () => useOverlay.setState({ overlay: null })
  const accounts = overlay === 'accounts'
  const open = accounts || overlay === 'app-menu'
  const dialog = useRef<HTMLDialogElement>(null)
  const first = useRef<HTMLButtonElement>(null)
  const back = useRef<HTMLButtonElement>(null)
  const accountEntry = useRef<HTMLButtonElement>(null)
  const menuBody = useRef<HTMLDivElement>(null)
  // Keep login progress and the floating window alive when the menu closes.
  const [visitedAccounts, setVisitedAccounts] = useState(false)
  useEffect(() => {
    const element = dialog.current
    if (!element) return
    if (!open) {
      if (element.open) element.close()
      return
    }
    if (!element.open) {
      element.showModal()
      if (menuBody.current) menuBody.current.scrollTop = 0
      first.current?.focus()
    } else if (accounts) back.current?.focus()
    else accountEntry.current?.focus()
  }, [open, accounts])

  const navigate = (go: () => void) => {
    // Let the destination take focus as soon as it mounts.
    dialog.current?.close()
    close()
    go()
  }
  const mode = (section: 'terminal' | 'server' | 'diagnostics') => () =>
    navigate(() => useLayoutStore.getState().setMode(section))

  return (
    <dialog ref={dialog} className="settings app-menu" aria-labelledby="app-menu-title"
      onCancel={(event) => { event.preventDefault(); close() }}>
      <header className="shortcut-head">
        {accounts && <button type="button" ref={back} className="btn btn-ghost btn-icon" aria-label="Back to app menu" onClick={openAppMenu}>
          <ArrowLeft {...icon(16)} />
        </button>}
        <h2 id="app-menu-title">{accounts ? 'Accounts & quotas' : 'App menu'}</h2>
        <button type="button" ref={first} className="btn btn-ghost btn-icon" aria-label="Close app menu" onClick={close}>
          <X {...icon(16)} />
        </button>
      </header>
      <div ref={menuBody} className="app-menu-body" hidden={accounts}>
        <div className="app-menu-group">
          <button type="button" className="btn btn-ghost app-menu-phone" onClick={() => navigate(() => openWorkspacePane('overview'))}>
            <Activity {...icon(16)} /> Overview
          </button>
          <button type="button" className="btn btn-ghost app-menu-phone" onClick={mode('terminal')}>
            <SquareTerminal {...icon(16)} /> Terminals
          </button>
          <button type="button" className="btn btn-ghost" onClick={() => navigate(() => openWorkspacePane('issues'))}>
            <GitPullRequest {...icon(16)} /> Issues &amp; PRs
          </button>
          <button type="button" className="btn btn-ghost" aria-haspopup="dialog" onClick={openScheduledTasks}>
            <CalendarClock {...icon(16)} /> Scheduled tasks
          </button>
          <AttentionWindow labelled onActivate={close} />
        </div>
        <div className="app-menu-group">
          <button type="button" className="btn btn-ghost" onClick={mode('server')}><Server {...icon(16)} /> Server</button>
          <button type="button" className="btn btn-ghost" onClick={mode('diagnostics')}><Activity {...icon(16)} /> Diagnostics</button>
        </div>
        <div className="app-menu-group">
          <button type="button" className="btn btn-ghost" aria-haspopup="dialog" onClick={openSettings}><Settings {...icon(16)} /> Settings</button>
          <button type="button" ref={accountEntry} className="btn btn-ghost" onClick={() => {
            setVisitedAccounts(true)
            useOverlay.setState({ overlay: 'accounts' })
          }}><Users {...icon(16)} /> Accounts &amp; quotas</button>
          <NotifyToggle labelled onActivate={close} />
          <SoundToggle labelled />
          <button type="button" className="btn btn-ghost" aria-haspopup="dialog" onClick={openShortcuts}>
            <Keyboard {...icon(16)} /> Keyboard shortcuts
          </button>
        </div>
        <div className="app-menu-group">{open && <SignOut className="app-menu-signout" />}</div>
      </div>
      {visitedAccounts && <div className="app-menu-body accounts-body" hidden={!accounts}>
        <QuotaWidget />
        <Accounts />
      </div>}
    </dialog>
  )
}
