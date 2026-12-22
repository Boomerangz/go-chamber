import { expect, test } from '@playwright/test'
import { existsSync, mkdirSync, mkdtempSync, readFileSync, realpathSync, writeFileSync, rmSync } from 'node:fs'
import { execFileSync } from 'node:child_process'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'
import { openNewSession, showPane, showSessionDetails, openSettingsCategory } from './pane'
const headers = { Authorization: `Bearer ${token}` }

test('Native retries HTTP 500 twice within one turn', async ({ page }) => {
 const response = await page.request.post('/api/sessions', {
  headers, data: { agent: 'native', cwd: process.cwd(), model: 'openrouter:test/native' },
 })
 expect(response.ok()).toBe(true)
 const session = await response.json()
 const prompt = `native retry 500 probe ${session.id}`
 await page.goto(`/s/${session.id}?token=${token}`)
 await page.getByLabel('Message', { exact: true }).fill(prompt)
 await page.getByRole('button', { name: 'Send', exact: true }).click()
 await expect(page.getByText(`native: ${prompt}`, { exact: true })).toBeVisible({ timeout: 20_000 })
 await expect(page.getByText('model endpoint returned HTTP 500', { exact: true })).toHaveCount(0)
})

test('Native active goal recovers from HTTP 500, interrupted SSE and HTTP 503 beyond the ordinary retry limit', async ({ page }) => {
 test.setTimeout(50_000)
 const response = await page.request.post('/api/sessions', {
  headers, data: { agent: 'native', cwd: process.cwd(), model: 'openrouter:test/native' },
 })
 expect(response.ok()).toBe(true)
 const session = await response.json()
 await page.goto(`/s/${session.id}?token=${token}`)
 await page.getByLabel('Message', { exact: true }).fill(`/goal native goal retry 500 probe ${session.id}`)
 await page.getByRole('button', { name: 'Send', exact: true }).click()
 const strip = page.getByRole('region', { name: 'Session goal' })
 await expect(strip.getByText('Complete', { exact: true })).toBeVisible({ timeout: 40_000 })
 await expect(page.getByText('goal step 1', { exact: true })).toHaveCount(1)
 await expect(page.getByText('discard this partial answer')).toHaveCount(0)
})

test('Native shows evaluation in progress and one final goal notice', async ({ page }) => {
 const response = await page.request.post('/api/sessions', {
  headers, data: { agent: 'native', cwd: process.cwd(), model: 'openrouter:test/native' },
 })
 expect(response.ok()).toBe(true)
 const session = await response.json()
 await page.goto(`/s/${session.id}?token=${token}`)
 await page.bringToFront()
 await page.getByLabel('Message', { exact: true }).fill('/goal native evaluating goal probe')
 await page.getByRole('button', { name: 'Send', exact: true }).click()
 const strip = page.getByRole('region', { name: 'Session goal' })
 await expect(strip.getByText('Evaluating…', { exact: true })).toBeVisible()
 const notice = page.locator('.toast').filter({ hasText: 'Goal complete' })
 await expect(notice).toHaveCount(0)
 await expect(strip.getByText('Complete', { exact: true })).toBeVisible()
 await expect(notice).toHaveCount(1)
 await expect(notice).toContainText('Audit probe evidence')
 await page.reload()
 await expect(strip.getByText('Complete', { exact: true })).toBeVisible()
 await expect(notice).toHaveCount(0)
})

