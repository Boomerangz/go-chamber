import { expect, test } from '@playwright/test'
import { token } from '../playwright.config'
import { showSessionDetails, showAppControls, openNewSession, showShells } from './pane'

test('names a session and a terminal', async ({ page }, info) => {
  const name = `Release notes ${info.project.name}`
  await page.goto(`/?token=${token}`)
  await openNewSession(page)
  await page.getByLabel('Working directory').fill('/tmp')
  await page.getByRole('button', { name: 'New session', exact: true }).click()
  await showSessionDetails(page)
  await page.getByRole('button', { name: 'Rename session' }).click()
  await page.getByRole('textbox', { name: 'Session name' }).fill(name)
  await page.keyboard.press('Enter')
  await expect(page.getByRole('heading', { name })).toBeVisible()

  // The first message no longer overrides a chosen name, and it survives a reload.
  await page.getByLabel('Message', { exact: true }).fill('hello')
  await page.getByRole('button', { name: 'Send', exact: true }).click()
  await expect(page.getByText('echo: hello')).toBeVisible()
  await page.reload()
  await expect(page.getByRole('heading', { name })).toBeVisible()

  await showAppControls(page)
  await page.getByRole('radio', { name: /^Terminal/ }).click()
  const panel = page.getByRole('region', { name: 'Terminals' })
  await panel.getByLabel('Terminal folder').fill('/tmp')
  await panel.getByRole('button', { name: 'New terminal' }).click()
  await page.getByRole('button', { name: 'Rename terminal' }).click()
  await page.getByRole('textbox', { name: 'Terminal name' }).fill(`logs ${info.project.name}`)
  await page.keyboard.press('Enter')
  await showShells(page)
  await expect(panel.getByRole('tab', { selected: true })).toContainText(`logs ${info.project.name}`)
})

test('a Claude session is named after its first turn, unless the owner already did', async ({ page }, info) => {
  await page.goto(`/?token=${token}`)
  await openNewSession(page)
  await page.getByLabel('Working directory').fill('/tmp')
  await page.getByRole('button', { name: 'New session', exact: true }).click()
  await page.getByLabel('Message', { exact: true }).fill(`name me ${info.project.name}`)
  await page.getByRole('button', { name: 'Send', exact: true }).click()
  await expect(page.getByText(`echo: name me ${info.project.name}`)).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Generated chat name' })).toBeVisible()
})
