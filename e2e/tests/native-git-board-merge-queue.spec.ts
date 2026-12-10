import { chooseAppMenu } from './pane'
import { expect, test } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { existsSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'

test('Native distinguishes the GitHub merge queue, auto-merge and a completed merge', async ({ page, isMobile }) => {
  const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-github-merge-queue-')))
  const queueFile = path.join(cwd, '.git', 'board-merge-queue')
  const log = path.join(cwd, '.git', 'board-merge-queue-writes')
  try {
    execFileSync('git', ['init', '-q', '-b', 'main'], { cwd })
    execFileSync('git', ['remote', 'add', 'origin', 'git@github.com:acme/review-example.git'], { cwd })
    writeFileSync(path.join(cwd, '.git', 'board-merge'), '')
    writeFileSync(queueFile, JSON.stringify({ required: true }))
    const response = await page.request.post('/api/sessions', {
      headers: { Authorization: `Bearer ${token}` }, data: { agent: 'native', cwd },
    })
    expect(response.ok()).toBe(true)
    const session = await response.json()
    await page.goto(`/s/${session.id}?token=${token}`)
    if (isMobile) await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: /^Sessions/ }).click()
    await chooseAppMenu(page, 'Issues & PRs')
    const board = page.getByRole('main', { name: 'Issues & PRs' })
    const project = board.getByRole('combobox', { name: 'Project' })
    await expect(project).toHaveValue(cwd)
    await board.getByRole('button', { name: 'Pull requests', exact: true }).click()
    const row = board.getByRole('region', { name: 'Board results' }).getByRole('button', { name: /Review the GitHub change/ })
    await row.click()
    const preview = board.getByRole('region', { name: 'Item preview' })
    const enqueue = preview.getByRole('button', { name: 'Add to merge queue' })
    await enqueue.click()
    const confirm = page.getByRole('dialog', { name: 'Confirm merge queue entry' })
    await expect(confirm.getByText('remote-feature → main')).toBeVisible()
    await expect(confirm.getByRole('combobox', { name: 'Merge method' })).toHaveCount(0)
    expect(existsSync(log)).toBe(false)
    await confirm.getByRole('button', { name: 'Confirm queue entry' }).click()
    await expect(preview.getByText('In merge queue · Position 3', { exact: true })).toBeVisible()
    await expect(preview.getByText('Merged', { exact: true })).toHaveCount(0)
    await expect(row).toBeVisible()
    await expect(enqueue).toHaveCount(0)
    await page.reload()
    await expect(board).toBeVisible()
    await project.selectOption(cwd)
    await expect(project).toHaveValue(cwd)
    await row.click()
    await expect(preview.getByText('In merge queue · Position 3', { exact: true })).toBeVisible()

    await preview.getByRole('button', { name: 'Remove from queue' }).click()
    const remove = page.getByRole('dialog', { name: 'Confirm removal from queue' })
    await remove.getByRole('button', { name: 'Confirm removal' }).click()
    await expect(enqueue).toBeVisible()
    await preview.getByRole('button', { name: 'Enable auto-merge' }).click()
    const schedule = page.getByRole('dialog', { name: 'Confirm auto-merge' })
    await schedule.getByRole('button', { name: 'Confirm auto-merge' }).click()
    await expect(preview.getByText('Auto-merge on', { exact: true })).toBeVisible()
    await expect(row).toBeVisible()
    await preview.getByRole('button', { name: 'Cancel auto-merge' }).click()
    await page.getByRole('dialog', { name: 'Confirm auto-merge cancellation' }).getByRole('button', { name: 'Confirm cancellation' }).click()
    await expect(enqueue).toBeVisible()
    const calls = readFileSync(log, 'utf8').trim().split('\n').map((entry) => JSON.parse(entry))
    const pr = { pullRequestId: 'PR_17' }
    const expected = { ...pr, expectedHeadOid: 'a'.repeat(40) }
    expect(calls).toEqual([
      { action: 'enqueue', input: expected },
      { action: 'dequeue', input: { id: 'PR_17' } },
      { action: 'enable', input: expected },
      { action: 'disable', input: pr },
    ])
    expect(JSON.parse(readFileSync(queueFile, 'utf8'))).toEqual({ required: true })

    await enqueue.click()
    await confirm.getByRole('button', { name: 'Confirm queue entry' }).click()
    await expect(preview.getByText('In merge queue · Position 3', { exact: true })).toBeVisible()
    writeFileSync(path.join(cwd, '.git', 'board-merge-writes'), '{}')
    writeFileSync(queueFile, JSON.stringify({ required: true, merged: true }))
    // The merge watcher can update the preview before the manual refresh.
    const merged = preview.getByText('Merged', { exact: true })
    await Promise.race([
      preview.getByRole('button', { name: 'Refresh merge status' }).click(),
      merged.waitFor(),
    ])
    await expect(merged).toBeVisible()
    await expect(preview.getByText('In merge queue · Position 3', { exact: true })).toHaveCount(0)
  } finally {
    rmSync(cwd, { recursive: true, force: true })
  }
})