test('Native catalog refresh, streaming, approval, question, fork and resume', async ({ page }) => {
 const cwd=realpathSync(mkdtempSync(path.join(tmpdir(),'native-e2e-')))
 await page.goto(`/?token=${token}`)
 await openNewSession(page)
 await page.getByRole('radio',{name:'Native',exact:true}).click()
 await page.getByLabel('Working directory').fill(cwd)
 await page.getByRole('button',{name:'New session',exact:true}).click()
 await expect(page.getByLabel('Message', { exact: true })).toBeVisible()
 await showSessionDetails(page)
 await page.getByRole('button',{name:'Model: Default model'}).click()
 await expect(page.getByRole('radio',{name:/Native test/})).toBeVisible()
 const before=await page.getByRole('radio',{name:/Fresh /}).textContent()
 await page.getByRole('button',{name:'Refresh models'}).click()
 await expect(page.getByRole('radio',{name:/Fresh /})).not.toHaveText(before!)
 await page.getByRole('radio',{name:/Native test/}).click()
 const send=async(text:string)=>{await page.getByLabel('Message', { exact: true }).fill(text);await page.getByRole('button',{name:'Send',exact:true}).click()}
 await send('hello')
 await expect(page.getByText('native: hello',{exact:true})).toBeVisible()
 await send('native permission')
 await page.locator('.chat .request').getByRole('button',{name:'Allow',exact:true}).click()
 await expect(page.getByText('native: native permission',{exact:true})).toBeVisible()
 await send('native question')
 const question=page.locator('.chat .request.question')
 await question.getByLabel('Blue',{exact:false}).check()
 await question.getByRole('button',{name:/Submit/}).click()
 await expect(page.getByText('native: native question',{exact:true})).toBeVisible()
 await page.reload()
 await expect(page.getByText('native: hello',{exact:true})).toBeVisible()
 await showSessionDetails(page)
 await page.getByRole('button',{name:'Fork',exact:true}).click()
 const previous=page.url()
 await page.getByRole('button',{name:'Create fork',exact:true}).click()
 await expect(page).not.toHaveURL(previous)
 await expect(page.getByText('native: hello',{exact:true})).toBeVisible()
 await expect(page.getByLabel('Message', { exact: true })).toHaveValue('')
 await send('branch')
 await expect(page.getByText('native: branch',{exact:true})).toBeVisible()
})

test('Native read-only shell shows Git diffs but blocks writes from child processes', async ({ page }) => {
 test.skip(process.platform !== 'darwin', 'Native read-only shell sandbox is available on macOS')
 const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-read-only-shell-')))
 try {
  const git = (...args: string[]) => execFileSync('git', args, { cwd })
  git('init', '-q')
  writeFileSync(path.join(cwd, 'tracked.txt'), 'before\n')
  git('add', 'tracked.txt')
  writeFileSync(path.join(cwd, 'tracked.txt'), 'read-only diff marker\n')
  const response = await page.request.post('/api/sessions', {
   headers, data: { agent: 'native', cwd, model: 'openrouter:test/native', permissionMode: 'read-only' },
  })
  expect(response.ok()).toBe(true)
  const session = await response.json()
  await page.goto(`/s/${session.id}?token=${token}`)
  await page.getByLabel('Message', { exact: true }).fill('native read-only shell probe')
  await page.getByRole('button', { name: 'Send', exact: true }).click()
  await expect(page.getByText('Read-only shell succeeded', { exact: true })).toBeVisible()
  expect(existsSync(path.join(cwd, 'forbidden.txt'))).toBe(false)
 } finally {
  rmSync(cwd, { recursive: true, force: true })
 }
})

test('Native shows failed bash output and remembers approval only for the same command', async ({ page }) => {
 const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-bash-')))
 try {
  const response = await page.request.post('/api/sessions', { headers, data: { agent: 'native', cwd, model: 'openrouter:test/native' } })
  expect(response.ok()).toBe(true)
  const session = await response.json()
  await page.goto(`/s/${session.id}?token=${token}`)
  const send = async (text: string) => {
   await page.getByLabel('Message', { exact: true }).fill(text)
   await page.getByRole('button', { name: 'Send', exact: true }).click()
  }
  const permission = page.locator('.chat .request.permission')
  await send('native bash failure')
  await permission.getByRole('button', { name: /^Allow (\S+ )?for session$/ }).click()
  const command = page.locator('.item.command.state-failed')
  await expect(command.getByText('exit 7', { exact: true })).toBeVisible()
  await expect(command.getByText('check failed', { exact: true })).toBeVisible()
  await expect(page.getByText('model received failed command output')).toBeVisible()
  await send('native bash failure')
  await expect(command).toHaveCount(2)
  await expect(page.getByText('model received failed command output')).toHaveCount(2)
  await send('native bash other')
  const otherCommand = page.getByText('printf "different command"', { exact: true })
  await permission.filter({ has: otherCommand }).getByRole('button', { name: 'Allow', exact: true }).click()
  await expect(page.getByText('native: native bash other', { exact: true })).toBeVisible()
 } finally {
  rmSync(cwd, { recursive: true, force: true })
 }
})

