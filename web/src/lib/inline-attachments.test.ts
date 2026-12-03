import { expect, it } from 'vitest'
import { inlineImageMarker, inlineAttachmentNames, inlineImageSpans, insertInlineAttachments, mapDraftSelection, removeInlineImage } from './inline-attachments'

const first = { id: 'a'.repeat(32) + '.png', name: 'screen "before".png' }
const second = { id: 'b'.repeat(32) + '.gif', name: 'animation (after).gif' }

it('uses the uploaded identity and preserves names and inline ordering', () => {
  const a = inlineImageMarker(first)
  const b = inlineImageMarker(second)
  const text = `one ${a} then ${b} not @image(../file,"no")`
  expect(inlineImageSpans(text)).toEqual([
    { ...first, from: 4, to: 4 + a.length },
    { ...second, from: 10 + a.length, to: 10 + a.length + b.length },
  ])
  expect(inlineImageSpans(a.replace('screen', 'invalid\\q') + b)).toEqual([{ ...second, from: a.length + 3, to: a.length + 3 + b.length }])
})

it('places a batch at the selected text and keeps the original words separated', () => {
  const a = inlineImageMarker(first)
  const b = inlineImageMarker(second)
  expect(insertInlineAttachments('ab XX cd', [first, second], { from: 3, to: 5 })).toEqual({ text: `ab ${a} ${b} cd`, caret: 5 + a.length + b.length })
  expect(insertInlineAttachments('abcd', [first], { from: 2, to: 2 }).text).toBe(`ab ${a} cd`)
  expect(insertInlineAttachments('', [second], { from: 0, to: 0 }).text).toBe(b)
})

it('tracks a pending insertion across edits before, after and at its location', () => {
  const caret = { from: 3, to: 3 }
  expect(mapDraftSelection('ab cd', 'ab cd', caret)).toEqual(caret)
  expect(mapDraftSelection('ab cd', '! ab cd', caret)).toEqual({ from: 5, to: 5 })
  expect(mapDraftSelection('ab cd', 'ab cd?!', caret)).toEqual(caret)
  expect(mapDraftSelection('ab cd', 'ab ?cd', caret)).toEqual({ from: 4, to: 4 })
  expect(mapDraftSelection('ab cd', 'abcd', caret)).toEqual({ from: 2, to: 2 })
  expect(mapDraftSelection('ab XX cd', 'ab YY cd', { from: 3, to: 5 })).toEqual({ from: 5, to: 5 })
})

it('removes only the selected image and can display a draft without storage IDs', () => {
  const a = inlineImageMarker(first)
  const b = inlineImageMarker(second)
  const text = `before ${a}, ${b}, again ${a}`
  expect(removeInlineImage(text, first.id)).toBe(`before , ${b}, again `)
  expect(inlineAttachmentNames(text)).toBe(`before [${first.name}], [${second.name}], again [${first.name}]`)
})
