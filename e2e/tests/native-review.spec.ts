import { expect, test } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { mkdtempSync, realpathSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'

test('Native reviews staged changes in a linked session and exchanges feedback through drafts', async ({ page, isMobile }) => {
  const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-review-')))
  const headers = { Authorization: `Bearer ${token}` }
  try {
    const git = (...args: string[]) => execFileSync('git', args, { cwd, encoding: 'utf8' })
    const file = path.join(cwd, 'README.md')
    git('init', '-q', '-b', 'main')
    writeFileSync(file, 'original content\n')
    git('add', 'README.md')
    git('-c', 'user.name=Test', '-c', 'user.email=test@example.test', 'commit', '-qm', 'initial')
    const head = git('rev-parse', 'HEAD').trim()
    writeFileSync(file, 'staged content\n')
    git('add', 'README.md')
    writeFileSync(file, 'unstaged content\n')
    const created = await page.request.post('/api/sessions', {
      headers, data: { agent: 'native', cwd, model: 'openrouter:test/native', permissionMode: 'full-access' },
    })
    expect(created.ok()).toBe(true)
    const source = await created.json()
    await page.goto(`/s/${source.id}?token=${token}`)
    const composer = page.getByLabel('Message', { exact: true })
    await composer.fill('Existing implementation draft')
    await composer.blur()
    if (isMobile) await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: /^Changes/ }).click()
    else await page.getByRole('toolbar', { name: 'Dock' }).getByRole('button', { name: 'Changes' }).click()
    const changes = page.getByRole('region', { name: 'Changes' })
    await changes.getByRole('combobox', { name: 'Change scope' }).selectOption('staged')
    await changes.getByRole('button', { name: 'Review', exact: true }).click()
    const dialog = page.getByRole('dialog', { name: 'Review changes' })
    await expect(dialog.getByLabel('Review scope')).toHaveValue('staged')
    await dialog.getByLabel('Review model').selectOption('openrouter:test/reviewer')
    await dialog.getByLabel('Review focus').fill('Check the staged wording.')
    await dialog.getByRole('button', { name: 'Start review' }).click()

    const finding = 'README.md:1 · Staged wording reviewed on test/reviewer'
    await expect(page.getByText(finding, { exact: true })).toBeVisible()
    const reviewURL = new URL(page.url())
    const reviewID = reviewURL.pathname.split('/').pop()!
    expect(reviewID).not.toBe(source.id)
    const review = await (await page.request.get(`/api/sessions/${reviewID}`, { headers })).json()
    expect(review).toMatchObject({ cwd, model: 'openrouter:test/reviewer', permissionMode: 'read-only' })
    const transcript = page.getByRole('list', { name: 'Transcript' })
    await expect(transcript).toContainText(head)
    await expect(transcript).not.toContainText('unstaged content')
    await composer.fill('Existing review draft')
    await page.reload()
    await page.getByRole('button', { name: 'Add findings to implementation draft' }).click()
    await expect(page).toHaveURL(new RegExp(`/s/${source.id}`))
    await expect(composer).toHaveValue(new RegExp(`^Existing implementation draft\\n\\n[\\s\\S]*${finding}$`))
    await expect(page.getByText(finding, { exact: true })).toHaveCount(0)
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await expect(page.getByText('Implementation response ready', { exact: true })).toBeVisible()
    await page.getByRole('button', { name: 'Add response to review draft' }).click()
    await expect(page).toHaveURL(new RegExp(`/s/${reviewID}`))
    await expect(composer).toHaveValue(/^Existing review draft\n\n[\s\S]*Implementation response ready$/)
    await expect(page.getByText('Implementation response ready', { exact: true })).toHaveCount(0)
    expect(git('diff', '--cached')).toContain('+staged content')
    expect(git('diff')).toContain('+unstaged content')
  } finally {
    rmSync(cwd, { recursive: true, force: true })
  }
})

