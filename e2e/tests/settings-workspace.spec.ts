import { expect, test, type Page } from '@playwright/test'
import { token } from '../playwright.config'
import { chooseAppMenu } from './pane'

async function openSettings(page: Page) {
  await chooseAppMenu(page, 'Settings')
  return page.getByRole('dialog', { name: 'Settings', exact: true })
}

test('finds and saves terminal font size without leaving the chat', async ({ page, isMobile }) => {
  const response = await page.request.post('/api/sessions', {
    headers: { Authorization: `Bearer ${token}` },
    data: { agent: 'claude', cwd: '/tmp' },
  })
  expect(response.ok()).toBe(true)
  const { id } = await response.json()
  await page.goto(`/s/${id}?token=${token}`)
  const message = page.getByLabel('Message', { exact: true })
  await message.fill('Keep this draft')
  await message.blur()

  const settings = await openSettings(page)
  const findFontSize = async () => {
    await settings.getByRole('searchbox', { name: 'Search settings' }).fill('font size')
    await settings.getByRole('button', { name: 'Terminal font size', exact: true }).click()
    const input = settings.getByRole('spinbutton', { name: 'Terminal font size' })
    await expect(input).toBeFocused()
    return input
  }
  if (isMobile) {
    await expect(settings.getByRole('heading', { name: 'Appearance' })).toBeHidden()
    await settings.getByRole('button', { name: 'Appearance', exact: true }).click()
    await expect(settings.getByRole('heading', { name: 'Appearance' })).toBeVisible()
    await settings.getByRole('button', { name: 'Back to settings categories' }).click()
    await expect(settings.getByRole('button', { name: 'Appearance', exact: true })).toBeFocused()
  } else {
    await expect(settings.getByRole('button', { name: 'Appearance', exact: true })).toHaveAttribute('aria-current', 'page')
  }

  const input = await findFontSize()
  await expect(input).toHaveValue('13')
  await input.fill('18')
  if (isMobile) await input.blur()
  else await input.press('Enter')
  await settings.getByRole('button', { name: 'Close', exact: true }).click()
  await expect(message).toHaveText('Keep this draft')
  await expect(page).toHaveURL(new RegExp(`/s/${id}$`))

  await page.reload()
  await expect(message).toBeVisible()
  await openSettings(page)
  await findFontSize()
  await expect(input).toHaveValue('18')
  await settings.getByRole('button', { name: 'Reset font size' }).click()
  await expect(input).toHaveValue('13')
})


test('settings link to the existing accounts and shortcuts dialogs', async ({ page }) => {
  await page.goto(`/?token=${token}`)
  const settings = await openSettings(page)
  await settings.getByRole('button', { name: 'Agents & models', exact: true }).click()
  await settings.getByRole('button', { name: 'Open accounts & quotas', exact: true }).click()
  const accounts = page.getByRole('dialog', { name: 'Accounts & quotas', exact: true })
  await expect(accounts.getByRole('button', { name: 'Back to app menu' })).toBeFocused()
  await accounts.getByRole('button', { name: 'Close app menu' }).click()

  await openSettings(page)
  await settings.getByRole('button', { name: 'Terminal & keyboard', exact: true }).click()
  await settings.getByRole('button', { name: 'Show keyboard shortcuts', exact: true }).click()
  await expect(page.getByRole('dialog', { name: 'Keyboard shortcuts', exact: true })).toBeVisible()
})
