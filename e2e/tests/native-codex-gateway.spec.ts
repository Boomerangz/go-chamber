import { expect, test } from '@playwright/test'
import { mkdirSync, rmSync, writeFileSync } from 'node:fs'
import { token } from '../playwright.config'
import { openSettingsCategory } from './pane'

test('sets a Native Codex gateway by hand or imports a compatible file', async ({ page, isMobile }) => {
  test.skip(isMobile, 'The setting is global to the shared test server.')
  const path = '/api/settings/native/credentials/codex/gateway'
  const headers = { Authorization: `Bearer ${token}` }
  const base = 'https://gateway.example.invalid/direct/codex/v1'
  const importedBase = 'https://imported.example.invalid/direct/codex/v1'
  const configFile = '.data/codex/config.toml'
  const openGateway = async () => {
    const settings = await openSettingsCategory(page, 'Agents & models')
    await settings.getByRole('button', { name: 'Open accounts & quotas' }).click()
    return page.getByRole('region', { name: 'Native Codex gateway' })
  }

  await page.goto(`/?token=${token}`)
  const gateway = await openGateway()
  const status = gateway.getByRole('status')
  try {
    await expect(status).toHaveText('Direct connection')
    await expect(gateway.getByRole('button', { name: 'Import from Codex config' })).toHaveCount(0)
    await gateway.getByRole('button', { name: 'Configure gateway' }).click()
    await gateway.getByLabel('Gateway base URL').fill(base.replace('https:', 'http:'))
    await gateway.getByLabel('X-Proxy-Token').fill('e2e-gateway-secret')
    await gateway.getByRole('button', { name: 'Save gateway' }).click()
    await expect(gateway.getByRole('alert')).toContainText('HTTPS')
    await gateway.getByLabel('Gateway base URL').fill(base)
    await gateway.getByRole('button', { name: 'Save gateway' }).click()
    await expect(status).toHaveText(base)

    await page.reload()
    await openGateway()
    await expect(status).toHaveText(base)
    await gateway.getByRole('button', { name: 'Edit gateway' }).click()
    await expect(gateway.getByLabel('X-Proxy-Token')).toHaveValue('')
    await gateway.getByRole('button', { name: 'Cancel' }).click()
    await gateway.getByRole('button', { name: 'Use direct connection' }).click()
    await expect(status).toHaveText('Direct connection')

    mkdirSync('.data/codex', { recursive: true })
    writeFileSync(configFile, `model_provider = "proxy"
[model_providers.proxy]
base_url = "${importedBase}"
wire_api = "responses"
requires_openai_auth = true
http_headers = { "X-Proxy-Token" = "fixture-import-secret" }
`, { mode: 0o600 })
    await page.reload()
    await openGateway()
    await expect(gateway.getByText(`Found in Codex config: ${importedBase}`)).toBeVisible()
    await gateway.getByRole('button', { name: 'Import from Codex config' }).click()
    await expect(status).toHaveText(importedBase)
  } finally {
    rmSync(configFile, { force: true })
    expect((await page.request.delete(path, { headers })).ok()).toBe(true)
  }
})
