import { showWorkspace, chooseAppMenu } from './pane'
import { expect, test } from '@playwright/test'
import { token } from '../playwright.config'

test('monitors the host and restores the server tab across navigation', async ({ page }, info) => {
  await page.goto(`/server?token=${token}`)
  await expect(page.getByRole('heading', { name: 'Server', exact: true })).toBeVisible()
  await expect(page.getByRole('region', { name: 'Host resources' })).toContainText('GiB')
  await expect(page.locator('.server-processes tbody tr').first()).toBeVisible()
  await page.getByLabel('Sort processes').selectOption('memory')
  await expect(page.getByLabel('Sort processes')).toHaveValue('memory')
  const response = await page.request.get('/api/server')
  expect(response.ok()).toBe(true)
  const metrics = await response.json()
  expect(metrics.memoryTotal).toBeGreaterThan(0)
  expect(metrics.processes[0]).not.toHaveProperty('cmdline')
  await page.reload()
  await expect(page.getByRole('heading', { name: 'Server', exact: true })).toBeVisible()
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  await page.screenshot({ path: info.outputPath('server.png'), fullPage: true })
  await showWorkspace(page)
  await expect(page.getByRole('heading', { name: 'Server', exact: true })).toHaveCount(0)
  await page.goBack()
  await expect(page.getByRole('heading', { name: 'Server', exact: true })).toBeVisible()
  await page.goForward()
  await expect(page.locator('.sidebar')).toBeVisible()
  await chooseAppMenu(page, 'Server')
  await expect(page.getByRole('heading', { name: 'Server', exact: true })).toBeVisible()
})
