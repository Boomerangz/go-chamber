import { chooseAppMenu } from './pane'
import { expect, test } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'

for (const host of ['github', 'gitlab'] as const) {
  test(`Native filters and edits labels on a ${host} board item`, async ({ page, isMobile }) => {
    const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), `native-${host}-board-labels-`)))
    const github = host === 'github'
    const repository = github ? 'acme/review-example' : 'acme/team/review-example'
    const labelsFile = path.join(cwd, '.git', 'board-item-labels')
    try {
      execFileSync('git', ['init', '-q', '-b', 'main'], { cwd })
      execFileSync('git', ['remote', 'add', 'origin', `git@${host}.com:${repository}.git`], { cwd })
      writeFileSync(labelsFile, '["bug"]')
      const created = await page.request.post('/api/sessions', { headers: { Authorization: `Bearer ${token}` }, data: { agent: 'native', cwd } })
      expect(created.ok()).toBe(true)
      const session = await created.json()
      await page.goto(`/s/${session.id}?token=${token}`)
      if (isMobile) await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: /^Sessions/ }).click()
      await chooseAppMenu(page, 'Issues & PRs')
      const board = page.getByRole('main', { name: 'Issues & PRs' })
      if (!github) await board.getByRole('button', { name: 'Pull requests', exact: true }).click()
      const list = board.getByRole('region', { name: 'Board results' })
      const row = list.getByRole('button', { name: github ? /GitHub retry issue/ : /Review the GitLab change/ })
      await row.click()
      const preview = board.getByRole('region', { name: 'Item preview' })
      await preview.getByRole('button', { name: 'Edit labels', exact: true }).click()
      const editor = page.getByRole('dialog', { name: 'Edit labels' })
      const search = editor.getByRole('searchbox', { name: 'Search labels' })
      await expect(editor.getByRole('checkbox', { name: 'bug', exact: true })).toBeChecked()
      await editor.getByRole('checkbox', { name: 'bug', exact: true }).uncheck()
      await search.fill('team')
      await expect(editor.getByRole('checkbox', { name: 'feature', exact: true })).toHaveCount(0)
      await editor.getByRole('checkbox', { name: 'team::review', exact: true }).check()
      writeFileSync(labelsFile, '["bug","feature"]')
      const blockRemoval = path.join(cwd, '.git', 'reject-board-label-removal')
      if (github && !isMobile) writeFileSync(blockRemoval, '')
      const saved = page.waitForResponse((response) => response.request().method() === 'PATCH' && response.url().includes('/labels?'))
      await editor.getByRole('button', { name: 'Done', exact: true }).click()
      expect((await saved).ok()).toBe(true)
      if (github && !isMobile) {
        await expect(editor.getByRole('alert')).toContainText('did not apply every label change')
        expect(JSON.parse(readFileSync(labelsFile, 'utf8')).sort()).toEqual(['bug', 'feature', 'team::review'])
        rmSync(blockRemoval)
        const retried = page.waitForRequest((request) => request.method() === 'PATCH' && request.url().includes('/labels?'))
        await editor.getByRole('button', { name: 'Done', exact: true }).click()
        expect((await retried).postDataJSON()).toEqual({ add: [], remove: ['bug'] })
      }
      await expect(editor).toHaveCount(0)
      expect(JSON.parse(readFileSync(labelsFile, 'utf8')).sort()).toEqual(['feature', 'team::review'])
      await expect(preview.getByText('team::review', { exact: true })).toBeVisible()
      await expect(preview.getByText('feature', { exact: true })).toBeVisible()
      const filter = board.getByRole('button', { name: /^Filter labels/ })
      await filter.click()
      const dialog = page.getByRole('dialog', { name: 'Filter labels' })
      await dialog.getByRole('checkbox', { name: 'feature', exact: true }).check()
      await dialog.getByRole('checkbox', { name: 'team::review', exact: true }).check()
      await expect(row).toBeVisible()
      await dialog.getByRole('checkbox', { name: 'bug', exact: true }).check()
      await expect(list.getByText('No matching items.')).toBeVisible()
      await dialog.getByRole('checkbox', { name: 'bug', exact: true }).uncheck()
      await dialog.getByRole('button', { name: 'Done', exact: true }).click()
      await expect(filter).toHaveText('Filter labels (2)')
    } finally {
      rmSync(cwd, { recursive: true, force: true })
    }
  })
}
