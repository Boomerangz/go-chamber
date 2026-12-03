import { expect, test } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { mkdir } from 'node:fs/promises'
import path from 'node:path'
import { token } from '../playwright.config'
import { showPane } from './pane'

test('project knowledge persists notes, todos and plans and launches a plan in a worktree', async ({ page }, info) => {
  const project = info.outputPath('knowledge-project')
  await mkdir(project, { recursive: true })
  const git = (...args: string[]) => execFileSync('git', args, { cwd: project, encoding: 'utf8' })
  git('init', '-q', '-b', 'main')
  git('-c', 'user.name=Test', '-c', 'user.email=test@example.test', 'commit', '--allow-empty', '-qm', 'base')
  const headers = { Authorization: `Bearer ${token}` }
  const response = await page.request.post('/api/sessions', { headers, data: { agent: 'native', cwd: project } })
  expect(response.ok()).toBe(true)
  const session = await response.json()
  await page.goto(`/s/${session.id}?token=${token}`)
  const knowledge = page.getByRole('dialog', { name: 'Project knowledge' })
  const open = async () => {
    await showPane(page, 'Sessions')
    await page.getByRole('button', { name: 'Project knowledge', exact: true }).click({ timeout: 3_000 })
    await expect(knowledge).toBeVisible()
  }
  const add = async (tab: string, title: string, body?: string) => {
    await knowledge.getByRole('tab', { name: tab, exact: true }).click()
    await knowledge.getByRole('button', { name: 'Add entry' }).click()
    await knowledge.getByRole('textbox', { name: 'Title', exact: true }).fill(title)
    if (body) await knowledge.getByRole('textbox', { name: 'Markdown', exact: true }).fill(body)
    await knowledge.getByRole('button', { name: 'Save entry' }).click()
    await expect(knowledge.getByRole('button', { name: title, exact: true })).toBeVisible()
  }
  await open()
  await add('Notes', 'Testing decision', '**SQLite** with WAL.')
  await add('Todos', 'Check migration')
  await knowledge.getByRole('checkbox', { name: 'Complete Check migration' }).check()
  await add('Plans', 'Release plan', '## Steps\n- [x] Baseline\n- [ ] Run checks')
  await page.reload()
  await open()
  await knowledge.getByLabel('Search project knowledge').fill('WAL')
  await expect(knowledge.getByRole('button', { name: 'Testing decision', exact: true })).toBeVisible()
  await knowledge.getByLabel('Search project knowledge').clear()
  await knowledge.getByRole('tab', { name: 'Todos', exact: true }).click()
  await expect(knowledge.getByRole('checkbox', { name: 'Complete Check migration' })).toBeChecked()
  await knowledge.getByRole('tab', { name: 'Plans', exact: true }).click()
  await knowledge.getByRole('button', { name: 'Release plan', exact: true }).click()
  await expect(knowledge.getByText('1 of 2 steps complete', { exact: true })).toBeVisible()
  await knowledge.getByRole('button', { name: 'Run in worktree' }).click()
  const runDialog = page.getByRole('dialog', { name: 'Run plan in worktree' })
  await expect(runDialog.getByRole('checkbox', { name: 'Run as goal' })).not.toBeChecked()
  await runDialog.getByRole('button', { name: 'Start session' }).click()
  await expect(knowledge).toHaveCount(0)
  await expect(page).not.toHaveURL(new RegExp(`/s/${session.id}(?:\\?|$)`))
  const current = new URL(page.url()).pathname.split('/').at(-1)!
  expect(current).not.toBe(session.id)
  const launched = await (await page.request.get(`/api/sessions/${current}`, { headers })).json()
  expect(launched.worktree.repo).toBe(project)
  await expect(page.getByText('Run checks', { exact: false }).first()).toBeVisible()
  await page.getByLabel('Message', { exact: true }).fill('native save project decision')
  await page.getByRole('button', { name: 'Send', exact: true }).click()
  await page.locator('.chat .request.permission').getByRole('button', { name: 'Allow', exact: true }).click()
  await expect(page.getByText('Project decision saved', { exact: true })).toBeVisible()
  await page.goto(`/s/${session.id}?token=${token}`)
  await open()
  const agentNote = knowledge.getByRole('listitem').filter({ hasText: 'Decision from the agent' })
  await expect(agentNote).toContainText('From agent')
  await knowledge.getByRole('tab', { name: 'Plans', exact: true }).click()
  await knowledge.getByRole('button', { name: 'Release plan', exact: true }).click()
  await knowledge.getByRole('button', { name: 'Open linked session', exact: true }).click({ timeout: 3000 })
  await expect(page).toHaveURL(new RegExp(`/s/${current}(?:\\?|$)`))
  await open()
  await knowledge.getByRole('tab', { name: 'Plans', exact: true }).click()
  await knowledge.getByRole('button', { name: 'Release plan', exact: true }).click()
  await knowledge.getByRole('button', { name: 'Unlink session', exact: true }).click()
  await expect(knowledge.getByRole('button', { name: 'Open linked session', exact: true })).toHaveCount(0)
  await knowledge.getByRole('button', { name: 'Link current session', exact: true }).click()
  await expect(knowledge.getByRole('button', { name: 'Open linked session', exact: true })).toBeVisible()

  await knowledge.locator('input[type=file]').setInputFiles({
    name: 'upgrade.md',
    mimeType: 'text/markdown',
    buffer: Buffer.from('# Upgrade plan\n\n## Steps\n- [ ] Compare compatible versions\n'),
  })
  await expect(knowledge.getByRole('textbox', { name: 'Title', exact: true })).toHaveValue('Upgrade plan')
  await knowledge.getByRole('button', { name: 'Save entry' }).click()
  await expect(knowledge.getByText('0 of 1 steps complete', { exact: true })).toBeVisible()
  await knowledge.getByRole('button', { name: 'Improve plan', exact: true }).click()
  await expect(knowledge).toHaveCount(0)
  await expect(page.getByText('Plan refinement started', { exact: true })).toBeVisible()
  const improvement = new URL(page.url()).pathname.split('/').at(-1)
  expect(improvement).not.toBe(current)
  await open()
  await knowledge.getByRole('tab', { name: 'Plans', exact: true }).click()
  await knowledge.getByRole('button', { name: 'Upgrade plan', exact: true }).click()
  await knowledge.getByRole('button', { name: 'Improve plan', exact: true }).click()
  await expect(knowledge).toHaveCount(0)
  await expect(page.getByText('Plan refinement started', { exact: true })).toHaveCount(2)
  await expect(page).toHaveURL(new RegExp(`/s/${improvement}(?:\\?|$)`))
})

