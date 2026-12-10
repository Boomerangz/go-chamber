import { expect, test } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'

test('Native starts a fresh goal from a past answer in a separate worktree', async ({ page }) => {
  const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-answer-handoff-')))
  const headers = { Authorization: `Bearer ${token}` }
  const assignment = 'native: implement the selected response'
  try {
    const git = (...args: string[]) => execFileSync('git', args, { cwd, encoding: 'utf8' }).trim()
    git('init', '-q', '-b', 'main')
    writeFileSync(path.join(cwd, 'seed.txt'), 'committed')
    git('add', '.')
    git('-c', 'user.name=Test', '-c', 'user.email=test@example.test', 'commit', '-qm', 'initial')
    writeFileSync(path.join(cwd, 'seed.txt'), 'source edits')
    const created = await page.request.post('/api/sessions', {
      headers, data: { agent: 'native', cwd, model: 'openrouter:test/native' },
    })
    expect(created.ok()).toBe(true)
    const original = await created.json()
    await page.goto(`/s/${original.id}?token=${token}`)
    const transcript = page.getByRole('list', { name: 'Transcript' })
    const send = async (text: string) => {
      await page.getByLabel('Message', { exact: true }).fill(text)
      await page.getByRole('button', { name: 'Send', exact: true }).click()
    }
    await send('implement the selected response')
    await expect(transcript.getByText(assignment, { exact: true })).toBeVisible()
    await send('later unrelated response')
    await expect(transcript.getByText('native: later unrelated response', { exact: true })).toBeVisible()
    const row = transcript.getByRole('listitem').filter({ hasText: assignment })
    const actions = row.getByRole('button', { name: 'Reply actions' })
    const start = row.getByRole('button', { name: 'Start new session from this answer' })
    await expect(start).toBeHidden()
    await actions.press('Enter')
    await start.press('Enter')
    await page.getByRole('dialog', { name: 'Start new session from this answer' }).waitFor()
    await page.keyboard.press('Escape')
    await expect(actions).toBeFocused()
    await actions.click()
    await start.click()
    const dialog = page.getByRole('dialog', { name: 'Start new session from this answer' })
    await expect(dialog.getByLabel('Assignment')).toHaveValue(assignment)
    await dialog.getByLabel('Run as goal').check()
    await dialog.getByLabel('Create worktree').check()
    await dialog.getByRole('button', { name: 'Start session', exact: true }).click()
    await expect(page.getByRole('region', { name: 'Session goal' })).toContainText(assignment)
    await expect(page.getByRole('region', { name: 'Session goal' }).getByText('Complete', { exact: true })).toBeVisible()
    await expect(transcript.getByText('native: later unrelated response', { exact: true })).toHaveCount(0)
    const sessions = await (await page.request.get('/api/sessions', { headers })).json()
    const child = sessions.find((entry: { worktree?: { repo: string } }) => entry.worktree?.repo === cwd)
    expect(child).toMatchObject({ model: 'openrouter:test/native', worktree: { base: git('rev-parse', 'HEAD') } })
    expect(child.id).not.toBe(original.id)
    expect(child.forkOf).toBeUndefined()
    expect(readFileSync(path.join(child.cwd, 'seed.txt'), 'utf8')).toBe('committed')
    expect(readFileSync(path.join(cwd, 'seed.txt'), 'utf8')).toBe('source edits')
    await page.goto(`/s/${original.id}?token=${token}`)
    await expect(transcript.getByText('native: later unrelated response', { exact: true })).toBeVisible()
  } finally {
    rmSync(cwd, { recursive: true, force: true })
  }
})

