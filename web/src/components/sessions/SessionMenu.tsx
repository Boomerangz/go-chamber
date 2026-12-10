import { Ellipsis } from 'lucide-react'
import { useCallback, useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent } from 'react'
import { createPortal } from 'react-dom'
import { interrupt, type Session } from '../../lib/api'
import { usePending } from '../../lib/pending'
import { sessionTitle, startFolder } from '../../lib/sessions'
import { describeError, fail, notify } from '../../stores/notices'
import { useSessionStore } from '../../stores/session'
import { useShellsWithin } from '../../stores/terminals'
import { closingNote } from '../../lib/shells'
import { icon } from '../icon'
import { matches } from '../chat/useMedia'
import { openProjectKnowledge } from '../shell/overlay'
import TitleField from '../title/TitleField'
import './SessionMenu.css'

// Where the menu opens: under its button, or at the pointer for a right click.
interface Anchor {
  x: number
  y: number
  // alignRight lines the menu's right edge up with x (under the button).
  alignRight: boolean
  // above is where the sheet's foot goes when it has no room below y.
  above: number
  // from is the "⋯" button's top when x and y were taken: the row moves
  // while the sheet is open, and every placing shifts by as much.
  from: number
}

type Step = 'menu' | 'rename' | 'delete' | 'worktree'

// the sheet keeps this far from the window's edges (a phone's gutter there)
const edge = () => (window.innerWidth <= 720 ? 14 : 8)

const touch = () => matches('(pointer: coarse)')

// neighbourOf finds where focus goes once a row leaves the list (archived,
// unarchived or deleted): the next row, else the previous one. Rows nested
// in the leaving one leave with it. The open session's row is where you
// are: when it moves (archived or brought back) the focus follows it to
// its new place, which the sidebar scrolls to, instead of taking the list
// away to a neighbour.
function neighbourOf(trigger: React.RefObject<HTMLElement | null>, follow?: string): () => void {
  const item = trigger.current?.parentElement
  const rows = [...document.querySelectorAll<HTMLElement>('button.session')]
  const own = item?.querySelector<HTMLElement>(':scope > button.session')
  const at = own ? rows.indexOf(own) : -1
  const others = (list: HTMLElement[]) => list.filter((r) => !item?.contains(r))
  const next = at < 0 ? [] : [...others(rows.slice(at + 1)), ...others(rows.slice(0, at)).reverse()]
  return () => {
    // With no row left, the search field takes it, but not on a touch
    // screen: focusing a field there brings the keyboard up.
    const search = touch() ? null : document.querySelector<HTMLElement>('input[aria-label="Search sessions"]')
    const moved = follow
      ? [...document.querySelectorAll<HTMLElement>(`button.session[data-session="${CSS.escape(follow)}"]`)].find((r) => r !== own)
      : undefined
    const target = moved ?? next.find((r) => r.isConnected) ?? search
    target?.focus()
  }
}

// focusRestored puts the focus where a session brought back by Undo is
// used: the composer when it is the open one (and on screen: a phone may
// show the list instead), else its row in the list. A touch screen gets
// the row: a focused composer there brings the keyboard up.
function focusRestored(id: string) {
  const open = useSessionStore.getState().activeId === id && !touch()
  const composer = open ? document.querySelector<HTMLElement>(':is(textarea, .composer-editor)[aria-label="Message"]') : null
  const target =
    composer && (composer.checkVisibility?.() ?? true)
      ? composer
      : document.querySelector<HTMLElement>(`button.session[data-session="${CSS.escape(id)}"]`)
  target?.focus()
}