test('Native child sessions and interrupt',async({page})=>{
 const cwd=realpathSync(mkdtempSync(path.join(tmpdir(),'native-child-')))
 const response=await page.request.post('/api/sessions',{headers,data:{agent:'native',cwd,model:'openrouter:test/native'}})
 expect(response.ok()).toBe(true)
 const session=await response.json()
 await page.goto(`/s/${session.id}?token=${token}`)
 await page.getByLabel('Message', { exact: true }).fill('native spawn')
 await page.getByRole('button',{name:'Send',exact:true}).click()
 await expect(page.getByText('native: native spawn',{exact:true})).toBeVisible()
 const sessions=await (await page.request.get('/api/sessions',{headers})).json()
 const child=sessions.find((s:{parentId?:string})=>s.parentId===session.id)
 expect(child).toBeTruthy()
 await page.goto(`/s/${child.id}?token=${token}`)
 await expect(page.getByText('native: child task',{exact:true})).toBeVisible()
 await page.goto(`/s/${session.id}?token=${token}`)
 await page.getByLabel('Message', { exact: true }).fill('native slow')
 await page.getByRole('button',{name:'Send',exact:true}).click()
 await page.getByRole('button',{name:'Stop',exact:true}).click()
 await expect(page.locator('.chat-meta .status')).toHaveText('idle')
 await page.getByLabel('Message', { exact: true }).fill('native permission')
 await page.getByRole('button',{name:'Send',exact:true}).click()
 await expect(page.locator('.chat .request')).toBeVisible()
 await page.getByRole('button',{name:'Stop',exact:true}).click()
 await expect(page.locator('.chat .request')).toHaveCount(0)
 await expect(page.locator('.chat-meta .status')).toHaveText('idle')
 await page.getByLabel('Message', { exact: true }).fill('after stop')
 await page.getByRole('button',{name:'Send',exact:true}).click()
 await expect(page.getByText('native: after stop',{exact:true})).toBeVisible()
})

test('Native delegates to another model with narrower permissions in a new worktree', async ({ page }) => {
 const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-worktree-')))
 try {
  const git = (...args: string[]) => execFileSync('git', args, { cwd })
  git('init', '-q', '-b', 'main')
  writeFileSync(path.join(cwd, 'seed.txt'), 'committed')
  git('add', 'seed.txt')
  git('-c', 'user.name=Test', '-c', 'user.email=test@example.test', 'commit', '-qm', 'initial')
  writeFileSync(path.join(cwd, 'seed.txt'), 'parent edits')
  const response = await page.request.post('/api/sessions', { headers, data: { agent: 'native', cwd, model: 'openrouter:test/native', permissionMode: 'full-access' } })
  expect(response.ok()).toBe(true)
  const parent = await response.json()
  await page.goto(`/s/${parent.id}?token=${token}`)
  await page.getByLabel('Message', { exact: true }).fill('native isolated delegation')
  await page.getByRole('button', { name: 'Send', exact: true }).click()
  const children = async () => (await (await page.request.get('/api/sessions', { headers })).json())
   .filter((s: { parentId?: string }) => s.parentId === parent.id)
  await expect.poll(async () => (await children()).length).toBe(1)
  const [child] = await children()
  expect(child).toMatchObject({ model: 'openrouter:test/reviewer', permissionMode: 'safety-net', worktree: { repo: cwd } })
  expect(child.cwd).toBe(child.worktree.path)
  expect(child.cwd).not.toBe(cwd)
  await page.goto(`/s/${child.id}?token=${token}`)
  await expect(page.getByText('finished on test/reviewer', { exact: true })).toBeVisible()
  expect(readFileSync(path.join(child.cwd, 'child.txt'), 'utf8')).toBe('model test/reviewer read committed')
  expect(existsSync(path.join(cwd, 'child.txt'))).toBe(false)
  expect(readFileSync(path.join(cwd, 'seed.txt'), 'utf8')).toBe('parent edits')
  await page.goto(`/s/${parent.id}?token=${token}`)
  await expect(page.getByText('isolated child: finished on test/reviewer', { exact: true })).toBeVisible()
 } finally {
  rmSync(cwd, { recursive: true, force: true })
 }
})

