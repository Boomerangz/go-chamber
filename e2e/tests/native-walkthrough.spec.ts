import { expect, test } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { mkdtempSync, realpathSync, rmSync, writeFileSync } from 'node:fs'
import { readFile } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { pathToFileURL } from 'node:url'
import { token } from '../playwright.config'
import { showPane } from './pane'

test('Native generates a walkthrough, opens its diff and flags a changed snapshot', async ({ page, isMobile }) => {
  const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-walkthrough-')))
  try {
    const git = (...args: string[]) => execFileSync('git', args, { cwd })
    git('init', '-q', '-b', 'main')
    writeFileSync(path.join(cwd, 'README.md'), 'old README\n')
    git('add', '.')
    git('-c', 'user.name=Test', '-c', 'user.email=test@example.test', 'commit', '-qm', 'initial')
    writeFileSync(path.join(cwd, 'README.md'), 'new README\n')
    writeFileSync(path.join(cwd, 'z.go'), 'package z\n')
    const response = await page.request.post('/api/sessions', {
      headers: { Authorization: `Bearer ${token}` },
      data: { agent: 'native', cwd, model: 'openrouter:test/native' },
    })
    expect(response.ok()).toBe(true)
    const session = await response.json()
    await page.goto(`/s/${session.id}?token=${token}`)
    const openChanges = () => isMobile
      ? page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: /^Changes/ }).click()
      : page.getByRole('toolbar', { name: 'Dock' }).getByRole('button', { name: 'Changes' }).click()
    await openChanges()
    const changes = page.getByRole('region', { name: 'Changes' })
    await changes.getByRole('button', { name: 'Generate walkthrough' }).click()
    const walkthrough = changes.getByRole('region', { name: 'Changes walkthrough' })
    await expect(walkthrough.getByRole('heading', { level: 4 })).toHaveText(['Implementation first', 'Then the interface'])
    await walkthrough.getByRole('button', { name: 'z.go', exact: true }).click()
    await expect(changes.locator('[data-path="z.go"] .diff-add')).toContainText('package z')
    writeFileSync(path.join(cwd, 'z.go'), 'package updated\n')
    await changes.getByRole('button', { name: 'Refresh changes' }).click()
    await expect(walkthrough.getByText('Outdated')).toBeVisible()
    await expect(walkthrough.getByRole('heading', { name: 'Implementation first' })).toBeVisible()
  } finally {
    rmSync(cwd, { recursive: true, force: true })
  }
})

