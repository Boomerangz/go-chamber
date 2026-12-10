import { chooseAppMenu } from './pane'
import { expect, test } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'

for (const host of ['github', 'gitlab'] as const) {
  test(`Native changes draft state and target branch for a ${host} change request`, async ({ page, isMobile }) => {
    const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), `native-${host}-board-lifecycle-`)))
    const github = host === 'github'
    const repository = github ? 'acme/review-example' : 'acme/team/review-example'
    const state = path.join(cwd, '.git', 'board-lifecycle')
    const title = `Review the ${github ? 'GitHub' : 'GitLab'} change`
    try {
      execFileSync('git', ['init', '-q', '-b', 'main'], { cwd })
      execFileSync('git', ['remote', 'add', 'origin', `git@${host}.com:${repository}.git`], { cwd })
      writeFileSync(state, JSON.stringify({ draft: false, branch: 'main' }))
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
      const status = preview.getByRole('button', { name: 'Change status' })
      await status.click()
      await preview.getByRole('button', { name: 'Convert to draft' }).click()
      await expect(status).toHaveText('Draft')
      await expect(preview.getByRole('heading', { name: github ? title : `Draft: ${title}`, exact: true })).toBeVisible()
      expect(JSON.parse(readFileSync(state, 'utf8')).draft).toBe(true)
      await expect(preview.getByRole('button', { name: 'Merge', exact: true })).toHaveCount(0)
      await status.click()
      await preview.getByRole('button', { name: 'Ready for review' }).click()
      await expect(status).toHaveText('Open')
      expect(JSON.parse(readFileSync(state, 'utf8')).draft).toBe(false)

      const editBase = preview.getByRole('button', { name: 'Change base branch' })
      const picker = page.getByRole('dialog', { name: 'Change base branch' })
      await editBase.click()
      await expect(picker.getByRole('button', { name: 'main', exact: true })).toHaveCount(0)
      await expect(picker.getByRole('button', { name: 'release/next', exact: true })).toBeVisible()
      writeFileSync(state, JSON.stringify({ draft: false, branch: 'previous' }))
      await picker.getByRole('button', { name: 'release/next', exact: true }).click()
      await expect(picker.getByRole('alert')).toContainText('changed')
      expect(JSON.parse(readFileSync(state, 'utf8')).branch).toBe('previous')
      await picker.getByRole('button', { name: 'Refresh preview' }).click()
      await expect(picker).toHaveCount(0)
      await expect(preview.getByText('remote-feature → previous')).toBeVisible()
      await editBase.click()
      await expect(picker.getByRole('button', { name: 'previous', exact: true })).toHaveCount(0)
      await picker.getByRole('button', { name: 'release/next', exact: true }).click()
      await expect(picker).toHaveCount(0)
      await expect(preview.getByText('remote-feature → release/next')).toBeVisible()
      expect(JSON.parse(readFileSync(state, 'utf8')).branch).toBe('release/next')
    } finally {
      rmSync(cwd, { recursive: true, force: true })
    }
  })
}
