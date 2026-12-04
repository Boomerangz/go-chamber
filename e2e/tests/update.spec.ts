import { expect, test, type WebSocketRoute } from '@playwright/test'
import { token } from '../playwright.config'
import { openNewSession, showPane } from './pane'

test('only a changed build offers a reload, which keeps the route and text draft', async ({ page }) => {
  let version = 'build-a'
  let hellos = 0
  let current: WebSocketRoute
  await page.routeWebSocket('**/api/ws', (ws) => {
    current = ws
    const server = ws.connectToServer()
    server.onMessage((message) => {
      const frame = JSON.parse(message.toString())
      if (frame.type === 'server.version') {
        frame.version = version
        hellos++
        ws.send(JSON.stringify(frame))
      } else ws.send(message)
    })
  })
  await page.goto(`/?token=${token}`)
  await expect.poll(() => hellos).toBe(1)
  const banner = page.getByRole('status', { name: 'Update available' })
  await expect(banner).toHaveCount(0)
  await current!.close()
  await expect.poll(() => hellos).toBe(2)
  await expect(banner).toHaveCount(0)

  await showPane(page, 'Sessions')
  await openNewSession(page)
  await page.getByLabel('Working directory').fill('/tmp')
  await page.getByRole('button', { name: 'New session', exact: true }).click()
  await page.getByLabel('Message', { exact: true }).fill('unfinished thought')
  const url = page.url()
  version = 'build-b'
  await current!.close()
  await expect(banner).toBeVisible()
  await expect(page.getByLabel('Message', { exact: true })).toHaveValue('unfinished thought')
  expect(page.url()).toBe(url)
  const button = page.getByRole('button', { name: 'Reload page' })
  await expect(button).toBeInViewport()
  const layout = await page.locator('.layout').boundingBox()
  expect(layout!.y + layout!.height).toBeGreaterThan(page.viewportSize()!.height - 100)
  await page.screenshot({ path: test.info().outputPath('update-banner.png') })
  await Promise.all([page.waitForEvent('load'), button.click()])
  await expect.poll(() => hellos).toBe(4)
  await expect(banner).toHaveCount(0)
  await expect(page.getByLabel('Message', { exact: true })).toHaveValue('unfinished thought')
  expect(page.url()).toBe(url)
})
