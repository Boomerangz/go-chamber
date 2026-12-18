import type { QuotaWindow, Session, SessionStatus } from './api'
import type { ChatState } from './events'

const claudeWindows: Record<string, string> = {
  five_hour: '5h window',
  seven_day: '7d window',
  seven_day_opus: '7d Opus',
  seven_day_sonnet: '7d Sonnet',
}

// windowLabel names a rate-limit window for people: Codex reports its
// duration in minutes ("300m"), Claude a well-known key ("five_hour").
export function windowLabel(w: QuotaWindow): string {
  const minutes = /^(\d+)m$/.exec(w.status ?? '')
  if (minutes) return `${duration(Number(minutes[1]))} window`
  return claudeWindows[w.name] ?? w.name.replace(/_/g, ' ')
}

function duration(minutes: number): string {
  if (minutes % 1440 === 0) return `${minutes / 1440}d`
  if (minutes % 60 === 0) return `${minutes / 60}h`
  return `${minutes}m`
}

function resetTime(resetsAt: string | undefined): Date | null {
  if (!resetsAt) return null
  const at = new Date(resetsAt)
  return Number.isNaN(at.getTime()) || at.getUTCFullYear() < 2000 ? null : at
}

// hasReset tells a window whose reset time has passed: the usage reported
// before it is old until fresh numbers arrive.
export function hasReset(resetsAt: string | undefined, now: Date = new Date()): boolean {
  const at = resetTime(resetsAt)
  return at !== null && at.getTime() <= now.getTime()
}

// resetLabel tells how long until a window resets, or how long ago it did
// ("reset 16d ago": a lone "reset" read like a command), or null when unknown.
export function resetLabel(resetsAt: string | undefined, now: Date = new Date()): string | null {
  const at = resetTime(resetsAt)
  if (!at) return null
  const ms = at.getTime() - now.getTime()
  if (ms <= 0) {
    const ago = Math.floor(-ms / 60_000)
    if (ago < 1) return 'reset just now'
    if (ago < 60) return `reset ${ago}m ago`
    if (ago < 1440) return `reset ${Math.floor(ago / 60)}h ago`
    return `reset ${Math.floor(ago / 1440)}d ago`
  }
  const mins = Math.max(1, Math.floor(ms / 60_000))
  const days = Math.floor(mins / 1440)
  const hours = Math.floor((mins % 1440) / 60)
  const rest = mins % 60
  if (days > 0) return `resets in ${days}d${hours ? ` ${hours}h` : ''}`
  if (hours > 0) return `resets in ${hours}h${rest ? ` ${rest}m` : ''}`
  return `resets in ${rest}m`
}

const numbers = new Intl.NumberFormat('en-US')

// count writes a number the one way the app writes numbers: "12,001".
export function count(n: number): string {
  return numbers.format(n)
}

function trimZeros(text: string): string {
  return text.replace(/\.?0+$/, '')
}

// compactCount shortens large token totals for turn footers ("4.96M", "23.7k").
export function compactCount(n: number): string {
  const abs = Math.abs(n)
  if (abs < 1000) return String(n)
  if (abs < 999_500) {
    return abs < 100_000 ? `${trimZeros((n / 1000).toFixed(1))}k` : `${Math.round(n / 1000)}k`
  }
  return abs < 10_000_000 ? `${trimZeros((n / 1_000_000).toFixed(2))}M` : `${trimZeros((n / 1_000_000).toFixed(1))}M`
}

// compactCost keeps dollar figures scannable without losing small-turn precision.
export function compactCost(usd: number): string {
  const abs = Math.abs(usd)
  if (abs >= 0.1) return `$${usd.toFixed(2)}`
  if (abs >= 0.001) return `$${usd.toFixed(3)}`
  return `$${usd.toFixed(4)}`
}

// lineCount says how many lines: "1 line", "12,001 lines".
export function lineCount(n: number): string {
  return `${count(n)} ${n === 1 ? 'line' : 'lines'}`
}

export function basename(path: string): string {
  const parts = path.split('/').filter(Boolean)
  return parts.length ? parts[parts.length - 1] : path
}

// displayStatus picks the status shown for the open session: the live chat
// once any event arrived, otherwise the stored session (history is not
// persisted across restarts, so an interrupted session has no events).
export function displayStatus(chat: ChatState, session: Pick<Session, 'status'> | undefined): SessionStatus {
  if (chat.lastSeq > 0) return chat.status
  return session?.status ?? chat.status
}