// SessionMenu is a session row's "⋯" button and its menu: Rename, Archive
// or Unarchive, Remove worktree (a worktree session) and Delete after an
// in-place question. Right-clicking the
// row (the list item the menu sits in) opens it too. It renders next to
// the row's button, inside the row's list item.
export default function SessionMenu({ session }: { session: Session }) {
  const [anchor, setAnchor] = useState<Anchor | null>(null)
  const [step, setStep] = useState<Step>('menu')
  const triggerRef = useRef<HTMLButtonElement>(null)
  const title = sessionTitle(session)

  const close = useCallback((refocus = false) => {
    setAnchor(null)
    setStep('menu')
    if (refocus) triggerRef.current?.focus()
  }, [])

  // A right click anywhere on the row opens the menu at the pointer. A
  // subagent row inside handles its own click first and marks it handled.
  useEffect(() => {
    const row = triggerRef.current?.parentElement
    if (!row) return
    const onContext = (e: MouseEvent) => {
      if (e.defaultPrevented) return
      e.preventDefault()
      setStep('menu')
      const from = triggerRef.current?.getBoundingClientRect().top ?? 0
      setAnchor({ x: e.clientX, y: e.clientY, alignRight: false, above: e.clientY, from })
    }
    row.addEventListener('contextmenu', onContext)
    return () => row.removeEventListener('contextmenu', onContext)
  }, [])

  const openFromButton = () => {
    if (anchor) {
      close()
      return
    }
    const r = triggerRef.current!.getBoundingClientRect()
    // Below the row, or above it: never over the row the sheet is about.
    const row = triggerRef.current!.parentElement?.getBoundingClientRect() ?? r
    setStep('menu')
    setAnchor({ x: r.right, y: Math.max(r.bottom, row.bottom) + 2, alignRight: true, above: Math.min(r.top, row.top) - 2, from: r.top })
  }

  return (
    <>
      <button
        ref={triggerRef}
        type="button"
        className="btn btn-ghost btn-icon session-menu-trigger"
        aria-label={`Actions for ${title}`}
        title="Actions"
        aria-haspopup="menu"
        aria-expanded={anchor !== null}
        onClick={openFromButton}
      >
        <Ellipsis {...icon(14)} />
      </button>
      {anchor &&
        createPortal(
          <MenuSheet
            session={session}
            title={title}
            anchor={anchor}
            step={step}
            setStep={setStep}
            onClose={close}
            trigger={triggerRef}
          />,
          document.body,
        )}
    </>
  )
}