test('Native starts a plan as a regular assignment in the same folder', async ({ page }) => {
  const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-plan-handoff-')))
  const headers = { Authorization: `Bearer ${token}` }
  try {
    const created = await page.request.post('/api/sessions', {
      headers, data: { agent: 'native', cwd, model: 'openrouter:test/reviewer' },
    })
    expect(created.ok()).toBe(true)
    const original = await created.json()
    await page.goto(`/s/${original.id}?token=${token}`)
    await page.getByLabel('Message', { exact: true }).fill('native plan')
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await page.getByRole('button', { name: 'Start new session from this plan', exact: true }).click()
    const dialog = page.getByRole('dialog', { name: 'Start new session from this plan' })
    await expect(dialog.getByLabel('Assignment')).toHaveValue(/Read the code[\s\S]*Write the fix/)
    await expect(dialog.getByLabel('Create worktree')).toBeDisabled()
    await dialog.getByLabel('Assignment').fill('/goal clear\n\nWrite the fix')
    await dialog.getByRole('button', { name: 'Start session', exact: true }).click()
    await expect(page.getByText('native: Assignment from another session:', { exact: false })).toBeVisible()
    await expect(page.getByRole('region', { name: 'Session goal' })).toHaveCount(0)
    const sessions = await (await page.request.get('/api/sessions', { headers })).json()
    const child = sessions.find((entry: { id: string; cwd: string }) => entry.cwd === cwd && entry.id !== original.id)
    expect(child).toMatchObject({ cwd, model: 'openrouter:test/reviewer' })
    expect(child.worktree).toBeUndefined()
  } finally {
    rmSync(cwd, { recursive: true, force: true })
  }
})

test('Native session panels preserve the transcript height', async ({ page, isMobile }) => {
  await page.setViewportSize(isMobile ? { width: 390, height: 844 } : { width: 1280, height: 800 })
  const response = await page.request.post('/api/chats', {
    headers: { Authorization: `Bearer ${token}` }, data: { agent: 'native', model: 'openrouter:test/native' },
  })
  await page.goto(`/s/${(await response.json()).id}?token=${token}`)
  const panel = page.getByRole('button', { name: isMobile ? 'Session details' : 'Open context', exact: true })
  await panel.waitFor()
  const transcript = page.locator('.chat > .scroll')
  const height = await transcript.evaluate(el => el.clientHeight)
  await panel.click()
  if (isMobile) await expect(page.getByRole('button', { name: 'Delegate task' })).toBeVisible()
  else await expect(page.getByRole('button', { name: 'Close context' })).toBeVisible()
  expect(await transcript.evaluate(el => el.clientHeight)).toBeGreaterThanOrEqual(height - 4)
  if (isMobile) {
    await expect(page.getByRole('group', { name: 'Session details' }).getByText('idle', { exact: true })).toBeVisible()
    await page.getByRole('button', { name: 'Close session details' }).click()
    await expect(panel).toBeFocused()
    await page.getByRole('button', { name: 'More', exact: true }).click()
    await expect(page.getByRole('dialog', { name: 'App menu' })).toBeVisible()
    await expect(page.locator('.topbar')).toBeHidden()
  }
})

