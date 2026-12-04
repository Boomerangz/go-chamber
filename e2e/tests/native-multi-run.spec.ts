import { expect, test } from '@playwright/test'
import { createHash } from 'node:crypto'
import { execFileSync } from 'node:child_process'
import { existsSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'
import { showPane, showSessionDetails } from './pane'

test('Native opens one live comparison row in the project sidebar', async ({ page }, info) => {
  const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-run-sidebar-')))
  const headers = { Authorization: `Bearer ${token}` }
  const name = `Compare from projects ${info.project.name}`
  try {
    const original = await page.request.post('/api/sessions', {
      headers, data: { agent: 'native', cwd, model: 'openrouter:test/native' },
    })
    expect(original.ok()).toBe(true)
    const source = await original.json()
    await page.goto(`/s/${source.id}?token=${token}`)
    await showPane(page, 'Sessions')
    const project = page.getByRole('region', { name: `Project ${path.basename(cwd)}`, exact: true })
    await expect(project.locator(`[data-session="${source.id}"]`)).toBeVisible()
    const response = await page.request.post('/api/native/multi-runs', {
      headers,
      data: { name, cwd, prompt: 'native multi-run probe', models: ['openrouter:test/native', 'openrouter:test/reviewer'] },
    })
    expect(response.ok()).toBe(true)
    const { id } = await response.json()
    const row = project.getByRole('button', { name: `${name} · 2 runs`, exact: true })
    await expect(row).toBeVisible()
    const group = await (await page.request.get(`/api/native/multi-runs/${id}`, { headers })).json()
    for (const run of group.runs) await expect(project.locator(`[data-session="${run.sessionId}"]`)).toHaveCount(0)
    await page.reload()
    await showPane(page, 'Sessions')
    await row.click()
    const dialog = page.getByRole('dialog', { name: 'Multi-run' })
    await expect(dialog.getByRole('heading', { name, exact: true })).toBeVisible()
    await expect(dialog.getByText('Reply from test/reviewer', { exact: true })).toBeVisible()
    const reviewer = dialog.getByRole('listitem').filter({ has: page.getByRole('heading', { name: 'openrouter:test/reviewer', exact: true }) })
    await reviewer.getByRole('button', { name: 'Archive session', exact: true }).click()
    await expect(reviewer).toHaveCount(0)
    await dialog.getByRole('button', { name: 'Close', exact: true }).click()
    await expect(row).toHaveCount(0)
    const survivor = group.runs.find((run: { model: string }) => run.model === 'openrouter:test/native')
    await expect(project.locator(`[data-session="${survivor.sessionId}"]`)).toBeVisible()
  } finally {
    rmSync(cwd, { recursive: true, force: true })
  }
})

for (const prompt of ['native image comparison probe', '']) {
  test(`Native compares its first ${prompt ? 'text and image' : 'image-only'} prompt`, async ({ page }) => {
    const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-compare-image-')))
    const headers = { Authorization: `Bearer ${token}` }
    const png = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+/l0kAAAAASUVORK5CYII=', 'base64')
    const digest = createHash('sha256').update(png).digest('hex').slice(0, 12)
    const reply = (model: string) => `Reply from test/${model} to ${prompt || 'image only'}: ${digest}`
    try {
      const created = await page.request.post('/api/sessions', {
        headers, data: { agent: 'native', cwd, model: 'openrouter:test/native' },
      })
      expect(created.ok()).toBe(true)
      const source = await created.json()
      const uploaded = await page.request.post(`/api/sessions/${source.id}/images`, { headers, data: png })
      expect(uploaded.status()).toBe(201)
      const { id: image } = await uploaded.json()
      const sent = await page.request.post(`/api/sessions/${source.id}/messages`, {
        headers, data: { text: prompt, images: [image] },
      })
      expect(sent.ok()).toBe(true)
      await page.goto(`/s/${source.id}?token=${token}`)
      await expect(page.getByText(reply('native'), { exact: true })).toBeVisible()
      await page.getByRole('button', { name: 'Ask another model', exact: true }).click()
      const dialog = page.getByRole('dialog', { name: 'Multi-run' })
      await expect(dialog.getByRole('checkbox', { name: /Fresh \d+.*text input only/ })).toBeDisabled()
      await dialog.getByRole('checkbox', { name: /Native reviewer/ }).check()
      await dialog.getByRole('button', { name: 'Launch additional run' }).click()
      await expect(dialog.getByText(reply('reviewer'), { exact: true })).toBeVisible()
      const sessions = await (await page.request.get('/api/sessions', { headers })).json()
      const sibling = sessions.find((s: { cwd: string; id: string }) => s.cwd === cwd && s.id !== source.id)
      expect(sibling).toBeDefined()
      const stored = await page.request.get(`/api/sessions/${sibling.id}/images/${image}`, { headers })
      expect(stored.ok()).toBe(true)
      expect(await stored.body()).toEqual(png)
      if (!prompt) {
        const deleted = await page.request.delete(`/api/sessions/${source.id}`, { headers })
        expect(deleted.ok()).toBe(true)
        await expect(dialog.getByText(reply('native'), { exact: true })).toHaveCount(0)
        await dialog.getByRole('button', { name: 'Add a model' }).click()
        await dialog.getByLabel('Model to add').selectOption('openrouter:test/native')
        await dialog.getByRole('button', { name: 'Add run', exact: true }).click()
        await expect(dialog.getByText(reply('native'), { exact: true })).toBeVisible()
      }
    } finally {
      rmSync(cwd, { recursive: true, force: true })
    }
  })
}

test('Native can ask another model from its first reply without resending the original turn', async ({ page }) => {
  const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-ask-another-')))
  const headers = { Authorization: `Bearer ${token}` }
  try {
    const created = await page.request.post('/api/sessions', {
      headers, data: { agent: 'native', cwd, model: 'openrouter:test/native' },
    })
    expect(created.ok()).toBe(true)
    const source = await created.json()
    await page.goto(`/s/${source.id}?token=${token}`)
    const send = async (text: string) => {
      await page.getByLabel('Message', { exact: true }).fill(text)
      await page.getByRole('button', { name: 'Send', exact: true }).click()
    }
    await send('native multi-run probe')
    const ask = page.getByRole('button', { name: 'Ask another model', exact: true })
    await ask.click()
    const dialog = page.getByRole('dialog', { name: 'Multi-run' })
    await dialog.getByRole('checkbox', { name: /Native reviewer/ }).check()
    await dialog.getByRole('button', { name: 'Launch additional run' }).click()
    await expect(dialog.getByText('Reply from test/native', { exact: true })).toBeVisible()
    await expect(dialog.getByText('Reply from test/reviewer', { exact: true })).toBeVisible()
    const sessions = await (await page.request.get('/api/sessions', { headers })).json()
    expect(sessions.filter((s: { cwd: string }) => s.cwd === cwd)).toHaveLength(2)
    expect(sessions.find((s: { id: string }) => s.id === source.id)?.model).toBe('openrouter:test/native')
    await dialog.getByRole('button', { name: 'Close', exact: true }).click()
    await page.reload()
    await expect(page.getByText('Reply from test/native', { exact: true })).toHaveCount(1)
    await ask.click()
    await expect(dialog.getByText('Reply from test/reviewer', { exact: true })).toBeVisible()
    await dialog.getByRole('button', { name: 'Close', exact: true }).click()
    await send('Native follow-up')
    await expect(page.getByText('native: Native follow-up', { exact: true })).toBeVisible()
    await expect(ask).toHaveCount(0)
  } finally {
    rmSync(cwd, { recursive: true, force: true })
  }
})

test('Native compares parallel worktree runs and fuses their replies and changes', async ({ page }, info) => {
  const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-multi-run-')))
  const name = `Compare approaches ${info.project.name}`
  try {
    const git = (...args: string[]) => execFileSync('git', args, { cwd, encoding: 'utf8' }).trim()
    git('init', '-q', '-b', 'main')
    writeFileSync(path.join(cwd, 'seed.txt'), 'first\n')
    git('add', '.')
    git('-c', 'user.name=Test', '-c', 'user.email=test@example.test', 'commit', '-qm', 'initial')
    git('branch', 'comparison-base')
    const base = git('rev-parse', 'HEAD')
    writeFileSync(path.join(cwd, 'seed.txt'), 'later\n')
    git('-c', 'user.name=Test', '-c', 'user.email=test@example.test', 'commit', '-qam', 'later')
    const response = await page.request.post('/api/sessions', {
      headers: { Authorization: `Bearer ${token}` },
      data: { agent: 'native', cwd, model: 'openrouter:test/native' },
    })
    expect(response.ok()).toBe(true)
    const source = await response.json()
    await page.goto(`/s/${source.id}?token=${token}`)
    const openLauncher = async () => {
      await showSessionDetails(page)
      await page.getByRole('button', { name: /^Model:/ }).click()
      await page.getByRole('button', { name: 'Run on several models' }).click()
    }
    await openLauncher()
    const dialog = page.getByRole('dialog', { name: 'Multi-run' })
    await dialog.getByRole('textbox', { name: 'Run group', exact: true }).fill(name)
    await dialog.getByRole('textbox', { name: 'Prompt', exact: true }).fill('native multi-run probe')
    await dialog.getByRole('checkbox', { name: /Native test/ }).check()
    await dialog.getByRole('checkbox', { name: /Native reviewer/ }).check()
    await dialog.getByLabel('Separate worktrees').check()
    await dialog.getByLabel('Start from branch').fill('comparison-base')
    await dialog.getByRole('button', { name: 'Launch 2 runs' }).click()
    await expect(dialog.getByText('Reply from test/native', { exact: true })).toBeVisible()
    await expect(dialog.getByText('Reply from test/reviewer', { exact: true })).toBeVisible()
    const sessions = await (await page.request.get('/api/sessions', { headers: { Authorization: `Bearer ${token}` } })).json()
    const members = sessions.filter((s: { worktree?: { repo: string } }) => s.worktree?.repo === cwd)
    expect(members).toHaveLength(2)
    expect(new Set(members.map((s: { cwd: string }) => s.cwd)).size).toBe(2)
    expect(members.map((s: { worktree: { base: string } }) => s.worktree.base)).toEqual([base, base])
    const first = members.find((s: { model: string }) => s.model === 'openrouter:test/native')
    writeFileSync(path.join(first.cwd, 'implementation.txt'), 'first model result\n')
    const card = (model: string) => dialog.getByRole('listitem').filter({ has: page.getByRole('heading', { name: model, exact: true }) })
    const firstCard = card('openrouter:test/native')
    await firstCard.getByRole('button', { name: 'Show changed files' }).click()
    await expect(firstCard.getByRole('list', { name: 'Changed files' })).toContainText('implementation.txt')
    const secondCard = card('openrouter:test/reviewer')
    await secondCard.getByRole('button', { name: 'Show changed files' }).click()
    await expect(secondCard.getByText('No changes', { exact: true })).toBeVisible()
    await page.reload()
    await showSessionDetails(page)
    const modifier = await page.evaluate(() => /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent) ? 'Meta' : 'Control')
    await page.keyboard.press(`${modifier}+K`)
    await page.getByRole('dialog', { name: 'Go to session or terminal' }).getByRole('button', { name: 'Run in parallel' }).click()
    await dialog.getByRole('button', { name, exact: true }).click()
    await expect(dialog.getByText('Reply from test/native', { exact: true })).toBeVisible()
    await expect(dialog.getByText('Reply from test/reviewer', { exact: true })).toBeVisible()
    await dialog.getByRole('button', { name: 'Run fusion' }).click()
    await dialog.getByLabel('Fusion model').selectOption('openrouter:test/reviewer')
    const sourceRuns = dialog.getByRole('group', { name: 'Source runs' })
    await sourceRuns.getByRole('checkbox', { name: 'openrouter:test/native', exact: true }).uncheck()
    await expect(dialog.getByRole('button', { name: 'Start fusion' })).toBeDisabled()
    await sourceRuns.getByRole('checkbox', { name: 'openrouter:test/native', exact: true }).check()
    await dialog.getByRole('button', { name: 'Start fusion' }).click()
    const results = dialog.getByRole('region', { name: 'Fusion results' })
    await expect(results.getByText('Code fusion', { exact: true })).toBeVisible()
    await expect(results.getByText('Fusion saw two replies and the candidate patch', { exact: true })).toBeVisible()
    const fusedSessions = await (await page.request.get('/api/sessions', { headers: { Authorization: `Bearer ${token}` } })).json()
    const fusion = fusedSessions.find((s: { title: string }) => s.title === `${name} · Fusion`)
    expect(fusion.model).toBe('openrouter:test/reviewer')
    expect(fusion.worktree.base).toBe(base)
    expect(members.every((s: { cwd: string }) => s.cwd !== fusion.cwd)).toBe(true)
    const snapshot = git('for-each-ref', '--format=%(objectname)', 'refs/chamber/fusion')
    const patchCommit = snapshot.split('\n').find((commit) => git('ls-tree', '--name-only', commit, '--', 'implementation.txt'))
    expect(patchCommit).toBeDefined()
    expect(git('show', `${patchCommit}:implementation.txt`)).toBe('first model result')
    await card('openrouter:test/native').getByRole('button', { name: 'Open session' }).click()
    await expect(page).toHaveURL(new RegExp(`/s/${first.id}$`))
    await expect(page.getByText('Reply from test/native', { exact: true })).toBeVisible()
  } finally {
    rmSync(cwd, { recursive: true, force: true })
  }
})

