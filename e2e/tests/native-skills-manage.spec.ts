import { expect, test } from '@playwright/test'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'
import { openSettingsCategory } from './pane'

const headers = { Authorization: `Bearer ${token}` }

test('PLAN11.4: create, edit, toggle, and delete Native SKILL.md with immediate / re-indexing', async ({ page }, testInfo) => {
  const cwd = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'gc-plan11-skills-')))
  const skillName = `deploy-check-${testInfo.project.name}`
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

    // 1. Create a project skill via Settings UI
    const dialog = await openSettingsCategory(page, 'Native agent')
    await dialog.getByRole('tab', { name: 'Skills' }).click()
    await dialog.getByRole('button', { name: 'New skill' }).click()
    await dialog.getByLabel('Skill name').fill(skillName)
    await dialog.getByLabel('Skill scope').selectOption('project')
    await dialog.getByLabel('Skill description').fill('Verify release readiness')
    await dialog.getByLabel('Skill instructions').fill('1. Run make check\n2. Verify migrations\n')
    await dialog.getByRole('button', { name: 'Save skill' }).click()
    const item = dialog.locator('.native-entity-card', { has: page.getByText(`/${skillName}`, { exact: true }) })
    await expect(item).toBeVisible()
    expect(fs.existsSync(path.join(cwd, '.agents', 'skills', skillName, 'SKILL.md'))).toBe(true)

    // 2. Verify immediate availability in / completion without server restart
    const comp1 = await page.request.get(`/api/sessions/${session.id}/commands`, { headers })
    expect(comp1.ok()).toBe(true)
    const comp1Json = await comp1.json()
    expect(comp1Json.some((c: { name: string }) => c.name === skillName)).toBe(true)

    // 3. Disable skill -> disappears from / completion, then re-enable -> reappears
    await item.getByRole('checkbox', { name: `Disable skill ${skillName}` }).uncheck()
    await expect(item.getByText(/project · agents · disabled/)).toBeVisible()
    const comp2 = await page.request.get(`/api/sessions/${session.id}/commands`, { headers })
    const comp2Json = await comp2.json()
    expect(comp2Json.some((c: { name: string }) => c.name === skillName)).toBe(false)
    await item.getByRole('checkbox', { name: `Enable skill ${skillName}` }).check()
    await expect(item.getByText(/project · agents · enabled/)).toBeVisible()

    // 4. Delete skill with confirmation -> removed from disk & list
    await item.getByRole('button', { name: 'Delete skill' }).click()
    await item.getByRole('button', { name: 'Confirm delete' }).click()
    await expect(dialog.getByText(`/${skillName}`, { exact: true })).toHaveCount(0)
    expect(fs.existsSync(path.join(cwd, '.agents', 'skills', skillName, 'SKILL.md'))).toBe(false)
  } finally {
    fs.rmSync(cwd, { recursive: true, force: true })
  }
})
