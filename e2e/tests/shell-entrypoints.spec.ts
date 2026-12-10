import { expect, test } from '@playwright/test'
import { mkdtempSync, realpathSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'
import { openNewSession, showAccounts, showPane, showTerminals, requestsButton } from './pane'

const headers = { Authorization: `Bearer ${token}` }

test('project creation opens the shared dialog with the folder and agent visible', async ({ page }) => {
  const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'gc-project-entry-')))
  const made = await page.request.post('/api/sessions', { headers, data: { agent: 'claude', cwd } })
  expect(made.ok()).toBe(true)
  await page.goto(`/?token=${token}`)
  await showPane(page, 'Sessions')
  const group = page.getByRole('region', { name: `Project ${path.basename(cwd)}` })
  const create = group.getByRole('button', { name: `New session in ${cwd}` })
  await expect(page.getByLabel('Working directory')).toHaveCount(0)
  const before = await group.boundingBox()
  expect(before).not.toBeNull()
  await create.click()
  const dialog = page.getByRole('dialog', { name: 'New session', exact: true })
  await expect(dialog.getByLabel('Working directory')).toHaveValue(cwd)
  await expect(dialog.getByRole('radio', { name: 'Claude', exact: true })).toBeChecked()
  expect(await group.boundingBox()).toEqual(before)
  await dialog.getByRole('button', { name: 'Cancel' }).click()
  await expect(create).toBeFocused()
  await expect(group.locator('button.session')).toHaveCount(1)
})

test('Requests opens from Terminal and closes back to Terminal', async ({ page }, info) => {
  const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'gc-requests-entry-')))
  const made = await page.request.post('/api/sessions', { headers, data: { agent: 'claude', cwd } })
  expect(made.ok()).toBe(true)
  const { id } = await made.json() as { id: string }
  const text = `please permission shell entry ${info.project.name}`
  const sent = await page.request.post(`/api/sessions/${id}/messages`, { headers, data: { text } })
  expect(sent.ok()).toBe(true)
  try {
    await page.goto(`/?token=${token}`)
    await showTerminals(page)
    const terminal = page.getByRole('main', { name: 'Terminal' })
    const requests = requestsButton(page)
    await expect(requests).toBeVisible()
    await requests.click()
    const dialog = page.getByRole('dialog', { name: 'Requests', exact: true })
    await expect(dialog.locator('.tray-row').filter({ hasText: text })).toBeVisible()
    await page.keyboard.press('Escape')
    await expect(terminal).toBeVisible()
    await expect(requests).toBeFocused()
    await requests.click()
    await dialog.locator('.tray-row').filter({ hasText: text }).click()
    await expect(page.getByLabel('Message', { exact: true })).toBeVisible()
    await expect(page).toHaveURL(new RegExp(`/s/${id}`))
    await page.goBack()
    await expect(terminal).toBeVisible()
  } finally {
    await page.request.post(`/api/sessions/${id}/interrupt`, { headers })
  }
})

test('project actions open knowledge for the selected group without switching chats', async ({ page }) => {
  const folders = ['gc-knowledge-active-', 'gc-knowledge-other-'].map((name) => realpathSync(mkdtempSync(path.join(tmpdir(), name))))
  const ids: string[] = []
  for (const cwd of folders) {
    const made = await page.request.post('/api/sessions', { headers, data: { agent: 'claude', cwd } })
    expect(made.ok()).toBe(true)
    ids.push((await made.json()).id)
  }
  await page.goto(`/s/${ids[0]}?token=${token}`)
  await showPane(page, 'Sessions')
  const other = page.getByRole('button', { name: `Project actions for ${folders[1]}`, exact: true })
  await other.click()
  await page.getByRole('button', { name: 'Project knowledge', exact: true }).click()
  const knowledge = page.getByRole('dialog', { name: 'Project knowledge' })
  await expect(knowledge.getByLabel('Knowledge project folder')).toHaveValue(folders[1]!)
  await knowledge.getByRole('button', { name: 'Close' }).click()
  await expect(other).toBeFocused()
  await expect(page.locator(`button.session[data-session="${ids[0]}"]`)).toHaveAttribute('aria-current', 'true')
})

