import { expect, test } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { mkdirSync, mkdtempSync, realpathSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'

test('Native browses nested checkouts and opens their activity and diffs in the original session', async ({ page, isMobile }) => {
  const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-git-board-nested-')))
  try {
    const checkout = (dir: string, remote: string) => {
      mkdirSync(dir, { recursive: true })
      execFileSync('git', ['init', '-q', '-b', 'main'], { cwd: dir })
      execFileSync('git', ['remote', 'add', 'origin', remote], { cwd: dir })
    }
    checkout(cwd, 'git@github.com:acme/review-example.git')
    const related = path.join(cwd, 'components', 'related')
    const api = path.join(cwd, 'components', 'api')
    checkout(related, 'git@github.com:acme/other.git')
    checkout(api, 'git@gitlab.com:acme/team/review-example.git')
    for (const root of [cwd, related]) writeFileSync(path.join(root, '.git', 'board-cross-references'), '')
    writeFileSync(path.join(api, 'remote.go'), 'before\n')
    execFileSync('git', ['add', 'remote.go'], { cwd: api })
    execFileSync('git', ['-c', 'user.name=Test', '-c', 'user.email=test@example.test', 'commit', '-qm', 'initial'], { cwd: api })
    const created = await page.request.post('/api/sessions', {
      headers: { Authorization: `Bearer ${token}` }, data: { agent: 'native', cwd, model: 'openrouter:test/native' },
    })
    expect(created.ok()).toBe(true)
    const session = await created.json()
    await page.goto(`/s/${session.id}?token=${token}`)
    if (isMobile) await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: /^Sessions/ }).click()
    await page.getByRole('button', { name: 'Issues & PRs', exact: true }).click()
    const board = page.getByRole('main', { name: 'Issues & PRs' })
    const repo = board.getByRole('combobox', { name: 'Repository' })
    await expect(repo).toHaveValue('https://github.com/acme/review-example')
    const row = board.getByRole('region', { name: 'Board results' }).getByRole('button', { name: /GitHub retry issue/ })
    await row.click()
    const preview = board.getByRole('region', { name: 'Item preview' })
    await preview.getByRole('link', { name: 'acme/other#42', exact: true }).click()
    await expect(preview.getByRole('heading', { name: 'Cross-repository GitHub issue' })).toBeVisible()
    await expect(row).toBeVisible()
    await expect(repo).toHaveValue('https://github.com/acme/review-example')
    await expect(preview.getByRole('button', { name: 'Start in worktree' })).toHaveCount(0)
    await preview.getByRole('button', { name: 'Back to previous item' }).click()
    await expect(preview.getByRole('heading', { name: 'GitHub retry issue' })).toBeVisible()
    await board.getByRole('searchbox', { name: 'Search board' }).fill('https://github.com/acme/other/issues/42')
    await board.getByRole('button', { name: 'Search', exact: true }).click()
    await expect(preview.getByRole('heading', { name: 'Cross-repository GitHub issue' })).toBeVisible()
    await expect(row).toBeVisible()
    await preview.getByRole('button', { name: 'Back to previous item' }).click()

    await repo.selectOption({ label: 'acme/team/review-example · gitlab.com · components/api' })
    await board.getByRole('button', { name: 'Pull requests', exact: true }).click()
    await board.getByRole('searchbox', { name: 'Search board' }).fill('https://gitlab.com/acme/team/review-example/-/merge_requests/17')
    await board.getByRole('button', { name: 'Search', exact: true }).click()
    await expect(preview.getByRole('heading', { name: 'Review the GitLab change' })).toBeVisible()
    await expect(preview.getByRole('button', { name: 'Check out in worktree' })).toHaveCount(0)
    await preview.getByRole('button', { name: 'Open changes' }).click()
    await expect(page).toHaveURL(new RegExp(`/s/${session.id}$`))
    const changes = page.getByRole('region', { name: 'Pull request changes' })
    await changes.getByRole('button', { name: 'remote.go', exact: true }).click()
    await expect(changes.locator('.diff-add')).toContainText('gitlab remote change')
    await changes.getByRole('button', { name: 'Walkthrough', exact: true }).click()
    const walkthrough = changes.getByRole('region', { name: 'Changes walkthrough' })
    await walkthrough.getByRole('button', { name: 'Generate walkthrough' }).click()
    await expect(walkthrough.getByRole('heading', { name: 'Hosted gitlab walkthrough' })).toBeVisible()
    await expect(walkthrough.locator('.diff-add')).toContainText('gitlab remote change')
  } finally {
    rmSync(cwd, { recursive: true, force: true })
  }
})

test('Native browses a checkout inside a project folder without its own Git repository', async ({ page, isMobile }) => {
  const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-git-board-project-folder-')))
  try {
    const checkout = path.join(cwd, 'backend')
    execFileSync('git', ['init', '-q', '-b', 'main', checkout])
    execFileSync('git', ['remote', 'add', 'origin', 'git@github.com:acme/review-example.git'], { cwd: checkout })
    const created = await page.request.post('/api/sessions', {
      headers: { Authorization: `Bearer ${token}` }, data: { agent: 'native', cwd },
    })
    expect(created.ok()).toBe(true)
    const session = await created.json()
    await page.goto(`/s/${session.id}?token=${token}`)
    if (isMobile) await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: /^Sessions/ }).click()
    await page.getByRole('button', { name: 'Issues & PRs', exact: true }).click()
    const board = page.getByRole('main', { name: 'Issues & PRs' })
    await board.getByRole('button', { name: 'Issues', exact: true }).click()
    await board.getByRole('region', { name: 'Board results' }).getByRole('button', { name: /GitHub retry issue/ }).click()
    const preview = board.getByRole('region', { name: 'Item preview' })
    await expect(preview.getByRole('heading', { name: 'GitHub retry issue' })).toBeVisible()
    await expect(preview.getByText('Existing GitHub issue comment')).toBeVisible()
    await expect(preview.getByRole('button', { name: 'Start in worktree' })).toHaveCount(0)
  } finally {
    rmSync(cwd, { recursive: true, force: true })
  }
})
