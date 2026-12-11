import { expect, test } from '@playwright/test'
import { existsSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'
import { openNewSession, showPane, showSessionDetails, openSettingsCategory } from './pane'

test('a folderless Native chat keeps its files until the last fork is deleted', async ({ page }) => {
  const headers = { Authorization: `Bearer ${token}` }
  const sessionID = () => new URL(page.url()).pathname.split('/').at(-1)!
  await page.goto(`/?token=${token}`)
  await showPane(page, 'Sessions')
  const chats = page.getByRole('region', { name: 'Chats', exact: true })
  await chats.getByRole('button', { name: 'New chat', exact: true }).click()
  const draft = page.getByRole('dialog', { name: 'New chat', exact: true })
  await draft.getByRole('combobox', { name: 'Agent', exact: true }).selectOption('native')
  await draft.getByRole('button', { name: 'Start chat', exact: true }).click()
  const composer = page.getByRole('combobox', { name: 'Message' })
  await expect(composer).toBeVisible()
  const firstID = sessionID()
  const get = async (id: string) => {
    const response = await page.request.get(`/api/sessions/${id}`, { headers })
    expect(response.ok()).toBe(true)
    return response.json()
  }
  const first = await get(firstID)
  expect(first).toMatchObject({ agent: 'native', chatWorkspace: firstID })
  expect(path.basename(path.dirname(first.cwd))).toBe('chats')
  await expect(page.getByRole('button', { name: 'Changes', exact: true })).toHaveCount(0)
  const changes = await page.request.get(`/api/sessions/${firstID}/changes`, { headers })
  expect(changes.status()).toBe(400)
  const note = path.join(first.cwd, 'note.txt')
  writeFileSync(note, 'workspace stays with the chat')

  await composer.fill('standalone chat probe')
  await page.getByRole('button', { name: 'Send', exact: true }).click()
  await expect(page.getByText('native: standalone chat probe', { exact: true })).toBeVisible()
  await page.reload()
  await expect(page.getByText('native: standalone chat probe', { exact: true })).toBeVisible()
  await showSessionDetails(page)
  await page.getByRole('button', { name: 'Fork', exact: true }).click()
  await page.getByRole('button', { name: 'Create fork', exact: true }).click()
  await expect(page).not.toHaveURL(new RegExp(`/s/${firstID}(?:\\?|$)`))
  const secondID = sessionID()
  expect(await get(secondID)).toMatchObject({ chatWorkspace: firstID, cwd: first.cwd, forkOf: firstID })
  expect((await page.request.delete(`/api/sessions/${firstID}`, { headers })).ok()).toBe(true)
  expect(readFileSync(note, 'utf8')).toBe('workspace stays with the chat')
  expect((await page.request.delete(`/api/sessions/${secondID}`, { headers })).ok()).toBe(true)
  expect(existsSync(first.cwd)).toBe(false)
})

test('Native suggests a short title after the first reply', async ({ page }, info) => {
  const headers = { Authorization: `Bearer ${token}` }
  const response = await page.request.post('/api/chats', { headers, data: { agent: 'native' } })
  expect(response.ok()).toBe(true)
  const { id } = await response.json()
  await page.goto(`/s/${id}?token=${token}`)
  await page.getByLabel('Message', { exact: true }).fill(`native title probe ${info.project.name}`)
  await page.getByRole('button', { name: 'Send', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'Workspace title', exact: true })).toBeVisible()
  await page.reload()
  await expect(page.getByRole('heading', { name: 'Workspace title', exact: true })).toBeVisible()
})

