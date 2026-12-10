import { chooseAppMenu } from './pane'
import { expect, test } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'

for (const host of ['github', 'gitlab'] as const) {
  test(`Native checks out the pinned ${host} PR from a fork in its own worktree`, async ({ page, isMobile }) => {
    const parent = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-pr-worktree-')))
    const cwd = path.join(parent, `${path.basename(parent)}-${host}`)
    const fork = path.join(parent, 'fork')
    const bare = path.join(parent, 'upstream.git')
    const github = host === 'github'
    const upstream = `git@${host}.com:${github ? 'acme/review-example' : 'acme/team/review-example'}.git`
    const remoteRef = github ? 'refs/pull/17/head' : 'refs/merge-requests/17/head'
    const git = (folder: string, ...args: string[]) => execFileSync('git', args, { cwd: folder, encoding: 'utf8' }).trim()
    const commit = (folder: string, message: string) => git(folder, '-c', 'user.name=Test', '-c', 'user.email=test@example.test', 'commit', '-qam', message)
    try {
      git(parent, 'init', '-q', '-b', 'main', cwd)
      writeFileSync(path.join(cwd, 'remote.go'), 'before\n')
      git(cwd, 'add', '.')
      commit(cwd, 'initial')
      const original = git(cwd, 'rev-parse', 'HEAD')
      git(parent, 'clone', '-q', '--bare', cwd, bare)
      git(parent, 'clone', '-q', cwd, fork)
      git(cwd, 'remote', 'add', 'upstream', upstream)
      git(cwd, 'config', `url.file://${bare}.insteadOf`, upstream)
      const update = (body: string) => {
        writeFileSync(path.join(fork, 'remote.go'), body)
        commit(fork, 'fork update')
        const head = git(fork, 'rev-parse', 'HEAD')
        git(fork, 'push', '-q', bare, `HEAD:${remoteRef}`)
        writeFileSync(path.join(cwd, '.git', 'checkout-pr-head'), head)
        return head
      }
      let head = update('first fork revision\n')
      writeFileSync(path.join(cwd, 'remote.go'), 'dirty original\n')
      const headers = { Authorization: `Bearer ${token}` }
      const created = await page.request.post('/api/sessions', { headers, data: { agent: 'native', cwd, model: 'openrouter:test/native' } })
      expect(created.ok()).toBe(true)
      const source = await created.json()
      await page.goto(`/s/${source.id}?token=${token}`)
      if (isMobile) await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: /^Sessions/ }).click()
      await chooseAppMenu(page, 'Issues & PRs')
      const board = page.getByRole('main', { name: 'Issues & PRs' })
      await board.getByRole('button', { name: 'Pull requests', exact: true }).click()
      await board.getByRole('button', { name: /Review the .* change/ }).click()
      const preview = board.getByRole('region', { name: 'Item preview' })
      await preview.getByRole('button', { name: 'Check out in worktree' }).click()
      const checkoutHead = preview.locator('form').filter({ has: page.getByRole('button', { name: 'Create worktree' }) }).locator('code')
      await expect(checkoutHead).toHaveAttribute('title', head)
      if (github && !isMobile) {
        head = update('second fork revision\n')
        await preview.getByRole('button', { name: 'Create worktree' }).click()
        await expect(preview.getByRole('alert')).toContainText('Refresh the pull request preview')
        expect(git(cwd, 'branch', '--list', 'chamber/pr-17')).toBe('')
        await preview.getByRole('button', { name: 'Refresh preview' }).click()
        await expect(checkoutHead).toHaveAttribute('title', head)
      }

      const checkedOut = page.waitForResponse((response) => response.request().method() === 'POST' && response.url().endsWith('/api/issues/items/17/worktree'))
      await preview.getByRole('button', { name: 'Create worktree' }).click()
      const response = await checkedOut
      expect(response.ok()).toBe(true)
      const session = await response.json()
      expect(session.worktree.base).toBe(head)
      expect(session.worktree.branch).toBe(`chamber/${github ? 'pr' : 'mr'}-17`)
      expect(git(session.cwd, 'rev-parse', 'HEAD')).toBe(head)
      expect(git(cwd, 'rev-parse', 'HEAD')).toBe(original)
      expect(readFileSync(path.join(cwd, 'remote.go'), 'utf8')).toBe('dirty original\n')
      const reference = github ? '#17 Review the GitHub change' : '!17 Review the GitLab change'
      await expect(page.getByRole('combobox', { name: 'Message' }).getByRole('button', { name: reference })).toBeVisible()
      expect(new URL(page.url()).pathname).toBe(`/s/${session.id}`)
    } finally {
      rmSync(parent, { recursive: true, force: true })
    }
  })
}