test('Native adds line and file comments from Changes to the existing chat draft', async ({ page, isMobile }) => {
  const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-diff-comment-')))
  try {
    const git = (...args: string[]) => execFileSync('git', args, { cwd })
    const file = path.join(cwd, 'README.md')
    git('init', '-q', '-b', 'main')
    writeFileSync(file, 'before change\n')
    git('add', '.')
    git('-c', 'user.name=Test', '-c', 'user.email=test@example.test', 'commit', '-qm', 'initial')
    git('switch', '-qc', 'feature-comment')
    const head = git('rev-parse', 'HEAD').toString().trim()
    writeFileSync(file, 'staged change\n')
    git('add', 'README.md')
    writeFileSync(file, 'working change\n')
    const created = await page.request.post('/api/sessions', {
      headers: { Authorization: `Bearer ${token}` },
      data: { agent: 'native', cwd, model: 'openrouter:test/native' },
    })
    expect(created.ok()).toBe(true)
    const session = await created.json()
    await page.goto(`/s/${session.id}?token=${token}`)
    const composer = page.getByLabel('Message', { exact: true })
    await composer.fill('Existing draft')
    await composer.blur()
    let sent = 0
    page.on('request', (request) => {
      if (request.method() === 'POST' && new URL(request.url()).pathname === `/api/sessions/${session.id}/messages`) sent++
    })
    const showChanges = () => isMobile
      ? page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: /^Changes/ }).click()
      : page.getByRole('toolbar', { name: 'Dock' }).getByRole('button', { name: 'Changes' }).click()
    await showChanges()
    const changes = page.getByRole('region', { name: 'Changes' })
    const scope = changes.getByRole('combobox', { name: 'Change scope' })
    await scope.selectOption('staged')
    const walkthrough = changes.getByRole('region', { name: 'Changes walkthrough' })
    await walkthrough.getByRole('button', { name: 'Generate walkthrough' }).click()
    await expect(walkthrough.getByRole('heading', { name: 'Then the interface' })).toBeVisible()
    const dialog = page.getByRole('dialog', { name: 'Diff comment' })
    const add = async (text: string) => {
      await dialog.getByRole('textbox', { name: 'Comment' }).fill(text)
      await dialog.getByRole('button', { name: 'Add to draft' }).click()
      await expect(dialog).toHaveCount(0)
    }
    await walkthrough.getByRole('button', { name: 'Comment on deleted line 1' }).click()
    await add('Explain why this line was removed.')
    await expect(composer).toHaveValue(/^Existing draft\n\n[\s\S]*README\.md:1 \(old\)[\s\S]*Staged[\s\S]*branch feature-comment[\s\S]*> -before change[\s\S]*Explain why this line was removed\.$/)
    expect(await composer.inputValue()).toContain(head)

    if (isMobile) {
      await composer.blur()
      await showChanges()
      await scope.selectOption('staged')
    }
    const row = changes.locator('[data-path="README.md"]')
    await row.locator('.diff-file-toggle').click()
    await row.getByRole('button', { name: 'Comment on file README.md' }).click()
    await add('Check the entire file too.')
    await expect(composer).toHaveValue(/Explain why this line was removed\.\n\n[\s\S]*README\.md \(file\)[\s\S]*Check the entire file too\.$/)

    git('switch', '-qc', 'later-branch')
    writeFileSync(file, 'newer staged change\n')
    git('add', 'README.md')
    if (isMobile) {
      await composer.blur()
      await showChanges()
      await scope.selectOption('staged')
    } else {
      await changes.getByRole('button', { name: 'Refresh changes' }).click()
    }
    await expect(walkthrough.getByText('Outdated', { exact: true })).toBeVisible()
    await walkthrough.getByRole('button', { name: 'Comment on added line 1' }).click()
    await expect(dialog).toContainText('branch feature-comment')
    await expect(dialog).toContainText('Outdated walkthrough excerpt')
    await add('Keep this older discussion.')
    await expect(composer).toHaveValue(/Check the entire file too\.\n\n[\s\S]*branch feature-comment[\s\S]*Outdated walkthrough excerpt[\s\S]*> \+staged change[\s\S]*Keep this older discussion\.$/)
    const saved = await composer.inputValue()
    await page.reload()
    await expect(composer).toHaveValue(saved)
    expect(sent).toBe(0)
  } finally {
    rmSync(cwd, { recursive: true, force: true })
  }
})

