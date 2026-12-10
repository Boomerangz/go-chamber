import { chooseAppMenu } from './pane'
import { expect, test } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { mkdtempSync, realpathSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'

test('Native keeps the checkout identity in the combined Issues & PRs board', async ({ page, isMobile }) => {
  const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-git-board-group-')))
  try {
    const checkout = (folder: string, remote: string) => {
      const dir = path.join(cwd, folder)
      execFileSync('git', ['init', '-q', '-b', 'main', dir])
      execFileSync('git', ['remote', 'add', 'origin', remote], { cwd: dir })
      return dir
    }
    const github = [
      { folder: 'service', repo: 'acme/review-example', title: 'Retry in service' },
      { folder: 'client', repo: 'acme/other', title: 'Retry in client' },
    ]
    const fixture: Record<string, string | null> = { 'acme/private': null }
    for (const { folder, repo, title } of github) {
      const dir = checkout(folder, `git@github.com:${repo}.git`)
      writeFileSync(path.join(dir, '.git', 'board-group-repository'), repo)
      writeFileSync(path.join(dir, '.git', 'board-group-title'), title)
      fixture[repo] = title
    }
    checkout('gitlab', 'git@gitlab.com:acme/team/review-example.git')
    checkout('private', 'git@github.com:acme/private.git')
    checkout('other-host', 'git@code.example.test:acme/other-host.git')
    writeFileSync(path.join(cwd, '.board-group-fixture'), JSON.stringify(fixture))

    const response = await page.request.post('/api/sessions', {
      headers: { Authorization: `Bearer ${token}` }, data: { agent: 'native', cwd },
    })
    expect(response.ok()).toBe(true)
    const session = await response.json()
    await page.goto(`/s/${session.id}?token=${token}`)
    if (isMobile) await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: /^Sessions/ }).click()
    await chooseAppMenu(page, 'Issues & PRs')
    const board = page.getByRole('main', { name: 'Issues & PRs' })
    const repository = board.getByRole('combobox', { name: 'Repository' })
    await expect(repository).toHaveValue('all')
    const results = board.getByRole('region', { name: 'Board results' })
    const preview = board.getByRole('region', { name: 'Item preview' })
    const row = (title: string, repo: string) => results.getByRole('button', { name: `#12 ${title} ${repo} · open · me` })
    for (const { title, repo } of github) await expect(row(title, repo)).toBeVisible()
    await results.getByText('Excluded repositories (3)', { exact: true }).click()
    await expect(results.getByText('acme/private · github.com · private')).toBeVisible()
    await expect(results.getByText('acme/team/review-example · gitlab.com · gitlab')).toBeVisible()
    await expect(results.getByText('acme/other-host · code.example.test · other-host')).toBeVisible()

    const search = async (value: string) => {
      await board.getByRole('searchbox', { name: 'Search board' }).fill(value)
      await board.getByRole('button', { name: 'Search', exact: true }).click()
    }
    await search('service')
    await expect(row('Retry in service', 'acme/review-example')).toBeVisible()
    await expect(row('Retry in client', 'acme/other')).toHaveCount(0)
    await search('repo:acme/other is:open author:@me')
    await expect(row('Retry in client', 'acme/other')).toBeVisible()
    await expect(row('Retry in service', 'acme/review-example')).toHaveCount(0)
    await search('12')
    await expect(row('Retry in client', 'acme/other')).toBeVisible()
    await expect(preview).toHaveCount(0)
    for (const { title, repo } of github) {
      await row(title, repo).click()
      await expect(preview.getByRole('heading', { name: title })).toBeVisible()
      await expect(preview.getByRole('link', { name: 'View on GitHub' })).toHaveAttribute('href', `https://github.com/${repo}/issues/12`)
    }
    await search('https://github.com/acme/review-example/issues/12')
    await expect(preview.getByRole('heading', { name: 'Retry in service' })).toBeVisible()
    await expect(row('Retry in client', 'acme/other')).toHaveCount(0)
    await search('https://gitlab.com/acme/team/review-example/-/issues/12')
    await expect(preview.getByRole('heading', { name: 'GitLab retry issue' })).toBeVisible()
    await expect(row('Retry in service', 'acme/review-example')).toBeVisible()
    await repository.selectOption({ label: 'acme/other · github.com · client' })
    await expect(results.getByRole('heading', { name: 'acme/other' })).toBeVisible()
    await expect(results.getByRole('button', { name: /Retry in client/ })).toBeVisible()
  } finally {
    rmSync(cwd, { recursive: true, force: true })
  }
})
