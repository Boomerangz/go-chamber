import { expect, test, type Page } from '@playwright/test'
import { token } from '../playwright.config'

async function session(page: Page) {
  const response = await page.request.post('/api/sessions', {
    headers: { Authorization: `Bearer ${token}` },
    data: { agent: 'claude', cwd: '/tmp', permissionMode: 'bypassPermissions' },
  })
  expect(response.ok()).toBe(true)
  const { id } = await response.json() as { id: string }
  await page.goto(`/s/${id}?token=${token}`)
  await expect(page.getByLabel('Message', { exact: true })).toBeVisible()
}

for (const width of [320, 390, 430]) {
  test(`a ${width}px chat keeps its chrome compact and its navigation reachable`, async ({ page }) => {
    await page.setViewportSize({ width, height: 740 })
    await session(page)
    const header = page.locator('.chat-header')
    expect((await header.boundingBox())!.height).toBeLessThanOrEqual(48)
    await expect(page.locator('.topbar')).toBeHidden()
    const navigation = page.getByRole('navigation', { name: 'Views' })
    expect((await navigation.boundingBox())!.height).toBeLessThanOrEqual(45)
    for (const name of ['Sessions', 'Chat', 'Requests', 'More']) {
      const button = navigation.getByRole('button', { name: new RegExp(`^${name}`) })
      expect((await button.boundingBox())!.height).toBeGreaterThanOrEqual(44)
    }
    await expect(header.locator('.status')).toBeVisible()
    await page.getByRole('button', { name: 'Session details' }).click()
    await expect(page.locator('.topbar .mode-switch')).toBeHidden()
    await expect(page.getByRole('button', { name: 'Changes', exact: true })).toBeVisible()
    await expect(page.getByRole('button', { name: 'Rename session' })).toBeVisible()
    await expect(page.getByRole('button', { name: /^Model:/ })).toBeVisible()
    await page.getByRole('button', { name: 'Session details' }).click()
    await navigation.getByRole('button', { name: /^Sessions/ }).click()
    await expect(page.locator('.sidebar')).toBeVisible()
    await expect(page.getByLabel('Message', { exact: true })).toBeHidden()
    await expect(page.locator('.topbar .mode-switch')).toBeHidden()
  })
}

for (const width of [320, 390, 1440]) {
  test(`the empty composer at ${width}px centres its line and shrinks after a long draft`, async ({ page }) => {
    await page.setViewportSize({ width, height: 800 })
    await session(page)
    const field = page.getByLabel('Message', { exact: true })
    const composer = page.locator('form.composer')
    const empty = (await composer.boundingBox())!.height
    expect(empty).toBeLessThanOrEqual(48)
    const offset = () => field.evaluate((el) => {
      const rect = el.getBoundingClientRect(), style = getComputedStyle(el)
      const form = el.closest('form')!.getBoundingClientRect()
      const textCentre = rect.top + parseFloat(style.borderTopWidth) + parseFloat(style.paddingTop) + parseFloat(style.lineHeight) / 2
      return Math.abs(textCentre - (form.top + form.height / 2))
    })
    expect(await offset()).toBeLessThanOrEqual(1)
    await field.fill('First line\nSecond line\nThird line')
    await expect(composer).toHaveClass(/multiline/)
    expect((await composer.boundingBox())!.height).toBeGreaterThan(empty + 20)
    await field.clear()
    await expect(composer).not.toHaveClass(/multiline/)
    expect((await composer.boundingBox())!.height).toBeCloseTo(empty, 0)
    expect(await offset()).toBeLessThanOrEqual(1)
  })
}