test('Native anchors walkthrough steps and exports the visible overview for offline use', async ({ browser, page, isMobile }) => {
  const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-walkthrough-hunks-')))
  try {
    const git = (...args: string[]) => execFileSync('git', args, { cwd })
    const contents = Array.from({ length: 46 }, (_, i) => `line ${i + 1}`)
    const write = () => writeFileSync(path.join(cwd, 'README.md'), contents.join('\n') + '\n')
    git('init', '-q', '-b', 'main')
    write()
    git('add', '.')
    git('-c', 'user.name=Test', '-c', 'user.email=test@example.test', 'commit', '-qm', 'initial')
    contents[4] = 'walkthrough first'
    contents[21] = 'walkthrough second'
    write()
    const created = await page.request.post('/api/sessions', {
      headers: { Authorization: `Bearer ${token}` },
      data: { agent: 'native', cwd, model: 'openrouter:test/native' },
    })
    expect(created.ok()).toBe(true)
    const session = await created.json()
    await page.goto(`/s/${session.id}?token=${token}`)
    if (isMobile) await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: /^Changes/ }).click()
    else await page.getByRole('toolbar', { name: 'Dock' }).getByRole('button', { name: 'Changes' }).click()
    const changes = page.getByRole('region', { name: 'Changes' })
    const walkthrough = changes.getByRole('region', { name: 'Changes walkthrough' })
    await walkthrough.getByRole('button', { name: 'Generate walkthrough' }).click()
    const first = walkthrough.locator('.walkthrough-step').filter({ has: page.getByRole('heading', { name: 'First change' }) })
    const second = walkthrough.locator('.walkthrough-step').filter({ has: page.getByRole('heading', { name: 'Second change' }) })
    await expect(first.locator('.diff-add')).toHaveText(/walkthrough first/)
    await expect(second.locator('.diff-add')).toHaveText(/walkthrough second/)
    await expect(first.getByText('Key change', { exact: true })).toBeVisible()
    await expect(first.getByText('Keeps the fixture local.')).toBeVisible()
    await expect(second.getByText('Context', { exact: true })).toBeVisible()

    contents[21] = 'changed later'
    contents[39] = 'uncovered addition <script>alert(9)</script>'
    write()
    await changes.getByRole('button', { name: 'Refresh changes' }).click()
    await expect(second.getByText('Outdated', { exact: true })).toBeVisible()
    await expect(first.getByText('Outdated', { exact: true })).toHaveCount(0)
    await expect(second.locator('.diff-add')).toHaveText(/walkthrough second/)
    await walkthrough.getByText('Not covered', { exact: true }).click()
    const uncovered = walkthrough.getByRole('group', { name: 'Not covered' })
    await expect(uncovered.locator('.diff-add')).toHaveText([/changed later/, /uncovered addition/])

    let generations = 0
    page.on('request', (request) => {
      if (request.method() === 'POST' && new URL(request.url()).pathname.endsWith('/changes/walkthrough')) generations++
    })
    const exportAs = async (format: 'Markdown' | 'HTML', extension: string) => {
      await walkthrough.getByText('Export', { exact: true }).click()
      const event = page.waitForEvent('download')
      await walkthrough.getByRole('button', { name: `Export as ${format}` }).click()
      const download = await event
      expect(download.suggestedFilename()).toBe(`changes-walkthrough.${extension}`)
      const saved = path.join(cwd, download.suggestedFilename())
      await download.saveAs(saved)
      return saved
    }
    const markdown = await readFile(await exportAs('Markdown', 'md'), 'utf8')
    expect(markdown).toContain('## First change')
    expect(markdown).toContain('## Second change')
    expect(markdown).toContain('Outdated')
    expect(markdown).toContain('Decision · Keeps the fixture local.')
    expect(markdown).toContain('+walkthrough second')
    expect(markdown).toContain('## Not covered')
    expect(markdown).toContain('+changed later')
    expect(markdown).toContain('+uncovered addition <script>alert(9)</script>')
    const html = await exportAs('HTML', 'html')
    const offline = await browser.newContext({ offline: true, viewport: page.viewportSize() })
    try {
      const document = await offline.newPage()
      const remoteRequests: string[] = []
      document.on('request', (request) => {
        if (request.url().startsWith('http')) remoteRequests.push(request.url())
      })
      await document.goto(pathToFileURL(html).href)
      await expect(document.getByRole('heading', { level: 2 })).toHaveText(['First change', 'Second change', 'Not covered'])
      await expect(document.locator('main')).toContainText('Outdated')
      await expect(document.locator('main')).toContainText('Decision · Keeps the fixture local.')
      await expect(document.locator('main')).toContainText('+uncovered addition <script>alert(9)</script>')
      await expect(document.locator('script, link, img, iframe')).toHaveCount(0)
      expect(remoteRequests).toEqual([])
    } finally {
      await offline.close()
    }
    expect(generations).toBe(0)
  } finally {
    rmSync(cwd, { recursive: true, force: true })
  }
})

