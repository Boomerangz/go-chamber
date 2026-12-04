import { expect, test, type Locator } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { mkdtempSync, realpathSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'
import { openNewSession, showPane } from './pane'

// The sessions list keeps each row's facts on their own lines: what waits for
// the owner reads in full, and what is only context (a branch) yields.

const env = { ...process.env, GIT_AUTHOR_NAME: 't', GIT_AUTHOR_EMAIL: 't@t', GIT_COMMITTER_NAME: 't', GIT_COMMITTER_EMAIL: 't@t' }

function newRepo(): string {
  const repo = path.join(realpathSync(mkdtempSync(path.join(tmpdir(), 'gc-fit-'))), 'app')
  execFileSync('git', ['init', '-q', '-b', 'main', repo], { env })
  writeFileSync(path.join(repo, 'README.md'), 'hello\n')
  execFileSync('git', ['add', '.'], { cwd: repo, env })
  execFileSync('git', ['commit', '-q', '-m', 'init'], { cwd: repo, env })
  return repo
}

async function box(l: Locator) {
  const b = await l.boundingBox()
  if (!b) throw new Error('not rendered')
  return b
}

test('the folder field shows the end of a long path, also when the form unfolds on a phone', async ({ page }) => {
  const dir = path.join(realpathSync(mkdtempSync(path.join(tmpdir(), 'gc-field-'))), 'a-rather-long-folder-name', 'the-project-at-the-end')
  execFileSync('mkdir', ['-p', dir])
  const headers = { Authorization: `Bearer ${token}` }
  const created = await page.request.post('/api/sessions', { headers, data: { agent: 'claude', cwd: dir } })
  const { id } = (await created.json()) as { id: string }
  await page.goto(`/?token=${token}`)
  await page.goto(`/s/${id}`)
  await showPane(page, 'Sessions')
  await openNewSession(page)
  const input = page.getByLabel('Working directory')
  await expect(input).toHaveValue(dir)
  await expect
    .poll(() => input.evaluate((e: HTMLInputElement) => e.scrollWidth - e.clientWidth - e.scrollLeft))
    .toBeLessThanOrEqual(1)
  expect(await input.evaluate((e: HTMLInputElement) => e.scrollLeft)).toBeGreaterThan(0)
})

test('on a phone, the list moves as one block when the new-session form unfolds', async ({ page }, info) => {
  test.skip(info.project.name !== 'mobile', 'the form folds on a phone only')
  const dir = realpathSync(mkdtempSync(path.join(tmpdir(), 'gc-block-')))
  const headers = { Authorization: `Bearer ${token}` }
  for (let i = 0; i < 2; i++) await page.request.post('/api/sessions', { headers, data: { agent: 'claude', cwd: dir } })
  await page.goto(`/?token=${token}`)
  await showPane(page, 'Sessions')
  const open = page.locator('.new-session-open')
  await expect(open).toHaveAttribute('aria-expanded', 'false')
  // its own group: other specs on the shared server add rows to theirs
  const label = `Project ${path.basename(dir)}`
  const group = page.getByRole('region', { name: label })
  await expect(group.locator('.sessions > li').first()).toBeVisible()
  // record the gap between the group's header and its first row, every frame
  await page.evaluate((label) => {
    const g = document.querySelector(`[aria-label="${label}"]`)!
    const gaps: number[] = []
    ;(window as unknown as { gaps: number[] }).gaps = gaps
    const t0 = performance.now()
    const tick = () => {
      const h = g.querySelector('.group-header')!.getBoundingClientRect().top
      const r = g.querySelector('.sessions > li')!.getBoundingClientRect().top
      gaps.push(Math.round(r - h))
      if (performance.now() - t0 < 700) requestAnimationFrame(tick)
    }
    requestAnimationFrame(tick)
  }, label)
  await open.click()
  await page.waitForTimeout(800)
  const gaps = await page.evaluate(() => (window as unknown as { gaps: number[] }).gaps)
  expect(gaps.length).toBeGreaterThan(5)
  expect(Math.max(...gaps) - Math.min(...gaps)).toBeLessThanOrEqual(1)
})

test('a quota window that reset says when, and the footer still fits', async ({ page }) => {
  const past = new Date(Date.now() - 16 * 86_400_000).toISOString()
  await page.route('**/api/quotas', (route) =>
    route.fulfill({
      json: [
        { agent: 'claude', windows: [{ name: 'five_hour', usedPct: 30, resetsAt: past }, { name: 'seven_day', usedPct: 12, resetsAt: past }] },
        { agent: 'codex', windows: [{ name: 'primary', usedPct: 64, status: '300m', resetsAt: past }] },
      ],
    }),
  )
  await page.goto(`/?token=${token}`)
  await showPane(page, 'Sessions')
  const summary = page.locator('.quotas-details summary')
  await expect(summary).toContainText('awaiting update')
  await expect(summary.locator('.quota-when').filter({ hasText: /reset$/ })).toHaveCount(0)
  const s = await box(summary)
  for (const mini of await summary.locator('.quota-mini').all()) {
    const m = await box(mini)
    expect(m.x + m.width).toBeLessThanOrEqual(s.x + s.width + 0.5)
  }
})

test('a waiting worktree row keeps "waiting for you" on one line; the branch yields', async ({ page }, info) => {
  const repo = newRepo()
  await page.goto(`/?token=${token}`)
  await showPane(page, 'Sessions')
  await openNewSession(page)
  await page.getByLabel('Working directory').fill(repo)
  await page.getByLabel('In a new worktree').check()
  await page.getByLabel('Branch name').fill(`add-the-quarterly-billing-export-${info.project.name}-${Date.now()}`)
  await page.getByRole('button', { name: 'New session', exact: true }).click()
  await page.getByLabel('Message', { exact: true }).fill('ask me something')
  await page.getByRole('button', { name: 'Send', exact: true }).click()
  await expect(page.locator('legend', { hasText: 'Which option should we use?' })).toBeVisible()

  await showPane(page, 'Sessions')
  const row = page.locator('.session.active')
  const status = row.locator('.session-status-waiting')
  await expect(status).toHaveText('waiting for you')
  const [s, t, r] = await Promise.all([box(status), box(row.locator('.session-time')), box(row)])
  // one line: as tall as the time beside it
  expect(s.height).toBeLessThanOrEqual(t.height + 1)
  // the branch is the one cut, and the row's facts stay inside the row
  const branch = row.locator('.session-branch')
  expect(await branch.evaluate((e) => e.scrollWidth > e.clientWidth)).toBe(true)
  expect(t.x + t.width).toBeLessThanOrEqual(r.x + r.width)
})

test('an unread interrupted request keeps its status, count, new mark and age inside a narrow row', async ({ page, isMobile }) => {
  test.skip(isMobile, 'desktop sidebar')
  const headers = { Authorization: `Bearer ${token}` }
  const dir = realpathSync(mkdtempSync(path.join(tmpdir(), 'gc-unread-row-')))
  await page.setViewportSize({ width: 900, height: 800 })
  await page.goto(`/?token=${token}`)
  const created = await page.request.post('/api/sessions', { headers, data: { agent: 'claude', cwd: dir } })
  const { id } = await created.json() as { id: string }
  await page.request.post(`/api/sessions/${id}/messages`, { headers, data: { text: 'crash while asking' } })
  const row = page.locator(`[data-session="${id}"]`)
  await expect(row.locator('.session-status-waiting')).toBeVisible()
  await expect(row.locator('.badge')).toBeVisible()
  await expect(row.locator('.session-unseen')).toBeVisible()
  await expect.poll(() => row.evaluate((el) => {
    const edge = el.getBoundingClientRect().right - 6
    return [...el.querySelectorAll('.session-meta > *')].every((child) => child.getBoundingClientRect().right <= edge)
  })).toBe(true)
})

test('at 900 and 1024px, waiting rows (archived too) and the footer stay inside the sidebar', async ({ page }) => {
  test.skip(page.viewportSize()!.width <= 720, 'the narrow sidebar is a desktop width')
  const dir = realpathSync(mkdtempSync(path.join(tmpdir(), 'gc-narrow-')))
  const headers = { Authorization: `Bearer ${token}` }
  const past = new Date(Date.now() - 15 * 86_400_000).toISOString()
  await page.route('**/api/quotas', (route) =>
    route.fulfill({
      json: [
        { agent: 'claude', windows: [{ name: 'five_hour', usedPct: 30, resetsAt: past }] },
        { agent: 'codex', windows: [{ name: 'primary', usedPct: 25, status: '300m', resetsAt: past }] },
      ],
    }),
  )
  await page.goto(`/?token=${token}`)
  const ask = async () => {
    const { id } = (await (await page.request.post('/api/sessions', { headers, data: { agent: 'claude', cwd: dir } })).json()) as { id: string }
    await page.goto(`/s/${id}`)
    await page.getByLabel('Message', { exact: true }).fill('ask me something')
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await expect(page.locator('legend', { hasText: 'Which option should we use?' })).toBeVisible()
    return id
  }
  await ask()
  const away = await ask()
  await page.request.post(`/api/sessions/${away}/archive`, { headers })
  for (const width of [900, 1024]) {
    await page.setViewportSize({ width, height: 800 })
    const archived = page.locator('details.archived')
    if ((await archived.getAttribute('open')) === null) await archived.locator('summary').click()
    await expect(page.locator('.archived-list .session-status-waiting').first()).toBeVisible()
    const spills = await page.evaluate(() => {
      const out: string[] = []
      const sidebar = document.querySelector('.sidebar')!.getBoundingClientRect()
      for (const row of document.querySelectorAll<HTMLElement>('.sidebar .session')) {
        const r = row.getBoundingClientRect()
        for (const el of row.querySelectorAll<HTMLElement>('.session-meta > *')) {
          const b = el.getBoundingClientRect()
          if (b.width > 0 && b.right > r.right - 6) out.push(`row ${row.textContent}: ${el.className} ends at ${b.right} > ${r.right}`)
        }
      }
      const footer = document.querySelector<HTMLElement>('.sidebar-footer')!
      if (footer.scrollWidth > footer.clientWidth) out.push(`footer scrolls ${footer.scrollWidth} > ${footer.clientWidth}`)
      for (const el of footer.querySelectorAll<HTMLElement>('*')) {
        const b = el.getBoundingClientRect()
        if (b.width > 0 && b.right > sidebar.right + 0.5) out.push(`footer ${el.className || el.tagName} ends at ${b.right} > ${sidebar.right}`)
      }
      return out
    })
    expect(spills, `at ${width}px`).toEqual([])
    // A waiting row still says so, and its count shows.
    const row = page.locator('.groups .session').filter({ has: page.locator('.session-status-waiting') }).first()
    await expect(row.locator('.status-word')).toBeVisible()
    await expect(row.locator('.badge')).toBeVisible()
  }
})

// A worktree row's age reads whole beside its branch, and a removed
// worktree's row still names its branch, at the sidebar's narrow widths.
test('worktree rows keep their age and branch, removed or not', async ({ page, isMobile }) => {
  test.skip(isMobile, 'the sidebar beside the chat')
  const repo = newRepo()
  const headers = { Authorization: `Bearer ${token}` }
  const branches = ['feature-a', 'feature-b']
  const ids: string[] = []
  for (const branch of branches) {
    const res = await page.request.post('/api/worktrees', { headers, data: { agent: 'claude', cwd: repo, branch } })
    ids.push(((await res.json()) as { id: string }).id)
  }
  expect((await page.request.delete(`/api/sessions/${ids[1]}/worktree?force=1`, { headers })).status()).toBe(200)
  await page.goto(`/?token=${token}`)
  // to the fraction of a pixel: an ellipsis shows for a box 0.1px short
  const cut = (l: Locator) =>
    l.evaluate((e) => {
      const r = document.createRange()
      r.selectNodeContents(e)
      return e.scrollWidth > e.clientWidth || r.getBoundingClientRect().width > e.getBoundingClientRect().width + 0.01
    })
  for (const width of [1024, 1280]) {
    await page.setViewportSize({ width, height: 900 })
    for (const branch of branches) {
      const row = page.locator('.groups button.session').filter({ has: page.locator('.session-branch', { hasText: branch }) })
      await expect(row).toBeVisible()
      const what = `${width} ${branch}`
      await expect.poll(() => cut(row.locator('.session-time')), { message: `${what} time` }).toBe(false)
      const name = row.locator('.session-branch')
      await expect.poll(() => cut(name), { message: `${what} branch` }).toBe(false)
      const b = await box(name)
      const t = await box(row.locator('.session-time'))
      expect(b.x + b.width, what).toBeLessThanOrEqual(t.x)
    }
  }
})

// The sessions own the column: at a laptop's height the chrome around the
// list (view links above, accounts and settings below) leaves it most of the
// sidebar. Stacked view links and a second footer row took it under half.
test('at 1024x768 the session list keeps at least 60% of the sidebar', async ({ page, isMobile }) => {
  test.skip(isMobile, 'the sidebar beside the chat')
  await page.route('**/api/quotas', (route) =>
    route.fulfill({ json: [{ agent: 'claude', windows: [{ name: 'five_hour', usedPct: 30, resetsAt: new Date(Date.now() + 3_600_000).toISOString() }] }] }),
  )
  await page.setViewportSize({ width: 1024, height: 768 })
  await page.goto(`/?token=${token}`)
  await expect(page.locator('.sidebar-footer .quota-mini')).toHaveCount(1)
  await expect(page.locator('.new-session-open')).toHaveAttribute('aria-expanded', 'false')
  const share = () => page.evaluate(() => {
    const height = (sel: string) => document.querySelector(sel)!.getBoundingClientRect().height
    return height('.sidebar-body') / height('.sidebar')
  })
  await expect.poll(share).toBeGreaterThanOrEqual(0.6)
  // the view links read as two short columns, none cut
  const cut = await page.locator('.sidebar-nav button').evaluateAll((all) => all.filter((b) => b.scrollWidth > b.clientWidth).length)
  expect(cut).toBe(0)
})
