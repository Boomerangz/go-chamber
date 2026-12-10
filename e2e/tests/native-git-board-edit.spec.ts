import { chooseAppMenu } from './pane'
import { expect, test } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'

for (const host of ['github', 'gitlab'] as const) {
  test(`Native edits and changes the state of a ${host} board item`, async ({ page, isMobile }) => {
    const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), `native-${host}-board-edit-`)))
    const github = host === 'github'
    const repository = github ? 'acme/review-example' : 'acme/team/review-example'
    try {
      execFileSync('git', ['init', '-q', '-b', 'main'], { cwd })
      execFileSync('git', ['remote', 'add', 'origin', `git@${host}.com:${repository}.git`], { cwd })
      const marker = path.join(cwd, '.git', 'editable-board')
      writeFileSync(marker, '{}')
      const headers = { Authorization: `Bearer ${token}` }
      const created = await page.request.post('/api/sessions', { headers, data: { agent: 'native', cwd } })
      expect(created.ok()).toBe(true)
      const session = await created.json()
      await page.goto(`/s/${session.id}?token=${token}`)
      if (isMobile) await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: /^Sessions/ }).click()
      await chooseAppMenu(page, 'Issues & PRs')
      const board = page.getByRole('main', { name: 'Issues & PRs' })
      if (!github) await board.getByRole('button', { name: 'Pull requests', exact: true }).click()
      const list = board.getByRole('region', { name: 'Board results' })
      const preview = board.getByRole('region', { name: 'Item preview' })
      await list.getByRole('button', { name: github ? /GitHub retry issue/ : /Review the GitLab change/ }).click()
      await preview.getByRole('button', { name: 'Edit title and description' }).click()
      await preview.getByLabel('Title', { exact: true }).fill('Updated on the board')
      await preview.getByRole('textbox', { name: 'Description', exact: true }).fill('Updated **description**')

      if (github) {
        writeFileSync(marker, '{"title":"Edited on GitHub"}')
        await preview.getByRole('button', { name: 'Save changes' }).click()
        await expect(preview.getByRole('alert')).toContainText('changed on the host')
        await expect(preview.getByLabel('Title', { exact: true })).toHaveValue('Updated on the board')
        await preview.getByRole('button', { name: 'Refresh preview' }).click()
        await expect(preview.getByRole('heading', { name: 'Edited on GitHub' })).toBeVisible()
        await preview.getByRole('button', { name: 'Keep my draft' }).click()
      }
      await preview.getByRole('button', { name: 'Save changes' }).click()
      await expect(preview.getByRole('heading', { name: 'Updated on the board' })).toBeVisible()
      await expect(preview.getByText('Updated description', { exact: true })).toBeVisible()
      await expect(list.getByRole('button', { name: /Updated on the board/ })).toBeVisible()
      await preview.getByRole('button', { name: 'Change status' }).click()
      await preview.getByRole('button', { name: github ? 'Close as not planned' : 'Close merge request', exact: true }).click()
      await expect(preview.getByRole('button', { name: 'Change status' })).toHaveText(github ? 'Closed as not planned' : 'Closed')
      await expect(list.getByRole('button', { name: /Updated on the board/ })).toHaveCount(0)
      if (github) expect(JSON.parse(readFileSync(marker, 'utf8')).state_reason).toBe('not_planned')
      await preview.getByRole('button', { name: 'Change status' }).click()
      await preview.getByRole('button', { name: github ? 'Reopen issue' : 'Reopen merge request', exact: true }).click()
      await expect(preview.getByRole('button', { name: 'Change status' })).toHaveText('Open')
      await expect(list.getByRole('button', { name: /Updated on the board/ })).toBeVisible()
    } finally {
      rmSync(cwd, { recursive: true, force: true })
    }
  })
}