test('settings give Chats their own model and reasoning', async ({ page, isMobile }) => {
  test.skip(isMobile, 'The chat defaults are shared by both browser projects')
  const headers = { Authorization: `Bearer ${token}` }
  const original = await page.request.get('/api/settings/chats', { headers })
  const previous = original.ok() ? await original.json() : null
  const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'separate-chat-settings-')))
  let saved = false
  const current = async () => {
    const id = new URL(page.url()).pathname.split('/').at(-1)!
    const result = await page.request.get(`/api/sessions/${id}`, { headers })
    expect(result.ok()).toBe(true)
    return result.json()
  }
  try {
    await page.addInitScript(() => localStorage.setItem('gc.lastModel', JSON.stringify({
      native: { model: 'openrouter:test/native', effort: 'medium' },
    })))
    await page.goto(`/?token=${token}`)
    await openSettingsCategory(page, 'Agents & models')
    const settings = page.getByRole('dialog', { name: 'Settings' })
    const defaults = settings.getByRole('region', { name: 'Chat defaults', exact: true })
    await defaults.getByRole('combobox', { name: 'Agent', exact: true }).selectOption('native')
    await defaults.getByRole('searchbox', { name: 'Search models' }).fill('test/reviewer')
    await expect(defaults.getByRole('combobox', { name: 'Model', exact: true }).getByRole('option')).toHaveCount(2)
    await defaults.getByRole('combobox', { name: 'Model', exact: true }).selectOption('openrouter:test/reviewer')
    await defaults.getByRole('combobox', { name: 'Reasoning effort', exact: true }).selectOption('high')
    await defaults.getByRole('button', { name: 'Save chat defaults' }).click()
    saved = true
    await expect(defaults.getByRole('status')).toHaveText('Chat defaults saved')
    await page.reload()
    await openSettingsCategory(page, 'Agents & models')
    await expect(defaults.getByRole('combobox', { name: 'Model', exact: true })).toHaveValue('openrouter:test/reviewer')
    await expect(defaults.getByRole('combobox', { name: 'Reasoning effort', exact: true })).toHaveValue('high')
    await settings.getByRole('button', { name: 'Close', exact: true }).click()
    await page.getByRole('button', { name: 'New chat', exact: true }).click()
    const draft = page.getByRole('dialog', { name: 'New chat', exact: true })
    await expect(draft.getByRole('combobox', { name: 'Agent', exact: true })).toHaveValue('native')
    await draft.getByRole('button', { name: 'Start chat', exact: true }).click()
    await expect(page.getByRole('combobox', { name: 'Message' })).toBeVisible()
    expect(await current()).toMatchObject({ agent: 'native', model: 'openrouter:test/reviewer', effort: 'high' })

    await openNewSession(page)
    await page.getByRole('radio', { name: 'Native', exact: true }).click()
    await page.getByLabel('Working directory').fill(cwd)
    const chatURL = page.url()
    await page.getByRole('button', { name: 'New session', exact: true }).click()
    await expect(page).not.toHaveURL(chatURL)
    expect(await current()).toMatchObject({ agent: 'native', cwd, model: 'openrouter:test/native', effort: 'medium' })
  } finally {
    rmSync(cwd, { recursive: true, force: true })
    if (saved && previous) await page.request.put('/api/settings/chats', { headers, data: previous, timeout: 2000 })
  }
})

test('new session shortcuts remember the last destination and allow switching before sending', async ({ page }) => {
  const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'new-session-destination-')))
  const created: string[] = []
  page.on('request', (request) => {
    const path = new URL(request.url()).pathname
    if (request.method() === 'POST' && (path === '/api/chats' || path === '/api/sessions')) created.push(path)
  })
  try {
    await page.goto(`/?token=${token}`)
    await expect(page.getByRole('button', { name: 'New session…', exact: true })).toBeVisible()
    await page.keyboard.press('ControlOrMeta+n')
    const draft = page.getByRole('dialog', { name: 'New session', exact: true })
    await expect(draft.getByRole('radio', { name: 'Project', exact: true })).toBeChecked()
    await draft.getByLabel('First message').fill('new draft chat probe')
    await draft.getByRole('radio', { name: 'Chats', exact: true }).click()
    await draft.getByRole('combobox', { name: 'Agent', exact: true }).selectOption('codex')
    await expect(draft.getByLabel('Working directory')).toHaveCount(0)
    await expect(draft.getByLabel('First message')).toHaveValue('new draft chat probe')
    expect(created).toEqual([])
    await draft.getByRole('button', { name: 'Send and start', exact: true }).click()
    await expect(page.getByText('echo: new draft chat probe', { exact: true })).toBeVisible()
    expect(created).toEqual(['/api/chats'])
    const chatID = new URL(page.url()).pathname.split('/').at(-1)
    const chat = await page.request.get(`/api/sessions/${chatID}`)
    expect(chat.ok()).toBe(true)
    expect(await chat.json()).toMatchObject({ agent: 'codex', chatWorkspace: chatID })

    await page.reload()
    await expect(page.getByText('echo: new draft chat probe', { exact: true })).toBeVisible()
    await page.keyboard.press('ControlOrMeta+k')
    const palette = page.getByRole('dialog', { name: 'Go to session or terminal' })
    await palette.getByRole('combobox', { name: 'Go to' }).fill('new session')
    await palette.getByRole('option', { name: 'New session', exact: true }).click()
    await expect(draft.getByRole('radio', { name: 'Chats', exact: true })).toBeChecked()
    await draft.getByRole('radio', { name: 'Project', exact: true }).click()
    await draft.getByRole('radio', { name: 'Native', exact: true }).click()
    await draft.getByLabel('Working directory').fill(cwd)
    await draft.getByLabel('First message').fill('new draft project probe')
    await draft.getByRole('button', { name: 'Send and start', exact: true }).click()
    await expect(page.getByText('native: new draft project probe', { exact: true })).toBeVisible()
    expect(created).toEqual(['/api/chats', '/api/sessions'])

    await page.reload()
    await expect(page.getByText('native: new draft project probe', { exact: true })).toBeVisible()
    await page.keyboard.press('ControlOrMeta+n')
    await expect(draft.getByRole('radio', { name: 'Project', exact: true })).toBeChecked()
    await expect(draft.getByLabel('Working directory')).toHaveValue(cwd)
  } finally {
    rmSync(cwd, { recursive: true, force: true })
  }
})
