import { expect, test } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'

for (const host of ['github', 'gitlab'] as const) {
  test(`Native previews and reviews the exact ${host} pull request diff`, async ({ page, isMobile }) => {
    const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-hosted-review-')))
    const headers = { Authorization: `Bearer ${token}` }
    try {
      const github = host === 'github'
      const git = (...args: string[]) => execFileSync('git', args, { cwd })
      const local = path.join(cwd, 'remote.go')
      const repo = github ? 'acme/review-example' : 'acme/team/review-example'
      const url = `https://${host}.com/${repo}/${github ? 'pull' : '-/merge_requests'}/17`
      git('init', '-q', '-b', 'main')
      git('remote', 'add', 'origin', `git@${host}.com:${repo}.git`)
      writeFileSync(local, 'before\n')
      git('add', '.')
      git('-c', 'user.name=Test', '-c', 'user.email=test@example.test', 'commit', '-qm', 'initial')
      writeFileSync(local, 'local dirty workspace\n')
      const created = await page.request.post('/api/sessions', {
        headers, data: { agent: 'native', cwd, model: 'openrouter:test/native' },
      })
      expect(created.ok()).toBe(true)
      const source = await created.json()
      await page.goto(`/s/${source.id}?token=${token}`)
      const showChanges = () => isMobile
        ? page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: /^Changes/ }).click()
        : page.getByRole('toolbar', { name: 'Dock' }).getByRole('button', { name: 'Changes' }).click()
      await showChanges()
      await page.getByRole('region', { name: 'Changes' }).getByRole('button', { name: 'Pull request', exact: true }).click()
      const changes = page.getByRole('region', { name: 'Pull request changes' })
      await changes.getByLabel('Pull request URL').fill(url)
      const load = changes.getByRole('button', { name: 'Load pull request' })
      await load.click()
      const title = github ? 'Review the GitHub change' : 'Review the GitLab change'
      await expect(changes.getByRole('heading', { name: title })).toBeVisible()
      await changes.getByRole('button', { name: 'remote.go', exact: true }).click()
      await expect(changes.locator('.diff-add')).toContainText(`${host} remote change`)
      await expect(changes).not.toContainText('local dirty workspace')

      await changes.getByRole('button', { name: 'Walkthrough', exact: true }).click()
      const walkthrough = changes.getByRole('region', { name: 'Changes walkthrough' })
      await expect(walkthrough.getByRole('heading', { name: 'Changes walkthrough' })).toBeVisible()
      await expect(walkthrough.getByRole('heading', { name: `Hosted ${host} walkthrough` })).toHaveCount(0)
      await walkthrough.getByRole('button', { name: 'Generate walkthrough' }).click()
      await expect(walkthrough.getByRole('heading', { name: `Hosted ${host} walkthrough` })).toBeVisible()
      await expect(walkthrough.locator('.diff-add')).toContainText(`${host} remote change`)
      await expect(walkthrough).not.toContainText('local dirty workspace')

      if (github) {
        await walkthrough.getByRole('button', { name: 'Comment on added line 1' }).click()
        const comment = page.getByRole('dialog', { name: 'Diff comment' })
        await comment.getByLabel('Comment').fill('Check this hosted line.')
        await comment.getByRole('button', { name: 'Add to draft' }).click()
        const draft = await page.getByLabel('Message', { exact: true }).inputValue()
        expect(draft).toContain(url)
        expect(draft).toContain('a'.repeat(40))
        expect(draft).toContain('+github remote change')
        if (isMobile) {
          await showChanges()
          await expect(changes.getByRole('heading', { name: title })).toBeVisible()
          await expect(walkthrough.getByRole('heading', { name: 'Hosted github walkthrough' })).toBeVisible()
        }
      }

      const review = changes.getByRole('button', { name: 'Review', exact: true })
      const dialog = page.getByRole('dialog', { name: 'Review changes' })
      let revision = github ? 'a' : 'b'
      await review.click()
      if (github && !isMobile) {
        writeFileSync(path.join(cwd, '.git', 'hosted-review-moved'), '')
        await dialog.getByRole('button', { name: 'Start review' }).click()
        await expect(dialog.getByRole('alert')).toContainText('Reload the pull request diff')
        await dialog.getByRole('button', { name: 'Cancel' }).click()
        await walkthrough.getByRole('button', { name: 'Regenerate walkthrough' }).click()
        await expect(walkthrough.getByRole('alert')).toContainText('Reload the pull request diff')
        await load.click()
        await expect(changes.getByText(/cccccccccccc/)).toBeVisible()
        await expect(walkthrough.getByText('Outdated', { exact: true })).toBeVisible()
        const uncovered = walkthrough.getByRole('group', { name: 'Not covered' })
        await uncovered.getByText('Not covered', { exact: true }).click()
        await expect(uncovered.locator('.diff-add')).toContainText('github updated remote change')
        const comment = page.getByRole('dialog', { name: 'Diff comment' })
        await walkthrough.locator('.walkthrough-step').getByRole('button', { name: 'Comment on added line 1' }).click()
        await expect(comment).toContainText(`commit ${'a'.repeat(40)}`)
        await expect(comment).toContainText('Outdated walkthrough excerpt')
        await comment.getByRole('button', { name: 'Cancel' }).click()
        await uncovered.getByRole('button', { name: 'Comment on added line 1' }).click()
        await expect(comment).toContainText(`commit ${'c'.repeat(40)}`)
        await comment.getByRole('button', { name: 'Cancel' }).click()
        const download = page.waitForEvent('download')
        await walkthrough.getByText('Export', { exact: true }).click()
        await walkthrough.getByRole('button', { name: 'Export as Markdown' }).click()
        const markdown = readFileSync((await (await download).path())!, 'utf8')
        expect(markdown).toContain(url)
        expect(markdown).toContain('a'.repeat(40))
        expect(markdown).toContain('c'.repeat(40))
        await review.click()
        revision = 'c'
      }
      await dialog.getByRole('button', { name: 'Start review' }).click()
      await expect(page.getByText(`Reviewed ${host} snapshot ${revision}`, { exact: true })).toBeVisible()
      const reviewId = new URL(page.url()).pathname.split('/').pop()!
      expect(reviewId).not.toBe(source.id)
      const links = await (await page.request.get(`/api/sessions/${reviewId}/changes/review`, { headers })).json()
      expect(links).toMatchObject([{ sourceId: source.id, reviewId, pullRequest: { url, head: revision.repeat(40), base: '0'.repeat(40) } }])
      if (github && !isMobile) {
        expect(links[0].pullRequestSnapshot).toMatch(/^[0-9a-f]{64}$/)
        const exchange = page.getByRole('group', { name: 'Review sessions' })
        await exchange.getByRole('button', { name: 'Publish review' }).click()
        const publish = page.getByRole('dialog', { name: 'Publish review' })
        await expect(publish.getByLabel('Review text')).toHaveValue(`Reviewed github snapshot ${revision}`)
        await publish.getByRole('button', { name: 'Publish', exact: true }).click()
        await expect(publish.getByRole('status')).toContainText('Comment published')
        const request = JSON.parse(readFileSync(path.join(cwd, '.git', 'hosted-publications'), 'utf8'))
        expect(request).toMatchObject({ endpoint: 'repos/acme/review-example/issues/17/comments', body: { body: `Reviewed github snapshot ${revision}` } })
      }
      expect(readFileSync(local, 'utf8')).toBe('local dirty workspace\n')
    } finally {
      rmSync(cwd, { recursive: true, force: true })
    }
  })
}
