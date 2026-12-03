import { expect, test } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { existsSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'

for (const host of ['github', 'gitlab'] as const) {
  test(`Native explicitly publishes a review to ${host}`, async ({ page, isMobile }) => {
    const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-review-publication-')))
    const github = host === 'github'
    const repo = github ? 'acme/review-example' : 'acme/team/review-example'
    const url = `https://${host}.com/${repo}/${github ? 'pull' : '-/merge_requests'}/17`
    const log = path.join(cwd, '.git', 'hosted-publications')
    const writes = () => existsSync(log) ? readFileSync(log, 'utf8').trim().split('\n').map((line) => JSON.parse(line)) : []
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
      if (isMobile) await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: /^Changes/ }).click()
      else await page.getByRole('toolbar', { name: 'Dock' }).getByRole('button', { name: 'Changes' }).click()
      await page.getByRole('region', { name: 'Changes' }).getByRole('button', { name: 'Pull request', exact: true }).click()
      const changes = page.getByRole('region', { name: 'Pull request changes' })
      await changes.getByLabel('Pull request URL').fill(url)
      await changes.getByRole('button', { name: 'Load pull request' }).click()
      const open = changes.getByRole('button', { name: 'Publish review' })
      await open.click()
      const publish = page.getByRole('dialog', { name: 'Publish review' })
      await expect(publish).toContainText((github ? 'a' : 'b').repeat(12))
      await publish.getByLabel('Verdict').selectOption('request-changes')
      await expect(publish.getByRole('button', { name: 'Publish', exact: true })).toBeDisabled()
      await publish.getByLabel('Review text').fill('Please add a test.')
      expect(writes()).toEqual([])

      if (github) {
        const updated = path.join(cwd, '.git', 'hosted-review-moved')
        writeFileSync(updated, '')
        await publish.getByRole('button', { name: 'Publish', exact: true }).click()
        await expect(publish.getByRole('alert')).toContainText('Reload the pull request diff')
        expect(writes()).toEqual([])
        await expect(publish.getByLabel('Review text')).toHaveValue('Please add a test.')
        rmSync(updated)
        if (!isMobile) await page.route('**/changes/pull-request/publications', async (route) => {
          const posted = await route.fetch()
          expect(posted.ok()).toBe(true)
          await route.abort('connectionreset')
        }, { times: 1 })
        await publish.getByRole('button', { name: 'Publish', exact: true }).click()
        if (!isMobile) await publish.getByRole('button', { name: 'Check publication' }).click()
        await expect(publish.getByRole('status')).toContainText('Review published')
        expect(writes()).toMatchObject([{ body: { body: 'Please add a test.', event: 'REQUEST_CHANGES', commit_id: 'a'.repeat(40) } }])
        if (!isMobile) {
          await publish.getByRole('button', { name: 'Close' }).click()
          await open.click()
          await publish.getByLabel('Review text').fill('A separate comment.')
          const uncertain = path.join(cwd, '.git', 'uncertain-publication')
          writeFileSync(uncertain, '')
          await publish.getByRole('button', { name: 'Publish', exact: true }).click()
          await expect(publish.getByRole('alert')).toContainText('Check the pull request on its host')
          rmSync(uncertain)
          await publish.getByRole('button', { name: 'Prepare new publication' }).click()
          await expect(publish.getByLabel('Review text')).toHaveValue('A separate comment.')
          expect(writes()).toHaveLength(2)
          await publish.getByRole('button', { name: 'Publish', exact: true }).click()
          await expect(publish.getByRole('status')).toContainText('Comment published')
          expect(writes()).toHaveLength(3)
        }
      } else {
        writeFileSync(path.join(cwd, '.git', 'reject-publication-comment'), '')
        await publish.getByRole('button', { name: 'Publish', exact: true }).click()
        await expect(publish.getByRole('status')).toContainText('Verdict published')
        await expect(publish.getByLabel('Review text')).toHaveValue('Please add a test.')
        rmSync(path.join(cwd, '.git', 'reject-publication-comment'))
        await publish.getByRole('button', { name: 'Publish comment only' }).click()
        await expect(publish.getByRole('status')).toContainText('Comment published')
        expect(writes()).toMatchObject([
          { endpoint: 'graphql', body: { variables: { projectPath: repo, iid: '17' } } },
          { body: { body: 'Please add a test.' } },
          { body: { body: 'Please add a test.' } },
        ])
      }
    } finally {
      rmSync(cwd, { recursive: true, force: true })
    }
  })
}
