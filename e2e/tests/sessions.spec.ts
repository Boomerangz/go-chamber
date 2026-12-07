import { expect, test, type Locator } from '@playwright/test'
import { randomUUID } from 'node:crypto'
import fs from 'node:fs'
import os from 'node:os'
import { token } from '../playwright.config'
import { narrow, openNewSession, showPane } from './pane'

// Sessions are grouped by project folder, titled by their first message
// and searchable by title.
test('groups sessions by project and finds them by title', async ({ page }) => {
  const dir = fs.realpathSync(fs.mkdtempSync(`${os.tmpdir()}/gc-group-`))
  const name = dir.split('/').pop()!
  await page.goto(`/?token=${token}`)
  for (const text of ['first topic', 'second topic']) {
    await showPane(page, 'Sessions')
    await openNewSession(page)
    await page.getByLabel('Working directory').fill(dir)
    await page.getByRole('button', { name: 'New session', exact: true }).click()
    // the new session's empty chat, not the previous one still on screen
    await expect(page.locator('.chat-hint')).toBeVisible()
    await page.getByLabel('Message', { exact: true }).fill(text)
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await expect(page.locator('.item.assistant', { hasText: `echo: ${text}` })).toBeVisible()
  }
  await expect(page.locator('.chat-header h2')).toHaveText('second topic')
  // A later message doesn't rename the session but is found by content.
  // Give each run a distinct prefix even after the last three characters are dropped.
  const word = `quasar${randomUUID().replaceAll('-', '')}xyz`
  await page.getByLabel('Message', { exact: true }).fill(`mention ${word} here`)
  await page.getByRole('button', { name: 'Send', exact: true }).click()
  await expect(page.locator('.item.assistant', { hasText: word })).toBeVisible()

  await showPane(page, 'Sessions')
  const group = page.getByRole('region', { name: `Project ${name}` })
  await expect(group.locator('.session-title')).toHaveText(['second topic', 'first topic'])

  await group.getByRole('button', { name: new RegExp(`^${name}`) }).click()
  await expect(group.getByRole('button', { name: new RegExp(`^${name}`) })).toHaveAttribute('aria-expanded', 'false')
  await expect(group.locator('.session-title')).toHaveCount(0)
  await expect(group.getByRole('button', { name: new RegExp(`^${name}`) })).toHaveAttribute('aria-current', 'true')
  await expect(page.locator('.chat-header h2')).toHaveText('second topic')

  const search = page.getByRole('searchbox', { name: 'Search sessions', exact: true })
  const chooseResult = async (row: Locator) => {
    if (!narrow(page)) return row.click()
    await row.scrollIntoViewIfNeeded()
    const box = await row.boundingBox()
    if (!box) throw new Error('Search result is outside the layout')
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2)
    await page.mouse.down()
    try {
      // Blurring here restores the pane bar and can move the row before mouseup.
      await expect(search).toBeFocused()
    } finally {
      await page.mouse.up()
    }
  }
  await search.fill('first topic')
  await expect(group.locator('.session-title')).toHaveText(['first topic'])
  await chooseResult(group.locator('.session'))
  await expect(page.locator('.chat-header h2')).toHaveText('first topic')

  await showPane(page, 'Sessions')
  await search.fill(word.slice(0, -3))
  const hits = page.getByRole('region', { name: 'Message matches' })
  await expect(hits.locator('.session-title')).toHaveText(['second topic'])
  await expect(hits.locator('mark').first()).toContainText(word)
  if (narrow(page)) await hits.locator('.session').tap()
  else await hits.locator('.session').click()
  await expect(page.locator('.chat-header h2')).toHaveText('second topic')
})