function MenuSheet(props: {
  session: Session
  title: string
  anchor: Anchor
  step: Step
  setStep: (s: Step) => void
  onClose: (refocus?: boolean) => void
  trigger: React.RefObject<HTMLButtonElement | null>
}) {
  const { session, title, anchor, step, setStep, onClose, trigger } = props
  const sheet = useRef<HTMLDivElement>(null)
  const [pos, setPos] = useState<{ left: number; top: number } | null>(null)
  // The row's top where pos last put the sheet beside it.
  const placedAt = useRef(anchor.from)
  const archived = Boolean(session.archivedAt)
  const running = session.status === 'running'
  // A worktree whose folder is still there can go, with or without the session.
  const worktree = session.worktree && !session.worktree.removed ? session.worktree : undefined
  const [withFolder, setWithFolder] = useState(false)

  const setPinned = useSessionStore((s) => s.setPinned)
  const [pin, pinning] = usePending(async () => {
    const refocus = neighbourOf(trigger, session.id)
    if (await setPinned(session.id, !session.pinned)) {
      onClose()
      requestAnimationFrame(refocus)
    }
  })
  const renameSession = useSessionStore((s) => s.renameSession)
  const archiveSession = useSessionStore((s) => s.archiveSession)
  const unarchiveSession = useSessionStore((s) => s.unarchiveSession)
  const deleteSession = useSessionStore((s) => s.deleteSession)
  const [archive, archiving] = usePending(
    useCallback(async () => {
      const refocus = neighbourOf(trigger, useSessionStore.getState().activeId === session.id ? session.id : undefined)
      const ok = await (archived ? unarchiveSession(session.id) : archiveSession(session.id))
      if (ok) {
        onClose()
        refocus()
        // The row leaves the list: say where it went, and offer it back.
        if (!archived) {
          notify({
            kind: 'info',
            text: `Archived ${title.length > 60 ? `${title.slice(0, 59)}…` : title}`,
            key: `archive-${session.id}`,
            action: { label: 'Undo', run: () => void unarchiveSession(session.id).then((back) => back && requestAnimationFrame(() => focusRestored(session.id))) },
          })
        }
      } else {
        // The store's error notice says why; the menu gets out of its way.
        onClose(true)
      }
      return ok
    }, [archived, archiveSession, unarchiveSession, onClose, session.id, title, trigger]),
  )
  // Any session's turn stops from here, the archived ones included.
  const [stop, stopping] = usePending(
    useCallback(async () => {
      try {
        await interrupt(session.id)
      } catch (err) {
        fail("Couldn't stop the turn", err)
        return false
      }
      onClose(true)
      return true
    }, [onClose, session.id]),
  )
  // A deleted session's row leaves with its menu: stay busy until then.
  const [remove, deleting] = usePending(
    useCallback(async () => {
      const refocus = neighbourOf(trigger)
      const ok = await (withFolder ? deleteSession(session.id, { removeWorktree: true }) : deleteSession(session.id))
      if (ok) {
        onClose()
        refocus()
      }
      return ok
    }, [deleteSession, onClose, session.id, trigger, withFolder]),
    { holdOnSuccess: true },
  )

  // Fit the sheet on screen: flip above or shift left when it would spill.
  useLayoutEffect(() => {
    const el = sheet.current
    if (!el) return
    // Measured at the screen's left edge: a fixed sheet shrinks to fit the
    // room right of where it stands, so measured where the menu was, the
    // question would take that narrower width and spill once moved left.
    el.style.left = '0px'
    const { width, height } = el.getBoundingClientRect()
    // Placed again for the next step (a taller question), the sheet keeps
    // to where the row is now, not where it was when the menu opened.
    const now = trigger.current?.getBoundingClientRect().top ?? anchor.from
    const shift = now - anchor.from
    placedAt.current = now
    let left = anchor.alignRight ? anchor.x - width : anchor.x
    let top = anchor.y + shift
    const inset = edge()
    left = Math.max(inset, Math.min(left, window.innerWidth - width - inset))
    if (top + height > window.innerHeight - inset) top = Math.max(inset, anchor.above + shift - height)
    // Set here too: a left equal to the last one leaves React nothing to write.
    el.style.left = `${left}px`
    setPos({ left, top })
  }, [anchor, step, trigger])

  // The first item takes focus when the menu opens: once it is placed, as a
  // hidden element can't take focus.
  const placed = pos !== null
  useEffect(() => {
    if (placed && step === 'menu') sheet.current?.querySelector<HTMLElement>('[role="menuitem"]')?.focus()
  }, [step, placed])

  // A click or a scroll elsewhere closes it; the sheet doesn't follow the list.
  useEffect(() => {
    const onDown = (e: PointerEvent) => {
      const target = e.target as Node
      if (sheet.current?.contains(target) || trigger.current?.contains(target)) return
      onClose()
    }
    // The sheet follows its row while the row stays on screen: a live list
    // update above shifts the row without the owner doing anything, often
    // with no scroll at all (a group joins above an unscrolled list), so the
    // row is looked at every frame as well as on a scroll. Once the row
    // leaves the view it closes.
    // A phone keyboard opening for the rename field shrinks the viewport
    // (only its height) and can push the row out of view: while the owner
    // types in the sheet it stays; turning the phone still closes it.
    // Picking an emoji dismisses the phone keyboard too: the whole name
    // editor stays open across height changes, including its buttons.
    const typing = () => sheet.current?.contains(document.activeElement) && document.activeElement?.closest('input, .title-field')
    let lastWidth = window.innerWidth
    const onScroll = () => {
      const row = trigger.current?.getBoundingClientRect()
      if (!row) return
      if (row.bottom < 0 || row.top > window.innerHeight) {
        if (typing()) return
        onClose()
        return
      }
      const dy = row.top - placedAt.current
      placedAt.current = row.top
      if (dy !== 0) setPos((p) => (p ? { left: p.left, top: p.top + dy } : p))
    }
    const onResize = () => {
      const widthChanged = window.innerWidth !== lastWidth
      lastWidth = window.innerWidth
      if (widthChanged || !typing()) {
        onClose()
        return
      }
      // Keep the field above the keyboard.
      const h = sheet.current?.getBoundingClientRect().height ?? 0
      setPos((p) => (p ? { left: p.left, top: Math.max(edge(), Math.min(p.top, window.innerHeight - h - edge())) } : p))
    }
    let frame = requestAnimationFrame(function watch() {
      onScroll()
      frame = requestAnimationFrame(watch)
    })
    document.addEventListener('pointerdown', onDown)
    window.addEventListener('scroll', onScroll, true)
    window.addEventListener('resize', onResize)
    return () => {
      cancelAnimationFrame(frame)
      document.removeEventListener('pointerdown', onDown)
      window.removeEventListener('scroll', onScroll, true)
      window.removeEventListener('resize', onResize)
    }
  }, [onClose, trigger])

  const onMenuKey = (e: KeyboardEvent<HTMLDivElement>) => {
    if (e.key === 'Escape') {
      e.preventDefault()
      e.stopPropagation()
      onClose(true)
      return
    }
    if (step !== 'menu') return
    if (e.key === 'Tab') {
      onClose()
      return
    }
    if (e.key === 'Enter' || e.key === ' ') {
      // Activate here: left to the browser, the same key press can land on
      // the next step's focused button too (Keep, which would close it).
      e.preventDefault()
      ;(document.activeElement as HTMLElement | null)?.click()
      return
    }
    const items = [...(sheet.current?.querySelectorAll<HTMLElement>('[role="menuitem"]') ?? [])]
    const at = items.indexOf(document.activeElement as HTMLElement)
    const next = { ArrowDown: at + 1, ArrowUp: at - 1, Home: 0, End: items.length - 1 }[e.key]
    if (next === undefined) return
    e.preventDefault()
    items[(next + items.length) % items.length]?.focus()
  }

  return (
    <div
      ref={sheet}
      className="session-menu"
      role={step === 'menu' ? 'menu' : 'dialog'}
      aria-label={title}
      style={pos ? { left: pos.left, top: pos.top } : { left: anchor.x, top: anchor.y, visibility: 'hidden' }}
      onKeyDown={onMenuKey}
    >
      {step === 'menu' && (
        <>
          <button type="button" role="menuitem" tabIndex={-1} onClick={() => setStep('rename')}>
            Rename
          </button>
          {!session.parentId && !archived && (
            <button type="button" role="menuitem" tabIndex={-1} aria-busy={pinning || undefined} onClick={() => void pin()}>
              {session.pinned ? 'Unpin' : 'Pin'}
            </button>
          )}
          {running && (
            <button type="button" role="menuitem" tabIndex={-1} aria-busy={stopping || undefined} onClick={() => void stop()}>
              {stopping ? 'Stopping…' : 'Stop turn'}
            </button>
          )}
          {archived && !session.chatWorkspace && (
            <button type="button" role="menuitem" tabIndex={-1} aria-haspopup="dialog" onClick={() => {
              const folder = startFolder(useSessionStore.getState().sessions)(session)
              onClose(true)
              openProjectKnowledge(folder)
            }}>
              Project knowledge
            </button>
          )}
          <button type="button" role="menuitem" tabIndex={-1} aria-busy={archiving || undefined} onClick={() => void archive()}>
            {archiving ? (archived ? 'Unarchiving…' : 'Archiving…') : archived ? 'Unarchive' : 'Archive'}
          </button>
          {worktree && (
            <button
              type="button"
              role="menuitem"
              tabIndex={-1}
              className="session-menu-danger"
              aria-disabled={running || undefined}
              onClick={() => !running && setStep('worktree')}
            >
              Remove worktree…
              {running && <span className="session-menu-hint">stop first</span>}
            </button>
          )}
          <button
            type="button"
            role="menuitem"
            tabIndex={-1}
            className="session-menu-danger"
            aria-disabled={running || undefined}
            onClick={() => !running && setStep('delete')}
          >
            Delete…
            {running && <span className="session-menu-hint">stop first</span>}
          </button>
        </>
      )}
      {step === 'rename' && (
        <RenameField
          value={session.title ?? ''}
          onDone={(next) => {
            if (next !== null && next !== (session.title ?? '')) void renameSession(session.id, next)
            onClose(true)
          }}
        />
      )}
      {step === 'delete' && (
        <div className="session-menu-confirm" role="group" aria-label={`Delete ${title}?`}>
          <p>
            {/* the popover may cover the row it is about: the question names it */}
            Delete “{title}” from DSX? The agent's transcript on disk stays.
          </p>
          {worktree && (
            <label className="session-menu-check">
              <input type="checkbox" checked={withFolder} onChange={(e) => setWithFolder(e.target.checked)} />
              Also remove the worktree folder (branch {worktree.branch} kept)
            </label>
          )}
          {worktree && withFolder && <ClosingNote dir={worktree.path} />}
          <div className="session-menu-actions">
            <button type="button" className="btn btn-danger btn-xs" aria-busy={deleting || undefined} onClick={() => void remove()}>
              {deleting ? 'Deleting…' : 'Delete'}
            </button>
            <button type="button" className="btn btn-xs" autoFocus onClick={() => onClose(true)}>
              Keep
            </button>
          </div>
        </div>
      )}
      {step === 'worktree' && worktree && (
        <RemoveWorktree session={session} title={title} worktree={worktree} onDone={() => onClose(true)} />
      )}
    </div>
  )
}

