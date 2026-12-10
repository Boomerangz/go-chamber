import { chooseAppMenu } from './pane'
import { expect, test } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { existsSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'

for (const host of ['github', 'gitlab'] as const) {
  test(`Native starts source branch operations on ${host} for the reviewed head`, async ({ page, isMobile }) => {
    const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), `native-${host}-branch-update-`)))
    const github = host === 'github'
    const repository = github ? 'acme/review-example' : 'acme/team/review-example'
    const hostName = github ? 'GitHub' : 'GitLab'
    const title = `Review the ${hostName} change`
    const log = path.join(cwd, '.git', 'board-branch-update-writes')
    const nextHead = 'c'.repeat(40)
    try {
      execFileSync('git', ['init', '-q', '-b', 'main'], { cwd })
      execFileSync('git', ['remote', 'add', 'origin', `git@${host}.com:${repository}.git`], { cwd })
      writeFileSync(path.join(cwd, '.git', 'board-lifecycle'), JSON.stringify({ draft: false, branch: 'main' }))
      writeFileSync(path.join(cwd, '.git', 'board-branch-update'), '')
      const response = await page.request.post('/api/sessions', {
        headers: { Authorization: `Bearer ${token}` }, data: { agent: 'native', cwd },
      })
      expect(response.ok()).toBe(true)
      const session = await response.json()
      await page.goto(`/s/${session.id}?token=${token}`)
      if (isMobile) await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: /^Sessions/ }).click()
      await chooseAppMenu(page, 'Issues & PRs')
      const board = page.getByRole('main', { name: 'Issues & PRs' })
      await board.getByRole('button', { name: 'Pull requests', exact: true }).click()
      await board.getByRole('region', { name: 'Board results' }).getByRole('button', { name: new RegExp(title) }).click()
      const preview = board.getByRole('region', { name: 'Item preview' })
      const update = preview.getByRole('button', { name: 'Update branch', exact: true })
      const rebase = preview.getByRole('button', { name: 'Rebase onto base', exact: true })
      const dialog = page.getByRole('dialog', { name: 'Update source branch' })
      const action = github ? update : rebase
      const confirm = dialog.getByRole('button', { name: github ? 'Confirm update' : 'Confirm rebase' })
      await action.click()
      await expect(dialog.getByText('remote-feature → main')).toBeVisible()
      expect(existsSync(log)).toBe(false)
      await dialog.getByRole('button', { name: 'Cancel' }).click()
      expect(existsSync(log)).toBe(false)
      if (!github) await expect(update).toHaveCount(0)

      await action.click()
      writeFileSync(path.join(cwd, '.git', 'checkout-pr-head'), nextHead)
      await confirm.click()
      await expect(dialog.getByRole('alert')).toContainText('changed')
      await expect(confirm).toBeDisabled()
      expect(existsSync(log)).toBe(false)
      await dialog.getByRole('button', { name: 'Refresh preview', exact: true }).click()
      await action.click()
      await expect(dialog.getByText(nextHead.slice(0, 12), { exact: true })).toBeVisible()
      await confirm.click()
      await expect(preview.getByText(`${github ? 'Branch update' : 'Rebase'} started on ${hostName}.`)).toBeVisible()
      await expect(action).toBeDisabled()
      const writes = () => readFileSync(log, 'utf8').trim().split('\n').map((line) => JSON.parse(line))
      expect(writes()).toEqual(github ? [{ pullRequestId: 'PR_17', expectedHeadOid: nextHead, updateMethod: 'MERGE' }] : [{}])
      await preview.getByRole('button', { name: 'Refresh preview', exact: true }).click()
      await rebase.click()
      await expect(dialog.getByText(/rewrites the source branch/)).toBeVisible()
      await dialog.getByRole('button', { name: 'Confirm rebase' }).click()
      await expect(preview.getByText(`Rebase started on ${hostName}.`)).toBeVisible()
      expect(writes()).toEqual(github ? [
        { pullRequestId: 'PR_17', expectedHeadOid: nextHead, updateMethod: 'MERGE' },
        { pullRequestId: 'PR_17', expectedHeadOid: nextHead, updateMethod: 'REBASE' },
      ] : [{}])
    } finally {
      rmSync(cwd, { recursive: true, force: true })
    }
  })
}