test('agent choices flag current quota limits and ignore expired windows', async ({ page }) => {
  await page.route('**/api/quotas', (route) => route.fulfill({ json: [
    { agent: 'claude', reached: true, windows: [{ name: 'five_hour', usedPct: 100, resetsAt: new Date(Date.now() + 3600_000).toISOString() }] },
    { agent: 'codex', reached: true, windows: [{ name: 'primary', usedPct: 100, resetsAt: new Date(Date.now() - 3600_000).toISOString() }] },
  ] }))
  await page.goto(`/?token=${token}`)
  await openNewSession(page)
  const dialog = page.getByRole('dialog', { name: 'New session' })
  await expect(dialog.getByText('Claude usage limit reached', { exact: false })).toBeVisible()
  await expect(dialog.getByText('Codex usage limit reached', { exact: false })).toHaveCount(0)
  const claude = dialog.getByRole('radio', { name: 'Claude', exact: true })
  await expect(claude).toBeEnabled()
  await expect(claude).toHaveAccessibleDescription(/usage limit reached/)
})

test('an agent can report its limit without usage windows', async ({ page }) => {
  await page.route('**/api/quotas', (route) => route.fulfill({ json: [
    { agent: 'codex', reached: true, windows: null },
  ] }))
  await page.goto(`/?token=${token}`)
  await openNewSession(page)
  const dialog = page.getByRole('dialog', { name: 'New session' })
  await expect(dialog.getByRole('radio', { name: 'Codex', exact: true }))
    .toHaveAccessibleDescription('Codex usage limit reached', { timeout: 3_000 })
  await dialog.getByRole('button', { name: 'Cancel' }).click()
  const accounts = await showAccounts(page)
  await expect(accounts.getByText('awaiting update')).toBeVisible()
})

test('project knowledge stays reachable when the last session is archived', async ({ page }) => {
  const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'gc-archived-knowledge-')))
  const made = await page.request.post('/api/sessions', { headers, data: { agent: 'claude', cwd } })
  expect(made.ok()).toBe(true)
  const { id } = await made.json()
  expect((await page.request.post(`/api/sessions/${id}/archive`, { headers })).ok()).toBe(true)
  await page.goto(`/s/${id}?token=${token}`)
  await showPane(page, 'Sessions')
  const row = page.locator(`.archived-list button[data-session="${id}"]`)
  const trigger = row.locator('..').getByRole('button', { name: /^Actions for / })
  await trigger.click()
  await page.getByRole('menuitem', { name: 'Project knowledge', exact: true }).click({ timeout: 3_000 })
  const dialog = page.getByRole('dialog', { name: 'Project knowledge', exact: true })
  await expect(dialog.getByLabel('Knowledge project folder')).toHaveValue(cwd)
  await dialog.getByRole('button', { name: 'Close' }).click()
  await expect(trigger).toBeFocused()
})

test('Needs attention opens the global queue without replacing an open session panel', async ({ page, isMobile }) => {
  test.skip(isMobile, 'the desktop has a separate Needs attention button')
  const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'gc-global-attention-')))
  const make = () => page.request.post('/api/sessions', { headers, data: { agent: 'claude', cwd } }).then((r) => r.json())
  const active = await make()
  const waiting = await make()
  const text = 'please permission global attention panel'
  const sent = await page.request.post(`/api/sessions/${waiting.id}/messages`, { headers, data: { text } })
  expect(sent.ok()).toBe(true)
  try {
    await page.setViewportSize({ width: 1024, height: 768 })
    await page.goto(`/s/${active.id}?token=${token}`)
    const changes = page.getByRole('toolbar', { name: 'Dock' }).getByRole('button', { name: 'Changes' })
    await changes.click()
    await page.getByRole('button', { name: /^Needs attention/ }).click()
    const dialog = page.getByRole('dialog', { name: 'Requests', exact: true })
    await expect(dialog.locator('.tray-row').filter({ hasText: text })).toBeVisible()
    await dialog.getByRole('button', { name: 'Close requests' }).click()
    await expect(changes).toHaveAttribute('aria-pressed', 'true')
    await expect(page.getByRole('region', { name: 'Changes' })).toBeVisible()
    await expect(page.locator('.layout').getByRole('complementary', { name: 'Sessions' })).toBeVisible()
    await expect(page).toHaveURL(new RegExp(`/s/${active.id}`))
  } finally {
    await page.request.post(`/api/sessions/${waiting.id}/interrupt`, { headers })
  }
})
