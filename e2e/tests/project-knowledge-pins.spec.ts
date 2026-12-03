import { expect, test } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { mkdir } from 'node:fs/promises'
import { token } from '../playwright.config'
import { showPane } from './pane'

test('a project note is live context for the pinned Native session only', async ({ page }, info) => {
  const folder = info.outputPath('pinned-project')
  await mkdir(folder, { recursive: true })
  execFileSync('git', ['init', '-q', '-b', 'main'], { cwd: folder })
  const headers = { Authorization: `Bearer ${token}` }
  const start = async () => {
    const response = await page.request.post('/api/sessions', {
      headers, data: { agent: 'native', cwd: folder, model: 'openrouter:test/native' },
    })
    expect(response.ok()).toBe(true)
    return (await response.json()).id as string
  }
  const pinned = await start()
  const other = await start()
  const openSession = async (id: string) => {
    await page.goto(`/s/${id}?token=${token}`)
    await showPane(page, 'Chat')
    await expect(page.getByLabel('Message', { exact: true })).toBeVisible()
  }
  const knowledge = page.getByRole('dialog', { name: 'Project knowledge' })
  const openKnowledge = async () => {
    await showPane(page, 'Sessions')
    await page.getByRole('button', { name: 'Project knowledge', exact: true }).click()
    await expect(knowledge).toBeVisible()
  }
  const closeKnowledge = async () => {
    await knowledge.getByRole('button', { name: 'Close', exact: true }).click()
    await showPane(page, 'Chat')
  }
  const send = async (reply: string) => {
    await page.getByLabel('Message', { exact: true }).fill('native project pin probe')
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await expect(page.getByText(reply, { exact: true })).toBeVisible()
  }

  await openSession(pinned)
  await openKnowledge()
  await knowledge.getByRole('button', { name: 'Add entry' }).click()
  await knowledge.getByLabel('Title', { exact: true }).fill('Pinned decision')
  await knowledge.getByRole('textbox', { name: 'Markdown', exact: true }).fill('first revision of the pin')
  await knowledge.getByRole('button', { name: 'Save entry' }).click()
  await knowledge.getByRole('button', { name: 'Pin to session' }).click({ timeout: 3000 })
  await expect(knowledge.getByText('In session context', { exact: true })).toBeVisible()
  await closeKnowledge()
  await send('Pin context: first revision')

  await openSession(other)
  await send('Pin context: absent')
  await openKnowledge()
  await knowledge.getByRole('button', { name: 'Pinned decision', exact: true }).click()
  await expect(knowledge.getByRole('button', { name: 'Pin to session' })).toBeVisible()
  await knowledge.getByRole('button', { name: 'Edit entry' }).click()
  await knowledge.getByRole('textbox', { name: 'Markdown', exact: true }).fill('updated revision of the pin')
  await knowledge.getByRole('button', { name: 'Save entry' }).click()
  await expect(knowledge.getByText('updated revision of the pin', { exact: true })).toBeVisible()
  await closeKnowledge()

  await openSession(pinned)
  await send('Pin context: updated revision')
  await openKnowledge()
  await knowledge.getByRole('button', { name: 'Pinned decision', exact: true }).click()
  await knowledge.getByRole('button', { name: 'Unpin from session' }).click()
  await expect(knowledge.getByText('In session context', { exact: true })).toHaveCount(0)
  await closeKnowledge()
  await send('Pin context: absent')
})
