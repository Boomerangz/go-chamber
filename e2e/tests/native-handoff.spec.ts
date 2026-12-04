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
    await row.getByRole('button', { name: 'Start new session from this answer' }).click()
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
