import { expect, test } from '@playwright/test'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'
import { openSettingsCategory } from './pane'

const headers = { Authorization: `Bearer ${token}` }

test('toggles Native web settings and views Native skills in Settings', async ({ page }) => {
  const cwd = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'gc-web-settings-')))
  const skillDir = path.join(cwd, '.agents', 'skills', 'web-e2e-skill')
  fs.mkdirSync(skillDir, { recursive: true })
  fs.writeFileSync(path.join(skillDir, 'SKILL.md'), '---\nname: web-e2e-skill\ndescription: Visible in settings\n---\nInstructions.')

  try {
    const res = await page.request.post('/api/sessions', {
      headers,
      data: { agent: 'native', cwd, model: 'openrouter:test/native' },
    })
    expect(res.ok()).toBe(true)
    const session = await res.json()

    await page.goto(`/s/${session.id}?token=${token}`)
    const dialog = await openSettingsCategory(page, 'Native agent')

    // Verify skills catalog shows the project skill.
    await dialog.getByRole('tab', { name: 'Skills' }).click()
    const skillsSection = dialog.locator('[data-setting="skills"]')
    await expect(skillsSection.getByText('/web-e2e-skill', { exact: true })).toBeVisible()
    await expect(skillsSection.getByText('Visible in settings', { exact: true })).toBeVisible()

    // Enable web_search (searxng) + web_fetch and save.
    await dialog.getByRole('tab', { name: 'Permissions & Tools' }).click()
    const webSection = dialog.locator('[data-setting="web"]')
    await webSection.getByLabel('Enable web_search').check()
    await webSection.getByLabel('Enable web_fetch').check()
    await webSection.getByLabel('Search provider').selectOption('searxng')
    await webSection.getByLabel('Endpoint URL').fill('http://localhost:8080')
    await webSection.getByRole('button', { name: 'Save web settings' }).click()
    await expect(webSection.getByText('Web settings saved')).toBeVisible()
    await dialog.getByRole('button', { name: 'Close', exact: true }).click()

    // Next turn advertises web_search and web_fetch.
    const box = page.getByLabel('Message', { exact: true })
    await box.fill('native tools inventory')
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await expect(page.getByText(/tools: .*web_search.*web_fetch/)).toBeVisible()

    // Reload preserves settings, then disable them again.
    await page.reload()
    const reloadedDialog = await openSettingsCategory(page, 'Native agent')
    await reloadedDialog.getByRole('tab', { name: 'Permissions & Tools' }).click()
    const reloadedWeb = reloadedDialog.locator('[data-setting="web"]')
    await expect(reloadedWeb.getByLabel('Enable web_search')).toBeChecked()
    await expect(reloadedWeb.getByLabel('Enable web_fetch')).toBeChecked()
    await reloadedWeb.getByLabel('Enable web_search').uncheck()
    await reloadedWeb.getByLabel('Enable web_fetch').uncheck()
    await reloadedWeb.getByRole('button', { name: 'Save web settings' }).click()
    await expect(reloadedWeb.getByText('Web settings saved')).toBeVisible()
    await reloadedDialog.getByRole('button', { name: 'Close', exact: true }).click()

    await box.fill('native tools inventory')
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await expect(page.getByText(/^tools: /)).toHaveCount(2)
    const secondInventory = await page.getByText(/^tools: /).last().textContent()
    expect(secondInventory).not.toContain('web_search')
    expect(secondInventory).not.toContain('web_fetch')
  } finally {
    await page.request.put('/api/native/web-settings', {
      headers,
      data: { enabled: false, fetchEnabled: false, provider: 'brave', timeoutSeconds: 15, fetchTimeoutSeconds: 20, maxResults: 5 },
    }).catch(() => {})
    fs.rmSync(cwd, { recursive: true, force: true })
  }
})
