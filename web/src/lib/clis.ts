import { create } from 'zustand'
import { listAgents, type AgentKind, type CLIStatus, type AgentCapabilities } from './api'

// useCLIs knows which agent CLIs the server found on its PATH, so the
// new-session form offers only agents that can start. Until the server
// answers (or when it can't), every CLI is assumed to be there: the server
// still refuses a missing one in plain words.
interface CLIs {
  clis: CLIStatus[]
  load: () => Promise<void>
}

export const useCLIs = create<CLIs>((set) => ({
  clis: [],
  load: async () => {
    try {
      set({ clis: await listAgents() })
    } catch {
      // keep what was known
    }
  },
}))

export function missingCLIs(clis: CLIStatus[]): AgentKind[] {
  return clis.filter((c) => !c.found).map((c) => c.agent)
}

// isAgentEnabled reports whether the server enabled this agent (e.g. not
// hidden via -no-claude, -no-opencode, or -no-antigravity). Before /api/agents
// loads, clis is empty and all agents are assumed enabled.
export function isAgentEnabled(clis: CLIStatus[], agent: AgentKind): boolean {
  return agent === 'native' || clis.length === 0 || clis.some((c) => c.agent === agent)
}

// cliMissingText is the server's own sentence for a missing CLI.
export function cliMissingText(status: CLIStatus): string {
  const name = status.name ?? (status.agent === 'native' ? 'Native' : status.agent === 'claude' ? 'Claude Code' : status.agent === 'opencode' ? 'OpenCode' : status.agent === 'antigravity' ? 'Antigravity' : 'Codex')
  return `${name} CLI not found on PATH${status.hint ? `. Install it with ${status.hint}` : ''}`
}

export function resetCLIs(): void {
  useCLIs.setState({ clis: [] })
}

export function useCapabilities(agent: AgentKind): AgentCapabilities {
  const caps = useCLIs((s) => s.clis.find((c) => c.agent === agent)?.capabilities)
  if (!caps && agent === 'native') return { steer: true, images: true, fork: true, subagents: true, permissionModes: true, approvalReviewer: false, login: true, quotas: false, historyImport: false }
  if (!caps && agent === 'antigravity') return { steer: false, images: true, fork: true, subagents: true, permissionModes: true, approvalReviewer: false, login: false, quotas: true, historyImport: false }
  return caps ?? { steer: true, images: true, fork: true, subagents: true, permissionModes: agent !== 'opencode', approvalReviewer: agent === 'codex', login: agent === 'codex', quotas: agent !== 'opencode', historyImport: agent !== 'opencode' }
}