test('Native checks current parent permissions when a running turn delegates', async ({ page }) => {
 const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-delegation-mode-')))
 try {
  const git = (...args: string[]) => execFileSync('git', args, { cwd, encoding: 'utf8' })
  git('init', '-q', '-b', 'main')
  git('-c', 'user.name=Test', '-c', 'user.email=test@example.test', 'commit', '--allow-empty', '-qm', 'initial')
  const response = await page.request.post('/api/sessions', {
   headers, data: { agent: 'native', cwd, model: 'openrouter:test/native', permissionMode: 'full-access' },
  })
  expect(response.ok()).toBe(true)
  const parent = await response.json()
  await page.goto(`/s/${parent.id}?token=${token}`)
  await page.getByLabel('Message', { exact: true }).fill('native delegation after permission change')
  await page.getByRole('button', { name: 'Send', exact: true }).click()
  const question = page.locator('.chat .request.question')
  await question.getByRole('radio', { name: 'Continue', exact: true }).check()
  const changed = await page.request.post(`/api/sessions/${parent.id}/permission-mode`, { headers, data: { mode: 'read-only' } })
  expect(changed.ok()).toBe(true)
  await question.getByRole('button', { name: /Submit/ }).click()
  await expect(page.getByText('Both delegated launches were blocked', { exact: true })).toBeVisible()

  const sessions = await (await page.request.get('/api/sessions', { headers })).json()
  expect(sessions.filter((session: { parentId?: string }) => session.parentId === parent.id)).toHaveLength(0)
  expect(git('worktree', 'list', '--porcelain').split('\n').filter(line => line.startsWith('worktree '))).toEqual([`worktree ${cwd}`])
 } finally {
  rmSync(cwd, { recursive: true, force: true })
 }
})

test('Native session details let the owner delegate with explicit settings', async ({ page }) => {
 const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-owner-task-')))
 try {
  const git = (...args: string[]) => execFileSync('git', args, { cwd })
  git('init', '-q', '-b', 'main')
  writeFileSync(path.join(cwd, 'seed.txt'), 'committed')
  git('add', 'seed.txt')
  git('-c', 'user.name=Test', '-c', 'user.email=test@example.test', 'commit', '-qm', 'initial')
  writeFileSync(path.join(cwd, 'seed.txt'), 'parent edits')
  const response = await page.request.post('/api/sessions', {
   headers, data: { agent: 'native', cwd, model: 'openrouter:test/native', permissionMode: 'auto' },
  })
  expect(response.ok()).toBe(true)
  const parent = await response.json()
  const invalid = await page.request.post(`/api/sessions/${parent.id}/delegate`, {
   headers, data: { task: 'native worktree implementation', permissionMode: 'full-access', worktree: true },
  })
  expect(invalid.status()).toBe(400)
  expect(await invalid.json()).toMatchObject({ error: expect.stringContaining("parent's permissions") })

  await page.goto(`/s/${parent.id}?token=${token}`)
  await showSessionDetails(page)
  await page.getByRole('button', { name: 'Delegate task', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: 'Delegate task' })
  await dialog.getByLabel('Task', { exact: true }).fill('native worktree implementation')
  await dialog.getByRole('combobox', { name: 'Model', exact: true }).selectOption('openrouter:test/reviewer')
  await dialog.getByRole('combobox', { name: 'Permissions', exact: true }).selectOption('auto')
  await expect(dialog.getByRole('option', { name: 'Full access' })).toHaveCount(0)
  await dialog.getByLabel('Create worktree').check()
  await dialog.getByRole('button', { name: 'Start subagent' }).click()

  await page.locator('.chat .request.permission').getByRole('button', { name: 'Allow', exact: true }).click()
  await expect(page.getByText('finished on test/reviewer', { exact: true })).toBeVisible()
  const children = (await (await page.request.get('/api/sessions', { headers })).json())
   .filter((s: { parentId?: string }) => s.parentId === parent.id)
  expect(children).toHaveLength(1)
  const [child] = children
  expect(child).toMatchObject({ model: 'openrouter:test/reviewer', permissionMode: 'auto', worktree: { repo: cwd } })
  expect(child.cwd).toBe(child.worktree.path)
  expect(readFileSync(path.join(child.cwd, 'child.txt'), 'utf8')).toBe('model test/reviewer read committed')
  expect(existsSync(path.join(cwd, 'child.txt'))).toBe(false)

  await page.goto(`/s/${parent.id}?token=${token}`)
  await expect(page.getByText('worktree result received', { exact: true })).toBeVisible()
  await expect(page.getByText(/Background agent .* completed/)).toHaveCount(0)
 } finally {
  rmSync(cwd, { recursive: true, force: true })
 }
})


