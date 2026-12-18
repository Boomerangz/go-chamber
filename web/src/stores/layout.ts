import type { CSSProperties } from 'react'
import { create } from 'zustand'
import type { Hooks } from '../lib/tree'
import { useSessionStore } from './session'

// Mode is the workspace: agent sessions, or terminals on their own.
export type Mode = 'agents' | 'terminal' | 'diagnostics' | 'server'

// Dock is the side panel next to the chat; null when collapsed to its rail.
export type Dock = 'terminal' | 'changes' | 'context' | 'files' | 'trajectory' | 'preview' | null
export type DockTab = Exclude<Dock, null>

// Widths the owner can drag a dock and the sidebar to, in pixels.
export const DOCK_MIN = 280
export const DOCK_MAX = 1400
export const SIDEBAR_MIN = 200
export const SIDEBAR_MAX = 480

interface Layout {
  mode: Mode
  dock: Dock
  // focus leaves only the chat on screen until an agent needs the owner.
  focus: boolean
  // wrap folds long lines in diffs and the file viewer.
  wrap: boolean
  // widths is each dock's dragged width; a missing one takes the default.
  widths: Partial<Record<DockTab, number>>
  // sidebarWidth is the dragged sessions sidebar width, null for the default.
  sidebarWidth: number | null
  // sidebar is false while the sessions sidebar is hidden.
  sidebar: boolean
  // hooks is how many hook runs the transcript shows.
  hooks: Hooks
  characterShortcuts: boolean
  walkthroughModel: string
}

interface LayoutStore extends Layout {
  setMode: (mode: Mode) => void
  // toggleDock opens a dock tab, or collapses the dock when it is open.
  toggleDock: (tab: DockTab) => void
  toggleFocus: () => void
  toggleWrap: () => void
  // setDockWidth remembers a dock's width; null goes back to the default.
  setDockWidth: (tab: DockTab, px: number | null) => void
  setSidebarWidth: (px: number | null) => void
  toggleSidebar: () => void
  setCharacterShortcuts: (enabled: boolean) => void
  setHooks: (hooks: Hooks) => void
  setWalkthroughModel: (model: string) => void
}

const KEY = 'gc.layout'
const tabs: DockTab[] = ['terminal', 'changes', 'context', 'files', 'trajectory', 'preview']

function validDock(tab: unknown): tab is DockTab {
  return tabs.some((known) => known === tab)
}

const clamp = (px: number, min: number, max: number) => Math.round(Math.min(max, Math.max(min, px)))

function readWidths(raw: unknown): Layout['widths'] {
  const widths: Layout['widths'] = {}
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return widths
  for (const tab of tabs) {
    const px = (raw as Record<string, unknown>)[tab]
    if (typeof px === 'number' && Number.isFinite(px)) widths[tab] = clamp(px, DOCK_MIN, DOCK_MAX)
  }
  return widths
}

const defaults: Layout = { mode: 'agents', dock: null, focus: false, wrap: false, widths: {}, sidebarWidth: null, sidebar: true, hooks: 'some', characterShortcuts: true, walkthroughModel: '' }

export function loadLayout(): Layout {
  try {
    const raw = JSON.parse(localStorage.getItem(KEY) ?? '{}') as Record<string, unknown>
    return {
      mode: raw.mode === 'terminal' || raw.mode === 'diagnostics' || raw.mode === 'server' ? raw.mode : 'agents',
      dock: validDock(raw.dock) ? raw.dock : null,
      focus: raw.focus === true,
      wrap: raw.wrap === true,
      widths: readWidths(raw.widths),
      sidebarWidth: typeof raw.sidebarWidth === 'number' && Number.isFinite(raw.sidebarWidth) ? clamp(raw.sidebarWidth, SIDEBAR_MIN, SIDEBAR_MAX) : null,
      sidebar: raw.sidebar !== false,
      hooks: raw.hooks === 'off' || raw.hooks === 'all' ? raw.hooks : 'some',
      characterShortcuts: raw.characterShortcuts !== false,
      walkthroughModel: typeof raw.walkthroughModel === 'string' ? raw.walkthroughModel : '',
    }
  } catch {
    return { ...defaults }
  }
}

function save(layout: Layout) {
  const { mode, dock, focus, wrap, widths, sidebarWidth, sidebar, hooks, characterShortcuts, walkthroughModel } = layout
  try {
    localStorage.setItem(KEY, JSON.stringify({ mode, dock, focus, wrap, widths, sidebarWidth, sidebar, hooks, characterShortcuts, walkthroughModel }))
  } catch {
    // storage unavailable: the layout lasts for this page only
  }
}

