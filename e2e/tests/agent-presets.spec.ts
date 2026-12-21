import { expect, test } from '@playwright/test'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'
import { openNewSession, openSettingsCategory, showSessionDetails } from './pane'

const headers = { Authorization: `Bearer ${token}` }

async function closeSessionDetails(page: import('@playwright/test').Page) {
  const close = page.getByRole('button', { name: 'Close session details', exact: true })
  if (await close.isVisible().catch(() => false)) await close.click()
}

test('creates a preset in Settings, applies it on new session, keeps it after reload and switches next turn', async ({ page }, testInfo) => {
  const suffix = testInfo.project.name
  const presetId = `e2e-custom-${suffix}`
  const presetName = `E2E custom ${suffix}`
  const cwd = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'gc-preset-')))
  try {
    await page.goto(`/?token=${token}`)
    const dialog = await openSettingsCategory(page, 'Native agent')
    await dialog.getByRole('tab', { name: 'Presets' }).click()
    const section = dialog.locator('[data-setting="agent-presets"]')
    await expect(section).toBeVisible()
    const builtin = dialog.getByRole('group', { name: 'Reviewer, builtin' })
    await expect(builtin.getByText('read-only', { exact: true })).toBeVisible()
    await expect(builtin.getByRole('button', { name: 'Edit' })).toHaveCount(0)
    await expect(builtin.getByRole('button', { name: 'Delete' })).toHaveCount(0)

    await dialog.getByRole('button', { name: 'Add preset' }).click()
    const form = dialog.getByRole('form', { name: 'New agent preset' })
    await expect(form).toBeVisible()
    await form.getByLabel('Preset id').fill(presetId)
    await form.getByLabel('Name', { exact: true }).fill(presetName)
    await form.getByLabel('Persona / instructions').fill('e2e-custom-persona: inspect carefully and never edit files.')
    await form.getByRole('checkbox', { name: /^default\b/ }).uncheck()
    await form.getByRole('checkbox', { name: /^read-only\b/ }).check()
    await form.getByLabel('Exclude tools, one per line').fill('bash')
    await form.getByRole('button', { name: 'Save preset' }).click()
    await expect(form).toHaveCount(0)
    await expect(dialog.getByRole('group', { name: `${presetName}, personal` })).toBeVisible()
    await dialog.getByRole('button', { name: 'Close', exact: true }).click()

    await openNewSession(page)
    await page.getByRole('radio', { name: 'Native', exact: true }).click()
    await page.getByLabel('Working directory').fill(cwd)
    const presetSelect = page.getByLabel('Agent preset')
    await expect(presetSelect.locator(`option[value="${presetId}"]`)).toHaveCount(1)
    await presetSelect.selectOption(presetId)
    await page.getByRole('button', { name: 'New session', exact: true }).click()

    const box = page.getByLabel('Message', { exact: true })
    await expect(box).toBeVisible()
    await showSessionDetails(page)
    await expect(page.getByRole('combobox', { name: 'Agent preset' })).toHaveValue(presetId)
    await closeSessionDetails(page)
    const send = async (text: string) => {
      await box.fill(text)
      await page.getByRole('button', { name: 'Send', exact: true }).click()
    }
    await send('native preset expect custom')
    await expect(page.getByText(/^preset custom verified/).last()).toBeVisible()

    // The session keeps the chosen preset and its persona/tool policy after reload.
    await page.reload()
    await expect(page.getByText(/^preset custom verified/).first()).toBeVisible()
    await showSessionDetails(page)
    const detailSelect = page.getByRole('combobox', { name: 'Agent preset' })
    await expect(detailSelect).toHaveValue(presetId)
    await detailSelect.selectOption('')
    await expect(detailSelect).toHaveValue('')
    await closeSessionDetails(page)
    await send('native preset expect default')
    await expect(page.getByText(/^preset default verified/).last()).toBeVisible()

    // A session without a preset keeps the standard tool set.
    const response = await page.request.post('/api/sessions', {
      headers,
      data: { agent: 'native', cwd, model: 'openrouter:test/native' },
    })
    expect(response.ok()).toBe(true)
    const plain = await response.json()
    await page.goto(`/s/${plain.id}?token=${token}`)
    const plainBox = page.getByLabel('Message', { exact: true })
    await expect(plainBox).toBeVisible()
    await plainBox.fill('native preset expect default')
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await expect(page.getByText(/^preset default verified/).last()).toBeVisible()
  } finally {
    await page.request.delete(`/api/agent-presets/personal/${encodeURIComponent(presetId)}`, { headers }).catch(() => {})
    fs.rmSync(cwd, { recursive: true, force: true })
  }
})
