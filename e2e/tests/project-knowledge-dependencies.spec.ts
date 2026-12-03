import { expect, test } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { mkdir } from 'node:fs/promises'
import { token } from '../playwright.config'
import { showPane } from './pane'

test('a project plan groups tasks and completion unlocks its dependent todo', async ({ page }, info) => {
  const cwd = info.outputPath('project')
  await mkdir(cwd, { recursive: true })
  execFileSync('git', ['init', '-q', '-b', 'main'], { cwd })
  const created = await page.request.post('/api/sessions', {
    headers: { Authorization: `Bearer ${token}` }, data: { agent: 'native', cwd },
  })
  expect(created.ok()).toBe(true)
  const session = await created.json()
  await page.goto(`/s/${session.id}?token=${token}`)
  await showPane(page, 'Sessions')
  await page.getByRole('button', { name: 'Project knowledge', exact: true }).click()
  const knowledge = page.getByRole('dialog', { name: 'Project knowledge' })
  const add = async (tab: string, title: string, prepare?: () => Promise<void>) => {
    await knowledge.getByRole('tab', { name: tab, exact: true }).click()
    await knowledge.getByRole('button', { name: 'Add entry' }).click()
    await knowledge.getByRole('textbox', { name: 'Title', exact: true }).fill(title)
    if (prepare) await prepare()
    await knowledge.getByRole('button', { name: 'Save entry' }).click()
    await expect(knowledge.getByRole('button', { name: title, exact: true })).toBeVisible()
  }
  await add('Plans', 'Release')
  const plan = knowledge.getByRole('combobox', { name: 'Plan', exact: true })
  const linkRelease = async () => { await plan.selectOption({ label: 'Release' }) }
  await add('Notes', 'Release decision', linkRelease)
  await add('Todos', 'Build artifacts', linkRelease)
  await add('Todos', 'Publish artifacts', async () => {
    await linkRelease()
    await knowledge.getByRole('checkbox', { name: 'Depends on Build artifacts', exact: true }).check()
  })
  await expect(knowledge.getByText('Waiting for Build artifacts', { exact: true })).toBeVisible()
  const ready = knowledge.getByRole('checkbox', { name: 'Ready only' })
  await ready.check()
  await expect(knowledge.getByRole('button', { name: 'Publish artifacts', exact: true })).toHaveCount(0)
  await knowledge.getByRole('checkbox', { name: 'Complete Build artifacts', exact: true }).check()
  await expect(knowledge.getByRole('button', { name: 'Publish artifacts', exact: true })).toBeVisible()
  await expect(knowledge.getByText('Waiting for Build artifacts', { exact: true })).toHaveCount(0)

  await knowledge.getByRole('tab', { name: 'Plans', exact: true }).click()
  await knowledge.getByRole('button', { name: 'Release', exact: true }).click()
  const linked = knowledge.getByRole('list', { name: 'Todos in this plan' })
  await expect(linked.getByRole('checkbox', { name: 'Complete Build artifacts', exact: true })).toBeChecked()
  await expect(linked.getByRole('button', { name: 'Publish artifacts', exact: true })).toBeVisible()
  await expect(knowledge.getByRole('list', { name: 'Notes in this plan' })).toContainText('Release decision')
  await knowledge.getByRole('button', { name: 'Close', exact: true }).click()
  await showPane(page, 'Chat')
  await page.getByLabel('Message', { exact: true }).fill('native ready todo probe')
  await page.getByRole('button', { name: 'Send', exact: true }).click()
  await expect(page.getByText('Ready todos: Publish artifacts', { exact: true })).toBeVisible()
})
