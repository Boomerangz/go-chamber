import { describe, expect, it } from 'vitest'
import { basename, compactCost, compactCount, count, displayStatus, lineCount, resetLabel, windowLabel } from './format'
import { initialChat } from './events'

describe('windowLabel', () => {
  it('uses the window duration when the agent reports one', () => {
    expect(windowLabel({ name: 'primary', usedPct: 1, status: '300m' })).toBe('5h window')
    expect(windowLabel({ name: 'secondary', usedPct: 1, status: '10080m' })).toBe('7d window')
    expect(windowLabel({ name: 'primary', usedPct: 1, status: '45m' })).toBe('45m window')
    expect(windowLabel({ name: 'primary', usedPct: 1, status: '90m' })).toBe('90m window')
  })

  it('names known Claude windows', () => {
    expect(windowLabel({ name: 'five_hour', usedPct: 1, status: 'allowed' })).toBe('5h window')
    expect(windowLabel({ name: 'seven_day', usedPct: 1 })).toBe('7d window')
    expect(windowLabel({ name: 'seven_day_opus', usedPct: 1 })).toBe('7d Opus')
    expect(windowLabel({ name: 'seven_day_sonnet', usedPct: 1 })).toBe('7d Sonnet')
  })

  it('falls back to the raw name without underscores', () => {
    expect(windowLabel({ name: 'weird_window', usedPct: 1 })).toBe('weird window')
  })
})

describe('resetLabel', () => {
  const now = new Date('2026-09-25T12:00:00Z')

  it('hides missing, invalid and zero times', () => {
    expect(resetLabel(undefined, now)).toBeNull()
    expect(resetLabel('garbage', now)).toBeNull()
    expect(resetLabel('0001-01-01T00:00:00Z', now)).toBeNull()
  })

  it('shows time left relative to now', () => {
    // Once the time has passed the window has reset; its number is old.
    // past: says when it reset, so it doesn't read like a command
    expect(resetLabel('2026-09-25T12:00:00Z', now)).toBe('reset just now')
    expect(resetLabel('2026-09-25T11:59:20Z', now)).toBe('reset just now')
    expect(resetLabel('2026-09-25T11:00:00Z', now)).toBe('reset 1h ago')
    expect(resetLabel('2026-09-25T11:48:00Z', now)).toBe('reset 12m ago')
    expect(resetLabel('2026-09-09T10:00:00Z', now)).toBe('reset 16d ago')
    expect(resetLabel('2026-09-25T11:59:00Z', now)).toBe('reset 1m ago')
    expect(resetLabel('2026-09-24T12:00:00Z', now)).toBe('reset 1d ago')
    expect(resetLabel('2026-09-25T12:12:30Z', now)).toBe('resets in 12m')
    expect(resetLabel('2026-09-25T12:00:30Z', now)).toBe('resets in 1m')
    expect(resetLabel('2026-09-25T14:14:00Z', now)).toBe('resets in 2h 14m')
    expect(resetLabel('2026-09-25T15:00:00Z', now)).toBe('resets in 3h')
    expect(resetLabel('2026-09-28T16:00:00Z', now)).toBe('resets in 3d 4h')
    expect(resetLabel('2026-09-27T12:00:00Z', now)).toBe('resets in 2d')
  })
})

describe('basename', () => {
  it('returns the last path segment', () => {
    expect(basename('/tmp/proj')).toBe('proj')
    expect(basename('/tmp/proj/')).toBe('proj')
    expect(basename('/')).toBe('/')
    expect(basename('rel')).toBe('rel')
  })
})

describe('displayStatus', () => {
  it('prefers the live chat status once events arrived', () => {
    const chat = { ...initialChat('detached'), lastSeq: 3, status: 'running' as const }
    expect(displayStatus(chat, { status: 'idle' })).toBe('running')
  })

  it('falls back to the session status without history', () => {
    expect(displayStatus(initialChat('detached'), { status: 'interrupted' })).toBe('interrupted')
    expect(displayStatus(initialChat('detached'), undefined)).toBe('detached')
  })
})

describe('count and lineCount', () => {
  it('write numbers one way everywhere, grouped by thousands', () => {
    expect(count(7)).toBe('7')
    expect(count(10000)).toBe('10,000')
    expect(lineCount(1)).toBe('1 line')
    expect(lineCount(0)).toBe('0 lines')
    expect(lineCount(12001)).toBe('12,001 lines')
  })
})

describe('compactCount and compactCost', () => {
  it('shortens large token counts while keeping small ones exact', () => {
    expect(compactCount(678)).toBe('678')
    expect(compactCount(1000)).toBe('1k')
    expect(compactCount(12345)).toBe('12.3k')
    expect(compactCount(23722)).toBe('23.7k')
    expect(compactCount(124500)).toBe('125k')
    expect(compactCount(999950)).toBe('1M')
    expect(compactCount(4959546)).toBe('4.96M')
    expect(compactCount(12340000)).toBe('12.3M')
  })

  it('formats costs cleanly by magnitude', () => {
    expect(compactCost(1.4489)).toBe('$1.45')
    expect(compactCost(0.5)).toBe('$0.50')
    expect(compactCost(0.01234)).toBe('$0.012')
    expect(compactCost(0.0005)).toBe('$0.0005')
  })
})
