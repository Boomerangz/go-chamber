import { expect, test } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { access, mkdir, readFile, writeFile } from 'node:fs/promises'
import path from 'node:path'
import { token } from '../playwright.config'
import { showPane } from './pane'

test('a scheduled task can run now without consuming its next occurrence', async ({ page }, info) => {
  const headers = { Authorization: `Bearer ${token}` }
  const name = `Morning scheduled probe ${info.project.name}`
  await page.goto(`/?token=${token}`)
  await showPane(page, 'Sessions')
  await page.getByRole('button', { name: 'Scheduled tasks', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: 'Scheduled tasks' })
  await dialog.getByRole('button', { name: 'New task', exact: true }).click()
  await dialog.getByLabel('Name', { exact: true }).fill(name)
  await dialog.getByLabel('Prompt', { exact: true }).fill('scheduled chat probe')
  // Native, named: "Session defaults" reads the server's chat defaults,
  // which other specs on this shared backend may have saved as Claude
  await dialog.getByRole('combobox', { name: 'Agent', exact: true }).selectOption('native')
  await dialog.getByLabel('Repeat').selectOption('daily')
  await dialog.getByLabel('Times').fill('09:30')
  await dialog.getByLabel('Time zone').fill('UTC')
  await dialog.getByRole('button', { name: 'Save task' }).click()
  const row = dialog.getByRole('listitem').filter({ hasText: name })
  await expect(row).toBeVisible()
  const list = async () => (await (await page.request.get('/api/scheduled-tasks', { headers })).json()) as { id: string; name: string; nextAt: string }[]
  const task = (await list()).find((item) => item.name === name)!
  expect(task.nextAt).toBeTruthy()
  await row.getByRole('button', { name: 'Run now' }).click()
  await expect(dialog.getByRole('button', { name: 'Open run' })).toBeVisible()
  expect((await list()).find((item) => item.id === task.id)?.nextAt).toBe(task.nextAt)
  await dialog.getByRole('button', { name: 'Open run' }).click()
  await expect(page.getByText('native: scheduled chat probe', { exact: true })).toBeVisible()
  await expect(page.getByText('Scheduled', { exact: true })).toBeVisible()
  const session = new URL(page.url()).pathname.split('/').at(-1)!
  const snapshot = await (await page.request.get(`/api/sessions/${session}`, { headers })).json()
  expect(snapshot).toMatchObject({ agent: 'native', title: name, chatWorkspace: session })
  await page.reload()
  await showPane(page, 'Sessions')
  await page.getByRole('button', { name: 'Scheduled tasks', exact: true }).click()
  await row.getByRole('button', { name: 'Runs', exact: true }).click()
  await expect(dialog.getByText('Complete', { exact: true })).toBeVisible()
})

