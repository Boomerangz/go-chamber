import { expect, test } from '@playwright/test'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'

const headers = { Authorization: `Bearer ${token}` }

const pngBytes = Buffer.from('89504e470d0a1a0a0000000d49484452000000010000000108060000001f15c4890000000a49444154789c63000100000500010d0a2db40000000049454e44ae426082', 'hex')

test('Native uses apply_patch, read_image, and skill tools', async ({ page }) => {
  const cwd = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'gc-native-tools-')))
  fs.writeFileSync(path.join(cwd, 'note.txt'), 'before\n')
  fs.writeFileSync(path.join(cwd, 'shot.png'), pngBytes)
  const skillDir = path.join(cwd, '.agents', 'skills', 'e2e-helper')
  fs.mkdirSync(skillDir, { recursive: true })
  fs.writeFileSync(path.join(skillDir, 'SKILL.md'), '---\nname: e2e-helper\ndescription: Helper skill for e2e\n---\nFollow e2e helper steps.')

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

    // 1. Verify tools inventory: apply_patch, read_image, skill present; web_* absent by default.
    await box.fill('native tools inventory')
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await expect(page.getByText(/tools: .*apply_patch/)).toBeVisible()
    await expect(page.getByText(/tools: .*read_image/)).toBeVisible()
    await expect(page.getByText(/tools: .*skill/)).toBeVisible()
    const inventoryText = await page.getByText(/^tools: /).textContent()
    expect(inventoryText).not.toContain('web_search')
    expect(inventoryText).not.toContain('web_fetch')

    // 2. apply_patch with approval updates note.txt.
    await box.fill('native apply_patch note.txt')
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await page.getByRole('button', { name: 'Allow', exact: true }).click()
    await expect(page.getByText(/apply_patch result: M note\.txt/)).toBeVisible()
    expect(fs.readFileSync(path.join(cwd, 'note.txt'), 'utf8')).toBe('after\n')

    // 3. read_image delivers data URL in subsequent user message.
    await box.fill('native read_image shot.png')
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await expect(page.getByText(/read_image saw=true/)).toBeVisible()

    // 4. skill tool loads SKILL.md content.
    await box.fill('native skill e2e-helper')
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await expect(page.getByText(/skill result:[\s\S]*Follow e2e helper steps\./)).toBeVisible()
  } finally {
    fs.rmSync(cwd, { recursive: true, force: true })
  }
})