test('Native completes slash skills and reads the selected instructions', async ({ page, isMobile }) => {
 const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-skills-')))
 try {
  const skillDir = path.join(cwd, '.agents', 'skills', 'chart-probe')
  mkdirSync(skillDir, { recursive: true })
  writeFileSync(path.join(skillDir, 'SKILL.md'), '---\nname: chart-probe\ndescription: Plot the test metrics\n---\nchart-skill-loaded\n')
  const response = await page.request.post('/api/sessions', { headers, data: { agent: 'native', cwd, model: 'openrouter:test/native' } })
  expect(response.ok()).toBe(true)
  const session = await response.json()
  await page.goto(`/s/${session.id}?token=${token}`)
  const box = page.getByLabel('Message', { exact: true })
  await box.fill('/chart')
  await expect(page.getByRole('option', { name: /\/chart-probe/ })).toBeVisible()
  if (isMobile) await page.getByRole('option', { name: /\/chart-probe/ }).click()
  else await box.press('Tab')
  await expect(box).toHaveValue('/chart-probe ')
  await box.fill('/chart-probe plot results')
  await page.getByRole('button', { name: 'Send', exact: true }).click()
  await expect(page.locator('.item.assistant', { hasText: 'chart-skill-loaded' })).toBeVisible()
 } finally {
  rmSync(cwd, { recursive: true, force: true })
 }
})


test('Native delegates up to two levels and stops at leaf', async ({ page }) => {
 const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-depth-')))
 try {
  const response = await page.request.post('/api/sessions', { headers, data: { agent: 'native', cwd, model: 'openrouter:test/native', permissionMode: 'full-access' } })
  expect(response.ok()).toBe(true)
  const parent = await response.json()
  await page.goto(`/s/${parent.id}?token=${token}`)
  await page.getByLabel('Message', { exact: true }).fill('native delegation boundary')
  await page.getByRole('button', { name: 'Send', exact: true }).click()
  await expect(page.getByText('native: native delegation boundary', { exact: true })).toBeVisible({ timeout: 15_000 })
  const sessions = await (await page.request.get('/api/sessions', { headers })).json()
  const children = sessions.filter((s: { parentId?: string }) => s.parentId === parent.id)
  expect(children).toHaveLength(1)
  const grandchildren = sessions.filter((s: { parentId?: string }) => s.parentId === children[0].id)
  expect(grandchildren).toHaveLength(1)
  expect(grandchildren[0]).toMatchObject({ title: 'Leaf executor', permissionMode: 'full-access' })
  expect(sessions.filter((s: { parentId?: string }) => s.parentId === grandchildren[0].id)).toHaveLength(0)
  await page.goto(`/s/${grandchildren[0].id}?token=${token}`)
  await expect(page.getByText('executor boundary verified', { exact: true })).toBeVisible()
 } finally {
  rmSync(cwd, { recursive: true, force: true })
 }
})

