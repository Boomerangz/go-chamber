import { chooseAppMenu } from './pane'
import { expect, test } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { existsSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'

for (const host of ['github', 'gitlab'] as const) {
  test(`Native confirms a ${host} merge against the previewed revision`, async ({ page, isMobile }) => {
    const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), `native-${host}-board-merge-`)))
    const github = host === 'github'
    const repository = github ? 'acme/review-example' : 'acme/team/review-example'
    const title = `Review the ${github ? 'GitHub' : 'GitLab'} change`
    const log = path.join(cwd, '.git', 'board-merge-writes')
    const nextHead = 'c'.repeat(40)
    try {
      execFileSync('git', ['init', '-q', '-b', 'main'], { cwd })
      execFileSync('git', ['remote', 'add', 'origin', `git@${host}.com:${repository}.git`], { cwd })
      writeFileSync(path.join(cwd, '.git', 'board-merge'), '')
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
      const row = board.getByRole('region', { name: 'Board results' }).getByRole('button', { name: new RegExp(title) })
      await row.click()
      const preview = board.getByRole('region', { name: 'Item preview' })
      const merge = preview.getByRole('button', { name: 'Merge', exact: true })
      const dialog = page.getByRole('dialog', { name: 'Confirm merge' })
      const confirm = dialog.getByRole('button', { name: 'Confirm merge' })
      await merge.click()
      await expect(dialog).toContainText('remote-feature → main')
      expect(existsSync(log)).toBe(false)
      await dialog.getByRole('button', { name: 'Cancel' }).click()
      await expect(dialog).toHaveCount(0)
      expect(existsSync(log)).toBe(false)

      await merge.click()
      writeFileSync(path.join(cwd, '.git', 'checkout-pr-head'), nextHead)
      await confirm.click()
      await expect(dialog.getByRole('alert')).toContainText('changed')
      await expect(confirm).toBeDisabled()
      expect(existsSync(log)).toBe(false)
      await dialog.getByRole('button', { name: 'Refresh preview' }).click()
      await expect(dialog).toHaveCount(0)
      await merge.click()
      if (github) {
        const methods = dialog.getByRole('combobox', { name: 'Merge method' })
        await expect(methods.getByRole('option', { name: 'Rebase' })).toHaveCount(0)
        await methods.selectOption('squash')
      }
      await expect(dialog.getByText(nextHead.slice(0, 12), { exact: true })).toBeVisible()
      await confirm.click()
      await expect(dialog).toHaveCount(0)
      await expect(preview.getByText('Merged', { exact: true })).toBeVisible()
      await expect(merge).toHaveCount(0)
      await expect(row).toHaveCount(0)
      const request = JSON.parse(readFileSync(log, 'utf8'))
      expect(request).toEqual(github ? { sha: nextHead, merge_method: 'squash' } : { sha: nextHead })
    } finally {
      rmSync(cwd, { recursive: true, force: true })
    }
  })
}
