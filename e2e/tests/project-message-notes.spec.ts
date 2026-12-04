import { expect, test as base } from '@playwright/test'
import { mkdir } from 'node:fs/promises'
import { token } from '../playwright.config'
import { showPane } from './pane'

const test = base.extend<{ start: () => Promise<string> }>({
  start: async ({ request }, use, info) => {
    const project = info.outputPath('message-notes')
    await mkdir(project, { recursive: true })
    const headers = { Authorization: `Bearer ${token}` }
    const sessions: string[] = []
    await use(async () => {
      const response = await request.post('/api/sessions', { headers, data: { agent: 'native', cwd: project } })
      expect(response.ok()).toBe(true)
      const { id } = await response.json() as { id: string }
      sessions.push(id)
      return id
    })

    // The server is shared by every spec, even though browser contexts are isolated.
    for (const id of sessions) {
      await expect.poll(async () => (await request.delete(`/api/sessions/${id}`, { headers })).status(), {
        message: `Delete test session ${id} once its turn settles`,
      }).toBe(204)
    }
    const folder = encodeURIComponent(project)
    const notes = await request.get(`/api/project-knowledge?folder=${folder}`, { headers })
    expect(notes.ok()).toBe(true)
    const { entries } = await notes.json() as { entries: { id: string; revision: number }[] }
    for (const { id, revision } of entries) {
      const deleted = await request.delete(`/api/project-knowledge/${id}?folder=${folder}&revision=${revision}`, { headers })
      expect(deleted.status()).toBe(204)
    }
  },
})

test('saves a project note from a message and returns to the exact older reply', async ({ page, start }) => {
  const source = await start()
  const other = await start()
  await page.goto(`/s/${source}?token=${token}`)
  const send = async (message: string) => {
    await page.getByLabel('Message', { exact: true }).fill(message)
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    const reply = page.locator('.row-assistant_message').filter({ hasText: `native: ${message}` })
    await expect(reply).toBeVisible()
    return reply
  }
  const reply = await send('Message that becomes a project note')
  await reply.getByRole('button', { name: 'Reply actions' }).click()
  await reply.getByRole('button', { name: 'Save as note', exact: true }).click({ timeout: 3_000 })
  const knowledge = page.getByRole('dialog', { name: 'Project knowledge' })
  await expect(knowledge.getByRole('heading', { name: 'native: Message that becomes a project note' })).toBeVisible()
  await expect(knowledge.getByRole('button', { name: 'From chat', exact: true })).toBeVisible()
  await knowledge.getByRole('button', { name: 'Close', exact: true }).click()
  await send('Later reply for history pagination')

  // Use a small real history page so the source reply needs at least one older page.
  const history = new RegExp(`/api/sessions/${source}/events\\?limit=200`)
  await page.route(history, async (route) => {
    const url = new URL(route.request().url())
    url.searchParams.set('limit', '2')
    await route.continue({ url: url.toString() })
  })
  await page.goto(`/s/${other}?token=${token}`)
  await showPane(page, 'Sessions')
  await page.getByRole('button', { name: 'Project knowledge', exact: true }).click()
  await knowledge.getByRole('button', { name: 'native: Message that becomes a project note', exact: true }).click()
  await knowledge.getByRole('button', { name: 'Edit entry', exact: true }).click()
  await knowledge.getByRole('textbox', { name: 'Title', exact: true }).fill('Saved decision')
  await knowledge.getByRole('button', { name: 'Save entry', exact: true }).click()
  const older = page.waitForResponse((response) => {
    const url = new URL(response.url())
    return url.pathname === `/api/sessions/${source}/events` && url.searchParams.has('before')
  })
  await knowledge.getByRole('button', { name: 'From chat', exact: true }).click()
  await older
  await expect(page).toHaveURL(new RegExp(`/s/${source}(?:\\?|$)`))
  await expect(reply).toBeFocused()
  await expect(reply).toBeInViewport()
})
