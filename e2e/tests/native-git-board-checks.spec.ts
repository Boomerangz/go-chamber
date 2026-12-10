import { chooseAppMenu } from './pane'
import { expect, test } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { mkdtempSync, realpathSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'

for (const host of ['github', 'gitlab'] as const) {
  test(`Native shows checks for the previewed ${host} pull request`, async ({ page, isMobile }) => {
    const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), `native-${host}-board-checks-`)))
    const github = host === 'github'
    const repository = github ? 'acme/review-example' : 'acme/team/review-example'
    const title = `Review the ${github ? 'GitHub' : 'GitLab'} change`
    const stale = path.join(cwd, '.git', 'board-checks-stale')
    try {
      execFileSync('git', ['init', '-q', '-b', 'main'], { cwd })
      execFileSync('git', ['remote', 'add', 'origin', `git@${host}.com:${repository}.git`], { cwd })
      writeFileSync(path.join(cwd, '.git', 'board-checks'), '')
      const created = await page.request.post('/api/sessions', {
        headers: { Authorization: `Bearer ${token}` }, data: { agent: 'native', cwd },
      })
      expect(created.ok()).toBe(true)
      const session = await created.json()
      await page.goto(`/s/${session.id}?token=${token}`)
      if (isMobile) await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: /^Sessions/ }).click()
      await chooseAppMenu(page, 'Issues & PRs')
      const board = page.getByRole('main', { name: 'Issues & PRs' })
      await board.getByRole('button', { name: 'Pull requests', exact: true }).click()
      await board.getByRole('button', { name: new RegExp(title) }).click()
      const preview = board.getByRole('region', { name: 'Item preview' })
      const checks = preview.getByRole('region', { name: 'Checks', exact: true })
      await expect(checks.getByRole('link', { name: 'lint', exact: true })).toHaveAttribute('href', github
        ? 'https://ci.example.com/lint' : `https://gitlab.com/${repository}/-/jobs/2`)
      const build = checks.getByRole('listitem').filter({ hasText: 'build' })
      await expect(build).toContainText('Passed')
      await expect(checks.getByRole('listitem').filter({ hasText: 'lint' })).toContainText('Failed')
      if (!github) await expect(checks.getByRole('link', { name: 'View pipeline' })).toHaveAttribute('href', `https://gitlab.com/${repository}/-/pipelines/37`)
      const refresh = checks.getByRole('button', { name: 'Refresh checks' })
      writeFileSync(stale, '')
      await refresh.click()
      await expect(checks.getByText('Checks are unavailable for this revision.')).toBeVisible()
      await expect(build).toHaveCount(0)
      await expect(preview.getByRole('heading', { name: title })).toBeVisible()
      rmSync(stale)
      await refresh.click()
      await expect(build).toContainText('Passed')
    } finally {
      rmSync(cwd, { recursive: true, force: true })
    }
  })
}