test('Native prepares a review handoff in the implementation chat from the composer', async ({ page, isMobile }) => {
  const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-review-handoff-')))
  const headers = { Authorization: `Bearer ${token}` }
  try {
    const git = (...args: string[]) => execFileSync('git', args, { cwd })
    git('init', '-q', '-b', 'main')
    const file = path.join(cwd, 'README.md')
    writeFileSync(file, 'baseline\n')
    git('add', 'README.md')
    git('-c', 'user.name=Test', '-c', 'user.email=test@example.test', 'commit', '-qm', 'initial')
    writeFileSync(file, 'context-staged content\n')
    git('add', 'README.md')
    const created = await page.request.post('/api/sessions', {
      headers, data: { agent: 'native', cwd, model: 'openrouter:test/native', permissionMode: 'full-access' },
    })
    expect(created.ok()).toBe(true)
    const source = await created.json()
    await page.goto(`/s/${source.id}?token=${token}`)
    const composer = page.getByLabel('Message', { exact: true })
    const send = page.getByRole('button', { name: 'Send', exact: true })
    await composer.fill('native review context probe')
    await send.click()
    await expect(page.getByText('native: native review context probe', { exact: true })).toBeVisible()

    await composer.fill('/handoff')
    const command = page.getByRole('option', { name: /handoff-review/ })
    await expect(command).toBeVisible()
    if (isMobile) await command.click()
    else await composer.press('Tab')
    await expect(composer).toHaveValue(/^\/handoff-review\s*$/)
    await send.click()
    const dialog = page.getByRole('dialog', { name: 'Review changes' })
    await expect(dialog.getByLabel('Generate handoff from implementation chat')).toBeChecked()
    await dialog.getByLabel('Review scope').selectOption('staged')
    await dialog.getByLabel('Review model').selectOption('openrouter:test/reviewer')
    await dialog.getByRole('button', { name: 'Start review' }).click()

    await expect(page.getByText('Reviewed the staged diff with the implementation handoff', { exact: true })).toBeVisible()
    const reviewID = new URL(page.url()).pathname.split('/').pop()!
    expect(reviewID).not.toBe(source.id)
    await page.getByRole('button', { name: 'Open implementation session' }).click()
    await expect(page).toHaveURL(new RegExp(`/s/${source.id}`))
    await expect(page.getByText('Verified handoff from the implementation context', { exact: true })).toBeVisible()
    await expect(page.getByRole('group', { name: 'Review sessions' })).toBeVisible()
    await expect(page.getByRole('button', { name: 'Add response to review draft' })).toHaveCount(0)
    await expect(composer).toHaveValue('')

    await composer.fill('native review cancellation probe')
    await send.click()
    await expect(page.getByText('native: native review cancellation probe', { exact: true })).toBeVisible()
    await composer.blur()
    if (isMobile) await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: /^Changes/ }).click()
    else await page.getByRole('toolbar', { name: 'Dock' }).getByRole('button', { name: 'Changes' }).click()
    await page.getByRole('region', { name: 'Changes' }).getByRole('button', { name: 'Review', exact: true }).click()
    await dialog.getByLabel('Generate handoff from implementation chat').check()
    await dialog.getByRole('button', { name: 'Start review' }).click()
    await expect(dialog.getByRole('status')).toHaveText('Preparing a handoff in the implementation chat…')
    const sourceState = async () => (await page.request.get(`/api/sessions/${source.id}`, { headers })).json()
    await expect.poll(sourceState).toMatchObject({ status: 'running' })
    await dialog.getByRole('button', { name: 'Cancel' }).click()
    await expect(dialog).toHaveCount(0)
    await expect.poll(sourceState).toMatchObject({ status: 'idle' })
    await expect(page).toHaveURL(new RegExp(`/s/${source.id}`))
    const links = await page.request.get(`/api/sessions/${source.id}/changes/review`, { headers })
    expect(await links.json()).toMatchObject([{ reviewId: reviewID }])
  } finally {
    rmSync(cwd, { recursive: true, force: true })
  }
})
