import { expect, test } from '@playwright/test'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'
import { openSettingsCategory, showSessionDetails } from './pane'

const headers = { Authorization: `Bearer ${token}` }

test('manages Native auto-compact, standalone hooks, MCP inspection, skills, and per-session overrides', async ({ page }, testInfo) => {
  const cwd = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'gc-native-mgmt-')))
  const suffix = testInfo.project.name
  const hookId = `e2e-hook-${suffix}`
  const mcpName = `e2e_mcp_${suffix}`
  const skillName = `e2e-skill-${suffix}`
  const stdio = path.resolve('fixtures/native-mcp-stdio.mjs')
  const skillDir = path.join(cwd, '.agents', 'skills', skillName)
  fs.mkdirSync(skillDir, { recursive: true })
  fs.writeFileSync(path.join(skillDir, 'SKILL.md'), `---\nname: ${skillName}\ndescription: E2E managed skill\n---\nFollow instructions.\n`)

  let sessionId = ''
  try {
    const res = await page.request.post('/api/sessions', {
      headers,
      data: { agent: 'native', cwd, model: 'openrouter:test/native' },
    })
    expect(res.ok()).toBe(true)
    const session = await res.json()
    sessionId = session.id

    await page.goto(`/s/${sessionId}?token=${token}`)
    await expect(page.getByLabel('Message', { exact: true })).toBeVisible()

    // 1. Settings -> Native agent: Auto-compact (project override)
    const dialog = await openSettingsCategory(page, 'Native agent')
    const compSection = dialog.locator('[data-setting="auto-compact"]')
    await expect(compSection).toBeVisible()
    await compSection.getByRole('radio', { name: 'Project' }).click()
    const threshold = compSection.getByLabel('Compaction threshold percent')
    await threshold.fill('75')
    await compSection.getByRole('button', { name: 'Save compaction' }).click()
    await expect(compSection.getByRole('status')).toHaveText('Project compaction saved')

    // 2. Settings -> Native agent -> Hooks: create + test standalone hook
    await dialog.getByRole('tab', { name: 'Hooks' }).click()
    await dialog.getByRole('button', { name: 'Add hook' }).click()
    await dialog.getByLabel('Hook id').fill(hookId)
    await dialog.getByLabel('Name', { exact: true }).fill(`Hook ${suffix}`)
    await dialog.getByLabel('Scope').selectOption('project')
    await dialog.getByLabel('Command').fill('/bin/sh')
    await dialog.getByLabel('Arguments (one per line)').fill('-c\nprintf \'{"decision":"allow"}\'')
    await dialog.getByLabel(/Tool filter/).fill('bash, mcp_*')
    await dialog.getByRole('button', { name: 'Save hook' }).click()
    const hookCard = dialog.getByRole('group', { name: `Hook ${suffix}, project` })
    await expect(hookCard).toBeVisible()
    await hookCard.getByRole('button', { name: 'Test hook' }).click()
    await expect(hookCard.getByText(/decision: allow/)).toBeVisible()

    // 3. Settings -> Native agent -> MCP: add + inspect tools
    await dialog.getByRole('tab', { name: 'MCP' }).click()
    await dialog.getByRole('button', { name: 'Add MCP server' }).click()
    const mcpForm = dialog.getByRole('form', { name: 'MCP server' })
    await mcpForm.getByLabel('Server name').fill(mcpName)
    await mcpForm.getByLabel('Scope').selectOption('project')
    await mcpForm.getByRole('textbox', { name: 'Command', exact: true }).fill('node')
    await mcpForm.getByLabel('Arguments, one per line').fill(`${stdio}\ninspect-ok`)
    await mcpForm.getByRole('button', { name: 'Save server' }).click()
    const mcpCard = dialog.getByRole('group', { name: `${mcpName}, project` })
    await expect(mcpCard).toBeVisible()
    await mcpCard.getByRole('button', { name: 'Test & inspect tools' }).click()
    await expect(mcpCard.getByText(/Connected · 1 tool/)).toBeVisible({ timeout: 10_000 })
    await expect(mcpCard.getByText(`mcp_${mcpName}_lookup`)).toBeVisible()

    // 4. Close Settings and open quick Native session settings popover in chat
    await dialog.getByRole('button', { name: 'Close', exact: true }).click()
    await showSessionDetails(page)
    const trigger = page.getByRole('button', { name: 'Native session settings' })
    await expect(trigger).toBeVisible()
    await trigger.click()

    const pop = page.getByRole('dialog', { name: 'Native session settings' })
    await expect(pop).toBeVisible()
    await expect(pop.getByLabel('Session compaction threshold')).toHaveValue('75')

    // Toggle per-session overrides: disable auto-compact, change goal continuations, disable skill, disable MCP, disable hook
    await pop.getByRole('checkbox', { name: 'Session auto-compact' }).uncheck()
    await pop.getByLabel('Session goal max continuations').selectOption('50')
    await pop.getByRole('checkbox', { name: `Skill ${skillName}` }).uncheck()
    await pop.getByRole('checkbox', { name: `MCP server ${mcpName}` }).uncheck()
    await pop.getByRole('checkbox', { name: `Hook Hook ${suffix}` }).uncheck()
    await expect(pop.getByRole('button', { name: 'Reset' })).toBeVisible()

    // Verify per-session skill disable immediately removes it from /commands for this session
    const cmdsOff = await (await page.request.get(`/api/sessions/${sessionId}/commands`, { headers })).json()
    expect(cmdsOff.some((c: { name: string }) => c.name === skillName)).toBe(false)

    // Reload and verify overrides persist
    await page.reload()
    await showSessionDetails(page)
    await expect(page.getByRole('button', { name: 'Native session settings' })).toHaveClass(/has-overrides/)
    await page.getByRole('button', { name: 'Native session settings' }).click()
    await expect(pop.getByRole('checkbox', { name: 'Session auto-compact' })).not.toBeChecked()
    await expect(pop.getByLabel('Session goal max continuations')).toHaveValue('50')
    await expect(pop.getByRole('checkbox', { name: `Skill ${skillName}` })).not.toBeChecked()

    // Reset restores defaults and skill reappears in /commands
    await pop.getByRole('button', { name: 'Reset' }).click()
    await expect(pop.getByRole('checkbox', { name: 'Session auto-compact' })).toBeChecked()
    await expect(pop.getByLabel('Session goal max continuations')).toHaveValue('20')
    await expect(pop.getByRole('checkbox', { name: `Skill ${skillName}` })).toBeChecked()
    const cmdsOn = await (await page.request.get(`/api/sessions/${sessionId}/commands`, { headers })).json()
    expect(cmdsOn.some((c: { name: string }) => c.name === skillName)).toBe(true)
  } finally {
    if (sessionId) {
      await page.request.delete(`/api/native/hooks/project/${hookId}?session=${sessionId}`, { headers }).catch(() => {})
      await page.request.delete(`/api/native/mcp/project/${mcpName}?session=${sessionId}`, { headers }).catch(() => {})
    }
    fs.rmSync(cwd, { recursive: true, force: true })
  }
})
