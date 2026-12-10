import { expect, test } from '@playwright/test'
import { token } from '../playwright.config'
import { closeRequestDialog, openNewSession, requestsButton } from './pane'

test('focus keeps the inline request visible and opens the global inbox on demand', async ({ page }, info) => {
  test.skip(info.project.name === 'mobile', 'one pane at a time already')
  const text = `focus ${info.repeatEachIndex} ${Date.now()}: please permission`
  await page.goto(`/?token=${token}`)
  await openNewSession(page)
  await page.getByLabel('Working directory').fill('/tmp')
  await page.getByRole('button', { name: 'New session', exact: true }).click()
  await expect(page.getByLabel('Message', { exact: true })).toBeVisible()

  await page.getByRole('button', { name: 'Focus' }).click()
  await expect(page.locator('.sidebar')).toBeHidden()
  await expect(page.getByRole('toolbar', { name: 'Dock' })).toBeHidden()

  await page.getByLabel('Message', { exact: true }).fill(text)
  await page.getByRole('button', { name: 'Send', exact: true }).click()
  await expect(page.locator('.request.permission').getByRole('button', { name: 'Allow', exact: true })).toBeVisible()
  const inbox = page.getByRole('dialog', { name: 'Requests', exact: true })
  await expect(inbox).toBeHidden()
  await expect(page.getByRole('toolbar', { name: 'Dock' })).toBeHidden()
  await requestsButton(page).click()
  const line = inbox.getByRole('listitem').filter({ hasText: text })
  await expect(line).toBeVisible()
  await page.screenshot({ path: info.outputPath('focus.png') })
  await line.getByRole('button', { name: 'Allow', exact: true }).click()
  await closeRequestDialog(page)
  await expect(page.locator('.item.assistant', { hasText: /approved: run/ })).toBeVisible()

  // the focus survives a reload
  await page.reload()
  await expect(page.getByRole('button', { name: 'Focus' })).toHaveAttribute('aria-pressed', 'true')
  await expect(page.locator('.sidebar')).toBeHidden()
})
