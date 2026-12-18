import { expect, test } from '@playwright/test'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'

const headers = { Authorization: `Bearer ${token}` }

test('PLAN11.1: Safety Net auto-allows safe bash, prompts risky bash with badge, and Allow pattern skips repeat', async ({ page }) => {
  const cwd = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'gc-plan11-sn-')))
  try {
    const res = await page.request.post('/api/sessions', {
      headers,
      data: { agent: 'native', cwd, model: 'openrouter:test/native', permissionMode: 'safety-net' },
    })
    expect(res.ok()).toBe(true)
    const session = await res.json()

    await page.goto(`/s/${session.id}?token=${token}`)
    const box = page.getByLabel('Message', { exact: true })
    await expect(box).toBeVisible()

    // 1. Safe bash command executes without prompting under Safety Net
    await box.fill('safety net safe')
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await expect(page.getByText('safe-result: safety-net-ok')).toBeVisible({ timeout: 15_000 })

    // 2. Risky bash command opens approval card with Safety Net reason badge; Allow pattern saves rule & approves
    await box.fill('safety net risky 1')
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await expect(page.getByText(/Safety Net: filesystem mutation \(touch\)/)).toBeVisible({ timeout: 15_000 })
    await page.getByRole('button', { name: 'Allow pattern…' }).click()
    const patternInput = page.getByLabel('Bash allow pattern')
    await expect(patternInput).toHaveValue('touch safety-marker-1.txt')
    await patternInput.fill('touch *')
    await page.getByLabel('Rule scope').selectOption('project')
    await page.getByRole('button', { name: 'Save & Allow' }).click()
    await expect(page.getByText(/risky1-done:/)).toBeVisible({ timeout: 15_000 })
    expect(fs.existsSync(path.join(cwd, 'safety-marker-1.txt'))).toBe(true)

    // 3. Repeat matching bash command passes automatically without prompting
    await box.fill('safety net risky 2')
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await expect(page.getByText(/risky2-done:/)).toBeVisible({ timeout: 15_000 })
    expect(fs.existsSync(path.join(cwd, 'safety-marker-2.txt'))).toBe(true)
  } finally {
    fs.rmSync(cwd, { recursive: true, force: true })
  }
})