// RemoveWorktree asks before removing a session's worktree folder; its
// branch stays. Uncommitted changes the server finds ask once more.
function RemoveWorktree({ session, title, worktree, onDone }: { session: Session; title: string; worktree: NonNullable<Session['worktree']>; onDone: () => void }) {
  const removeWorktree = useSessionStore((s) => s.removeWorktree)
  const [dirty, setDirty] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [remove, removing] = usePending(
    useCallback(
      async (force: boolean) => {
        setError(null)
        try {
          await removeWorktree(session.id, force)
        } catch (err) {
          const msg = describeError(err)
          if (!force && msg.includes('uncommitted')) setDirty(true)
          else setError(msg)
          return false
        }
        notify({ kind: 'info', text: `Worktree removed · branch ${worktree.branch} kept`, sessionId: session.id })
        onDone()
        return true
      },
      [removeWorktree, session.id, worktree.branch, onDone],
    ),
  )
  return (
    <div className="session-menu-confirm" role="group" aria-label={`Remove the worktree of ${title}?`}>
      <p>
        Remove the worktree folder {worktree.path}? Branch {worktree.branch} is kept.
      </p>
      <ClosingNote dir={worktree.path} />
      {dirty && <p className="session-menu-warn">It has uncommitted changes: they will be lost.</p>}
      {error && (
        <p className="session-menu-error" role="alert">
          {error}
        </p>
      )}
      <div className="session-menu-actions">
        <button type="button" className="btn btn-danger btn-xs" aria-busy={removing || undefined} onClick={() => void remove(dirty)}>
          {removing ? 'Removing…' : dirty ? 'Remove anyway' : 'Remove'}
        </button>
        <button type="button" className="btn btn-xs" autoFocus disabled={removing} onClick={onDone}>
          Keep
        </button>
      </div>
    </div>
  )
}

// ClosingNote says how many shells close with a worktree folder.
function ClosingNote({ dir }: { dir: string }) {
  const note = closingNote(useShellsWithin(dir))
  return note ? <p className="session-menu-warn">{note}</p> : null
}

// RenameField edits the name in the menu: Enter saves, Escape keeps it.
function RenameField({ value, onDone }: { value: string; onDone: (next: string | null) => void }) {
  const [draft, setDraft] = useState(value)
  return (
    <TitleField
      className="session-menu-input"
      label="Session name"
      value={draft}
      onChange={setDraft}
      onSave={() => onDone(draft.trim())}
      onCancel={() => onDone(null)}
    />
  )
}
