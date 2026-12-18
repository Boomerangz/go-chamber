import type { AgentKind, ModelInfo, Session } from './api'

// effortsFor lists the efforts to offer: the chosen model's, or for the
// default model every effort any model accepts.
export function effortsFor(models: ModelInfo[], modelId: string): string[] {
  const chosen = models.find((m) => m.id === modelId) ?? (modelId === '' ? models.find((m) => m.default) : undefined)
  if (chosen) return chosen.efforts ?? []
  const all: string[] = []
  for (const m of models) for (const e of m.efforts ?? []) if (!all.includes(e)) all.push(e)
  return all
}

function dedupeProvider(name: string): string {
  return name.replace(/^([^:]+):\s+(?=\1\b)/i, '')
}

export function modelLabel(models: ModelInfo[], session: Pick<Session, 'model' | 'effort'>): string {
  const raw = session.model ? models.find((m) => m.id === session.model)?.name ?? session.model : 'Default model'
  const name = dedupeProvider(raw)
  return session.effort ? `${name} · ${session.effort}` : name
}

// neverAsks lists the permission modes in which the agent acts without
// asking first: Claude's bypass and Codex's full access.
const neverAsks = new Set(['bypassPermissions', 'full-access', 'danger-full-access'])

export function isDangerousMode(mode: string | undefined): boolean {
  return mode !== undefined && neverAsks.has(mode)
}

export function supportsImages(agent: AgentKind, models: ModelInfo[] | undefined, model: string): boolean {
  if (agent !== 'opencode') return true
  const selected = models?.find((m) => model ? m.id === model : m.default)
  return selected?.images === true
}