test('Native keeps one result and recovers the other worktree from its Git snapshot', async ({ page }, info) => {
  const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-keep-')))
  try {
    const git = (folder: string, ...args: string[]) => execFileSync('git', args, { cwd: folder, encoding: 'utf8' }).trim()
    git(cwd, 'init', '-q', '-b', 'main')
    writeFileSync(path.join(cwd, 'seed.txt'), 'original\n')
    git(cwd, 'add', '.')
    git(cwd, '-c', 'user.name=Test', '-c', 'user.email=test@example.test', 'commit', '-qm', 'initial')
    const headers = { Authorization: `Bearer ${token}` }
    const response = await page.request.post('/api/sessions', {
      headers, data: { agent: 'native', cwd, model: 'openrouter:test/native' },
    })
    expect(response.ok()).toBe(true)
    const seed = await response.json()
    await page.goto(`/s/${seed.id}?token=${token}`)
    await showSessionDetails(page)
    await page.getByRole('button', { name: /^Model:/ }).click()
    await page.getByRole('button', { name: 'Run on several models' }).click()
    const dialog = page.getByRole('dialog', { name: 'Multi-run' })
    await dialog.getByRole('textbox', { name: 'Run group' }).fill(`Keep a result ${info.project.name}`)
    await dialog.getByRole('textbox', { name: 'Prompt', exact: true }).fill('native multi-run probe')
    await dialog.getByRole('checkbox', { name: /Native test/ }).check()
    await dialog.getByRole('checkbox', { name: /Native reviewer/ }).check()
    await dialog.getByLabel('Separate worktrees').check()
    await dialog.getByRole('button', { name: 'Launch 2 runs' }).click()
    await expect(dialog.getByText('Reply from test/native', { exact: true })).toBeVisible()
    await expect(dialog.getByText('Reply from test/reviewer', { exact: true })).toBeVisible()
    type Session = { id: string; cwd: string; model: string; archivedAt?: string; worktree?: { repo: string; branch: string; removed?: boolean } }
    const sessions = async (): Promise<Session[]> => (await page.request.get('/api/sessions', { headers })).json()
    const members = (await sessions()).filter((session) => session.worktree?.repo === cwd)
    const winner = members.find((session) => session.model === 'openrouter:test/native')!
    const other = members.find((session) => session.model === 'openrouter:test/reviewer')!
    writeFileSync(path.join(other.cwd, 'seed.txt'), 'staged version\n')
    git(other.cwd, 'add', 'seed.txt')
    writeFileSync(path.join(other.cwd, 'seed.txt'), 'working version\n')
    writeFileSync(path.join(other.cwd, 'untracked.txt'), 'untracked version\n')
    const card = dialog.getByRole('listitem').filter({ has: page.getByRole('heading', { name: 'openrouter:test/native', exact: true }) })
    await card.getByRole('button', { name: 'Keep this result' }).click()
    const confirm = dialog.getByRole('group', { name: 'Confirm keeping a result' })
    await confirm.getByRole('button', { name: 'Cancel' }).click()
    expect(existsSync(other.cwd)).toBe(true)
    await card.getByRole('button', { name: 'Keep this result' }).click()
    await confirm.getByRole('button', { name: 'Keep result and clean up' }).click()
    const report = dialog.getByRole('region', { name: 'Worktree cleanup' })
    await expect(report.getByRole('status')).toHaveText('Result kept')
    const ref = await report.locator('code').textContent()
    expect(ref).toMatch(/^refs\/chamber\/keep\//)
    expect(git(cwd, 'show', `${ref}:seed.txt`)).toBe('working version')
    expect(git(cwd, 'show', `${ref}^:seed.txt`)).toBe('staged version')
    expect(git(cwd, 'show', `${ref}:untracked.txt`)).toBe('untracked version')
    expect(git(cwd, 'for-each-ref', `refs/heads/${other.worktree!.branch}`)).toBe('')
    expect(existsSync(other.cwd)).toBe(false)
    expect(existsSync(winner.cwd)).toBe(true)
    const archived = (await sessions()).find((session) => session.id === other.id)
    expect(archived?.archivedAt).toBeTruthy()
    expect(archived?.worktree?.removed).toBe(true)
    await card.getByRole('button', { name: 'Open session' }).click()
    await expect(page).toHaveURL(new RegExp(`/s/${winner.id}$`))
  } finally {
    rmSync(cwd, { recursive: true, force: true })
  }
})

test('Native starts automatic fusion after all runs finish with the comparison closed', async ({ page }, info) => {
  const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-auto-fusion-')))
  const name = `Automatic fusion ${info.project.name}`
  try {
    const headers = { Authorization: `Bearer ${token}` }
    const response = await page.request.post('/api/sessions', {
      headers, data: { agent: 'native', cwd, model: 'openrouter:test/native' },
    })
    expect(response.ok()).toBe(true)
    const source = await response.json()
    await page.goto(`/s/${source.id}?token=${token}`)
    const openMultiRun = async () => {
      await showSessionDetails(page)
      await page.getByRole('button', { name: /^Model:/ }).click()
      await page.getByRole('button', { name: 'Run on several models' }).click()
    }
    await openMultiRun()
    const dialog = page.getByRole('dialog', { name: 'Multi-run' })
    await dialog.getByRole('textbox', { name: 'Run group', exact: true }).fill(name)
    await dialog.getByRole('textbox', { name: 'Prompt', exact: true }).fill('native auto fusion probe')
    await dialog.getByRole('checkbox', { name: /Native test/ }).check()
    await dialog.getByRole('checkbox', { name: /Native reviewer/ }).check()
    await dialog.getByLabel('Automatic fusion model').selectOption('openrouter:test/reviewer')
    await dialog.getByLabel('Automatic fusion reasoning effort').selectOption('high')
    await dialog.getByRole('button', { name: 'Launch 2 runs' }).click()
    await expect(dialog.getByText('Waiting for all runs to finish', { exact: true })).toBeVisible()
    await dialog.getByRole('button', { name: 'Close', exact: true }).click()
    await expect(dialog).toBeHidden()
    const judgeSessions = async () => {
      const response = await page.request.get('/api/sessions', { headers })
      const sessions: { id: string; title: string; model: string; status: string }[] = await response.json()
      return sessions.filter((session) => session.title === `${name} · Fusion`)
    }
    await expect.poll(async () => (await judgeSessions()).map(({ model, status }) => ({ model, status }))).toEqual([
      { model: 'openrouter:test/reviewer', status: 'idle' },
    ])
    await openMultiRun()
    await dialog.getByRole('button', { name, exact: true }).click()
    const results = dialog.getByRole('region', { name: 'Fusion results' })
    await expect(results.getByRole('heading', { name: 'Automatic fusion · openrouter:test/reviewer · high', exact: true })).toHaveCount(1)
    await expect(results.getByText('Automatic fusion saw both replies', { exact: true })).toBeVisible()
    expect(await judgeSessions()).toHaveLength(1)
  } finally {
    rmSync(cwd, { recursive: true, force: true })
  }
})

test('Native compares different reasoning efforts and gives Fusion its own effort', async ({ page }, info) => {
  const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-effort-')))
  try {
    const headers = { Authorization: `Bearer ${token}` }
    const response = await page.request.post('/api/sessions', {
      headers, data: { agent: 'native', cwd, model: 'openrouter:test/native' },
    })
    expect(response.ok()).toBe(true)
    const seed = await response.json()
    await page.goto(`/s/${seed.id}?token=${token}`)
    await showSessionDetails(page)
    await page.getByRole('button', { name: /^Model:/ }).click()
    await page.getByRole('button', { name: 'Run on several models' }).click()
    const dialog = page.getByRole('dialog', { name: 'Multi-run' })
    await dialog.getByRole('textbox', { name: 'Run group' }).fill(`Different efforts ${info.project.name}`)
    await dialog.getByRole('textbox', { name: 'Prompt', exact: true }).fill('native effort probe')
    await dialog.getByRole('checkbox', { name: /Native test/ }).check()
    await dialog.getByRole('button', { name: 'Repeat Native test', exact: true }).click()
    await dialog.getByRole('combobox', { name: 'Reasoning effort for Native test #1', exact: true }).selectOption('low')
    await dialog.getByRole('combobox', { name: 'Reasoning effort for Native test #2', exact: true }).selectOption('high')
    await dialog.getByRole('button', { name: 'Launch 2 runs' }).click()
    await expect(dialog.getByRole('heading', { name: 'openrouter:test/native #1 · low', exact: true })).toBeVisible()
    await expect(dialog.getByRole('heading', { name: 'openrouter:test/native #2 · high', exact: true })).toBeVisible()
    await expect(dialog.getByText('Provider received effort low', { exact: true })).toBeVisible()
    await expect(dialog.getByText('Provider received effort high', { exact: true })).toBeVisible()
    await dialog.getByRole('button', { name: 'Run fusion' }).click()
    const sources = dialog.getByRole('group', { name: 'Source runs' })
    await expect(sources.getByRole('checkbox', { name: 'openrouter:test/native #1 · low', exact: true })).toBeChecked()
    await expect(sources.getByRole('checkbox', { name: 'openrouter:test/native #2 · high', exact: true })).toBeChecked()
    await dialog.getByRole('combobox', { name: 'Fusion model', exact: true }).selectOption('openrouter:test/reviewer')
    await dialog.getByRole('combobox', { name: 'Fusion reasoning effort', exact: true }).selectOption('medium')
    await dialog.getByRole('button', { name: 'Start fusion' }).click()
    await expect(dialog.getByText('Fusion used its own effort and both configured runs', { exact: true })).toBeVisible()
  } finally {
    rmSync(cwd, { recursive: true, force: true })
  }
})

test('Native compares prompt variants, fuses results, and manages saved group members', async ({ page }, info) => {
  const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-prompt-variants-')))
  const name = `Prompt variants ${info.project.name}`
  const promptA = 'native variant: choose a simple design'
  const promptB = 'native variant: choose an extensible design'
  try {
    const git = (...args: string[]) => execFileSync('git', args, { cwd, encoding: 'utf8' }).trim()
    git('init', '-q', '-b', 'main')
    git('-c', 'user.name=Test', '-c', 'user.email=test@example.test', 'commit', '--allow-empty', '-qm', 'initial')
    const base = git('rev-parse', 'HEAD')
    const headers = { Authorization: `Bearer ${token}` }
    const response = await page.request.post('/api/sessions', {
      headers, data: { agent: 'native', cwd, model: 'openrouter:test/native' },
    })
    expect(response.ok()).toBe(true)
    const seed = await response.json()
    await page.goto(`/s/${seed.id}?token=${token}`)
    const openMultiRun = async () => {
      await showSessionDetails(page)
      await page.getByRole('button', { name: /^Model:/ }).click()
      await page.getByRole('button', { name: 'Run on several models' }).click()
    }
    await openMultiRun()
    const dialog = page.getByRole('dialog', { name: 'Multi-run' })
    await dialog.getByRole('textbox', { name: 'Run group' }).fill(name)
    const prompt = dialog.getByRole('textbox', { name: 'Prompt', exact: true })
    const variantA = dialog.getByRole('button', { name: 'Variant A', exact: true })
    const variantB = dialog.getByRole('button', { name: 'Variant B', exact: true })
    const model = dialog.getByRole('checkbox', { name: /Native test/ })
    await prompt.fill(promptA)
    await model.check()
    await dialog.getByRole('button', { name: 'Add prompt variant' }).click()
    await expect(variantB).toHaveAttribute('aria-pressed', 'true')
    await prompt.fill(promptB)
    await model.check()
    await variantA.click()
    await expect(prompt).toHaveValue(promptA)
    await expect(model).toBeChecked()
    await dialog.getByLabel('Separate worktrees').check()
    await dialog.getByRole('button', { name: 'Launch 2 runs' }).click()
    await expect(dialog.getByRole('region', { name: 'Variant A' })).toContainText(`native: ${promptA}`)
    await expect(dialog.getByRole('region', { name: 'Variant B' })).toContainText(`native: ${promptB}`)
    const sessions: { id: string; title: string; model: string; cwd: string; worktree?: { base: string } }[] =
      await (await page.request.get('/api/sessions', { headers })).json()
    const variants = sessions.filter((session) => session.title?.startsWith(`${name} · Variant `))
    expect(variants).toHaveLength(2)
    expect(variants.map((session) => session.model)).toEqual(['openrouter:test/native', 'openrouter:test/native'])
    expect(variants.map((session) => session.worktree?.base)).toEqual([base, base])
    expect(new Set(variants.map((session) => session.cwd)).size).toBe(2)
    await page.reload()
    await openMultiRun()
    await dialog.getByRole('button', { name, exact: true }).click()
    await dialog.getByRole('button', { name: 'Run fusion' }).click()
    const sources = dialog.getByRole('group', { name: 'Source runs' })
    await expect(sources.getByRole('checkbox', { name: 'Variant A · openrouter:test/native', exact: true })).toBeChecked()
    await expect(sources.getByRole('checkbox', { name: 'Variant B · openrouter:test/native', exact: true })).toBeChecked()
    await dialog.getByLabel('Fusion model').selectOption('openrouter:test/reviewer')
    await dialog.getByRole('button', { name: 'Start fusion' }).click()
    await expect(dialog.getByText('Fusion matched both prompt variants to their replies')).toBeVisible()

    const sectionA = dialog.getByRole('region', { name: 'Variant A' })
    const sectionB = dialog.getByRole('region', { name: 'Variant B' })
    await sectionB.getByRole('button', { name: 'Add a model' }).click()
    await sectionB.getByRole('combobox', { name: 'Model to add' }).selectOption('openrouter:test/reviewer')
    await sectionB.getByRole('combobox', { name: 'Reasoning effort for the new run' }).selectOption('high')
    await sectionB.getByRole('button', { name: 'Add run' }).click()
    const addedCard = sectionB.getByRole('listitem').filter({ has: page.getByRole('heading', { name: 'openrouter:test/reviewer · high', exact: true }) })
    await expect(addedCard).toContainText(`native: ${promptB}`)
    type Member = { id: string; title: string; cwd: string; effort?: string; archivedAt?: string; worktree?: { base: string } }
    const listSessions = async (): Promise<Member[]> => (await page.request.get('/api/sessions', { headers })).json()
    const added = (await listSessions()).find((session) => session.title === `${name} · Variant B · Native reviewer · high`)
    expect(added?.worktree?.base).toBe(base)
    expect(added?.effort).toBe('high')
    expect(variants.every((session) => session.cwd !== added?.cwd)).toBe(true)
    const archivedId = variants.find((session) => session.title.includes('Variant A'))!.id
    await sectionA.getByRole('button', { name: 'Archive session' }).click()
    await expect(sectionA.getByRole('listitem')).toHaveCount(0)
    expect((await listSessions()).find((session) => session.id === archivedId)?.archivedAt).toBeTruthy()
    expect((await page.request.post(`/api/sessions/${archivedId}/unarchive`, { headers })).ok()).toBe(true)
    await expect(sectionA.getByRole('listitem')).toHaveCount(1)

    const detached = added!
    const retainedFile = path.join(detached.cwd, 'keep.txt')
    writeFileSync(retainedFile, 'local work')
    await addedCard.getByRole('button', { name: 'Leave run group' }).click()
    await expect(addedCard).toHaveCount(0)
    const surviving = (await listSessions()).find((session) => session.id === detached.id)
    expect(surviving?.title).toBe(name)
    expect(surviving?.cwd).toBe(detached.cwd)
    expect(surviving?.worktree?.base).toBe(base)
    expect(readFileSync(retainedFile, 'utf8')).toBe('local work')
  } finally {
    rmSync(cwd, { recursive: true, force: true })
  }
})
