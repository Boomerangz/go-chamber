import { chooseAppMenu } from './pane'
import { expect, test } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { mkdtempSync, realpathSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'

for (const host of ['github', 'gitlab'] as const) {
  test(`Native follows ${host} timeline mentions without replacing the board list`, async ({ page, isMobile }) => {
    const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), `native-${host}-board-references-`)))
    const github = host === 'github'
    const hostName = github ? 'GitHub' : 'GitLab'
    const mainRepo = github ? 'acme/review-example' : 'acme/team/review-example'
    const linkedRepo = github ? 'acme/other' : 'acme/team/shared'
    try {
      execFileSync('git', ['init', '-q', '-b', 'main'], { cwd })
      execFileSync('git', ['remote', 'add', 'origin', `git@${host}.com:${mainRepo}.git`], { cwd })
      execFileSync('git', ['remote', 'add', 'related', `git@${host}.com:${linkedRepo}.git`], { cwd })
      writeFileSync(path.join(cwd, '.git', 'board-cross-references'), '')
      const created = await page.request.post('/api/sessions', {
        headers: { Authorization: `Bearer ${token}` }, data: { agent: 'native', cwd },
      })
      expect(created.ok()).toBe(true)
      const session = await created.json()
      await page.goto(`/s/${session.id}?token=${token}`)
      if (isMobile) await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: /^Sessions/ }).click()
      await chooseAppMenu(page, 'Issues & PRs')
      const board = page.getByRole('main', { name: 'Issues & PRs' })
      const issue = `${hostName} retry issue`
      const row = board.getByRole('region', { name: 'Board results' }).getByRole('button', { name: new RegExp(issue) })
      await board.getByRole('searchbox', { name: 'Search board' }).fill('retry')
      await board.getByRole('button', { name: 'Search', exact: true }).click()
      await row.click()
      const preview = board.getByRole('region', { name: 'Item preview' })
      const activity = preview.getByRole('region', { name: 'Activity', exact: true })
      await expect(activity.getByText(`Existing ${hostName} issue comment`)).toBeVisible()
      const referenceLink = { name: `${linkedRepo}#42`, exact: true }
      const remote = activity.getByRole('link', referenceLink)
      await expect(remote).toBeVisible()
      const mention = activity.getByRole('listitem').filter({ has: page.getByRole('link', referenceLink) })
      await expect(mention.getByText('other', { exact: true })).toBeVisible()
      await expect(mention.locator('time')).toHaveAttribute('datetime', '2025-02-01T10:07:00Z')
      const external = activity.getByRole('link', { name: 'external/track#7', exact: true })
      await expect(external).toHaveAttribute('href', `https://${host}.com/external/track/${github ? '' : '-/'}issues/7`)
      await remote.click()
      await expect(preview.getByRole('heading', { name: `Cross-repository ${hostName} issue` })).toBeVisible()
      await expect(row).toBeVisible()
      await expect(board.getByRole('combobox', { name: 'Repository' })).toHaveValue(`https://${host}.com/${mainRepo}`)
      await expect(board.getByRole('searchbox', { name: 'Search board' })).toHaveValue('retry')
      await expect(board.getByRole('button', { name: 'Issues', exact: true })).toHaveAttribute('aria-pressed', 'true')
      await expect(preview.getByRole('link', { name: `View on ${hostName}` })).toHaveAttribute('href', `https://${host}.com/${linkedRepo}/${github ? '' : '-/'}issues/42`)
      const back = preview.getByRole('button', { name: 'Back to previous item', exact: true })
      await back.click()
      await expect(preview.getByRole('heading', { name: issue })).toBeVisible()
      await activity.getByRole('link', { name: github ? '#17' : '!17', exact: true }).click()
      await expect(preview.getByRole('heading', { name: `Review the ${hostName} change` })).toBeVisible()
      await expect(row).toBeVisible()
      await back.click()
      await expect(row).toHaveAttribute('aria-pressed', 'true')
    } finally {
      rmSync(cwd, { recursive: true, force: true })
    }
  })
}
