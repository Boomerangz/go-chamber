import { describe, expect, it } from 'vitest'
import { CHAMBER_PALETTE, findScheme, schemes, tokens, type Palette } from './schemes'

function luminance(hex: string): number {
  const [r, g, b] = [1, 3, 5].map((i) => {
    const c = parseInt(hex.slice(i, i + 2), 16) / 255
    return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4
  }) as [number, number, number]
  return 0.2126 * r + 0.7152 * g + 0.0722 * b
}

function contrast(a: string, b: string): number {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x) as [number, number]
  return (hi + 0.05) / (lo + 0.05)
}

const sheets: [string, Palette, boolean][] = [
  ['Chamber light', CHAMBER_PALETTE.light, false],
  ['Chamber dark', CHAMBER_PALETTE.dark, true],
  ...schemes.flatMap((s) => [
    [`${s.name} light`, s.light, false],
    [`${s.name} dark`, s.dark, true],
  ] as [string, Palette, boolean][]),
]

describe('colour schemes', () => {
  it('have unique ids and a dark and a light palette each', () => {
    expect(new Set(schemes.map((s) => s.id)).size).toBe(schemes.length)
    expect(sheets).toHaveLength((schemes.length + 1) * 2)
  })

  it('includes both classic schemes and color-frame schemes', () => {
    expect(findScheme('solarized')).toBeDefined()
    expect(findScheme('nord')).toBeDefined()
    expect(findScheme('lime')?.light.chrome).toBeDefined()
    expect(findScheme('mustard')?.light.chrome).toBeDefined()
    expect(findScheme('denim')?.light.chrome).toBeDefined()
  })

  it.each(sheets)('%s reads: text, chrome, and signal colours clear 4.5:1', (_, p) => {
    for (const ink of [p.ink, p.ink2, p.ink3, p.act, p.req, p.bad]) expect(contrast(ink, p.paper)).toBeGreaterThanOrEqual(4.5)
    expect(contrast(p.ink2, p.paper2)).toBeGreaterThanOrEqual(4.5)
    expect(contrast(p.ink, p.paper3)).toBeGreaterThanOrEqual(4.5)
    expect(contrast(p.actInk, p.act)).toBeGreaterThanOrEqual(4.5)
    if (p.chrome) {
      expect(contrast(p.chrome.ink, p.chrome.bg)).toBeGreaterThanOrEqual(4.5)
      expect(contrast(p.chrome.ink2, p.chrome.bg)).toBeGreaterThanOrEqual(4.5)
      expect(contrast(p.chrome.ink, p.chrome.hover)).toBeGreaterThanOrEqual(4.5)
    }
  })

  it.each(sheets)('%s keeps its surface ladder monotonic and its rules apart', (_, p, dark) => {
    const lp1 = luminance(p.paper)
    const lp2 = luminance(p.paper2)
    const lp3 = luminance(p.paper3)
    expect(dark ? lp1 < lp2 && lp2 < lp3 : lp1 > lp2 && lp2 > lp3).toBe(true)
    expect(p.rule).not.toBe(p.paper)
    expect(p.ruleStrong).not.toBe(p.rule)
  })

  it('maps a palette onto the stylesheet tokens, including chrome frame tokens when present', () => {
    const plain = tokens(schemes[0]!.dark)
    expect(plain['--paper']).toBe(schemes[0]!.dark.paper)
    expect(plain['--chevron']).toContain(schemes[0]!.dark.ink3.slice(1))
    expect(Object.keys(plain)).toContain('--act-wash')
    expect(plain['--chrome']).toBeUndefined()

    const framed = findScheme('lime')!
    const framedTokens = tokens(framed.light)
    expect(framedTokens['--chrome']).toBe(framed.light.chrome!.bg)
    expect(framedTokens['--chrome-hover']).toBe(framed.light.chrome!.hover)
    expect(framedTokens['--chrome-ink']).toBe(framed.light.chrome!.ink)
    expect(framedTokens['--chrome-ink-2']).toBe(framed.light.chrome!.ink2)
    expect(framedTokens['--chrome-rule']).toBe(framed.light.chrome!.rule)
  })
})
