import { expect, test } from '@playwright/test'
import { mkdtempSync, realpathSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'
import { showPane, openSettingsCategory } from './pane'

test('Native settings apply personal and project MCP servers to existing sessions', async ({ page }, info) => {
  const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-mcp-project-')))
  const another = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-mcp-other-')))
  const personal = `shared_${info.project.name}`
  const project = `scoped_${info.project.name}`
  const headers = { Authorization: `Bearer ${token}` }
  const stdio = path.resolve('fixtures/native-mcp-stdio.mjs')
  const port = (Number(process.env.E2E_PORT) || 7788) + 1
  let sessionId = ''
  try {
    const create = async (folder: string) => {
      const response = await page.request.post('/api/sessions', { headers, data: { agent: 'native', cwd: folder, model: 'openrouter:test/native' } })
      expect(response.ok()).toBe(true)
      return (await response.json()).id as string
    }
    sessionId = await create(cwd)
    const anotherId = await create(another)
    const open = (id: string) => page.goto(`/s/${id}?token=${token}`)
    await open(sessionId)
    const send = async (text: string) => {
      await page.getByLabel('Message', { exact: true }).fill(text)
      await page.getByRole('button', { name: 'Send', exact: true }).click()
    }
    await send('native list mcp before setup')
    await expect(page.getByText(/^native list mcp before setup:/)).toBeVisible()
    const settings = page.getByRole('dialog', { name: 'Settings' })
    const openMCP = async () => {
      await showPane(page, 'Sessions')
      await openSettingsCategory(page, 'Integrations & permissions')
      await settings.getByRole('button', { name: 'MCP servers' }).click()
    }
    const closeMCP = async () => {
      await settings.getByRole('button', { name: 'Close', exact: true }).click()
      await showPane(page, 'Chat')
    }
    const form = settings.getByRole('form', { name: 'MCP server' })
    await openMCP()
    await settings.getByRole('button', { name: 'Add MCP server' }).click()
    await form.getByLabel('Server name').fill(project)
    await form.getByLabel('Scope').selectOption('project')
    await form.getByRole('textbox', { name: 'Command', exact: true }).fill('node')
    await form.getByLabel('Arguments, one per line').fill(`${stdio}\nfirst value`)
    await form.getByRole('button', { name: 'Save server' }).click()
    const projectRow = settings.getByRole('group', { name: `${project}, project` })
    await expect(projectRow).toBeVisible()
    await settings.getByRole('button', { name: 'Add MCP server' }).click()
    await form.getByLabel('Server name').fill(personal)
    await form.getByLabel('Transport').selectOption('remote')
    await form.getByLabel('Server URL').fill(`http://127.0.0.1:${port}/fake-mcp`)
    await form.getByRole('button', { name: 'Save server' }).click()
    await expect(settings.getByRole('group', { name: `${personal}, personal` })).toBeVisible()
    await closeMCP()
    await send('native list mcp with settings')
    const list = page.getByText(/^native list mcp with settings:/)
    await expect(list).toContainText(`mcp_${project}_lookup`)
    await expect(list).toContainText(`mcp_${personal}_lookup`)
    await send(`native lookup mcp mcp_${project}_lookup`)
    await page.locator('.chat .request.permission').getByRole('button', { name: /^Allow (\S+ )?for session$/ }).click()
    await expect(page.getByText('MCP returned first value', { exact: true })).toBeVisible()
    await openMCP()
    await projectRow.getByRole('button', { name: 'Edit' }).click()
    await form.getByLabel('Arguments, one per line').fill(`${stdio}\nsecond value`)
    await form.getByRole('button', { name: 'Save server' }).click()
    await expect(form).toHaveCount(0)
    await closeMCP()
    await send(`native lookup mcp mcp_${project}_lookup`)
    const newApproval = page.locator('.chat .request.permission').getByRole('button', { name: 'Allow', exact: true }).filter({ visible: true })
    await newApproval.and(page.locator('button:enabled')).click()
    await expect(page.getByText('MCP returned second value', { exact: true })).toBeVisible()
    await open(anotherId)
    await send('native list mcp other project')
    const other = page.getByText(/^native list mcp other project:/)
    await expect(other).toContainText(`mcp_${personal}_lookup`)
    await expect(other).not.toContainText(`mcp_${project}_lookup`)
    await open(sessionId)
    await openMCP()
    await projectRow.getByRole('button', { name: 'Disable' }).click()
    await expect(projectRow.getByRole('button', { name: 'Enable', exact: true })).toBeVisible()
    await closeMCP()
    await send('native list mcp disabled settings')
    const disabled = page.getByText(/^native list mcp disabled settings:/)
    await expect(disabled).toContainText(`mcp_${personal}_lookup`)
    await expect(disabled).not.toContainText(`mcp_${project}_lookup`)
  } finally {
    await page.request.delete(`/api/native/mcp/personal/${personal}`, { headers })
    if (sessionId) await page.request.delete(`/api/native/mcp/project/${project}?session=${sessionId}`, { headers })
    rmSync(cwd, { recursive: true, force: true })
    rmSync(another, { recursive: true, force: true })
  }
})
