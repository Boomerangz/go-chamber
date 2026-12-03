import type { WalkthroughScope, Walkthrough, WalkthroughHunk, WalkthroughStep } from './api'

export const walkthroughImportance = { normal: '', key: 'Key change', context: 'Context' }
export const walkthroughObservations = {
  decision: 'Decision', cost: 'Cost', limitation: 'Limitation', difference: 'Difference', untested: 'Untested',
}

export const changeScopeLabels: Record<WalkthroughScope, string> = {
  '': 'Session changes', uncommitted: 'All uncommitted', staged: 'Staged', unstaged: 'Unstaged', branch: 'This branch', 'pull-request': 'Pull request',
}

function exportMetadata(state: Walkthrough, scope: WalkthroughScope): [string, string][] {
  const fields: [string, string][] = [['Scope', changeScopeLabels[scope]]]
  const hosted = state.pullRequest
  if (hosted) fields.push(['Pull request', hosted.url], ['Base', hosted.base], ['Head', hosted.head])
  const current = state.currentPullRequest
  if (current) fields.push(['Current base', current.base], ['Current head', current.head])
  if (state.model) fields.push(['Model', state.model])
  if (state.language) fields.push(['Language', state.language])
  return fields
}

function walkthroughNotices(state: Walkthrough): string[] {
  const notices: string[] = []
  if (state.previousChoice) notices.push('Showing the previous walkthrough.')
  if (state.unverified) notices.push('The current diff is too large to verify this walkthrough.')
  else if (state.stale && !state.steps?.some((step) => step.hunks?.length)) notices.push('Outdated.')
  return notices
}

function stepMarks(step: WalkthroughStep): string[] {
  const marks: string[] = []
  const importance = step.importance && walkthroughImportance[step.importance]
  if (importance) marks.push(importance)
  if (step.outdated) marks.push('Outdated')
  return marks
}

function stepObservation(step: WalkthroughStep): string | undefined {
  if (step.observation) return `${walkthroughObservations[step.observation.kind]} · ${step.observation.text}`
}

