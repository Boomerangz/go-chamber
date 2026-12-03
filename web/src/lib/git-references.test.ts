import { describe, expect, it } from 'vitest'
import {
  findGitReferences, gitReferenceDiffBytes, insertGitReferences, joinGitReferenceDrafts, messageWithGitReferences, removeGitReference, splitGitReferences,
} from './git-references'

describe('Native Git references', () => {
  const issue = 'https://github.com/acme/project/issues/17'
  const mr = 'https://gitlab.com/acme/team/project/-/merge_requests/21'
  const item = { url: issue, number: 17, kind: 'issue' as const, title: 'Retry timer', body: 'Description of the retry timer', state: 'open', updated: '' }

  it('keeps the selected PR diff with its revision across draft recovery', () => {
    const url = 'https://github.com/acme/project/pull/17'
    const diff = { base: 'b'.repeat(40), head: 'a'.repeat(40), snapshot: '1'.repeat(64), files: [{ path: 'file.go', diff: '-old\n+new\n' }] }
    const previewed = { ...item, url, kind: 'pull-request' as const, head: 'c'.repeat(40), diff }
    const raw = messageWithGitReferences(`Review ${url}`, [previewed])
    const recovered = splitGitReferences(joinGitReferenceDrafts([raw, 'Focus on the parser.']))
    expect(recovered.text).toBe(`Review ${url}\n\nFocus on the parser.`)
    expect(recovered.references).toEqual([expect.objectContaining({ url, head: diff.head, diff })])
    expect(messageWithGitReferences('Focus on the parser.', [previewed])).toBe('Focus on the parser.')
    const multibyte = { ...previewed, diff: { ...diff, files: [{ path: 'file.go', diff: '+содержание\n' }] } }
    expect(gitReferenceDiffBytes([item, multibyte])).toBe(new TextEncoder().encode(JSON.stringify(multibyte.diff.files)).length)
  })

  it('inserts selected links at a text selection and skips links already in the surrounding draft', () => {
    expect(insertGitReferences('Before selection after', [issue, mr], 7, 16)).toEqual({
      text: `Before ${issue} ${mr} after`, caret: 8 + issue.length + mr.length,
    })
    const text = `Before ${issue} after`
    expect(insertGitReferences(text, [issue], 6, 6)).toEqual({ text, caret: 6 })
    expect(insertGitReferences('Look:', [issue], 5, 5)).toEqual({ text: `Look: ${issue}`, caret: 6 + issue.length })
    expect(findGitReferences(insertGitReferences('Look.continue', [issue], 4, 4).text)).toEqual([issue])
  })

  it('finds supported references in prose and normalizes alternate views', () => {
    expect(findGitReferences(`Compare (${issue}#issuecomment-12), ${mr}/diffs and ${issue}.\n` +
      'Leave https://github.com/acme/project/wiki and https://github.com.example/acme/project/issues/17 as text.'))
      .toEqual([issue, mr])
  })

  it('removes the chosen reference wherever it still appears in the message', () => {
    expect(removeGitReference(`Compare (${issue}#issuecomment-12) and ${mr}. Also ${issue}.`, issue))
      .toBe(`Compare () and ${mr}. Also .`)
  })

  it('keeps the original draft recoverable and sends a snapshot of each referenced item', () => {
    const draft = `Read this: ${issue}`
    const sent = messageWithGitReferences(draft, [item])
    expect(sent).toContain('Description of the retry timer')
    expect(splitGitReferences(sent)).toEqual({ text: draft, references: [expect.objectContaining({ url: issue, title: 'Retry timer' })] })
    expect(messageWithGitReferences(sent, [item])).toBe(sent)
    expect(messageWithGitReferences(`Read ${mr}`, [item])).toBe(`Read ${mr}`)
    expect(splitGitReferences('A regular message')).toEqual({ text: 'A regular message', references: [] })
  })
})
