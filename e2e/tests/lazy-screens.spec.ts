import { expect, test } from '@playwright/test'
import { token } from '../playwright.config'

test('terminal and diagnostics code load only when their screens open', async ({ page }) => {
  const scripts: string[] = []
  page.on('request', (request) => {
    if (request.resourceType() === 'script') scripts.push(request.url())
  })
  await page.goto(`/?token=${token}`)
  await expect(page.getByRole('radiogroup', { name: 'Mode' })).toBeVisible()
  expect(scripts.some((url) => /TerminalWorkspace-|DiagnosticsPage-/.test(url))).toBe(false)
  await page.getByRole('radio', { name: /^Terminal/ }).click()
  await expect(page.getByRole('button', { name: 'New terminal', exact: true })).toBeVisible()
  expect(scripts.some((url) => /TerminalWorkspace-/.test(url))).toBe(true)
  expect(scripts.some((url) => /DiagnosticsPage-/.test(url))).toBe(false)
  await page.getByRole('radio', { name: 'Diagnostics', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'Diagnostics', exact: true })).toBeVisible()
  expect(scripts.some((url) => /DiagnosticsPage-/.test(url))).toBe(true)
})