test('a scheduled message waits for a busy existing Native session and tracks its own result', async ({ page }, info) => {
  const headers = { Authorization: `Bearer ${token}` }
  const created = await page.request.post('/api/chats', { headers, data: { agent: 'native' } })
  expect(created.ok()).toBe(true)
  const session = await created.json()
  await page.goto(`/s/${session.id}?token=${token}`)
  const message = page.getByLabel('Message', { exact: true })
  await message.fill(`earlier answer ${info.project.name}`)
  await page.getByRole('button', { name: 'Send', exact: true }).click()
  await expect(page.getByText(`native: earlier answer ${info.project.name}`, { exact: true })).toBeVisible()
  const busy = await page.request.post(`/api/sessions/${session.id}/messages`, { headers, data: { text: 'native slow' } })
  expect(busy.ok()).toBe(true)

  await showPane(page, 'Sessions')
  await page.getByRole('button', { name: 'Scheduled tasks', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: 'Scheduled tasks' })
  await dialog.getByRole('button', { name: 'New task' }).click()
  const name = `Scheduled follow-up ${info.project.name}`
  await dialog.getByLabel('Name', { exact: true }).fill(name)
  await dialog.getByLabel('Prompt', { exact: true }).fill('scheduled follow-up in current context')
  await dialog.getByLabel('Run in').selectOption('existing', { timeout: 3_000 })
  await dialog.getByLabel('Existing session').selectOption(session.id)
  await dialog.getByRole('button', { name: 'Save task' }).click()
  const row = dialog.getByRole('listitem').filter({ hasText: name })
  await row.getByRole('button', { name: 'Run now' }).click()
  const runs = row.getByRole('list', { name: 'Run history' })
  await expect(runs.getByText('Queued', { exact: true })).toBeVisible()
  await expect(runs.getByText('Complete', { exact: true })).toHaveCount(0)
  const ended = await page.request.post(`/api/sessions/${session.id}/interrupt`, { headers })
  expect(ended.ok()).toBe(true)
  await expect(runs.getByText('Complete', { exact: true })).toBeVisible({ timeout: 8_000 })
  await runs.getByRole('button', { name: 'Open run' }).click()
  await expect(page).toHaveURL(new RegExp(`/s/${session.id}$`))
  await expect(page.getByText('native: scheduled follow-up in current context', { exact: true })).toBeVisible()
  await expect(page.getByText('Scheduled', { exact: true })).toBeVisible()

  const goal = await page.request.post('/api/scheduled-tasks', { headers, data: {
    name: `Scheduled goal in existing session ${info.project.name}`, prompt: 'native evaluating goal probe',
    targetSessionId: session.id, goal: true, enabled: false, schedule: { kind: 'daily', timezone: 'UTC', times: ['09:00'] },
  } })
  expect(goal.ok()).toBe(true)
  const goalTask = await goal.json()
  const goalRun = await page.request.post(`/api/scheduled-tasks/${goalTask.id}/run`, { headers })
  expect(goalRun.ok()).toBe(true)
  expect(await goalRun.json()).toMatchObject({ sessionId: session.id })
  await expect(page.getByRole('region', { name: 'Session goal' })).toContainText('Complete')
})

test('scheduled runs create separate worktrees from the selected base branch', async ({ page }, info) => {
  const project = info.outputPath('worktree-project')
  await mkdir(project, { recursive: true })
  const env = { ...process.env, GIT_AUTHOR_NAME: 't', GIT_AUTHOR_EMAIL: 't@t', GIT_COMMITTER_NAME: 't', GIT_COMMITTER_EMAIL: 't@t' }
  const git = (...args: string[]) => execFileSync('git', args, { cwd: project, env, encoding: 'utf8' }).trim()
  git('init', '-q', '-b', 'main')
  const file = path.join(project, 'README.md')
  await writeFile(file, 'release base\n')
  git('add', 'README.md')
  git('commit', '-qm', 'release base')
  git('branch', 'release')
  const base = git('rev-parse', 'release')
  await writeFile(file, 'main branch\n')
  git('commit', '-qam', 'main branch')
  await writeFile(file, 'local edit\n')

  await page.goto(`/?token=${token}`)
  await showPane(page, 'Sessions')
  await page.getByRole('button', { name: 'Scheduled tasks', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: 'Scheduled tasks' })
  await dialog.getByRole('button', { name: 'New task' }).click()
  const name = `Scheduled worktree ${info.project.name}`
  await dialog.getByLabel('Name', { exact: true }).fill(name)
  await dialog.getByLabel('Prompt', { exact: true }).fill('review the release')
  await dialog.getByLabel('Run in').selectOption('worktree', { timeout: 3_000 })
  await dialog.getByLabel('Project folder', { exact: true }).fill(project)
  await dialog.getByLabel('Base branch').fill('release')
  await dialog.getByRole('button', { name: 'Save task' }).click()
  const row = dialog.getByRole('listitem').filter({ hasText: name })
  await row.getByRole('button', { name: 'Run now' }).click()
  const history = row.getByRole('list', { name: 'Run history' })
  await expect(history.getByText('Complete', { exact: true })).toHaveCount(1)
  await row.getByRole('button', { name: 'Run now' }).click()
  await expect(history.getByText('Complete', { exact: true })).toHaveCount(2)
  const headers = { Authorization: `Bearer ${token}` }
  const sessions = (await (await page.request.get('/api/sessions', { headers })).json()) as {
    title: string; cwd: string; worktree?: { base: string; branch: string }
  }[]
  const isolated = sessions.filter((session) => session.title === name)
  expect(isolated).toHaveLength(2)
  expect(new Set(isolated.map((session) => session.cwd)).size).toBe(2)
  for (const session of isolated) {
    expect(session.worktree).toMatchObject({ base })
    expect(await readFile(path.join(session.cwd, 'README.md'), 'utf8')).toBe('release base\n')
  }
  expect(isolated[0].worktree?.branch).not.toBe(isolated[1].worktree?.branch)
  expect(await readFile(file, 'utf8')).toBe('local edit\n')
})

