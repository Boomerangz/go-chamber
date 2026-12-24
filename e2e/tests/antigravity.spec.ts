import { expect, test } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { mkdtempSync, realpathSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'
import { openNewSession, openSettingsCategory, showAccounts, showSessionDetails } from './pane'

const headers = { Authorization: `Bearer ${token}` }

test('Antigravity cannot lower full access during an active turn', async ({ page, isMobile }) => {
  const res = await page.request.post('/api/sessions', { headers, data: { agent: 'antigravity', cwd: '/tmp', permissionMode: 'full-access' } })
  expect(res.ok()).toBe(true)
  const session = await res.json()
  await page.goto(`/s/${session.id}?token=${token}`)
  await page.getByLabel('Message', { exact: true }).fill('slow')
  await page.getByRole('button', { name: 'Send', exact: true }).click()
  await expect(page.getByRole('button', { name: 'Stop', exact: true })).toBeVisible()
  if (isMobile) await showSessionDetails(page)
  const mode = page.getByLabel('Permission mode')
  await expect(mode).toHaveValue('full-access')
  await expect(mode).toBeDisabled()
  const rejected = await page.request.post(`/api/sessions/${session.id}/permission-mode`, { headers, data: { mode: '' } })
  expect(rejected.status()).toBe(409)
  await page.reload()
  if (isMobile) await showSessionDetails(page)
  await expect(mode).toHaveValue('full-access')
  await page.getByRole('button', { name: 'Stop', exact: true }).click()
  await expect(page.locator('.chat-meta .status')).toHaveText('idle')
  if (isMobile) await showSessionDetails(page)
  await expect(mode).toBeEnabled()
  await mode.selectOption('')
  await expect(mode).toHaveValue('')
})

test('Antigravity restarts with and without full access', async ({ page, isMobile }) => {
  await page.goto(`/?token=${token}`)
  await openNewSession(page)
  await page.getByRole('radio', { name: 'Antigravity', exact: true }).click()
  await page.getByLabel('Working directory').fill('/tmp')
  await page.getByRole('button', { name: 'New session', exact: true }).click()
  const send = async () => {
    await page.getByLabel('Message', { exact: true }).fill('permission flag?')
    await page.getByRole('button', { name: 'Send', exact: true }).click()
  }
  await send()
  await expect(page.getByText('permission flag: false', { exact: true })).toHaveCount(1)
  await expect(page.locator('.chat-meta .status')).toHaveText('idle')
  if (isMobile) await showSessionDetails(page)
  await page.getByLabel('Permission mode').selectOption('full-access')
  await page.getByRole('group', { name: /^Confirm/ }).getByRole('button', { name: 'Switch' }).click()
  await send()
  await expect(page.getByText('permission flag: true', { exact: true })).toHaveCount(1)
  await expect(page.locator('.chat-meta .status')).toHaveText('idle')
  await page.reload()
  await expect(page.getByText('permission flag: true', { exact: true })).toBeVisible()
  if (isMobile) await showSessionDetails(page)
  await expect(page.getByLabel('Permission mode')).toHaveValue('full-access')
  await page.getByLabel('Permission mode').selectOption('')
  await send()
  await expect(page.getByText('permission flag: false', { exact: true })).toHaveCount(2)
})

test('Antigravity models, effort, mode, tools, session permission, quotas, and fork', async ({ page }) => {
  await page.goto(`/?token=${token}`)
  await openNewSession(page)
  await page.getByRole('radio', { name: 'Antigravity', exact: true }).click()
  await page.getByLabel('Working directory').fill('/tmp')
  await page.getByRole('button', { name: 'New session', exact: true }).click()
  await expect(page.getByLabel('Message', { exact: true })).toBeVisible()

  // Model, reasoning effort, and permission mode controls
  await showSessionDetails(page)
  await expect(page.getByLabel('Permission mode')).toBeVisible()
  await page.getByLabel('Permission mode').selectOption('accept-edits')
  await page.getByRole('button', { name: 'Model: Default model' }).click()
  await page.getByRole('radio', { name: /^Gemini Carbon/ }).click()
  await page.getByRole('button', { name: 'Model: Gemini Carbon' }).click()
  await page.getByRole('radio', { name: 'medium', exact: true }).click()

  const send = async (text: string) => {
    await page.getByLabel('Message', { exact: true }).fill(text)
    await page.getByRole('button', { name: 'Send', exact: true }).click()
  }

  // Streaming thought, file change tool diff, and assistant reply
  await send('tools')
  await expect(page.getByText('echo: tools', { exact: true })).toBeVisible()
  await expect(page.locator('.chat-meta .status')).toHaveText('idle')

  // Interactive permission approval for session: second request auto-approves
  await send('permission')
  await page.locator('.chat .request').getByRole('button', { name: /^Allow (\S+ )?for session$/ }).click()
  await expect(page.locator('.item.assistant').getByText('approved', { exact: true })).toBeVisible()

  await send('permission')
  await expect(page.locator('.chat .request')).toHaveCount(0)
  await expect(page.locator('.item.assistant').filter({ hasText: 'approved' })).toHaveCount(2)

  // Refresh Antigravity subscription quotas and verify Accounts & Quotas view
  const quotaRes = await page.request.post('/api/quotas/antigravity/refresh', { headers })
  expect(quotaRes.ok()).toBe(true)
  await showAccounts(page)
  const accountsDialog = page.getByRole('dialog', { name: 'Accounts & quotas', exact: true })
  await expect(accountsDialog).toContainText('Antigravity')
  await expect(accountsDialog).toContainText('Signed in with the CLI login')
  await page.keyboard.press('Escape')

  // Reload and fork conversation natively via session/fork
  await page.reload()
  await expect(page.getByText('echo: tools', { exact: true })).toBeVisible()
  await showSessionDetails(page)
  const previous = page.url()
  await page.getByRole('button', { name: 'Fork', exact: true }).click()
  await page.getByRole('button', { name: 'Create fork', exact: true }).click()
  await expect(page).not.toHaveURL(previous)
  await expect(page.getByRole('heading', { name: 'tools (fork)', exact: true })).toBeVisible()
  await expect(page.getByText('echo: tools', { exact: true })).toBeVisible()
  await send('branched')
  await expect(page.getByText('echo: branched', { exact: true })).toBeVisible()
})

test('Antigravity interrupt and resume in a worktree', async ({ page }, info) => {
  const repo = realpathSync(mkdtempSync(path.join(tmpdir(), 'gc-agy-')))
  const env = { ...process.env, GIT_AUTHOR_NAME: 'test', GIT_AUTHOR_EMAIL: 'test@test', GIT_COMMITTER_NAME: 'test', GIT_COMMITTER_EMAIL: 'test@test' }
  execFileSync('git', ['init', '-q', '-b', 'main'], { cwd: repo, env })
  writeFileSync(path.join(repo, 'test.txt'), 'original\n')
  execFileSync('git', ['add', '.'], { cwd: repo, env })
  execFileSync('git', ['commit', '-qm', 'init'], { cwd: repo, env })

  const res = await page.request.post('/api/worktrees', { headers, data: { agent: 'antigravity', cwd: repo, branch: `agy-${info.project.name}` } })
  expect(res.ok()).toBe(true)
  const session = await res.json()
  await page.goto(`/s/${session.id}?token=${token}`)

  await page.getByLabel('Message', { exact: true }).fill('slow')
  await page.getByRole('button', { name: 'Send', exact: true }).click()
  await expect(page.getByRole('button', { name: 'Stop', exact: true })).toBeVisible()
  await expect(page.getByPlaceholder('Wait for the turn to finish…')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Steer', exact: true })).toHaveCount(0)
  await page.getByRole('button', { name: 'Stop', exact: true }).click()
  await expect(page.locator('.chat-meta .status')).toHaveText('idle')

  await page.getByLabel('Message', { exact: true }).fill('continue')
  await page.getByRole('button', { name: 'Send', exact: true }).click()
  await expect(page.getByText('echo: continue', { exact: true })).toBeVisible()
  await expect(page.locator('.chat-meta .status')).toHaveText('idle')
})

test('CLI environment variables configured in Settings pass plain and write-only secret values to spawned CLI', async ({ page, isMobile }) => {
  test.skip(isMobile, 'The setting is global to the shared test server.')
  const plainKey = 'GC_E2E_PROXY'
  const secretKey = 'GC_E2E_SECRET'
  try {
    await page.goto(`/?token=${token}`)
    const settings = await openSettingsCategory(page, 'Agents & models')
    const region = settings.getByRole('region', { name: 'CLI environment variables' })
    await region.getByRole('radio', { name: /^Antigravity/ }).click()

    await region.getByRole('button', { name: 'Add variable' }).click()
    await region.getByLabel('Variable name').first().fill(plainKey)
    await region.getByLabel('Variable value').first().fill('http://127.0.0.1:8118')

    await region.getByRole('button', { name: 'Add variable' }).click()
    await region.getByLabel('Variable name').nth(1).fill(secretKey)
    await region.getByRole('checkbox', { name: 'Secret' }).nth(1).click()
    await region.getByLabel('Variable value').nth(1).fill('tok_live_e2e_999')

    await region.getByRole('button', { name: 'Save Antigravity environment' }).click()
    await expect(region.getByRole('status')).toHaveText('Antigravity environment saved')
    await expect(region.getByText(/Saved secret/)).toBeVisible()
    await settings.getByRole('button', { name: 'Close', exact: true }).click()

    // Reloading the app keeps plain values visible and keeps secrets write-only.
    await page.reload()
    const reloadedSettings = await openSettingsCategory(page, 'Agents & models')
    const reloadedRegion = reloadedSettings.getByRole('region', { name: 'CLI environment variables' })
    await reloadedRegion.getByRole('radio', { name: /^Antigravity/ }).click()
    await expect(reloadedRegion.getByLabel('Variable value')).toHaveValue('http://127.0.0.1:8118')
    await expect(reloadedRegion.getByText(/Saved secret/)).toBeVisible()
    await reloadedSettings.getByRole('button', { name: 'Close', exact: true }).click()

    await openNewSession(page)
    await page.getByRole('radio', { name: 'Antigravity', exact: true }).click()
    await page.getByLabel('Working directory').fill('/tmp')
    await page.getByRole('button', { name: 'New session', exact: true }).click()

    await page.getByLabel('Message', { exact: true }).fill(`env:${plainKey}`)
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await expect(page.getByText(`env:${plainKey}=http://127.0.0.1:8118`, { exact: true })).toBeVisible()

    await page.getByLabel('Message', { exact: true }).fill(`env:${secretKey}`)
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await expect(page.getByText(`env:${secretKey}=tok_live_e2e_999`, { exact: true })).toBeVisible()
  } finally {
    await page.request.put('/api/settings/cli-env/antigravity', {
      headers,
      data: { variables: [] },
    })
  }
})
