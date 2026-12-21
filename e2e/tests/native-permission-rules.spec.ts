import { expect, test } from '@playwright/test'
import { access, mkdir, mkdtemp, readFile, realpath, rm, writeFile } from 'node:fs/promises'
import { execFileSync } from 'node:child_process'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'
import { showPane, openSettingsCategory } from './pane'

test('Native permission rules block writes in the selected project and can be removed', async ({ page }) => {
  const cwd = await realpath(await mkdtemp(path.join(tmpdir(), 'native-rules-')))
  const other = await realpath(await mkdtemp(path.join(tmpdir(), 'native-rules-other-')))
  const headers = { Authorization: `Bearer ${token}` }
  try {
    const create = async (dir: string) => {
      const response = await page.request.post('/api/sessions', {
        headers, data: { agent: 'native', cwd: dir, model: 'openrouter:test/native', permissionMode: 'full-access' },
      })
      expect(response.ok()).toBe(true)
      return (await response.json()).id as string
    }
    const session = await create(cwd)
    await page.goto(`/s/${session}?token=${token}`)
    const settings = page.getByRole('dialog', { name: 'Settings' })
    const openRules = async () => {
      await showPane(page, 'Sessions')
      await openSettingsCategory(page, 'Native agent')
      await settings.getByRole('tab', { name: 'Permissions & Tools' }).click()
      await settings.getByRole('button', { name: 'Native permission rules', exact: true }).click({ timeout: 3_000 })
    }
    const closeRules = async () => {
      await settings.getByRole('button', { name: 'Close', exact: true }).click()
      await showPane(page, 'Chat')
    }
    const send = async () => {
      await page.getByLabel('Message', { exact: true }).fill('native permission')
      await page.getByRole('button', { name: 'Send', exact: true }).click()
    }
    await openRules()
    await settings.getByRole('button', { name: 'Add rule' }).click()
    const form = settings.getByRole('form', { name: 'Permission rule' })
    await form.getByLabel('Scope').selectOption('project')
    await form.getByLabel('Tool').fill('write')
    await form.getByRole('textbox', { name: 'Resource', exact: true }).fill('native-output.txt')
    await form.getByLabel('Effect').selectOption('deny')
    await form.getByRole('button', { name: 'Save rule' }).click()
    await expect(settings.getByText('native-output.txt', { exact: true })).toBeVisible()
    await closeRules()
    await send()
    await expect(page.getByText('native: native permission', { exact: true })).toBeVisible()
    await expect(access(path.join(cwd, 'native-output.txt'))).rejects.toMatchObject({ code: 'ENOENT' })

    await page.goto(`/s/${await create(other)}?token=${token}`)
    await send()
    await expect(page.getByText('native: native permission', { exact: true })).toBeVisible()
    await expect(access(path.join(other, 'native-output.txt'))).resolves.toBeUndefined()

    await page.goto(`/s/${session}?token=${token}`)
    await openRules()
    await settings.getByRole('button', { name: 'Remove rule' }).click()
    await expect(settings.getByText('native-output.txt', { exact: true })).toHaveCount(0)
    await closeRules()
    await send()
    await expect(page.getByText('native: native permission', { exact: true })).toHaveCount(2)
    await expect(access(path.join(cwd, 'native-output.txt'))).resolves.toBeUndefined()
  } finally {
    await rm(cwd, { recursive: true, force: true })
    await rm(other, { recursive: true, force: true })
  }
})

test('Native imports reviewed repository rules into linked worktrees', async ({ page }, info) => {
  const project = await realpath(await mkdtemp(path.join(tmpdir(), 'native-rule-file-')))
  const checkout = info.outputPath('linked')
  const git = (...args: string[]) => execFileSync('git', args, { cwd: project, encoding: 'utf8' })
  try {
    git('init', '-q', '-b', 'main')
    git('-c', 'user.name=Test', '-c', 'user.email=test@example.test', 'commit', '--allow-empty', '-qm', 'base')
    git('worktree', 'add', '--detach', checkout)
    const cwd = path.join(checkout, 'pkg')
    await mkdir(cwd)
    const config = path.join(project, 'opencode.jsonc')
    const writeRule = (effect: string) => writeFile(config,
      `{\n // Shared repository policy\n "permissions":[{"action":"edit","resource":"pkg/native-output.txt","effect":"${effect}",},],\n}`)
    await writeRule('deny')
    const response = await page.request.post('/api/sessions', {
      headers: { Authorization: `Bearer ${token}` },
      data: { agent: 'native', cwd, model: 'openrouter:test/native', permissionMode: 'full-access' },
    })
    expect(response.ok()).toBe(true)
    const session = await response.json()
    await page.goto(`/s/${session.id}?token=${token}`)
    const output = path.join(cwd, 'native-output.txt')
    const send = async (count: number) => {
      await showPane(page, 'Chat')
      await page.getByLabel('Message', { exact: true }).fill('native permission')
      await page.getByRole('button', { name: 'Send', exact: true }).click()
      await expect(page.getByText('native: native permission', { exact: true })).toHaveCount(count)
    }
    await send(1)
    await rm(output)
    await showPane(page, 'Sessions')
    await openSettingsCategory(page, 'Native agent')
    const settings = page.getByRole('dialog', { name: 'Settings' })
    await settings.getByRole('tab', { name: 'Permissions & Tools' }).click()
    await settings.getByRole('button', { name: 'Native permission rules', exact: true }).click()
    const review = settings.getByRole('button', { name: 'Review repository rules' })
    const apply = settings.getByRole('button', { name: 'Apply repository rules' })
    await review.click({ timeout: 3_000 })
    await expect(settings.getByRole('group', { name: 'Repository rules preview' })).toContainText('native-output.txt')
    await writeRule('allow')
    await apply.click()
    await expect(settings.getByRole('alert')).toContainText('repository permission file changed')
    await writeRule('deny')
    await review.click()
    await apply.click()
    await expect(settings.getByText('Repository rules applied', { exact: true })).toBeVisible()
    const download = page.waitForEvent('download')
    await settings.getByRole('button', { name: 'Export project rules' }).click()
    const exported = await download
    expect(exported.suggestedFilename()).toBe('native-permissions.json')
    expect(JSON.parse(await readFile(await exported.path(), 'utf8')).rules).toContainEqual({
      tool: 'write', resource: 'pkg/native-output.txt', effect: 'deny', literal: false,
    })
    await settings.getByRole('button', { name: 'Close', exact: true }).click()
    await writeRule('allow')
    await send(2)
    await expect(access(output)).rejects.toMatchObject({ code: 'ENOENT' })
  } finally {
    await rm(project, { recursive: true, force: true })
  }
})
