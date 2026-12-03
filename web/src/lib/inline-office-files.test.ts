import { expect, it } from 'vitest'
import { inlineOfficeFileMarker, inlineOfficeFileSpans, isOfficeFile, loadOfficeMode, officeFileURLs, removeInlineOfficeFile, saveOfficeMode } from './inline-office-files'

it('recognizes office formats and renders opaque attachment markers safely', () => {
  expect(isOfficeFile('plan.PPTX')).toBe(true)
  expect(isOfficeFile('plan.pdf')).toBe(false)
  const file = { name: 'Report @"elsewhere"', id: 'a'.repeat(32) + '.docx', office: true as const }
  const marker = inlineOfficeFileMarker(file)
  const draft = 'Read ' + marker
  expect(marker).not.toContain(file.name)
  expect(inlineOfficeFileSpans(draft)).toEqual([{ ...file, from: 5, to: draft.length }])
  expect(removeInlineOfficeFile(draft, file.id)).toBe('Read ')
  expect(removeInlineOfficeFile(draft, 'missing')).toEqual(draft)
  expect(inlineOfficeFileSpans(marker.replace(file.id, '../plan.docx'))).toEqual([])
  expect(officeFileURLs('s', file.id, 'Plan A.docx').download).toContain('?name=Plan%20A.docx')
})

it('asks by default and can remember either Office choice', () => {
  saveOfficeMode('ask')
  expect(loadOfficeMode()).toBe('ask')
  saveOfficeMode('original')
  expect(loadOfficeMode()).toBe('original')
  saveOfficeMode('text')
  expect(loadOfficeMode()).toBe('text')
  saveOfficeMode('ask')
})
