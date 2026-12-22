import type { AgentKind } from './api'

export type SessionDestination = 'project' | 'chat'

function readPreference(key: string): string {
  try {
    return localStorage.getItem(key) ?? ''
  } catch {
    return ''
  }
}

function writePreference(key: string, value: string): void {
  try {
    localStorage.setItem(key, value)
  } catch {
    // The next start uses the default if storage is unavailable.
  }
}

export function lastSessionDestination(): SessionDestination {
  return readPreference('gc.lastSessionDestination') === 'chat' ? 'chat' : 'project'
}

export function rememberSessionDestination(destination: SessionDestination): void {
  writePreference('gc.lastSessionDestination', destination)
}

export const sessionAgents: [AgentKind, string][] = [['claude', 'Claude'], ['codex', 'Codex'], ['opencode', 'OpenCode'], ['antigravity', 'Antigravity'], ['native', 'Native']]

export function lastAgent(): AgentKind {
  const saved = readPreference('gc.lastAgent')
  return sessionAgents.find(([agent]) => agent === saved)?.[0] ?? 'claude'
}

export function rememberAgent(agent: AgentKind): void {
  writePreference('gc.lastAgent', agent)
}

export function lastFolder(): string {
  return readPreference('gc.lastFolder')
}

export function rememberFolder(cwd: string): void {
  writePreference('gc.lastFolder', cwd)
}
