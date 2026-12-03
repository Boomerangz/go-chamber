import { expect, it } from 'vitest'
import { inlineTextFileMarker, inlineTextFileSpans, previewInlineTextFile, readInlineTextFile, removeInlineTextFile, tooManyLocalTextFiles } from './inline-text-files'

const id = 'a'.repeat(32)
const original = { id, name: 'Имя @"private.txt"', text: 'Речь\nПример https://github.com/acme/pull/1\n' }

it('round-trips a UTF-8 snapshot and removes exactly its card', () => {
  const token = inlineTextFileMarker(original)
  expect(token).not.toContain('private.txt')
  const draft = `Compare ${token}, please`
  const [card] = inlineTextFileSpans(draft)
  expect(card).toMatchObject({ id, name: original.name, from: 8, to: 8 + token.length })
  expect(previewInlineTextFile(card!.encoded)).toBe(original.text)
  expect(removeInlineTextFile(draft, id)).toBe('Compare , please')
  expect(removeInlineTextFile(draft, 'missing')).toBe(draft)
  expect(previewInlineTextFile('_invalid')).toBeUndefined()
})

it('reads only bounded UTF-8 text and preserves empty files', async () => {
  const bytes = (data: number[]) => ({ name: 'local.txt', size: data.length, arrayBuffer: async () => Uint8Array.from(data).buffer })
  await expect(readInlineTextFile(bytes([]))).resolves.toMatchObject({ name: 'local.txt', text: '' })
  await expect(readInlineTextFile(bytes([0]))).rejects.toThrow('UTF-8')
  await expect(readInlineTextFile(bytes([255]))).rejects.toThrow('UTF-8')
  await expect(readInlineTextFile({ ...bytes([]), size: 32769 })).rejects.toThrow('32 KiB')
  await expect(readInlineTextFile({ ...bytes([]), name: 'x'.repeat(1025) })).rejects.toThrow('file name')
})

it('applies local upload count and byte limits without double-counting the same attachment', () => {
  const encoded = btoa('x'.repeat(32768))
  const piece = { id, encoded }
  expect(tooManyLocalTextFiles([piece, { ...piece, id: 'other' }, piece])).toBe(false)
  expect(tooManyLocalTextFiles([piece, { ...piece, id: 'other' }, { id: 'third', encoded: 'YQ==' }])).toBe(true)
  expect(tooManyLocalTextFiles(Array.from({ length: 9 }, (_, i) => ({ id: String(i), encoded: '' })))).toBe(true)
})
