import { expect, test } from '@playwright/test'
import { mkdir, writeFile } from 'node:fs/promises'
import { token } from '../playwright.config'

test('opens the tail, loads older messages on demand and keeps the reading position', async ({ page }, info) => {
  const nativeId = `aaaaaaaa-0000-4000-8000-00000000000${info.project.name === 'desktop' ? 3 : 4}`
  const folder = '.data/claude/projects/-tmp'
  await mkdir(folder, { recursive: true })
  const messages = Array.from({ length: 240 }, (_, i) => JSON.stringify({
    sessionId: nativeId, cwd: '/tmp', isSidechain: false, type: 'assistant', uuid: `p${i}`,
    message: { id: `m${i}`, role: 'assistant', content: [{ type: 'text', text: `History message ${String(i).padStart(3, '0')}` }] },
  }))
  const prompt = JSON.stringify({ sessionId: nativeId, cwd: '/tmp', type: 'user', uuid: 'prompt', message: { role: 'user', content: 'Read this long conversation' } })
  await writeFile(`${folder}/${nativeId}.jsonl`, [prompt, ...messages].join('\n') + '\n')
  const headers = { Authorization: `Bearer ${token}` }
  const imported = await page.request.post('/api/history/import', { headers, data: { agent: 'claude', nativeId } })
  expect(imported.ok(), await imported.text()).toBeTruthy()
  const session = await imported.json() as { id: string }
  const requests: string[] = []
  page.on('request', (request) => { if (request.url().includes(`/sessions/${session.id}/events`)) requests.push(request.url()) })
  await page.goto(`/s/${session.id}?token=${token}`)
  await expect(page.getByText('History message 239', { exact: true })).toBeVisible()
  await expect(page.getByText('History message 000', { exact: true })).toHaveCount(0)
  expect(requests.some((url) => url.includes('limit=200'))).toBeTruthy()
  const scroll = page.locator('.chat > .scroll')
  await scroll.evaluate((el) => { el.scrollTop = 250 })
  const anchor = page.locator('[data-row]').filter({ hasText: 'History message 100' })
  const before = await anchor.boundingBox()
  // This position is above the auto-load threshold: the button is also a
  // keyboard-accessible way to request the preceding page.
  await page.getByRole('button', { name: 'Load older messages' }).evaluate((el: HTMLButtonElement) => el.click())
  await expect(page.getByText('History message 000', { exact: true })).toHaveCount(1)
  await expect(page.getByRole('button', { name: 'Load older messages' })).toHaveCount(0)
  const after = await anchor.boundingBox()
  expect(before).not.toBeNull()
  expect(after).not.toBeNull()
  expect(Math.abs(after!.y - before!.y)).toBeLessThan(4)
  expect(requests.some((url) => url.includes('&before='))).toBeTruthy()
  // Reloading starts at the tail again instead of downloading every page.
  await page.reload()
  await expect(page.getByText('History message 239', { exact: true })).toBeVisible()
  await expect(page.getByText('History message 000', { exact: true })).toHaveCount(0)
  await scroll.evaluate((el) => { el.scrollTop = 0 })
  await expect(page.getByText('History message 000', { exact: true })).toHaveCount(1)
})

test('one upward scroll crosses several history pages occupied by the same collapsed tool group', async ({ page }, info) => {
  const nativeId = `aaaaaaaa-0000-4000-8000-00000000000${info.project.name === 'desktop' ? 5 : 6}`
  const folder = '.data/claude/projects/-tmp'
  await mkdir(folder, { recursive: true })
  const base = { sessionId: nativeId, cwd: '/tmp', isSidechain: false }
  const toolCount = 640
  const tools = Array.from({ length: toolCount }, (_, i) => {
    const id = `read-${i}`
    return [
      { ...base, type: 'assistant', uuid: `call-${i}`, message: { id: `msg-${i}`, role: 'assistant', content: [{ type: 'tool_use', id, name: 'Read', input: { file_path: `/tmp/${i}` } }] } },
      { ...base, type: 'user', uuid: `result-${i}`, message: { role: 'user', content: [{ type: 'tool_result', tool_use_id: id, content: 'fixture' }] } },
    ]
  }).flat()
  const prompt = { ...base, type: 'user', uuid: 'prompt', message: { role: 'user', content: 'Read all the fixture files' } }
  const reply = { ...base, type: 'assistant', uuid: 'reply', message: { id: 'last', role: 'assistant', content: [
    { type: 'text', text: Array.from({ length: 60 }, (_, i) => `Summary paragraph ${i + 1}`).join('\n\n') },
  ] } }
  await writeFile(`${folder}/${nativeId}.jsonl`, [prompt, ...tools, reply].map((record) => JSON.stringify(record)).join('\n') + '\n')
  const imported = await page.request.post('/api/history/import', { headers: { Authorization: `Bearer ${token}` }, data: { agent: 'claude', nativeId } })
  expect(imported.ok(), await imported.text()).toBeTruthy()
  const { id } = await imported.json() as { id: string }
  const cursors: string[] = []
  page.on('request', (request) => {
    const url = new URL(request.url())
    const before = url.searchParams.get('before')
    if (url.pathname === `/api/sessions/${id}/events` && before) cursors.push(before)
  })
  await page.goto(`/s/${id}?token=${token}`)
  const group = page.locator('.tool-group-label')
  const first = page.getByRole('list', { name: 'Transcript' }).getByText('Read all the fixture files', { exact: true })
  await expect(group).toHaveText(/^Read \d+ files$/)
  await expect(first).toHaveCount(0)
  expect(cursors).toEqual([])
  await page.locator('.chat > .scroll').evaluate((box) => { box.scrollTop = 0 })
  await expect(first).toBeInViewport()
  await expect(group).toHaveText(`Read ${toolCount} files`)
  await expect(page.locator('details.tool-group')).not.toHaveAttribute('open', '')
  expect(cursors.length).toBeGreaterThan(1)
  expect(new Set(cursors).size).toBe(cursors.length)
})
