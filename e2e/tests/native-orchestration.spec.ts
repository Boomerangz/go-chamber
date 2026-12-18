import { expect, test } from '@playwright/test'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'

const headers = { Authorization: `Bearer ${token}` }

test('PLAN5: nested subagents, shared team board, declarative workflow, and external Claude delegation', async ({ page }) => {
  const cwd = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'gc-plan5-')))
  fs.writeFileSync(path.join(cwd, 'hello.txt'), 'hello workflow\n')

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

    // 1. Shared team board: create + claim + live panel + persists across reload.
    await box.fill('native team probe')
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await expect(page.getByText(/team result:/)).toBeVisible()
    const teamPanel = page.getByRole('region', { name: 'Team task board' })
    const teamToggle = teamPanel.getByRole('button', { name: /Team board 0\/1 · 1 active/ })
    await expect(teamToggle).toBeVisible()
    await teamToggle.click()
    await expect(teamPanel.getByText('E2E team task')).toBeVisible()
    await page.reload()
    await expect(page.getByRole('region', { name: 'Team task board' }).getByRole('button', { name: /Team board 0\/1 · 1 active/ })).toBeVisible()

    // 2. Nested subagents (root -> child L1 -> grand L2) + list_agents.
    await box.fill('native nested probe')
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await expect(page.getByText(/nested result:.*grandchild done/)).toBeVisible({ timeout: 15_000 })

    // Subagents receive word-based names (no alphanumeric gibberish IDs).
    const listRes = await page.request.get('/api/sessions', { headers })
    expect(listRes.ok()).toBe(true)
    const allSessions = (await listRes.json()) as Array<{ id: string; parentId?: string; nativeId?: string; title?: string }>
    const childL1 = allSessions.find((s) => s.parentId === session.id && s.title === 'Child L1')
    expect(childL1).toBeTruthy()
    expect(childL1!.id).toMatch(/^[a-z]+(-[a-z]+)+$/)
    expect(childL1!.nativeId).toBe(childL1!.id)
    const grandL2 = allSessions.find((s) => s.parentId === childL1!.id && s.title === 'Grand L2')
    expect(grandL2).toBeTruthy()
    expect(grandL2!.id).toMatch(/^[a-z]+(-[a-z]+)+$/)
    expect(grandL2!.nativeId).toBe(grandL2!.id)

    // 3. Declarative workflow with foreach agent steps + read tool step.
    await box.fill('native workflow probe')
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await expect(page.getByText(/workflow result:.*handled wf item one/)).toBeVisible({ timeout: 15_000 })
    await expect(page.getByText(/workflow result:.*hello workflow/)).toBeVisible()

    // 4. External delegation from Native to Claude Code via API/UI dialog.
    const extRes = await page.request.post(`/api/sessions/${session.id}/delegate`, {
      headers,
      data: { agent: 'claude', task: 'External claude check', model: '', permissionMode: 'read-only', worktree: false },
    })
    expect(extRes.status()).toBe(201)
    const extChild = await extRes.json()
    expect(extChild.agent).toBe('claude')
    expect(extChild.parentId).toBe(session.id)
    expect(extChild.permissionMode).toBe('plan')
    expect(extChild.id).toMatch(/^[a-z]+(-[a-z]+)+$/)
  } finally {
    fs.rmSync(cwd, { recursive: true, force: true })
  }
})
