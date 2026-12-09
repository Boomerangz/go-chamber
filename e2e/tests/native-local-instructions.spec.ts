import { expect, test } from '@playwright/test'
import { mkdirSync, mkdtempSync, realpathSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'

const headers = { Authorization: `Bearer ${token}` }

test('Native loads shared and local instructions from ancestors in precedence order', async ({ page }) => {
  const root = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-local-instructions-')))
  const cwd = path.join(root, 'project')
  mkdirSync(cwd)
  try {
    for (const [dir, prefix] of [[root, 'parent'], [cwd, 'project']]) {
      for (const [name, kind] of [['AGENTS.md', 'shared'], ['AGENTS.local.md', 'local'], ['agents.local.md', 'lowercase']]) {
        writeFileSync(path.join(dir, name), `${prefix}-${kind}-rule-7193\n`)
      }
    }
    const response = await page.request.post('/api/sessions', {
      headers, data: { agent: 'native', cwd, model: 'openrouter:test/native' },
    })
    expect(response.ok()).toBe(true)
    const session = await response.json()
    await page.goto(`/s/${session.id}?token=${token}`)
    await page.getByLabel('Message', { exact: true }).fill('native local instructions probe')
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await expect(page.getByText('Native received local instructions in precedence order', { exact: true })).toBeVisible()
  } finally {
    rmSync(root, { recursive: true, force: true })
  }
})