test('Native plans, waits for delegated work and pursues a goal until audited', async ({ page }) => {
 const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-goal-')))
 try {
  const response = await page.request.post('/api/sessions', { headers, data: { agent: 'native', cwd, model: 'openrouter:test/native' } })
  expect(response.ok()).toBe(true)
  const session = await response.json()
  await page.goto(`/s/${session.id}?token=${token}`)
  const send = async (text: string) => { await page.getByLabel('Message', { exact: true }).fill(text); await page.getByRole('button', { name: 'Send', exact: true }).click() }
  await send('native plan')
  await expect(page.getByText('native: native plan', { exact: true })).toBeVisible()
  const plan = page.locator('.chat .item.plan')
  await expect(plan.getByRole('checkbox')).toHaveCount(2)
  await expect(plan.getByRole('listitem').filter({ hasText: 'Read the code' }).getByRole('checkbox')).toBeChecked()
  await expect(plan.getByRole('listitem').filter({ hasText: 'Write the fix' }).getByRole('checkbox')).not.toBeChecked()
  await expect(plan).toHaveCSS('text-transform', 'none')
  await send('native foreground')
  await expect(page.getByText('parent got: native: child task', { exact: true })).toBeVisible()
  await send('native background')
  await expect(page.getByText('launched: running', { exact: true })).toBeVisible()
  await expect(page.getByText('parent woke with the child result', { exact: true })).toBeVisible()
  await expect(page.getByRole('list', { name: 'Transcript' }).getByText(/^Background agent /)).toHaveCount(0)
  await expect(page.locator('.chat-meta .status')).toHaveText('idle')
  await page.getByLabel('Message', { exact: true }).fill('/go')
  await expect(page.getByRole('option', { name: /goal/ })).toBeVisible()
  await send('/goal native goal probe')
  await expect(page.getByText('goal step 1', { exact: true })).toBeVisible()
  await expect(page.getByText('goal step 2', { exact: true })).toBeVisible()
  await expect(page.getByText(/Goal active · continuation 1 of 20/)).toBeVisible()
  await expect(page.getByText(/Goal complete · continuation 1 of 20/)).toBeVisible()
  await expect(page.getByRole('region', { name: 'Session goal' }).getByText('probe verified', { exact: true })).toBeVisible()
  await expect(page.getByRole('region', { name: 'Session goal' })).toContainText('native goal probe')
  await expect(page.getByRole('region', { name: 'Session goal' }).getByText('Complete', { exact: true })).toBeVisible()
  await expect(page.locator('.chat-meta .status')).toHaveText('idle')
  await expect(page.getByText('goal step 3', { exact: true })).toHaveCount(0)
  await send('/goal')
  await expect(page.getByText(/Goal complete · continuation 1 of 20/)).toHaveCount(2)
  await send('/goal clear')
  await expect(page.getByText('Goal cleared.', { exact: true })).toBeVisible()
  await expect(page.getByRole('region', { name: 'Session goal' })).toHaveCount(0)
  await page.goto(`/overview?token=${token}`)
  await expect(page.locator('.attention-summary')).toBeVisible()
  const activity = page.getByRole('region', { name: 'Session activity' })
  await expect(activity).toBeVisible()
  await expect(activity.getByText(/^Subagent of /)).toHaveCount(0)
 } finally {
  rmSync(cwd, { recursive: true, force: true })
 }
})
test('Native limits shell output, groups grep hits and records automatic clearing', async ({ page }) => {
 const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-budget-')))
 try {
  writeFileSync(path.join(cwd, 'sample.txt'), 'needle\nother\nneedle\n')
  const response = await page.request.post('/api/sessions', {
   headers, data: { agent: 'native', cwd, model: 'openrouter:test/native', permissionMode: 'full-access' },
  })
  expect(response.ok()).toBe(true)
  const session = await response.json()
  await page.goto(`/s/${session.id}?token=${token}`)
  await page.getByLabel('Message', { exact: true }).fill('native output budget probe')
  await page.getByRole('button', { name: 'Send', exact: true }).click()
  await expect(page.getByText('Output budget verified', { exact: true })).toBeVisible()
  await page.reload()
  await page.getByRole('button', { name: 'Open context', exact: true }).click()
  const panel = page.getByRole('region', { name: 'Recorded session usage' })
  await expect(panel).toContainText('Automatic clearings1')
  await expect(panel).toContainText('Tool outputs cleared2')
  await expect(panel).toContainText(/Estimated tokens freed10,\d{3}/)
 } finally {
  rmSync(cwd, { recursive: true, force: true })
 }
})

test('Native checks context and requests a focused checkpoint within one turn', async ({ page }) => {
 const response = await page.request.post('/api/sessions', {
  headers, data: { agent: 'native', cwd: process.cwd(), model: 'openrouter:test/native' },
 })
 expect(response.ok()).toBe(true)
 const session = await response.json()
 await page.goto(`/s/${session.id}?token=${token}`)
 await page.getByLabel('Message', { exact: true }).fill('native checkpoint probe ' + 'earlier details '.repeat(140))
 await page.getByRole('button', { name: 'Send', exact: true }).click()
 const reply = page.getByText('Continued from parser checkpoint', { exact: true })
 await expect(reply).toBeVisible()
 await page.reload()
 await expect(reply).toBeVisible()
})

