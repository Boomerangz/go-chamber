import { chooseAppMenu } from './pane'
import { expect, test } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'

for (const host of ['github', 'gitlab'] as const) {
  test(`Native edits people on a ${host} board item`, async ({ page, isMobile }) => {
    const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), `native-${host}-board-people-`)))
    const github = host === 'github'
    const repository = github ? 'acme/review-example' : 'acme/team/review-example'
    const peopleFile = path.join(cwd, '.git', 'board-item-people')
    const rejectFile = path.join(cwd, '.git', 'reject-board-person-add')
    try {
      execFileSync('git', ['init', '-q', '-b', 'main'], { cwd })
      execFileSync('git', ['remote', 'add', 'origin', `git@${host}.com:${repository}.git`], { cwd })
      writeFileSync(peopleFile, '["previous"]')
      const created = await page.request.post('/api/sessions', {
        headers: { Authorization: `Bearer ${token}` }, data: { agent: 'native', cwd },
      })
      expect(created.ok()).toBe(true)
      const session = await created.json()
      await page.goto(`/s/${session.id}?token=${token}`)
      if (isMobile) await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: /^Sessions/ }).click()
      await chooseAppMenu(page, 'Issues & PRs')
      const board = page.getByRole('main', { name: 'Issues & PRs' })
      if (github) await board.getByRole('button', { name: 'Pull requests', exact: true }).click()
      const row = board.getByRole('button', { name: github ? /Review the GitHub change/ : /GitLab retry issue/ })
      await row.click()
      const preview = board.getByRole('region', { name: 'Item preview' })
      const title = github ? 'Edit reviewers' : 'Edit assignees'
      await preview.getByRole('button', { name: title, exact: true }).click()
      const editor = page.getByRole('dialog', { name: title, exact: true })
      const previous = editor.getByRole('checkbox', { name: 'previous', exact: true })
      await expect(previous).toBeChecked()
      await previous.uncheck()
      const search = editor.getByRole('searchbox', { name: 'Search people' })
      if (github) {
        await search.fill('me')
        await expect(editor.getByText('No matching people.')).toBeVisible()
        await expect(editor.getByRole('checkbox', { name: 'me', exact: true })).toHaveCount(0)
      }
      await search.fill('New Person')
      await editor.getByRole('checkbox', { name: 'new-user', exact: true }).check()
      writeFileSync(peopleFile, '["previous","concurrent"]')
      if (github && !isMobile) writeFileSync(rejectFile, '')
      await editor.getByRole('button', { name: 'Done', exact: true }).click()
      if (github && !isMobile) {
        await expect(editor.getByRole('alert')).toContainText('remaining')
        expect(JSON.parse(readFileSync(peopleFile, 'utf8')).sort()).toEqual(['concurrent'])
        rmSync(rejectFile)
        const retry = page.waitForRequest((request) => request.method() === 'PATCH' && request.url().includes('/people?'))
        await editor.getByRole('button', { name: 'Done', exact: true }).click()
        expect((await retry).postDataJSON()).toEqual({ add: ['new-user'], remove: [] })
      }
      await expect(editor).toHaveCount(0)
      await expect(preview.getByText(/concurrent, new-user/)).toBeVisible()
      expect(JSON.parse(readFileSync(peopleFile, 'utf8')).sort()).toEqual(['concurrent', 'new-user'])
      if (!github) {
        await preview.getByRole('button', { name: title, exact: true }).click()
        await editor.getByRole('checkbox', { name: 'me', exact: true }).check()
        await editor.getByRole('button', { name: 'Done', exact: true }).click()
        await expect(editor).toHaveCount(0)
        await board.getByRole('combobox', { name: 'People', exact: true }).selectOption('assigned')
        await row.click()
        await preview.getByRole('button', { name: title, exact: true }).click()
        await editor.getByRole('checkbox', { name: 'concurrent', exact: true }).uncheck()
        await editor.getByRole('checkbox', { name: 'new-user', exact: true }).uncheck()
        await editor.getByRole('checkbox', { name: 'me', exact: true }).uncheck()
        await editor.getByRole('button', { name: 'Done', exact: true }).click()
        await expect(editor).toHaveCount(0)
        expect(JSON.parse(readFileSync(peopleFile, 'utf8'))).toEqual([])
        await expect(board.getByText('No matching items.')).toBeVisible()
      }
    } finally {
      rmSync(cwd, { recursive: true, force: true })
    }
  })
}
