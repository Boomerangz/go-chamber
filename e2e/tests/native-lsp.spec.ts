import { expect, test } from '@playwright/test'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { token } from '../playwright.config'
import { openSettingsCategory } from './pane'

const headers = { Authorization: `Bearer ${token}` }

test('PLAN4: configure stdio LSP server in Settings and query definition and hover from Native', async ({ page }) => {
  const cwd = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'gc-plan4-lsp-')))
  fs.writeFileSync(path.join(cwd, 'main.go'), 'package main\nfunc E2ESymbol() int { return 1 }\n')
  const lspScript = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../fixtures/native-lsp-stdio.mjs')

  try {
    const res = await page.request.post('/api/sessions', {
      headers,
      data: { agent: 'native', cwd, model: 'openrouter:test/native' },
    })
    expect(res.ok()).toBe(true)
    const session = await res.json()

    await page.goto(`/s/${session.id}?token=${token}`)
    const box = page.getByLabel('Message', { exact: true })
    await expect(box).toBeVisible()

    // 1. Before configuration, lsp tool is hidden and calling it fails cleanly.
    await box.fill('native lsp probe')
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await expect(page.getByText(/lsp def:.*unknown tool "lsp"/)).toHaveCount(1, { timeout: 15_000 })

    // 2. Configure project-scoped fake stdio LSP server via Settings UI
    const dialog = await openSettingsCategory(page, 'Native agent')
    await dialog.getByRole('tab', { name: 'Permissions & Tools' }).click()
    await dialog.getByRole('button', { name: 'Add LSP server' }).click()
    await dialog.getByLabel('LSP server name').fill('fake-go')
    await dialog.getByLabel('LSP scope').selectOption('project')
    await dialog.getByLabel('Command').fill(process.execPath)
    await dialog.getByLabel(/Arguments/).fill(lspScript)
    await dialog.getByLabel(/Extensions/).fill('.go=go')
    await dialog.getByRole('button', { name: 'Save LSP server' }).click()
    await expect(dialog.getByText('fake-go', { exact: true })).toBeVisible()
    await dialog.getByRole('button', { name: 'Close', exact: true }).click()

    // 3. Query definition + hover via Native lsp tool (also works in read-only mode)
    await page.request.patch(`/api/sessions/${session.id}/permission-mode`, {
      headers,
      data: { permissionMode: 'read-only' },
    })
    await box.fill('native lsp probe')
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await expect(page.getByText(/lsp def: main\.go:2:6 \| hover: func E2ESymbol\(\) int/)).toBeVisible({ timeout: 15_000 })

    // 4. Delete LSP server -> Prepare hot-reload hides lsp again on next turn
    const delRes = await page.request.delete(`/api/native/lsp/project/fake-go?session=${session.id}`, { headers })
    expect(delRes.ok()).toBe(true)
    await box.fill('native lsp probe')
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await expect(page.getByText(/lsp def:.*unknown tool "lsp"/)).toHaveCount(2, { timeout: 15_000 })
  } finally {
    fs.rmSync(cwd, { recursive: true, force: true })
  }
})
