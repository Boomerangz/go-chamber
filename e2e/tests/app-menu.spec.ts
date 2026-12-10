import { expect, test } from '@playwright/test'
import { mkdtempSync, realpathSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'

const headers = { Authorization: `Bearer ${token}` }

test('desktop navigation fits at laptop width and opens server metrics on demand', async ({ page, isMobile }) => {
  test.skip(isMobile, 'desktop navigation')
  await page.setViewportSize({ width: 1024, height: 768 })
  let polls = 0
  page.on('request', (request) => {
    if (new URL(request.url()).pathname === '/api/server') polls++
  })
  await page.goto(`/?token=${token}`)
  const nav = page.getByRole('navigation', { name: 'Application' })
  await expect(nav.getByRole('button', { name: 'Overview' })).toBeVisible()
  await expect(nav.getByRole('radio', { name: 'Workspace' })).toBeChecked()
  await expect(nav.getByRole('radio', { name: /^Terminals/ })).toBeVisible()
  expect((await page.locator('.topbar').boundingBox())?.height).toBe(44)
  const menu = page.getByRole('button', { name: 'App menu' })
  await menu.click()
  const dialog = page.getByRole('dialog', { name: 'App menu' })
  await expect(dialog.getByRole('button', { name: 'Diagnostics' })).toBeVisible()
  expect(polls).toBe(0)
  await dialog.getByRole('button', { name: 'Server', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'Server', exact: true })).toBeVisible()
  await expect.poll(() => polls).toBeGreaterThan(0)
})

test('menu dialogs return focus to the action that opened them', async ({ page, isMobile }) => {
  await page.goto(`/?token=${token}`)
  const trigger = page.getByRole('button', { name: isMobile ? 'More' : 'App menu', exact: true })
  const menu = page.getByRole('dialog', { name: 'App menu', exact: true })
  await trigger.click()
  const accounts = menu.getByRole('button', { name: 'Accounts & quotas' })
  await accounts.click()
  const back = page.getByRole('button', { name: 'Back to app menu' })
  await expect(back).toBeFocused()
  await back.click()
  await expect(accounts).toBeFocused()
  await menu.getByRole('button', { name: 'Settings', exact: true }).click()
  await expect(page.getByRole('dialog', { name: 'Settings', exact: true })).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(trigger).toBeFocused()
})

for (const agent of ['native', 'codex'] as const) {
  test(`a phone opens app controls independently of ${agent} session details`, async ({ page, isMobile }) => {
    test.skip(!isMobile, 'phone navigation')
    const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'gc-phone-menu-')))
    const created = await page.request.post('/api/sessions', { headers, data: { agent, cwd } })
    expect(created.ok()).toBe(true)
    const { id } = await created.json() as { id: string }
    await page.goto(`/s/${id}?token=${token}`)
    const more = page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: 'More', exact: true })
    const details = page.getByRole('button', { name: 'Session details', exact: true })
    await expect(details).toBeVisible()
    await more.click()
    const dialog = page.getByRole('dialog', { name: 'App menu' })
    await expect(dialog.getByRole('button', { name: 'Settings' })).toBeVisible()
    await expect(details).toHaveAttribute('aria-expanded', 'false')
    await dialog.getByRole('button', { name: 'Terminals', exact: true }).click()
    await expect(page.getByRole('main', { name: 'Terminal' })).toBeVisible()
    await page.goBack()
    await expect(page.getByLabel('Message', { exact: true })).toBeVisible()
    await details.click()
    await expect(page.locator('.topbar')).toBeHidden()
    await expect(page.getByRole('button', { name: 'Sessions and app controls' })).toHaveCount(0)
    await expect(page.getByRole('button', { name: 'Changes', exact: true })).toBeVisible()
  })
}