// Focus mode keeps the session tools closed. Changes and Context are
// available for the kinds of sessions they describe.
export function visibleDock(layout: Pick<Layout, 'dock' | 'focus'>, hasProjectSession = true, hasNative = false, hasSession = hasProjectSession): Dock {
  if (layout.focus) return null
  if (layout.dock === 'changes' && !hasProjectSession) return null
  if (layout.dock === 'context' && !hasNative) return null
  if ((layout.dock === 'files' || layout.dock === 'trajectory' || layout.dock === 'preview') && !hasSession) return null
  return layout.dock
}

// CROWDED covers the desktop layout with room for only one side panel
// alongside the chat. Changes, Context, Files and Trajectory can overlay the chat there.
export const CROWDED = '(min-width: 721px) and (max-width: 1100px)'

const crowdedNow = () => typeof window !== 'undefined' && !!window.matchMedia?.(CROWDED).matches

export function canOverlayChat(dock: Dock): boolean {
  return dock === 'changes' || dock === 'context' || dock === 'files' || dock === 'trajectory' || dock === 'preview'
}

export function sidebarShown(layout: Pick<Layout, 'sidebar' | 'focus'>, dock: Dock, crowded: boolean): boolean {
  return layout.sidebar && !layout.focus && !(crowded && dock !== null && !canOverlayChat(dock))
}

export const useLayoutStore = create<LayoutStore>((set, get) => {
  const update = (patch: Partial<Layout>) => {
    set(patch)
    save(get())
  }
  return {
    ...loadLayout(),
    setMode: (mode) => update({ mode }),
    toggleDock: (tab) => {
      if (get().dock === tab) return update({ dock: null })
      // Changes are a session's: without one there is nothing to open.
      if (tab === 'changes' && !hasProjectSession(useSessionStore.getState())) return
      if (tab === 'context' && !hasNativeSession(useSessionStore.getState())) return
      update({ dock: tab })
    },
    toggleFocus: () => update({ focus: !get().focus }),
    toggleWrap: () => update({ wrap: !get().wrap }),
    setDockWidth: (tab, px) => {
      const widths = { ...get().widths }
      if (px === null) delete widths[tab]
      else widths[tab] = clamp(px, DOCK_MIN, DOCK_MAX)
      update({ widths })
    },
    setCharacterShortcuts: (characterShortcuts) => update({ characterShortcuts }),
    setHooks: (hooks) => update({ hooks }),
    setWalkthroughModel: (walkthroughModel) => update({ walkthroughModel }),
    setSidebarWidth: (px) => update({ sidebarWidth: px === null ? null : clamp(px, SIDEBAR_MIN, SIDEBAR_MAX) }),
    toggleSidebar: () => {
      const layout = get()
      // Crowded out by the dock: bringing the sessions back collapses the dock.
      if (layout.sidebar && crowdedNow()) {
        const state = useSessionStore.getState()
        const dock = visibleDock(layout, hasProjectSession(state), hasNativeSession(state), Boolean(state.activeId))
        if (dock && !canOverlayChat(dock)) return update({ dock: null })
      }
      update({ sidebar: !layout.sidebar })
    },
  }
})

export function hasNativeSession({ sessions, activeId }: Pick<ReturnType<typeof useSessionStore.getState>, 'sessions' | 'activeId'>) {
  return sessions.some((session) => session.id === activeId && session.agent === 'native')
}

export function hasProjectSession({ sessions, activeId }: Pick<ReturnType<typeof useSessionStore.getState>, 'sessions' | 'activeId'>) {
  return Boolean(activeId && !sessions.find((session) => session.id === activeId)?.chatWorkspace)
}

// useLayoutVars is the grid's dragged widths, as CSS variables: the open
// dock's and the sidebar's. Without them each takes its default width.
export function useLayoutVars(dock: Dock): CSSProperties {
  const dockWidth = useLayoutStore((s) => (dock ? s.widths[dock] : undefined))
  const sidebarWidth = useLayoutStore((s) => s.sidebarWidth)
  const vars: Record<string, string> = {}
  if (dockWidth) vars['--dock-w'] = `${dockWidth}px`
  if (sidebarWidth) vars['--sidebar-w'] = `${sidebarWidth}px`
  return vars as CSSProperties
}

export function resetLayout() {
  useLayoutStore.setState(loadLayout())
}