test('scheduled cleanup removes an opted-in clean checkout and retains a checkout with changes', async ({ page }, info) => {
  const project = info.outputPath('cleanup-project')
  await mkdir(project, { recursive: true })
  const env = { ...process.env, GIT_AUTHOR_NAME: 't', GIT_AUTHOR_EMAIL: 't@t', GIT_COMMITTER_NAME: 't', GIT_COMMITTER_EMAIL: 't@t' }
  const git = (...args: string[]) => execFileSync('git', args, { cwd: project, env, encoding: 'utf8' }).trim()
  git('init', '-q', '-b', 'main')
  await writeFile(path.join(project, 'README.md'), 'base\n')
  git('add', 'README.md')
  git('commit', '-qm', 'base')
  const headers = { Authorization: `Bearer ${token}` }

  await page.goto(`/?token=${token}`)
  await showPane(page, 'Sessions')
  await page.getByRole('button', { name: 'Scheduled tasks', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: 'Scheduled tasks' })
  await dialog.getByRole('button', { name: 'New task' }).click()
  const name = `Scheduled cleanup ${info.project.name}`
  await dialog.getByLabel('Name', { exact: true }).fill(name)
  await dialog.getByLabel('Prompt', { exact: true }).fill('cleanup check')
  await dialog.getByLabel('Run in').selectOption('worktree')
  await dialog.getByLabel('Project folder', { exact: true }).fill(project)
  await dialog.getByLabel('Clean up worktree after run').check({ timeout: 3_000 })
  await dialog.getByRole('button', { name: 'Save task' }).click()
  const row = dialog.getByRole('listitem').filter({ hasText: name })
  await row.getByRole('button', { name: 'Run now' }).click()
  const runs = row.getByRole('list', { name: 'Run history' })
  await expect(runs.getByText('Worktree removed', { exact: true })).toBeVisible({ timeout: 10_000 })
  await runs.getByRole('button', { name: 'Open run' }).click()
  await expect(page.getByText('native: cleanup check', { exact: true })).toBeVisible()
  const cleanedID = new URL(page.url()).pathname.split('/').at(-1)
  const cleaned = await (await page.request.get(`/api/sessions/${cleanedID}`, { headers })).json()
  expect(cleaned.worktree.removed).toBe(true)
  await expect(access(cleaned.cwd)).rejects.toMatchObject({ code: 'ENOENT' })
  expect(git('branch', '--list', cleaned.worktree.branch)).toBe('')

  const creates = await page.request.post('/api/scheduled-tasks', { headers, data: {
    name: `Dirty cleanup ${info.project.name}`, prompt: 'native slow', cwd: project, agent: 'native', runInWorktree: true,
    cleanupWorktree: true, enabled: false, schedule: { kind: 'daily', timezone: 'UTC', times: ['09:00'] },
  } })
  expect(creates.ok()).toBe(true)
  const task = await creates.json()
  const run = await (await page.request.post(`/api/scheduled-tasks/${task.id}/run`, { headers })).json()
  expect(run.sessionId).toBeTruthy()
  const dirty = await (await page.request.get(`/api/sessions/${run.sessionId}`, { headers })).json()
  const output = path.join(dirty.cwd, 'keep.txt')
  await writeFile(output, 'uncommitted work\n')
  expect((await page.request.post(`/api/sessions/${run.sessionId}/interrupt`, { headers })).ok()).toBe(true)
  await expect.poll(async () => {
    const runs = await (await page.request.get(`/api/scheduled-tasks/${task.id}/runs`, { headers })).json()
    return runs[0]?.cleanupStatus
  }, { timeout: 10_000 }).toBe('retained')
  expect(await readFile(output, 'utf8')).toBe('uncommitted work\n')
  expect(git('branch', '--list', dirty.worktree.branch)).toContain(dirty.worktree.branch)
})

