import { chooseAppMenu } from './pane'
import { expect, test } from '@playwright/test'
import { token } from '../playwright.config'

test('saves the Native turn step limit and restores it after reload', async ({ page, isMobile }) => {
  test.skip(isMobile, 'The setting is global to the shared test server.')
  const headers = { Authorization: `Bearer ${token}` }
  const url = '/api/settings/native'
  await page.goto(`/?token=${token}`)
  const openNativeSettings = async () => {
    await chooseAppMenu(page, 'Settings')
    const dialog = page.getByRole('dialog', { name: 'Settings' })
    await dialog.getByRole('button', { name: 'Native', exact: true }).click()
    return dialog.getByRole('region', { name: 'Native turn limits' })
  }
  const settings = await openNativeSettings()
  const input = settings.getByRole('spinbutton', { name: 'Maximum steps per turn' })
  await expect(input).toHaveValue('100')
  try {
    await input.fill('250')
    await settings.getByRole('button', { name: 'Save turn limit' }).click()
    await expect(settings.getByRole('status')).toHaveText('Turn limit saved')
    await page.reload()
    await openNativeSettings()
    await expect(input).toHaveValue('250')
  } finally {
    expect((await page.request.put(url, { headers, data: { turnStepLimit: 100 } })).ok()).toBe(true)
  }
})
