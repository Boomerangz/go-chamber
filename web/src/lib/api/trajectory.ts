import { request } from './http'

export interface TrajectoryUsage {
  inputTokens?: number
  outputTokens?: number
  totalTokens?: number
  costUsd?: number
  source?: string
  reported: boolean
}

export interface TrajectoryRecord {
  id: string
  kind: string
  name?: string
  status?: string
  parentId?: string
  agentId?: string
  startedAt?: string
  endedAt?: string
  durationMs?: number
  ttftMs?: number
  waitedMs?: number
  input?: string
  inputTruncated?: boolean
  output?: string
  outputTruncated?: boolean
  outputBytes?: number
  exitCode?: number
  path?: string
  diff?: string
  diffTruncated?: boolean
}

export interface TrajectoryTurn {
  key: string
  number: number
  startedAt?: string
  endedAt?: string
  durationMs?: number
  status: string
  result?: { isError?: boolean; stopped?: boolean; error?: string; interruptionReason?: string }
  usage: TrajectoryUsage
  records: TrajectoryRecord[]
  truncated?: boolean
}

export interface TrajectoryPage {
  turns: TrajectoryTurn[]
  before: number
  hasMore: boolean
  lastSeq: number
}

export function getTrajectory(id: string, before?: number, limit = 5, signal?: AbortSignal): Promise<TrajectoryPage> {
  const qs = new URLSearchParams({ limit: String(limit) })
  if (before && before > 0) qs.set('before', String(before))
  return request<TrajectoryPage>(`/api/sessions/${encodeURIComponent(id)}/trajectory?${qs}`, { signal })
}

