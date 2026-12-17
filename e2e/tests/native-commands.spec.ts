import { expect, test } from '@playwright/test'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'

const headers = { Authorization: `Bearer ${token}` }

test('a preset prompt command is listed, completed and sent to the model', async ({ page }, testInfo) => {
  const suffix = testInfo.project.name
  const presetId = `e2e-commands-${suffix}`
  const cwd = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'gc-commands-')))
  try {
    const saved = await page.request.put(`/api/agent-presets/personal/${presetId}`, {
      headers,
      data: {
        id: presetId,
        name: `Command preset ${suffix}`,
        agent: 'native',
        toolSets: ['default'],
        commands: [{
          name: 'explain',
          description: 'Explain the input',
          argumentHint: '<text>',
          prompt: 'Explain this with marker $ARGUMENTS',
        }],
      },
    })
    expect(saved.ok()).toBe(true)

    const created = await page.request.post('/api/sessions', {
      headers,
      data: { agent: 'native', cwd, model: 'openrouter:test/native', preset: presetId, permissionMode: 'full-access' },
    })
    expect(created.ok()).toBe(true)
    const session = await created.json()

    const commands = await page.request.get(`/api/sessions/${session.id}/commands`, { headers })
    expect(commands.ok()).toBe(true)
    const listed = await commands.json() as Array<{ name: string; insert: string; argumentHint?: string }>
    expect(listed.find((command) => command.name === 'explain')).toMatchObject({ insert: '/explain', argumentHint: '<text>' })

    await page.goto(`/s/${session.id}?token=${token}`)
    const box = page.getByLabel('Message', { exact: true })
    await expect(box).toBeVisible()
    await box.fill('/exp')
    await expect(page.getByRole('option', { name: /\/explain/ })).toBeVisible()
    await box.fill('/explain index.ts')
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await expect(page.getByText('preset command expanded: index.ts', { exact: true })).toBeVisible()
  } finally {
    await page.request.delete(`/api/agent-presets/personal/${presetId}`, { headers }).catch(() => {})
    fs.rmSync(cwd, { recursive: true, force: true })
  }
})
