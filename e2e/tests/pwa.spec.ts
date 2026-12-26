import { openAppMenu } from './pane'
import { chromium, expect, test } from '@playwright/test'
import { token } from '../playwright.config'

test('the app is installable and its service worker runs', async ({ page, request }) => {
  const manifest = await request.get('/manifest.webmanifest')
  expect(manifest.ok()).toBe(true)
  const body = await manifest.json()
  expect(body.name).toBe('DSX')
  expect(body.short_name).toBe('DSX')
  expect(body.id).toBe('/')
  expect(body.icons).toEqual(expect.arrayContaining([expect.objectContaining({ purpose: 'maskable' })]))
  expect(body.display).toBe('standalone')
  for (const icon of body.icons as { src: string }[]) {
    const response = await request.get(icon.src)
    expect(response.headers()['content-type']).toContain('image/png')
    expect((await response.body()).subarray(1, 4).toString()).toBe('PNG')
  }

  await page.goto(`/?token=${token}`)
  await expect(page.getByRole('status', { name: 'online' })).toBeVisible()
  const scope = await page.evaluate(async () => (await navigator.serviceWorker.ready).scope)
  expect(scope).toMatch(/\/$/)
  await expect((await openAppMenu(page)).getByRole('button', { name: 'Notifications' })).toBeVisible()
})

test('Chrome offers installation in a regular profile', async ({ baseURL }, testInfo) => {
  test.skip(testInfo.project.name !== 'desktop', 'installability check requires desktop Chrome profile')
  const context = await chromium.launchPersistentContext(testInfo.outputPath('profile'), {
    channel: testInfo.project.use.channel,
    baseURL,
  })
  try {
    const page = await context.newPage()
    await page.goto(`/?token=${token}`)
    await page.evaluate(() => navigator.serviceWorker.ready.then(() => true))
    const chrome = await context.newCDPSession(page)
    const { installabilityErrors } = await chrome.send('Page.getInstallabilityErrors')
    expect(installabilityErrors).toEqual([])
  } finally {
    await context.close()
  }
})
