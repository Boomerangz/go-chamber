import { chooseAppMenu } from './pane'
import { expect, test } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'

for (const host of ['github', 'gitlab'] as const) {
  test(`Native discusses a ${host} item from Issues & PRs`, async ({ page, isMobile }) => {
    const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), `native-${host}-board-discussion-`)))
    const github = host === 'github'
    const repository = github ? 'acme/review-example' : 'acme/team/review-example'
    const reject = path.join(cwd, '.git', 'reject-board-comment')
    try {
      execFileSync('git', ['init', '-q', '-b', 'main'], { cwd })
      execFileSync('git', ['remote', 'add', 'origin', `git@${host}.com:${repository}.git`], { cwd })
      writeFileSync(path.join(cwd, '.git', 'board-discussion'), '[]')
      writeFileSync(reject, '')
      const headers = { Authorization: `Bearer ${token}` }
      const created = await page.request.post('/api/sessions', { headers, data: { agent: 'native', cwd } })
      expect(created.ok()).toBe(true)
      const session = await created.json()
      await page.goto(`/s/${session.id}?token=${token}`)
      if (isMobile) await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: /^Sessions/ }).click()
      await chooseAppMenu(page, 'Issues & PRs')
      const board = page.getByRole('main', { name: 'Issues & PRs' })
      if (!github) await board.getByRole('button', { name: 'Pull requests', exact: true }).click()
      await board.getByRole('button', { name: github ? /GitHub retry issue/ : /Review the GitLab change/ }).click()
      const preview = board.getByRole('region', { name: 'Item preview' })
      const activity = preview.getByRole('region', { name: 'Activity', exact: true })
      await expect(activity.getByText(github ? 'Existing GitHub issue comment' : 'Hosted PR thread')).toBeVisible()
      const draft = preview.getByRole('textbox', { name: 'Comment text', exact: true })
      await draft.fill('Comment from the board')
      const comment = preview.getByRole('button', { name: 'Comment', exact: true })
      await comment.click()
      await expect(preview.getByRole('alert')).toContainText('rejected')
      await expect(draft).toHaveValue('Comment from the board')
      rmSync(reject)
      const receipt = page.waitForResponse((response) => response.request().method() === 'POST' && response.url().includes('/activity/publications?'))
      await comment.click()
      await expect(draft).toHaveValue('')
      if (github) {
        const published = await receipt
        const retry = await page.request.post(published.url(), { headers, data: published.request().postDataJSON() })
        expect(await retry.json()).toEqual(await published.json())
        expect(JSON.parse(readFileSync(path.join(cwd, '.git', 'board-discussion'), 'utf8'))).toHaveLength(1)
      }
      const posted = activity.getByRole('listitem').filter({ has: page.getByText('Comment from the board', { exact: true }) })
      await posted.getByRole('button', { name: 'Edit', exact: true }).click()
      const editor = page.getByRole('dialog', { name: 'Edit comment' })
      await editor.getByRole('textbox', { name: 'Comment', exact: true }).fill('Updated from the board')
      await editor.getByRole('button', { name: 'Save', exact: true }).click()
      const updated = activity.getByRole('listitem').filter({ has: page.getByText('Updated from the board', { exact: true }) })
      await updated.getByRole('button', { name: 'Delete', exact: true }).click()
      await page.getByRole('dialog', { name: 'Delete comment' }).getByRole('button', { name: 'Delete', exact: true }).click()
      await expect(updated).toHaveCount(0)
      if (!github) {
        const thread = activity.getByRole('listitem').filter({ has: page.getByText('Hosted PR thread', { exact: true }) })
        await thread.getByRole('button', { name: 'Reply', exact: true }).first().click()
        await activity.getByRole('textbox', { name: 'Reply text', exact: true }).fill('A reply from the board')
        await activity.getByRole('button', { name: 'Send reply', exact: true }).click()
        await expect(thread.getByRole('list', { name: 'Replies' })).toContainText('A reply from the board')
        const headFile = path.join(cwd, '.git', 'checkout-pr-head')
        writeFileSync(headFile, 'c'.repeat(40))
        await draft.fill('Check this revision')
        await preview.getByRole('button', { name: 'Request changes', exact: true }).click()
        await expect(preview.getByRole('alert')).toContainText('changed')
        await expect(draft).toHaveValue('Check this revision')
        const refresh = preview.getByRole('button', { name: 'Refresh preview', exact: true })
        await expect(preview.getByRole('button', { name: 'Request changes', exact: true })).toBeDisabled()
        await refresh.click()
        await expect(preview.getByRole('button', { name: 'Request changes', exact: true })).toBeEnabled()
        writeFileSync(reject, '')
        await preview.getByRole('button', { name: 'Request changes', exact: true }).click()
        await expect(preview.getByText('Verdict published.', { exact: false })).toBeVisible()
        await expect(draft).toHaveValue('Check this revision')
        await preview.getByRole('button', { name: 'Publish comment only', exact: true }).click()
        await expect(preview.getByRole('alert')).toContainText('rejected')
        await expect(preview.getByRole('button', { name: 'Request changes', exact: true })).toHaveCount(0)
        rmSync(reject)
        await preview.getByRole('button', { name: 'Publish comment only', exact: true }).click()
        await expect(activity.getByText('Check this revision', { exact: true })).toBeVisible()
        const writes = readFileSync(path.join(cwd, '.git', 'hosted-publications'), 'utf8')
        expect(writes.trim().split('\n').filter((line) => line.includes('mergeRequestRequestChanges'))).toHaveLength(1)
      }
    } finally {
      rmSync(cwd, { recursive: true, force: true })
    }
  })
}