test('Native workflow panels keep Send reachable with a queued review and a blocked goal', async ({ page, isMobile }) => {
  await page.setViewportSize(isMobile ? { width: 390, height: 550 } : { width: 844, height: 390 })
  const response = await page.request.post('/api/chats', {
    headers: { Authorization: `Bearer ${token}` }, data: { agent: 'native', model: 'openrouter:test/native' },
  })
  const { id } = await response.json()
  const note = 'The requested behaviour differs from the implementation. '.repeat(6)
  await page.route('**/api/sessions', async route => {
    const response = await route.fetch()
    const sessions = await response.json()
    const session = sessions.find((entry: { id: string }) => entry.id === id)
    session.goal = { status: 'blocked', objective: 'Check the change', note, tokensUsed: 2000 }
    await route.fulfill({ json: sessions })
  })
  await page.route(`**/api/sessions/${id}/changes/review`, route => route.fulfill({ json: [{
    sourceId: id, reviewId: 'review', scope: 'uncommitted', auto: { status: 'disputed', rounds: [{ findings: note, response: note }] },
  }] }))
  const rows = Array.from({ length: 5 }, (_, i) => ({ id: String(i), state: 'queued', text: `Follow-up ${i}`, images: [] }))
  await page.route(`**/api/sessions/${id}/queue`, route => route.fulfill({ json: rows }))
  await page.route(`**/api/sessions/${id}/queue/*`, route => {
    const index = rows.findIndex(row => route.request().url().endsWith('/' + row.id))
    return route.fulfill({ json: rows.splice(index, 1)[0] })
  })
  await page.goto(`/s/${id}?token=${token}`)
  const queue = page.getByRole('region', { name: 'Queued messages' })
  const review = page.getByRole('group', { name: 'Review sessions' })
  await review.waitFor()
  await queue.waitFor()
  const height = () => page.locator('.chat > .scroll').evaluate(el => el.clientHeight)
  expect(await height()).toBeGreaterThan(100)
  const composer = page.getByLabel('Message', { exact: true })
  await composer.fill('Follow up')
  await page.getByRole('button', { name: 'Queue message', exact: true }).click({ trial: true })
  const queueDetails = queue.getByRole('button', { name: 'Queued messages (5)' })
  await queueDetails.click()
  await queue.getByRole('button', { name: 'Remove' }).last().click()
  await expect(queue.getByRole('button', { name: 'Remove' }).last()).toBeFocused()
  await queue.getByRole('button', { name: 'Edit' }).first().click()
  await expect(queue.locator('[popover]')).toBeHidden()
  await expect(composer).toBeFocused()
  await expect(composer).toHaveValue('Follow up\n\nFollow-up 0')
  const reviewDetails = review.getByRole('button', { name: /Auto-review disputed/ })
  await reviewDetails.focus()
  // Leaving the mobile editor restores the bottom navigation before we measure the popover.
  await expect(page.locator('html')).not.toHaveAttribute('data-typing', 'chat')
  const multilineHeight = await height()
  await reviewDetails.click()
  await expect(review.getByText('Reviewer findings')).toBeVisible()
  expect(await height()).toBe(multilineHeight)
  await page.keyboard.press('Escape')
  const goal = page.getByRole('button', { name: 'Goal · Blocked' })
  for (const close of ['Escape', 'Close goal settings']) {
    await goal.click()
    await page.getByRole('button', { name: 'Goal settings', exact: true }).click()
    const settings = page.getByRole('dialog', { name: 'Goal settings' })
    await expect(settings).toBeVisible()
    if (close === 'Escape') await page.keyboard.press('Escape')
    else await settings.getByRole('button', { name: close }).click()
    await expect(goal).toBeFocused()
  }
})

test('inspecting Native context preserves Focus mode', async ({ page, isMobile }) => {
  test.skip(isMobile, 'Focus mode is a desktop layout')
  const response = await page.request.post('/api/chats', {
    headers: { Authorization: `Bearer ${token}` }, data: { agent: 'native', model: 'openrouter:test/native' },
  })
  await page.goto(`/s/${(await response.json()).id}?token=${token}`)
  const focus = page.getByRole('button', { name: 'Focus', exact: true })
  await focus.click()
  await page.getByRole('button', { name: 'Open context' }).click()
  await page.getByRole('button', { name: 'Close context' }).click()
  await expect(focus).toHaveAttribute('aria-pressed', 'true')
  await expect(page.locator('.sidebar')).toBeHidden()
  await expect(page.getByRole('button', { name: 'Open context' })).toBeFocused()
})

test('cancelling a nested Native dialog returns to the visible panel button', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 550 })
  const headers = { Authorization: `Bearer ${token}` }
  const created = await page.request.post('/api/sessions', { headers,
    data: { agent: 'native', cwd: process.cwd(), model: 'openrouter:test/native' } })
  const { id } = await created.json()
  await page.route(`**/api/sessions/${id}/changes/review`, route => route.fulfill({ json: [{
    reviewId: id, sourceId: 'other', scope: 'pull-request', pullRequestSnapshot: 'abc',
    pullRequest: { url: 'https://github.com/acme/example/pull/1', number: 1, repository: 'acme/example', head: 'abc', state: 'open' },
  }] }))
  await page.goto(`/s/${id}?token=${token}`)
  await page.getByLabel('Message', { exact: true }).fill('hello')
  await page.getByRole('button', { name: 'Send', exact: true }).click()
  await page.getByText('native: hello', { exact: true }).waitFor()
  for (const [trigger, action] of [['Session details', 'Fork'], ['Session details', 'Delegate task'], ['Review sessions', 'Publish review']]) {
    const button = page.getByRole('button', { name: trigger, exact: true })
    await button.press('Enter')
    await page.getByRole('button', { name: action, exact: true }).press('Enter')
    await page.locator('dialog[open]').waitFor()
    await page.keyboard.press('Escape')
    await expect(button).toBeFocused()
  }
})