const entities: Record<string, string> = { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }
const htmlText = (text: string) => text.replace(/[&<>"']/g, (char) => entities[char]!)

// Keep generated prose as text in both formats. File names containing
// control whitespace are represented as a single quoted path.
const markdownText = (text: string) => htmlText(text).replace(/[\\`*_{}[\]()#!|~]/g, '\\$&')
const line = (text: string) => text.replace(/[\r\n]+/g, ' ')
const markdownPath = (path: string) => markdownText(/[\r\n\t]/.test(path) ? JSON.stringify(path) : path)

function markdownFragment(hunk: WalkthroughHunk): string {
  let size = 3
  for (const run of hunk.diff.matchAll(/`{3,}/g)) size = Math.max(size, run[0].length + 1)
  const fence = '`'.repeat(size)
  const code = hunk.diff.endsWith('\n') ? hunk.diff : hunk.diff + '\n'
  return `### ${markdownPath(hunk.path)}${hunk.outdated ? ' · Outdated' : ''}\n\n${fence}diff\n${code}${fence}`
}

export function walkthroughMarkdown(state: Walkthrough, scope: WalkthroughScope): string {
  const blocks = ['# Changes walkthrough', exportMetadata(state, scope)
    .map(([label, value]) => `- **${label}** ${markdownText(line(value))}`).join('\n')]
  for (const notice of walkthroughNotices(state)) blocks.push(`> ${notice}`)
  for (const step of state.steps ?? []) {
    blocks.push(`## ${markdownText(line(step.title))}`)
    const marks = stepMarks(step)
    if (marks.length) blocks.push(`**${marks.join(' · ')}**`)
    blocks.push(markdownText(step.explanation))
    const observation = stepObservation(step)
    if (observation) blocks.push(markdownText(observation))
    if (step.hunks?.length) blocks.push(...step.hunks.map(markdownFragment))
    else if (step.files.length) blocks.push(step.files.map((path) => `- ${markdownPath(path)}`).join('\n'))
  }
  if (state.uncoveredHunks?.length) {
    blocks.push('## Not covered', ...state.uncoveredHunks.map(markdownFragment))
  } else if (state.uncovered?.length) {
    blocks.push('## Not covered', state.uncovered.map((path) => `- ${markdownPath(path)}`).join('\n'))
  }
  return blocks.join('\n\n') + '\n'
}

function htmlFragment(hunk: WalkthroughHunk): string {
  const code = hunk.diff.split('\n').map((text) => {
    const content = htmlText(text)
    if (text.startsWith('@@')) return `<span class="hunk">${content}</span>`
    if (text.startsWith('+') && !text.startsWith('+++ ')) return `<span class="add">${content}</span>`
    if (text.startsWith('-') && !text.startsWith('--- ')) return `<span class="remove">${content}</span>`
    return content
  }).join('\n')
  return `<figure><figcaption><code>${htmlText(hunk.path)}</code>${hunk.outdated ? ' · Outdated' : ''}</figcaption><pre><code>${code}</code></pre></figure>`
}

const htmlPaths = (paths: string[]) => paths.length
  ? `<ul>${paths.map((path) => `<li><code>${htmlText(path)}</code></li>`).join('')}</ul>`
  : ''

export function walkthroughHTML(state: Walkthrough, scope: WalkthroughScope): string {
  const fields = exportMetadata(state, scope).map(([label, value]) => `<dt>${label}</dt><dd>${htmlText(value)}</dd>`).join('')
  const notices = walkthroughNotices(state).map((notice) => `<p class="notice">${notice}</p>`).join('\n')
  const steps = (state.steps ?? []).map((step) => {
    const marks = stepMarks(step)
    const observation = stepObservation(step)
    const fragments = step.hunks?.length ? step.hunks.map(htmlFragment).join('\n') : htmlPaths(step.files)
    return `<section>
<h2>${htmlText(step.title)}</h2>
${marks.length ? `<p class="mark">${marks.join(' · ')}</p>` : ''}
<p>${htmlText(step.explanation)}</p>
${observation ? `<p class="observation">${htmlText(observation)}</p>` : ''}
${fragments}
</section>`
  }).join('\n')
  const uncovered = state.uncoveredHunks?.length ? state.uncoveredHunks.map(htmlFragment).join('\n') : htmlPaths(state.uncovered ?? [])
  return `<!doctype html>
<html lang="${htmlText(state.language ?? 'en')}">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'">
<title>Changes walkthrough</title>
<style>
body { max-width: 76ch; margin: 2rem auto; padding: 0 1rem; color: #182126; background: #fafaf9; font: 1rem/1.55 system-ui, sans-serif }
h1, h2 { line-height: 1.2 }
dl { display: grid; grid-template-columns: max-content minmax(0, 1fr); column-gap: 1rem }
dd, figure { margin: 0 }
section { border-top: 1px solid #d2d8d7; margin-top: 1.5rem; overflow-wrap: anywhere }
p { white-space: pre-wrap }
.mark, .notice { color: #80441a; font-weight: 650 }
.observation { border-inline-start: .2rem solid #7c9992; padding-inline-start: .65rem }
figure { border: 1px solid #d2d8d7; border-radius: .35rem; margin-block: .75rem; overflow: hidden }
figcaption, pre { padding: .5rem .75rem }
figcaption { background: #eef0f0 }
pre { margin: 0; white-space: pre-wrap; overflow-wrap: anywhere; tab-size: 4; font-size: .86rem }
.add { color: #1a622f; background: #eaf5e8 }
.remove { color: #8a2e26; background: #fbeceb }
.hunk { color: #334d7a }
</style>
</head>
<body>
<main>
<h1>Changes walkthrough</h1>
<dl>${fields}</dl>
${notices}
${steps}
${uncovered ? `<section><h2>Not covered</h2>${uncovered}</section>` : ''}
</main>
</body>
</html>
`
}