test('Native walkthroughs keep staged, unstaged and branch changes separate', async ({ page, isMobile }) => {
  const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-walkthrough-scopes-')))
  try {
    const git = (...args: string[]) => execFileSync('git', args, { cwd })
    const writeReadme = (text: string) => writeFileSync(path.join(cwd, 'README.md'), text + '\n')
    const commit = (message: string) => git('-c', 'user.name=Test', '-c', 'user.email=test@example.test', 'commit', '-qm', message)
    git('init', '-q', '-b', 'main')
    writeReadme('base text')
    git('add', '.')
    commit('base')
    git('switch', '-qc', 'feature')
    writeReadme('branch text')
    git('add', '.')
    commit('branch change')
    writeReadme('staged text')
    git('add', '.')
    writeReadme('working text')
    writeFileSync(path.join(cwd, 'z.go'), 'package untracked\n')
    const response = await page.request.post('/api/sessions', {
      headers: { Authorization: `Bearer ${token}` },
      data: { agent: 'native', cwd, model: 'openrouter:test/native' },
    })
    expect(response.ok()).toBe(true)
    const session = await response.json()
    await page.goto(`/s/${session.id}?token=${token}`)
    const openChanges = () => isMobile
      ? page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: /^Changes/ }).click()
      : page.getByRole('toolbar', { name: 'Dock' }).getByRole('button', { name: 'Changes' }).click()
    await openChanges()
    const changes = page.getByRole('region', { name: 'Changes' })
    const scope = changes.getByRole('combobox', { name: 'Change scope' })
    const walkthrough = changes.getByRole('region', { name: 'Changes walkthrough' })
    for (const [value, from, to, untracked] of [
      ['staged', 'branch text', 'staged text', false],
      ['unstaged', 'staged text', 'working text', true],
      ['branch', 'base text', 'branch text', false],
    ] as const) {
      await scope.selectOption(value)
      await expect(changes.locator('[data-path="z.go"]')).toHaveCount(untracked ? 1 : 0)
      await walkthrough.getByRole('button', { name: 'Generate walkthrough', exact: true }).click()
      await expect(walkthrough.getByRole('heading', { level: 4 })).toHaveText(
        untracked ? ['Implementation first', 'Then the interface'] : ['Then the interface'],
      )
      await walkthrough.getByRole('button', { name: 'README.md', exact: true }).click()
      const row = changes.locator('[data-path="README.md"]')
      await expect(row.locator('.diff-del')).toContainText(from)
      await expect(row.locator('.diff-add')).toContainText(to)
    }
    await scope.selectOption('staged')
    await expect(walkthrough.getByRole('heading', { name: 'Then the interface' })).toBeVisible()
    await expect(walkthrough.getByText('Outdated')).toHaveCount(0)
    writeReadme('new working text')
    const checked = page.waitForResponse((response) => response.url().includes('/changes/walkthrough?verify=1&scope=staged'))
    await changes.getByRole('button', { name: 'Refresh changes' }).click()
    expect((await (await checked).json()).stale).toBeFalsy()
    await expect(walkthrough.getByRole('heading', { name: 'Then the interface' })).toBeVisible()
    await expect(walkthrough.getByText('Outdated')).toHaveCount(0)
    await scope.selectOption('unstaged')
    await expect(walkthrough.getByText('Outdated')).toBeVisible()
    await walkthrough.getByRole('button', { name: 'Regenerate walkthrough' }).click()
    await expect(walkthrough.getByText('Outdated')).toHaveCount(0)
    await expect(walkthrough.getByRole('heading', { name: 'Then the interface' })).toBeVisible()
    writeReadme('working text')
    const restored = page.waitForResponse((response) => response.url().includes('/changes/walkthrough?verify=1&scope=unstaged'))
    await changes.getByRole('button', { name: 'Refresh changes' }).click()
    expect((await (await restored).json()).stale).toBeFalsy()
    await expect(walkthrough.getByRole('heading', { name: 'Then the interface' })).toBeVisible()
    await expect(walkthrough.getByText('Outdated')).toHaveCount(0)
  } finally {
    rmSync(cwd, { recursive: true, force: true })
  }
})

