import { expect, test } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { mkdtempSync, realpathSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'

test('Native browses GitHub and GitLab from the board and opens the selected PR diff', async ({ page, isMobile }) => {
  const parent = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-git-board-')))
  const headers = { Authorization: `Bearer ${token}` }
  try {
    const sessions: Record<string, { id: string; cwd: string }> = {}
    for (const host of ['github', 'gitlab']) {
      const cwd = path.join(parent, `${host}-branch`)
      execFileSync('git', ['init', '-q', '-b', 'main', cwd])
      const repo = host === 'github' ? 'acme/review-example' : 'acme/team/review-example'
      const git = (...args: string[]) => execFileSync('git', args, { cwd })
      git('remote', 'add', 'origin', `git@${host}.com:${repo}.git`)
      writeFileSync(path.join(cwd, 'remote.go'), 'before\n')
      git('add', '.')
      git('-c', 'user.name=Test', '-c', 'user.email=test@example.test', 'commit', '-qm', 'initial')
      const created = await page.request.post('/api/sessions', { headers, data: { agent: 'native', cwd, model: 'openrouter:test/native' } })
      expect(created.ok()).toBe(true)
      sessions[host] = await created.json()
    }
    const github = sessions.github!
    const gitlab = sessions.gitlab!
    await page.goto(`/s/${github.id}?token=${token}`)
    if (isMobile) await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: /^Sessions/ }).click()
    await page.getByRole('button', { name: 'Issues & PRs', exact: true }).click()
    const board = page.getByRole('main', { name: 'Issues & PRs' })
    await expect(page).toHaveURL(/\/issues$/)
    await board.getByLabel('Search board').fill('not a matching issue')
    await board.getByRole('button', { name: 'Search', exact: true }).click()
    await expect(board.getByText('No matching items.')).toBeVisible()
    writeFileSync(path.join(github.cwd, '.git', 'board-qualifier-fixture'), '')
    const people = board.getByRole('combobox', { name: 'People', exact: true })
    await people.selectOption('assigned')
    await board.getByLabel('Search board').fill('is:closed label:"build failure" author:other')
    await board.getByRole('button', { name: 'Search', exact: true }).click()
    const closed = board.getByRole('button', { name: /Closed GitHub retry issue/ })
    await expect(closed).toBeVisible()
    await closed.click()
    await expect(board.getByRole('heading', { name: 'Closed GitHub retry issue' })).toBeVisible()
    await expect(board.getByRole('combobox', { name: 'Status', exact: true })).toHaveValue('open')
    await expect(people).toHaveValue('assigned')
    await people.selectOption('')
    await board.getByLabel('Search board').fill('retry')
    await board.getByRole('button', { name: 'Search', exact: true }).click()
    await expect(board.getByRole('button', { name: /GitHub retry issue/ })).toBeVisible()
    await board.getByRole('button', { name: /GitHub retry issue/ }).click()
    await expect(board.getByText('Description of the GitHub issue')).toBeVisible()
    await expect(board.getByText('Existing GitHub issue comment')).toBeVisible()

    await board.getByLabel('Project').selectOption(gitlab.cwd)
    await board.getByRole('button', { name: 'Pull requests', exact: true }).click()
    await board.getByLabel('Search board').fill('https://gitlab.com/acme/team/review-example/-/merge_requests/17')
    await board.getByRole('button', { name: 'Search', exact: true }).click()
    await expect(board.getByRole('heading', { name: 'Review the GitLab change' })).toBeVisible()
    await expect(board.getByText('remote-feature → main')).toBeVisible()
    await board.getByRole('button', { name: 'Back to workspace' }).click()
    await expect(page).toHaveURL(new RegExp(`/s/${github.id}$`))
    if (isMobile) await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: /^Sessions/ }).click()
    await page.getByRole('button', { name: 'Issues & PRs', exact: true }).click()
    await expect(board.getByLabel('Project')).toHaveValue(gitlab.cwd)
    await board.getByRole('button', { name: /Review the GitLab change/ }).click()
    await board.getByRole('button', { name: 'Open changes' }).click()
    await expect(page).toHaveURL(new RegExp(`/s/${gitlab.id}$`))
    const changes = page.getByRole('region', { name: 'Pull request changes' })
    await expect(changes.getByRole('heading', { name: 'Review the GitLab change' })).toBeVisible()
    await changes.getByRole('button', { name: 'remote.go', exact: true }).click()
    await expect(changes.locator('.diff-add')).toContainText('gitlab remote change')
    if (isMobile) await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: /^Sessions/ }).click()
    await page.getByRole('button', { name: 'Issues & PRs', exact: true }).click()
    await board.getByLabel('Project').selectOption(github.cwd)
    await board.getByRole('button', { name: 'Issues', exact: true }).click()
    await board.getByRole('button', { name: /GitHub retry issue/ }).click()
    await board.getByRole('button', { name: 'New Native session' }).click()
    const reference = page.getByRole('combobox', { name: 'Message' }).getByRole('button', { name: '#12 GitHub retry issue' })
    await expect(reference).toBeVisible()
    expect(new URL(page.url()).pathname).not.toBe(`/s/${github.id}`)
    expect(new URL(page.url()).pathname).not.toBe(`/s/${gitlab.id}`)
    if (!isMobile) {
      await page.getByRole('button', { name: 'Issues & PRs', exact: true }).click()
      await board.getByRole('button', { name: /GitHub retry issue/ }).click()
      await board.getByRole('button', { name: 'Start in worktree' }).click()
      await expect(board.getByRole('textbox', { name: 'Branch', exact: true })).toHaveValue('issue-12')
      const created = page.waitForResponse((response) => response.request().method() === 'POST' && response.url().endsWith('/api/worktrees'))
      await board.getByRole('button', { name: 'Create worktree' }).click()
      const worktree = await created
      expect(worktree.ok()).toBe(true)
      const inWorktree = await worktree.json()
      expect(inWorktree.worktree.branch).toContain('issue-12')
      await expect(reference).toBeVisible()
    }
  } finally {
    rmSync(parent, { recursive: true, force: true })
  }
})
