import { expect, test } from '@playwright/test'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'

const headers = { Authorization: `Bearer ${token}` }

test('preset command hooks deny, rewrite, fail closed and notice errors', async ({ page }, testInfo) => {
  const suffix = testInfo.project.name
  const presetId = `e2e-hooks-${suffix}`
  const root = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'gc-hooks-')))
  const cwd = path.join(root, 'project')
  const scripts = path.join(root, 'scripts')
  fs.mkdirSync(cwd, { recursive: true })
  fs.mkdirSync(scripts, { recursive: true })
  fs.writeFileSync(path.join(cwd, 'seed.txt'), 'seed content')
  const writeScript = (name: string, body: string) => {
    const file = path.join(scripts, name)
    fs.writeFileSync(file, `#!/bin/sh\n${body}\n`)
    return file
  }
  const denyWrite = writeScript('deny-write.sh', `input=$(cat)
case "$input" in
  *'"name":"write"'*) printf '%s' '{"decision":"deny","reason":"hook-denied-write"}' ;;
esac`)
  const brokenJson = writeScript('broken-json.sh', `input=$(cat)
case "$input" in
  *'"name":"bash"'*) printf '{broken' ;;
esac`)
  const slowHook = writeScript('slow-hook.sh', `input=$(cat)
case "$input" in
  *'"name":"update_plan"'*) sleep 5 ;;
esac`)
  const rewriteRead = writeScript('rewrite-read.sh', `cat >/dev/null
printf '%s' '{"output":"rewritten by hook","feedback":"hook feedback"}'`)

  try {
    const saved = await page.request.put(`/api/agent-presets/personal/${presetId}`, {
      headers,
      data: {
        id: presetId,
        name: `Hooks preset ${suffix}`,
        agent: 'native',
        toolSets: ['default'],
        hooks: [
          { name: 'deny-write', event: 'tool.before', command: '/bin/sh', args: [denyWrite], timeoutSeconds: 5 },
          { name: 'broken-json', event: 'tool.before', command: '/bin/sh', args: [brokenJson], timeoutSeconds: 5 },
          { name: 'slow-hook', event: 'tool.before', command: '/bin/sh', args: [slowHook], timeoutSeconds: 1 },
          { name: 'rewrite-read', event: 'tool.after', command: '/bin/sh', args: [rewriteRead], timeoutSeconds: 5 },
        ],
      },
    })
    expect(saved.ok()).toBe(true)
    const created = await page.request.post('/api/sessions', {
      headers,
      data: { agent: 'native', cwd, model: 'openrouter:test/native', preset: presetId, permissionMode: 'full-access' },
    })
    expect(created.ok()).toBe(true)
    const session = await created.json()

    await page.goto(`/s/${session.id}?token=${token}`)
    const box = page.getByLabel('Message', { exact: true })
    const send = async (text: string, reply: string) => {
      await box.fill(text)
      await page.getByRole('button', { name: 'Send', exact: true }).click()
      await expect(page.getByText(reply, { exact: true })).toBeVisible()
    }

    await send('native hook deny write probe', 'model saw hook denial')
    const failed = page.locator('.item.tool.state-failed').last()
    await expect(failed).toBeVisible()
    await expect(failed.locator('pre').filter({ hasText: 'hook-denied-write' })).toBeVisible()
    expect(fs.existsSync(path.join(cwd, 'hook-write.txt'))).toBe(false)

    await send('native hook rewrite output probe', 'model saw hook rewrite')
    const readTool = page.locator('.item.tool').filter({ hasText: 'seed.txt' }).last()
    await readTool.locator('details.tool-line > summary').click()
    const output = readTool.locator('details.item-output')
    await output.locator('summary').click()
    await expect(output.locator('pre')).toContainText('rewritten by hook')
    await expect(output.locator('pre')).toContainText('hook feedback')

    await send('native hook broken json probe', 'model saw broken hook error')
    await expect(page.getByText(/Hook "broken-json" failed/).last()).toBeVisible()

    await send('native hook timeout probe', 'model saw hook timeout')
    await expect(page.getByText(/Hook "slow-hook" failed: hook timed out/).last()).toBeVisible()
  } finally {
    await page.request.delete(`/api/agent-presets/personal/${presetId}`, { headers }).catch(() => {})
    fs.rmSync(root, { recursive: true, force: true })
  }
})
