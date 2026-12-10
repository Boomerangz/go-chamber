import { showChanges } from './pane'
import { expect, test } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { existsSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'

for (const host of ['github', 'gitlab'] as const) {
  test(`Native reads ${host} activity and only manages the signed-in author's comments`, async ({ page, isMobile }) => {
    const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-hosted-activity-')))
    const github = host === 'github'
    const repo = github ? 'acme/review-example' : 'acme/team/review-example'
    const url = `https://${host}.com/${repo}/${github ? 'pull' : '-/merge_requests'}/17`
    try {
      const git = (...args: string[]) => execFileSync('git', args, { cwd })
      git('init', '-q', '-b', 'main')
      git('remote', 'add', 'origin', `git@${host}.com:${repo}.git`)
      writeFileSync(path.join(cwd, 'remote.go'), 'before\n')
      git('add', '.')
      git('-c', 'user.name=Test', '-c', 'user.email=test@example.test', 'commit', '-qm', 'initial')
      const headers = { Authorization: `Bearer ${token}` }
      const created = await page.request.post('/api/sessions', { headers, data: { agent: 'native', cwd, model: 'openrouter:test/native' } })
      expect(created.ok()).toBe(true)
      const source = await created.json()
      await page.goto(`/s/${source.id}?token=${token}`)
      if (isMobile) await showChanges(page)
      else await page.getByRole('toolbar', { name: 'Dock' }).getByRole('button', { name: 'Changes' }).click()
      await page.getByRole('region', { name: 'Changes' }).getByRole('button', { name: 'Pull request', exact: true }).click()
      const changes = page.getByRole('region', { name: 'Pull request changes' })
      await changes.getByLabel('Pull request URL').fill(url)
      if (github && !isMobile) writeFileSync(path.join(cwd, '.git', 'activity-multiple-pages'), '')
      await changes.getByRole('button', { name: 'Load pull request' }).click()
      await changes.getByRole('button', { name: 'Activity' }).click()
      const activity = changes.getByRole('region', { name: 'Pull request activity' })
      await expect(activity.getByText('Add hosted support')).toBeVisible()
      await expect(activity.getByText(github ? 'Approved' : 'approved this merge request', { exact: true })).toBeVisible()
      const thread = activity.locator('.hosted-activity-items > li').filter({ hasText: 'Hosted PR thread' })
      const replies = thread.getByRole('list', { name: 'Replies' })
      await replies.getByRole('listitem').filter({ hasText: 'Earlier reply' }).getByRole('button', { name: 'Reply' }).click()
      const reply = page.getByRole('dialog', { name: 'Reply in thread' })
      await expect(reply.getByRole('button', { name: 'Send reply' })).toBeDisabled()
      await reply.getByLabel('Reply text').fill('A reply from Native')
      const replyFile = path.join(cwd, '.git', 'hosted-thread-replies')
      expect(existsSync(replyFile)).toBe(false)
      if (github && !isMobile) await page.route('**/changes/pull-request/activity/replies', async (route) => {
        const response = await route.fetch()
        expect(response.ok()).toBe(true)
        await route.abort('connectionreset')
      }, { times: 1 })
      await reply.getByRole('button', { name: 'Send reply' }).click()
      if (github && !isMobile) await reply.getByRole('button', { name: 'Check publication' }).click()
      await expect(reply.getByRole('status')).toContainText('Reply published')
      await reply.getByRole('button', { name: 'Close' }).click()
      const newReply = replies.getByRole('listitem').filter({ hasText: 'A reply from Native' })
      await expect(newReply.getByRole('button', { name: 'Edit' })).toBeVisible()
      expect(readFileSync(replyFile, 'utf8').trim().split('\n')).toHaveLength(1)
      const refreshed = page.waitForResponse((response) => response.request().method() === 'GET' && response.url().includes('/activity?'))
      await activity.getByRole('button', { name: 'Refresh activity' }).click()
      expect((await refreshed).ok()).toBe(true)
      await expect(newReply).toHaveCount(1)
      await newReply.getByRole('button', { name: 'Edit' }).click()
      const editReply = page.getByRole('dialog', { name: 'Edit comment' })
      await editReply.getByLabel('Comment').fill('An edited reply from Native')
      await editReply.getByRole('button', { name: 'Save' }).click()
      const editedReply = replies.getByRole('listitem').filter({ hasText: 'An edited reply from Native' })
      await expect(editedReply).toBeVisible()
      await editedReply.getByRole('button', { name: 'Delete' }).click()
      await page.getByRole('dialog', { name: 'Delete comment' }).getByRole('button', { name: 'Delete' }).click()
      await expect(editedReply).toHaveCount(0)
      await expect(replies.getByText('Earlier reply')).toBeVisible()
      if (github && !isMobile) {
        await activity.getByRole('button', { name: 'Load more activity' }).click()
        await expect(activity.getByText('An activity item on page two')).toBeVisible()
        await expect(activity.getByText('Add hosted support')).toHaveCount(1)
      }
      const own = activity.getByRole('listitem').filter({ hasText: 'My hosted comment' })
      const other = activity.getByRole('listitem').filter({ hasText: 'Another hosted comment' })
      await expect(other).toBeVisible()
      await expect(other.getByRole('button', { name: 'Edit' })).toHaveCount(0)
      if (github) await expect(other.getByRole('button', { name: 'Reply' })).toHaveCount(0)
      await own.getByRole('button', { name: 'Edit' }).click()
      const edit = page.getByRole('dialog', { name: 'Edit comment' })
      await edit.getByLabel('Comment').fill('Revised hosted comment')
      await edit.getByRole('button', { name: 'Save' }).click()
      const edited = activity.getByRole('listitem').filter({ hasText: 'Revised hosted comment' })
      await expect(edited).toBeVisible()
      await edited.getByRole('button', { name: 'Delete' }).click()
      const deletion = page.getByRole('dialog', { name: 'Delete comment' })
      await expect(deletion).toContainText('Revised hosted comment')
      await deletion.getByRole('button', { name: 'Cancel' }).click()
      await expect(edited).toBeVisible()
      await edited.getByRole('button', { name: 'Delete' }).click()
      await deletion.getByRole('button', { name: 'Delete' }).click()
      await expect(edited).toHaveCount(0)
      await activity.getByRole('button', { name: 'Refresh activity' }).click()
      await expect(other).toBeVisible()
      await expect(edited).toHaveCount(0)
      await changes.getByRole('button', { name: 'Publish review' }).click()
      const publish = page.getByRole('dialog', { name: 'Publish review' })
      await publish.getByLabel('Review text').fill('A new comment in the activity feed')
      await publish.getByRole('button', { name: 'Publish', exact: true }).click()
      await expect(publish.getByRole('status')).toContainText('Comment published')
      await publish.getByRole('button', { name: 'Close' }).click()
      await expect(activity.getByRole('listitem').filter({ hasText: 'A new comment in the activity feed' })
        .getByRole('button', { name: 'Edit' })).toBeVisible()
      if (!github && !isMobile) {
        writeFileSync(path.join(cwd, '.git', 'activity-large-diff'), '')
        await changes.getByRole('button', { name: 'Load pull request' }).click()
        await expect(changes.getByRole('alert')).toContainText('too many changed files')
        await expect(activity.getByText('A new comment in the activity feed')).toBeVisible()
      }
    } finally {
      rmSync(cwd, { recursive: true, force: true })
    }
  })
}