test('runs the saved plan as an audited goal in a new session or a worktree', async ({ page }, info) => {
  const project = info.outputPath('plan-goal-project')
  await mkdir(project, { recursive: true })
  const git = (...args: string[]) => execFileSync('git', args, { cwd: project })
  git('init', '-q', '-b', 'main')
  git('-c', 'user.name=Test', '-c', 'user.email=test@example.test', 'commit', '--allow-empty', '-qm', 'base')
  const headers = { Authorization: `Bearer ${token}` }
  const folder = encodeURIComponent(project)
  const session = await (await page.request.post('/api/sessions', { headers, data: { agent: 'native', cwd: project } })).json()
  const body = '## Steps\n- [ ] Check the plan goal start marker\n' +
    'Record verification evidence for each release requirement.\n'.repeat(100) +
    '- [ ] Check the plan goal final marker'
  const plan = await (await page.request.post(`/api/project-knowledge?folder=${folder}`, {
    headers, data: { kind: 'plan', title: 'Audited release', body },
  })).json()
  const invalid = await page.request.post(`/api/project-knowledge/${plan.id}/run?folder=${folder}`, {
    headers, data: { target: 'current', sessionId: session.id, revision: plan.revision, tokenBudget: 0 },
  })
  expect(invalid.status()).toBe(400)
  await page.goto(`/s/${session.id}?token=${token}`)
  for (const worktree of [false, true]) {
    await showPane(page, 'Sessions')
    await page.getByRole('button', { name: 'Project knowledge', exact: true }).click()
    const knowledge = page.getByRole('dialog', { name: 'Project knowledge' })
    await knowledge.getByRole('tab', { name: 'Plans', exact: true }).click()
    await knowledge.getByRole('button', { name: 'Audited release', exact: true }).click()
    const target = worktree ? 'worktree' : 'new session'
    await knowledge.getByRole('button', { name: `Run in ${target}`, exact: true }).click()
    const run = page.getByRole('dialog', { name: `Run plan in ${target}` })
    await run.getByRole('checkbox', { name: 'Run as goal' }).check()
    const budget = run.getByRole('textbox', { name: 'Goal token budget' })
    await budget.fill('bad')
    await expect(run.getByRole('button', { name: 'Start session' })).toBeDisabled()
    await budget.fill(worktree ? '1' : '')
    await run.getByRole('button', { name: 'Start session' }).click()
    await expect(knowledge).toHaveCount(0)
    const current = new URL(page.url()).pathname.split('/').at(-1)
    expect(current).not.toBe(session.id)
    if (worktree) {
      const strip = page.getByRole('region', { name: 'Session goal' })
      await expect(strip.getByText('Budget reached', { exact: true })).toBeVisible()
      await strip.getByRole('button', { name: 'Goal settings' }).click()
      const settings = page.getByRole('dialog', { name: 'Goal settings' })
      await settings.getByRole('textbox', { name: 'Goal token budget' }).fill('500000')
      await settings.getByRole('button', { name: 'Save changes' }).click()
      await strip.getByRole('button', { name: 'Resume goal' }).click()
    }
    await expect.poll(async () => {
      const actual = await (await page.request.get(`/api/sessions/${current}`, { headers })).json()
      return actual.goal?.status
    }).toBe('complete')
    const actual = await (await page.request.get(`/api/sessions/${current}`, { headers })).json()
    expect(actual.goal.objective).toContain(body)
    expect(actual.goal.note).toBe('Full saved plan verified')
    expect(actual.goal.tokenBudget ?? 0).toBe(worktree ? 500000 : 0)
    expect(actual.worktree?.repo).toBe(worktree ? project : undefined)
    const knowledgeAfter = await (await page.request.get(`/api/project-knowledge?folder=${folder}`, { headers })).json()
    expect(knowledgeAfter.entries.find((entry: { id: string }) => entry.id === plan.id).sessionId).toBe(current)
  }
})
