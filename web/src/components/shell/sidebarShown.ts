import { CROWDED, hasNativeSession, hasProjectSession, sidebarShown, useLayoutStore, visibleDock } from '../../stores/layout'
import { useSessionStore } from '../../stores/session'
import { useMedia } from '../chat/useMedia'

// useSidebarShown reports whether there is room for the sessions list around split docks.
export function useSidebarShown(): boolean {
  const crowded = useMedia(CROWDED)
  const sidebar = useLayoutStore((s) => s.sidebar)
  const focus = useLayoutStore((s) => s.focus)
  const dock = useLayoutStore((s) => s.dock)
  const layout = { sidebar, focus, dock }
  const hasProject = useSessionStore(hasProjectSession)
  const hasNative = useSessionStore(hasNativeSession)
  return sidebarShown(layout, visibleDock(layout, hasProject, hasNative), crowded)
}