test('Native walkthroughs reuse each model and language without generating on switch', async ({ page, isMobile }) => {
  const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-walkthrough-options-')))
  try {
    const git = (...args: string[]) => execFileSync('git', args, { cwd })
    git('init', '-q', '-b', 'main')
    writeFileSync(path.join(cwd, 'README.md'), 'before\n')
    git('add', '.')
    git('-c', 'user.name=Test', '-c', 'user.email=test@example.test', 'commit', '-qm', 'base')
    writeFileSync(path.join(cwd, 'README.md'), 'walkthrough language probe\n')
    const created = await page.request.post('/api/sessions', {
      headers: { Authorization: `Bearer ${token}` },
      data: { agent: 'native', cwd, model: 'openrouter:test/native' },
    })
    expect(created.ok()).toBe(true)
    const session = await created.json()
    await page.goto(`/s/${session.id}?token=${token}`)
    await showPane(page, 'Sessions')
    await page.getByRole('button', { name: 'Settings', exact: true }).click()
    const settings = page.getByRole('dialog', { name: 'Settings' })
    await settings.getByRole('combobox', { name: 'Default walkthrough model' }).selectOption('openrouter:test/reviewer')
    await settings.getByRole('button', { name: 'Close', exact: true }).click()
    await showPane(page, 'Chat')
    if (isMobile) await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: /^Changes/ }).click()
    else await page.getByRole('toolbar', { name: 'Dock' }).getByRole('button', { name: 'Changes' }).click()
    const walkthrough = page.getByRole('region', { name: 'Changes walkthrough' })
    const model = walkthrough.getByRole('combobox', { name: 'Walkthrough model' })
    const language = walkthrough.getByRole('combobox', { name: 'Walkthrough language' })
    const generation = walkthrough.getByRole('button', { name: /generate walkthrough/i })
    let requests = 0
    page.on('request', (request) => {
      if (request.method() === 'POST' && new URL(request.url()).pathname.endsWith('/changes/walkthrough')) requests++
    })

    await expect(model).toHaveValue('openrouter:test/reviewer')
    await generation.click()
    await expect(walkthrough.getByRole('heading', { name: 'Review from test/reviewer' })).toBeVisible()
    await expect(model.locator('option', { hasText: /^Fresh / })).toHaveCount(0)

    await language.selectOption('ru')
    await expect(walkthrough.getByText('Showing the previous walkthrough')).toBeVisible()
    await expect(walkthrough.getByRole('heading', { name: 'Review from test/reviewer' })).toBeVisible()
    expect(requests).toBe(1)
    await generation.click()
    await expect(walkthrough.getByRole('heading', { name: 'Обзор от test/reviewer' })).toBeVisible()
    await expect(walkthrough.getByRole('button', { name: 'README.md', exact: true })).toBeVisible()

    await language.selectOption('en')
    await expect(walkthrough.getByRole('heading', { name: 'Review from test/reviewer' })).toBeVisible()
    await language.selectOption('ru')
    await expect(walkthrough.getByRole('heading', { name: 'Обзор от test/reviewer' })).toBeVisible()
    await model.selectOption('openrouter:test/native')
    await expect(walkthrough.getByText('Showing the previous walkthrough')).toBeVisible()
    await generation.click()
    await expect(walkthrough.getByRole('heading', { name: 'Обзор от test/native' })).toBeVisible()
    await model.selectOption('openrouter:test/reviewer')
    await expect(walkthrough.getByRole('heading', { name: 'Обзор от test/reviewer' })).toBeVisible()
    await language.selectOption('de')
    await expect(walkthrough.getByText('Showing the previous walkthrough')).toBeVisible()
    await expect(walkthrough.getByRole('heading', { name: 'Обзор от test/reviewer' })).toBeVisible()
    expect(requests).toBe(3)
  } finally {
    rmSync(cwd, { recursive: true, force: true })
  }
})
