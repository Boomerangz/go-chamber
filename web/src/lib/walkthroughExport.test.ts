import { describe, expect, it } from 'vitest'
import type { Walkthrough } from './api'
import { walkthroughHTML, walkthroughMarkdown } from './walkthroughExport'

const patch = '@@ -1 +1 @@\n-old text\n+before ```` after\n+<img src="https://example.test/pixel">\n'
const walkthrough: Walkthrough = {
  status: 'ready',
  model: 'provider:reviewer',
  language: 'ru',
  stale: true,
  previousChoice: true,
  steps: [{
    title: 'Review [setup]',
    explanation: 'Uses <script>bad()</script> as literal test data.',
    importance: 'key',
    observation: { kind: 'decision', text: 'Keeps the fixture local.' },
    outdated: true,
    files: ['change.md'],
    hunks: [{ path: 'change.md', diff: patch, outdated: true }],
  }],
  uncoveredHunks: [{ path: 'remaining.txt', diff: '+remaining\n' }],
}

describe('walkthrough export', () => {
  it('preserves the patch in a fence longer than its contents and keeps notices and observations', () => {
    const markdown = walkthroughMarkdown(walkthrough, 'staged')
    expect(markdown).toContain('**Scope** Staged')
    expect(markdown).toContain('**Model** provider:reviewer')
    expect(markdown).toContain('**Language** ru')
    expect(markdown).toContain('Showing the previous walkthrough')
    expect(markdown).toContain('## Review \\[setup\\]')
    expect(markdown).toContain('Key change')
    expect(markdown).toContain('Outdated')
    expect(markdown).toContain('Decision · Keeps the fixture local.')
    expect(markdown).toContain('`````diff\n' + patch + '`````')
    expect(markdown).toContain('## Not covered')
    expect(markdown).toContain('&lt;script&gt;bad\\(\\)&lt;/script&gt;')
  })

  it('renders a standalone static page with every dynamic field as text', () => {
    const html = walkthroughHTML(walkthrough, 'staged')
    const doc = new DOMParser().parseFromString(html, 'text/html')
    expect(doc.documentElement.lang).toBe('ru')
    expect(doc.querySelector('meta[http-equiv="Content-Security-Policy"]')?.getAttribute('content')).toContain("default-src 'none'")
    expect(doc.querySelector('script, img, iframe, link, base, [src], [href]')).toBeNull()
    expect([...doc.querySelectorAll('h2')].map((item) => item.textContent)).toEqual(['Review [setup]', 'Not covered'])
    expect(doc.querySelector('pre')?.textContent).toBe(patch)
    expect(doc.body.textContent).toContain('Uses <script>bad()</script> as literal test data.')
    expect(doc.body.textContent).toContain('Decision · Keeps the fixture local.')
  })

  it('exports the file names and warning from a legacy overview', () => {
    const legacy: Walkthrough = {
      status: 'ready', stale: true, unverified: true,
      steps: [{ title: 'Legacy', explanation: 'Original overview', files: ['old.md'] }],
      uncovered: ['uncovered.md'],
    }
    const markdown = walkthroughMarkdown(legacy, '')
    expect(markdown).toContain('old.md')
    expect(markdown).toContain('## Not covered\n\n- uncovered.md')
    expect(markdown).toContain('too large to verify')
    const doc = new DOMParser().parseFromString(walkthroughHTML(legacy, ''), 'text/html')
    expect(doc.querySelector('pre')).toBeNull()
    expect(doc.body.textContent).toContain('uncovered.md')
  })

  it('identifies the reviewed and current pull request revisions in both formats', () => {
    const pullRequest = {
      host: 'github.com' as const, repository: 'acme/service', number: 17,
      url: 'https://github.com/acme/service/pull/17', title: 'Service change',
      base: 'old-base', head: 'old-head', baseBranch: 'main', headBranch: 'feature', changedFiles: 1,
    }
    const hosted = { ...walkthrough, pullRequest, currentPullRequest: { ...pullRequest, base: 'new-base', head: 'new-head' } }
    const markdown = walkthroughMarkdown(hosted, 'pull-request')
    expect(markdown).toContain(`**Pull request** ${pullRequest.url}`)
    expect(markdown).toContain('**Head** old-head')
    expect(markdown).toContain('**Current head** new-head')
    const doc = new DOMParser().parseFromString(walkthroughHTML(hosted, 'pull-request'), 'text/html')
    expect([...doc.querySelectorAll('dd')].map((item) => item.textContent)).toEqual([
      'Pull request', pullRequest.url, 'old-base', 'old-head', 'new-base', 'new-head', 'provider:reviewer', 'ru',
    ])
  })
})
