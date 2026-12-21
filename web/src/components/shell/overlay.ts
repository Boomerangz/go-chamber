import { create } from 'zustand'

// Overlay is the keyboard sheet open over the app: the switcher, the
// shortcut list or the settings.
export type Overlay = 'switcher' | 'help' | 'settings' | 'multi-run' | 'new-session' | 'new-chat' | 'scheduled-tasks' | 'project-knowledge' | 'requests' | 'app-menu' | 'accounts' | null

export interface SettingsTarget {
  page: string
  tab?: string
  setting?: string
}

export const useOverlay = create<{
  overlay: Overlay
  settingsTarget?: SettingsTarget
  accountsVisited?: boolean
  newSessionFolder?: string
  multiRunFolder: string
  multiRunSource?: string
  multiRunGroup?: string
  knowledgeFolder?: string
  knowledgeEntry?: string
}>(
  () => ({ overlay: null, multiRunFolder: '' }),
)

// openShortcuts shows the shortcut list, as ? does.
export function openShortcuts(): void {
  useOverlay.setState({ overlay: 'help' })
}

// openSettings shows the settings, as a comma does.
export function openSettings(): void {
  useOverlay.setState({ overlay: 'settings', settingsTarget: undefined })
}

// openSettingsAt jumps directly to a specific Settings page, tab, or setting.
export function openSettingsAt(target: SettingsTarget): void {
  useOverlay.setState({ overlay: 'settings', settingsTarget: target })
}

export function openRequests(): void {
  useOverlay.setState({ overlay: 'requests' })
}

export function openAccounts(): void {
  useOverlay.setState({ overlay: 'accounts', accountsVisited: true })
}

export function openAppMenu(): void {
  useOverlay.setState({ overlay: 'app-menu' })
}

export function openNewSessionDraft(): void {
  useOverlay.setState({ overlay: 'new-session', newSessionFolder: undefined })
}

export function openProjectSessionDraft(folder = ''): void {
  useOverlay.setState({ overlay: 'new-session', newSessionFolder: folder })
}

export function openNewChatDraft(): void {
  useOverlay.setState({ overlay: 'new-chat' })
}

export function openScheduledTasks(): void {
  useOverlay.setState({ overlay: 'scheduled-tasks' })
}

export function openProjectKnowledge(folder: string, entry?: string): void {
  useOverlay.setState({ overlay: 'project-knowledge', knowledgeFolder: folder, knowledgeEntry: entry })
}

export function openMultiRun(folder: string, source?: string): void {
  useOverlay.setState({ overlay: 'multi-run', multiRunFolder: folder, multiRunSource: source, multiRunGroup: undefined })
}

export function openMultiRunGroup(folder: string, group: string): void {
  useOverlay.setState({ overlay: 'multi-run', multiRunFolder: folder, multiRunSource: undefined, multiRunGroup: group })
}
