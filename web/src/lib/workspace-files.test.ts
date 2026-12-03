import { expect, it } from 'vitest'
import { insertWorkspaceFile, workspaceFileMarker, workspaceFileSpans } from './workspace-files'

it('keeps exact draft offsets for quoted paths and leaves bare mentions as text', () => {
  const marker = workspaceFileMarker('src/q"uote and space.ts')
  const text = `Use (${marker}) with @src/other.ts and email@"ignored.ts".`
  expect(workspaceFileSpans(text)).toEqual([{ path: 'src/q"uote and space.ts', from: 5, to: 5 + marker.length }])
  expect(workspaceFileSpans('@"bad\\q" @"" @"partial')).toEqual([])
  expect(workspaceFileSpans(`${marker} ${marker}`)).toHaveLength(2)
})

it('inserts a chosen file at the selection and places the caret after its separator', () => {
  const marker = workspaceFileMarker('notes.txt')
  expect(insertWorkspaceFile('before SELECT after', 'notes.txt', 7, 13)).toEqual({ text: `before ${marker} after`, caret: 8 + marker.length })
  expect(insertWorkspaceFile('beforeafter', 'notes.txt', 6, 6)).toEqual({ text: `before ${marker} after`, caret: 8 + marker.length })
  expect(insertWorkspaceFile('', 'notes.txt', 0, 0)).toEqual({ text: `${marker} `, caret: marker.length + 1 })
  expect(insertWorkspaceFile('before', 'notes.txt', 6, 6)).toEqual({ text: `before ${marker} `, caret: 8 + marker.length })
})