test('a scheduled model override keeps the existing Native session defaults', async ({ page }, info) => {
  const headers = { Authorization: `Bearer ${token}` }
  const created = await page.request.post('/api/chats', { headers, data: { agent: 'native', model: 'openrouter:test/native', effort: 'low' } })
  expect(created.ok()).toBe(true)
  const session = await created.json()
  await page.goto(`/s/${session.id}?token=${token}`)
  const message = page.getByLabel('Message', { exact: true })
  await message.fill('seed the existing conversation')
  await page.getByRole('button', { name: 'Send', exact: true }).click()
  await expect(page.getByText('native: seed the existing conversation', { exact: true })).toBeVisible()

  await showPane(page, 'Sessions')
  await page.getByRole('button', { name: 'Scheduled tasks', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: 'Scheduled tasks' })
  await dialog.getByRole('button', { name: 'New task' }).click()
  const name = `Scheduled model ${info.project.name}`
  await dialog.getByLabel('Name', { exact: true }).fill(name)
  await dialog.getByLabel('Prompt', { exact: true }).fill('scheduled model probe')
  await dialog.getByLabel('Run in').selectOption('existing')
  await dialog.getByLabel('Existing session').selectOption(session.id)
  await dialog.getByRole('combobox', { name: 'Model', exact: true }).selectOption('openrouter:test/reviewer', { timeout: 3_000 })
  await dialog.getByRole('combobox', { name: 'Reasoning effort', exact: true }).selectOption('high')
  await dialog.getByRole('button', { name: 'Save task' }).click()
  const row = dialog.getByRole('listitem').filter({ hasText: name })
  await row.getByRole('button', { name: 'Run now' }).click()
  const runs = row.getByRole('list', { name: 'Run history' })
  await expect(runs.getByText('Complete', { exact: true })).toBeVisible()
  await runs.getByRole('button', { name: 'Open run' }).click()
  await expect(page.getByText('Scheduled tool turn used test/reviewer at high', { exact: true })).toBeVisible()
  const snapshot = await (await page.request.get(`/api/sessions/${session.id}`, { headers })).json()
  expect(snapshot).toMatchObject({ model: 'openrouter:test/native', effort: 'low' })

  await message.fill('model probe after schedule')
  await page.getByRole('button', { name: 'Send', exact: true }).click()
  await expect(page.getByText('Next turn used test/native at low with scheduled history=true', { exact: true })).toBeVisible()
})

test('the server starts a one-time Native goal without a browser action', async ({ page }, info) => {
  const headers = { Authorization: `Bearer ${token}` }
  const created = await page.request.post('/api/scheduled-tasks', {
    headers, data: { name: `Scheduled goal ${info.project.name}`, prompt: 'native evaluating goal probe', agent: 'native', goal: true, enabled: true,
      schedule: { kind: 'once', at: new Date(Date.now() + 2200).toISOString() } },
  })
  expect(created.ok()).toBe(true)
  const task = await created.json()
  const runs = async () => {
    const result = await page.request.get(`/api/scheduled-tasks/${task.id}/runs`, { headers })
    expect(result.ok()).toBe(true)
    return result.json()
  }
  await expect.poll(async () => (await runs())[0]?.status, { timeout: 15_000 }).toBe('complete')
  const results = await runs()
  expect(results).toHaveLength(1)
  expect(results[0].scheduledFor).toBe(task.nextAt)
  expect(results[0].sessionId).toBeTruthy()
  await page.goto(`/s/${results[0].sessionId}?token=${token}`)
  await expect(page.getByRole('region', { name: 'Session goal' })).toContainText('Complete')
})

