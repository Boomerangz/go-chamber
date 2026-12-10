import { expect, test } from '@playwright/test'
import { token } from '../playwright.config'
import { chooseAppMenu, openAppMenu, requestsButton, showTerminals } from './pane'

const headers = { Authorization: `Bearer ${token}` }

test('phone navigation and its menu fit with pending requests', async ({ page, isMobile }) => {
  test.skip(!isMobile, 'phone layout')
  const made = await page.request.post('/api/sessions', { headers, data: { agent: 'claude', cwd: '/tmp' } })
  expect(made.ok()).toBe(true)
  const { id } = await made.json() as { id: string }
  await page.request.post(`/api/sessions/${id}/messages`, { headers, data: { text: 'please permission' } })
  try {
    await page.goto(`/?token=${token}`)
    await showTerminals(page)
    await expect(requestsButton(page)).toHaveAccessibleName(/^Requests [1-9]/)
    const bar = page.getByRole('navigation', { name: 'Views' })
    for (const width of [320, 360, 390, 430]) {
      await page.setViewportSize({ width, height: 640 })
      for (const button of await bar.getByRole('button').all()) {
        await expect(button).toBeInViewport()
        expect((await button.boundingBox())?.height).toBeGreaterThanOrEqual(44)
      }
      const menu = await openAppMenu(page)
      await expect(menu).toBeInViewport()
      expect(await menu.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true)
      await menu.getByRole('button', { name: 'Close app menu' }).click()
      await expect(bar.getByRole('button', { name: 'More' })).toBeFocused()
    }
  } finally {
    await page.request.post(`/api/sessions/${id}/interrupt`, { headers })
  }
})

test('while live updates are down, Diagnostics stays in reach on a phone', async ({ page, isMobile }) => {
  test.skip(!isMobile, 'phone layout')
  const made = await page.request.post('/api/sessions', { headers, data: { agent: 'claude', cwd: '/tmp' } })
  expect(made.ok()).toBe(true)
  const { id } = await made.json() as { id: string }
  let drop: (() => void) | undefined
  let disconnected = false
  await page.routeWebSocket('**/api/ws', (ws) => {
    if (disconnected) {
      void ws.close()
      return
    }
    const server = ws.connectToServer()
    drop = () => {
      void server.close()
      void ws.close()
    }
  })
  await page.goto(`/s/${id}?token=${token}`)
  await expect(page.getByLabel('Message', { exact: true })).toBeVisible()
  await expect(page.locator('.topbar')).toBeHidden()
  await expect.poll(() => Boolean(drop)).toBe(true)
  disconnected = true
  drop?.()
  const health = page.locator('.topbar-end > .health-reconnecting')
  await expect(health).toBeVisible()
  await expect(health).toHaveAccessibleName(/reconnecting/)
  await chooseAppMenu(page, 'Diagnostics')
  await expect(page.getByRole('heading', { name: 'Diagnostics', exact: true })).toBeVisible()
})