test('Native shows model context, usage and compaction in the context panel', async ({ page }) => {
 const response = await page.request.post('/api/sessions', {
  headers, data: { agent: 'native', cwd: process.cwd(), model: 'openrouter:test/native' },
 })
 expect(response.ok()).toBe(true)
 const source = await response.json()
 await page.goto(`/s/${source.id}?token=${token}`)
 const send = async (text: string) => {
  await page.getByLabel('Message', { exact: true }).fill(text)
  await page.getByRole('button', { name: 'Send', exact: true }).click()
 }
 await send('native context probe ' + 'earlier conversation '.repeat(5000))
 await expect(page.getByText('Context probe reply', { exact: true })).toHaveCount(1)
 await send('native context probe follow-up')
 await expect(page.getByText('Context probe reply', { exact: true })).toHaveCount(2)
 const open = page.getByRole('button', { name: 'Open context', exact: true })
 await open.click()
 const panel = page.getByRole('region', { name: 'Context details' })
 const meter = panel.getByRole('meter')
 await expect(meter).toHaveAttribute('max', '64000')
 const before = Number(await meter.getAttribute('value'))
 expect(before).toBeGreaterThanOrEqual(24000)
 expect(before).toBeLessThan(24100)
 const last = panel.getByRole('region', { name: 'Last model reply' })
 await expect(last).toContainText('24,000')
 await expect(last).toContainText('500')
 await expect(last).toContainText('20')
 await expect(panel.getByText('$0.0048', { exact: true })).toBeVisible()
 await panel.getByRole('button', { name: 'Close context', exact: true }).click()
 await send('/compact')
 await expect(page.getByText('Context compacted.', { exact: true })).toBeVisible()
 await open.click()
 await expect.poll(async () => Number(await meter.getAttribute('value'))).toBeLessThan(before)
 await expect(last).toContainText('24,000')
 await expect(panel.getByText('$0.0048 reported', { exact: true })).toBeVisible()
 await page.reload()
 if (!(await panel.isVisible())) await open.click()
 await expect(meter).toHaveAttribute('max', '64000')
 await expect.poll(async () => Number(await meter.getAttribute('value'))).toBeLessThan(before)
})

test('Native starts, edits, resumes and removes a goal from the composer', async ({ page }) => {
 const response = await page.request.post('/api/sessions', {
  headers, data: { agent: 'native', cwd: process.cwd(), model: 'openrouter:test/native' },
 })
 expect(response.ok()).toBe(true)
 const session = await response.json()
 await page.goto(`/s/${session.id}?token=${token}`)
 await showPane(page, 'Sessions')
 await openSettingsCategory(page, 'Projects & automation')
 const appSettings = page.getByRole('dialog', { name: 'Settings', exact: true })
 await appSettings.getByLabel('Default goal token budget').fill('1')
 await appSettings.getByRole('button', { name: 'Close', exact: true }).click()
 await showPane(page, 'Chat')
 await page.getByRole('button', { name: 'Run as goal', exact: true }).click()
 await expect(page.getByLabel('Goal token budget')).toHaveValue('1')
 await page.getByLabel('Message', { exact: true }).fill('native goal UI probe')
 await page.getByRole('button', { name: 'Start goal', exact: true }).click()
 const strip = page.getByRole('region', { name: 'Session goal' })
 await expect(strip.getByText('Budget reached', { exact: true })).toBeVisible()
 await expect(strip).toContainText('15 of 1 tokens')
 await page.reload()
 await expect(strip).toContainText('native goal UI probe')
 await strip.getByRole('button', { name: 'Goal settings' }).click()
 const dialog = page.getByRole('dialog', { name: 'Goal settings' })
 await dialog.getByLabel('Objective').fill('native goal UI probe with verified results')
 await dialog.getByLabel('Goal token budget').fill('200')
 await dialog.getByRole('button', { name: 'Save changes' }).click()
 await expect(strip).toContainText('15 of 200 tokens')
 await strip.getByRole('button', { name: 'Resume goal' }).click()
 await expect(strip.getByText('Complete', { exact: true })).toBeVisible()
 await expect(strip).toContainText('native goal UI probe with verified results')
 await strip.getByRole('button', { name: 'Goal settings' }).click()
 await dialog.getByRole('button', { name: 'Remove goal' }).click()
 await expect(strip).toHaveCount(0)
 await page.getByRole('button', { name: 'Run as goal', exact: true }).click()
 await page.getByLabel('Message', { exact: true }).fill('native paused goal probe')
 await page.getByRole('button', { name: 'Start goal', exact: true }).click()
 await expect(strip.getByText('Active', { exact: true })).toBeVisible()
 await strip.getByRole('button', { name: 'Pause goal' }).click()
 await expect(strip.getByText('Paused', { exact: true })).toBeVisible()
 await page.getByLabel('Message', { exact: true }).fill('regular follow-up')
 await page.getByRole('button', { name: 'Send', exact: true }).click()
 await expect(page.getByText('native: regular follow-up', { exact: true })).toBeVisible()
 await expect(strip.getByText('Paused', { exact: true })).toBeVisible()
})