test('cron expressions are validated and saved with a time zone', async ({ page }, info) => {
  const name = `Cron schedule ${info.project.name}`
  await page.goto(`/?token=${token}`)
  await showPane(page, 'Sessions')
  await page.getByRole('button', { name: 'Scheduled tasks', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: 'Scheduled tasks' })
  await dialog.getByRole('button', { name: 'New task' }).click()
  await dialog.getByLabel('Name', { exact: true }).fill(name)
  await dialog.getByLabel('Prompt', { exact: true }).fill('weekday report')
  await dialog.getByLabel('Repeat').selectOption('cron', { timeout: 3_000 })
  await dialog.getByLabel('Time zone').fill('Europe/Paris')
  await dialog.getByLabel('Cron expression').fill('61 * * * *')
  await dialog.getByRole('button', { name: 'Save task' }).click()
  await expect(dialog.getByRole('alert').filter({ hasText: /invalid task schedule/i })).toBeVisible()
  await dialog.getByLabel('Cron expression').fill('17 0 9 L * ?')
  const preview = dialog.getByRole('list', { name: 'Upcoming runs' })
  await expect(preview.getByRole('listitem')).toHaveCount(4, { timeout: 3_000 })
  const firstRun = await preview.locator('time').first().getAttribute('datetime')
  expect(new Date(firstRun!).getUTCSeconds()).toBe(17)
  await dialog.getByRole('button', { name: 'Save task' }).click()
  const row = dialog.getByRole('listitem').filter({ hasText: name })
  await expect(row).toContainText('Next run')
  await page.reload()
  await showPane(page, 'Sessions')
  await page.getByRole('button', { name: 'Scheduled tasks', exact: true }).click()
  await row.getByRole('button', { name: 'Edit', exact: true }).click()
  await expect(dialog.getByLabel('Cron expression')).toHaveValue('17 0 9 L * ?')
  await expect(dialog.getByLabel('Time zone')).toHaveValue('Europe/Paris')
})

test('project loops are imported, enabled, edited and run in the browser', async ({ page }, info) => {
  const project = info.outputPath('loop-project')
  const directory = path.join(project, '.agents', 'loops')
  await mkdir(directory, { recursive: true })
  const source = path.join(directory, 'digest.md')
  const name = `Project digest ${info.project.name}`
  const renamedName = `Renamed digest ${info.project.name}`
  const definition = `---\nname: ${name}\nschedule: "0 9 * * MON-FRI"\nmodel: test/native\nenabled: true\n---\nwrite a digest of the project\n`
  await writeFile(source, definition)

  await page.goto(`/?token=${token}`)
  await showPane(page, 'Sessions')
  await page.getByRole('button', { name: 'Scheduled tasks', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: 'Scheduled tasks' })
  await dialog.getByLabel('Loop project folder').fill(project, { timeout: 3_000 })
  await dialog.getByRole('button', { name: 'Sync loops' }).click({ timeout: 3_000 })
  const row = dialog.getByRole('listitem').filter({ has: page.getByRole('heading', { name, exact: true }) })
  await expect(row).toContainText('Needs approval')
  await row.getByRole('button', { name: 'Enable', exact: true }).click()
  await expect(row).toContainText('Next run')
  await row.getByRole('button', { name: 'Pause', exact: true }).click()
  await expect(row).toContainText('Paused')
  const pausedSource = await readFile(source, 'utf8')
  expect(pausedSource).toContain('enabled: false')
  await row.getByRole('button', { name: 'Edit', exact: true }).click()
  await dialog.getByLabel('Loop Markdown').fill(pausedSource.replace(name, renamedName))
  await dialog.getByRole('button', { name: 'Save loop' }).click()
  const renamed = dialog.getByRole('listitem').filter({ has: page.getByRole('heading', { name: renamedName, exact: true }) })
  await expect(renamed).toBeVisible()
  await expect.poll(async () => readFile(source, 'utf8')).toContain(`name: ${renamedName}`)
  await renamed.getByRole('button', { name: 'Run now' }).click()
  await renamed.getByRole('button', { name: 'Open run' }).click()
  await expect(page.getByText('native: write a digest of the project', { exact: true })).toBeVisible()
  await showPane(page, 'Sessions')
  await page.getByRole('button', { name: 'Scheduled tasks', exact: true }).click()
  page.once('dialog', (confirmation) => confirmation.accept())
  await renamed.getByRole('button', { name: 'Delete', exact: true }).click()
  await expect(renamed).toHaveCount(0)
  await expect(access(source)).rejects.toMatchObject({ code: 'ENOENT' })
})
