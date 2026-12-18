import { expect, test, type Locator, type Page } from '@playwright/test'
import { mkdirSync, mkdtempSync, realpathSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'
import { requestsButton, openNewSession, showPane, chooseAppMenu } from './pane'

// DESIGN.md's shared rules, checked where jsdom can't: one look for a
// choice, one disabled style, one way to draw keys, mono only for code and paths.

const headers = { Authorization: `Bearer ${token}` }

async function newSession(page: Page) {
  await page.goto(`/?token=${token}`)
  await openNewSession(page)
  await page.getByLabel('Working directory').fill('/tmp')
  await page.getByRole('button', { name: 'New session', exact: true }).click()
  await expect(page.getByLabel('Message', { exact: true })).toBeVisible()
}

async function say(page: Page, text: string) {
  await page.getByLabel('Message', { exact: true }).fill(text)
  await page.getByRole('button', { name: 'Send', exact: true }).click()
}

const box = (l: Locator) => l.evaluate((el) => el.getBoundingClientRect().toJSON() as DOMRect)

// look is what a choice control draws: its own square, never the browser's.
function look(l: Locator) {
  return l.evaluate((el) => {
    const s = getComputedStyle(el)
    return {
      appearance: s.appearance,
      radius: s.borderTopLeftRadius,
      width: el.getBoundingClientRect().width,
      background: s.backgroundColor,
      sheet: getComputedStyle(document.body).backgroundColor,
    }
  })
}

for (const scheme of ['light', 'dark'] as const) {
  test(`a question's options and a checkbox are DESIGN's squares, not the browser's (${scheme})`, async ({ page }) => {
    await page.emulateMedia({ colorScheme: scheme })
    await newSession(page)
    // the new-session checkbox: an empty square on the sheet
    await showPane(page, 'Sessions')
    await openNewSession(page)
    const check = page.getByRole('checkbox', { name: /In a new worktree/ })
    const unchecked = await look(check)
    expect(unchecked.appearance).toBe('none')
    expect(unchecked.radius).toBe('1px')
    expect(unchecked.background).toBe(unchecked.sheet)
    await page.getByRole('dialog', { name: 'New session' }).getByRole('button', { name: 'Cancel' }).click()
    await showPane(page, 'Chat')

    await say(page, 'ask me something')
    const alpha = page.getByRole('radio', { name: /Alpha/ })
    const beta = page.getByRole('radio', { name: /Beta/ })
    await expect(alpha).toBeVisible()
    const rest = await look(beta)
    expect(rest.appearance).toBe('none')
    expect(rest.radius).toBe('1px')
    expect(rest.width).toBeLessThanOrEqual(14)
    // unchecked is the sheet itself: nothing that reads as chosen
    expect(rest.background).toBe(rest.sheet)
    await beta.click()
    await expect(beta).toBeChecked()
    // past the colour transition, a checked one is filled
    await expect.poll(async () => (await look(beta)).background).not.toBe(rest.sheet)
    // still a native radio group: the arrows move the choice
    await beta.focus()
    await page.keyboard.press('ArrowUp')
    await expect(alpha).toBeChecked()
  })
}

test('terminal mode: Browse stays a small button inside the folder field', async ({ page }) => {
  await page.goto(`/terminal?token=${token}`)
  const field = page.locator('.new-terminal .folder-field')
  await expect(field).toBeVisible()
  const browse = field.getByRole('button', { name: /Browse/ })
  const [f, b] = [await box(field), await box(browse)]
  expect(b.width).toBeLessThan(90)
  expect(f.right - b.right).toBeLessThan(12)
})

test('the request tray names the command and scope and fits the answer controls', async ({ page, isMobile }) => {
  if (!isMobile) await page.setViewportSize({ width: 1440, height: 900 })
  await newSession(page)
  // the tray lists every session's requests on the one server: this test's
  // row is found by its session's title, not as whichever row is first
  const title = `tray row ${Date.now()}: please permission`
  await say(page, title)
  await expect(page.locator('.request.permission')).toBeVisible()
  await requestsButton(page).click()
  const row = page
    .getByRole('complementary', { name: 'Pending requests' })
    .locator('li')
    .filter({ has: page.locator('.request-session', { hasText: title }) })
  const actions = row.locator('.tray-actions')
  await expect(row.locator('.request-kind')).toHaveText(/Approval.*Bash/)
  await expect(row.locator('.request-label code')).toBeVisible()
  await expect(actions.getByRole('button', { name: 'Allow Bash for session' })).toBeVisible()
  const boxes = await actions.locator('button').evaluateAll((els) => els.map((el) => el.getBoundingClientRect().toJSON() as DOMRect))
  expect(boxes).toHaveLength(3)
  if (isMobile) expect(boxes.every((target) => target.height >= 44 && target.width >= 44)).toBe(true)
  else expect(new Set(boxes.map((target) => Math.round(target.top))).size).toBe(1)
  await actions.getByRole('button', { name: 'Deny' }).click()
  await row.getByRole('button', { name: 'Confirm deny' }).click()
})

test('a failed offscreen session remains visible after reload', async ({ page, isMobile }, info) => {
  const folder = info.outputPath('failed-session')
  mkdirSync(folder, { recursive: true })
  const create = async () => {
    const response = await page.request.post('/api/sessions', { headers, data: { agent: 'claude', cwd: folder } })
    expect(response.ok()).toBe(true)
    return (await response.json()).id as string
  }
  const failed = await create()
  await page.goto(`/s/${failed}?token=${token}`)
  const title = `fail this turn (${info.project.name})`
  await say(page, title)
  await expect.poll(async () => {
    const response = await page.request.get(`/api/sessions/${failed}`, { headers })
    return (await response.json()).lastTurnFailed
  }).toBe(true)
  for (let i = 0; i < 6; i++) await create()
  await page.goto(`/?token=${token}`)
  await showPane(page, 'Sessions')
  const row = page.locator(`button[data-session="${failed}"]`)
  await expect(row).toHaveAccessibleName(/fail this turn.*Claude/)
  await expect(row.getByText('failed', { exact: true })).toBeVisible()
  // The word itself is on the row, not clipped behind the mark: a failed
  // session must not differ from an idle one by colour alone.
  const word = row.locator('.session-status-failed')
  expect(await word.evaluate((el) => el.scrollWidth <= el.clientWidth + 1 && el.getBoundingClientRect().width > 30)).toBe(true)
  await expect(word).toHaveAttribute('title', /failed/)
  if (isMobile) await showPane(page, 'Overview')
  else {
    await page.keyboard.press('ControlOrMeta+k')
    const switcher = page.getByRole('dialog', { name: 'Go to session or terminal' })
    await expect(switcher.getByRole('option').filter({ hasText: title }).getByText('failed', { exact: true })).toBeVisible()
    await page.keyboard.press('Escape')
    await page.getByRole('button', { name: 'Overview', exact: true }).click()
  }
  await expect(page.getByRole('region', { name: 'Needs a look' }).getByRole('button', { name: title, exact: true })).toBeVisible()
})

test('Server links the live Claude process to its session', async ({ page, isMobile }, info) => {
  await newSession(page)
  const title = `inspect process ${info.project.name} permission`
  await say(page, title)
  await expect(page.locator('.request.permission')).toBeVisible()
  if (isMobile) await showPane(page, 'Sessions')
  await chooseAppMenu(page, 'Server')
  const server = page.getByRole('main', { name: 'Server monitoring' })
  const session = server.getByRole('button', { name: title, exact: true })
  await expect(session).toBeVisible({ timeout: 12_000 })
  await expect(server.getByRole('row').filter({ has: page.getByRole('button', { name: title, exact: true }) }).getByText('claude', { exact: true })).toBeVisible()
  await session.click()
  await expect(page.getByRole('main', { name: 'Chat' }).getByRole('heading', { name: title })).toBeVisible()
  await page.getByRole('button', { name: 'Deny', exact: true }).click()
  await page.getByRole('button', { name: 'Confirm deny' }).click()
})

test('a gone folder reads as a label, the path in mono on its own line, then why', async ({ page }, info) => {
  const cwd = path.join(realpathSync(mkdtempSync(path.join(tmpdir(), 'gc-e2e-'))), `gone-rules-${info.project.name}`)
  mkdirSync(cwd)
  const made = (await (await page.request.post('/api/sessions', { headers, data: { agent: 'claude', cwd } })).json()) as { id: string }
  rmSync(cwd, { recursive: true, force: true })
  await page.goto(`/s/${made.id}?token=${token}`)
  const gone = page.getByRole('group', { name: 'Folder gone' })
  await expect(gone).toBeVisible()
  // no separator left hanging at a line's end
  expect(await gone.locator('p').first().innerText()).not.toMatch(/·\s*$/m)
  const kw = gone.locator('.worktree-gone-kw')
  const where = gone.locator('.gone-path')
  const why = gone.locator('.gone-why')
  await expect(why).toHaveText(/no longer exists/)
  expect((await box(where)).top).toBeGreaterThanOrEqual((await box(kw)).bottom - 1)
  expect((await box(why)).top).toBeGreaterThanOrEqual((await box(where)).bottom - 1)
  expect(await where.evaluate((el) => getComputedStyle(el).fontFamily)).toMatch(/PT Mono/)
})

test('chrome is the system face: folded summaries and buttons are not mono, the file name is', async ({ page }) => {
  await newSession(page)
  await say(page, 'edit some files')
  await expect(page.locator('.item.assistant', { hasText: 'edited a.go' })).toBeVisible()
  const font = (l: Locator) => l.evaluate((el) => getComputedStyle(el).fontFamily)
  expect(await font(page.locator('.item.file .item-output > summary').first())).not.toMatch(/PT Mono/)
  expect(await font(page.getByRole('button', { name: 'Send', exact: true }))).not.toMatch(/PT Mono/)
  expect(await font(page.locator('.item.file code').first())).toMatch(/PT Mono/)
})

test('key hints: one key per box, the same gap before their words', async ({ page, isMobile }) => {
  test.skip(isMobile, 'a touch screen shows no key hints')
  await newSession(page)
  // the gap between a hint's last box and its word, in the composer and the switcher
  const gapAfter = (l: Locator) =>
    l.evaluate((el) => {
      const keys = el.querySelectorAll('kbd')
      const last = keys[keys.length - 1]!
      const word = el.querySelector('.keys-label')!
      return Math.round(word.getBoundingClientRect().left - last.getBoundingClientRect().right)
    })
  const composer = await gapAfter(page.locator('.chat-hint-keys .keys').first())
  await page.keyboard.press('ControlOrMeta+k')
  const switcher = await gapAfter(page.locator('.switcher-foot .keys').first())
  expect(composer).toBeGreaterThanOrEqual(3)
  expect(composer).toBe(switcher)
  await page.keyboard.press('Escape')
})

test('a subagent’s Stop is a bordered danger button right after its line', async ({ page }) => {
  await newSession(page)
  await say(page, 'run a subagent')
  const stop = page.locator('.subagent .stop-task')
  await expect(stop).toBeVisible()
  expect(await stop.evaluate((el) => el.classList.contains('btn-danger'))).toBe(true)
  expect(await stop.evaluate((el) => getComputedStyle(el).borderTopStyle)).toBe('solid')
  const head = await box(page.locator('.subagent .subagent-head').first())
  const s = await box(stop)
  // not pushed to the far edge of the column
  expect(head.right - s.right).toBeGreaterThan(40)
})

test('disabled controls are ink-3 on a rule border, never faded or filled', async ({ page }) => {
  await page.goto(`/?token=${token}`)
  await page.getByRole('heading', { name: 'DSX', exact: true }).waitFor()
  await page.evaluate(() => {
    const box = document.createElement('div')
    box.id = 'probe'
    box.style.cssText = 'position:fixed;left:200px;top:200px;z-index:99;display:flex;gap:8px;background:var(--paper);padding:8px'
    box.innerHTML =
      '<button class="btn btn-primary" disabled>Primary</button><button class="btn" disabled>Plain</button>' +
      '<div class="segmented"><button disabled>Seg</button><button>Live</button></div><button class="rail-btn" disabled>R</button>'
    document.body.append(box)
  })
  const style = (name: string) =>
    page.getByRole('button', { name, exact: true }).evaluate((el) => {
      const s = getComputedStyle(el)
      return { color: s.color, background: s.backgroundColor, border: s.borderTopColor, opacity: s.opacity }
    })
  const plain = await style('Plain')
  const primary = await style('Primary')
  expect(primary.color).toBe(plain.color)
  expect(primary.border).toBe(plain.border)
  expect(primary.background).toBe(plain.background)
  for (const name of ['Seg', 'R']) {
    const s = await style(name)
    expect(s.opacity, name).toBe('1')
    expect(s.color, name).toBe(plain.color)
  }
  // a live segment is not drawn like a disabled one
  expect((await style('Live')).color).not.toBe(plain.color)
})

test('a count on a mode tab moves no tab', async ({ page, isMobile }) => {
  test.skip(isMobile, 'the centred desktop switch')
  await page.addInitScript(() => Object.defineProperty(window, 'RTCPeerConnection', { value: undefined }))
  const term = await page.request.post('/api/terminals', { headers, data: { cwd: '/tmp', cols: 80, rows: 24 } })
  expect(term.ok()).toBe(true)
  const { id } = (await term.json()) as { id: string }
  try {
    await page.setViewportSize({ width: 1440, height: 900 })
    await page.goto(`/?token=${token}`)
    const modes = page.getByRole('radiogroup', { name: 'Mode' })
    await expect(modes.locator('.count')).toBeVisible()
    const { counted, uncounted } = await modes.evaluate((element) => {
      const labels = () => [...element.querySelectorAll('[role="radio"]')].map((b) => {
        const r = document.createRange()
        r.selectNodeContents(b.firstChild!)
        return Math.round(r.getBoundingClientRect().left)
      })
      // Compare in the same frame so a live update to the adjacent toolbar cannot shift both measurements.
      const counted = labels()
      const style = document.createElement('style')
      style.textContent = '.mode-switch .count, .mode-switch .badge { display: none !important; }'
      document.head.append(style)
      try { return { counted, uncounted: labels() } } finally { style.remove() }
    })
    expect(uncounted).toEqual(counted)
    const tab = await box(modes.getByRole('radio', { name: /^Terminal/ }))
    const count = await box(modes.locator('.count'))
    expect(count.left).toBeGreaterThanOrEqual(tab.left)
    expect(count.right).toBeLessThanOrEqual(tab.right + 0.5)
  } finally {
    await page.request.delete(`/api/terminals/${id}`, { headers })
  }
})

test('"No uncommitted changes" lines up with the CHANGES label', async ({ page, isMobile }) => {
  test.skip(isMobile, 'the desktop dock')
  await page.setViewportSize({ width: 1440, height: 900 })
  const repo = realpathSync(mkdtempSync(path.join(tmpdir(), 'gc-e2e-')))
  const { execFileSync } = await import('node:child_process')
  execFileSync('git', ['init', '-q', repo])
  await page.goto(`/?token=${token}`)
  await openNewSession(page)
  await page.getByLabel('Working directory').fill(repo)
  await page.getByRole('button', { name: 'New session', exact: true }).click()
  await expect(page.getByLabel('Message', { exact: true })).toBeVisible()
  await page.getByRole('toolbar', { name: 'Dock' }).getByRole('button', { name: /^Changes/ }).click()
  const panel = page.getByRole('region', { name: 'Changes' })
  const none = panel.getByText('No uncommitted changes', { exact: true })
  await expect(none).toBeVisible()
  const label = await box(panel.locator('.section-title').first())
  expect(Math.abs((await box(none)).left - label.left)).toBeLessThanOrEqual(1)
})

test('a permission card that takes focus draws one frame, not a ring around its border', async ({ page, isMobile }) => {
  test.skip(isMobile, 'a touch screen focuses no card')
  await newSession(page)
  await say(page, 'please permission')
  const card = page.locator('.request.permission')
  await expect(card).toBeFocused()
  expect(await card.evaluate((el) => getComputedStyle(el).outlineStyle)).toBe('none')
  // the focus still shows: its own frame doubles
  expect(await card.evaluate((el) => getComputedStyle(el).boxShadow)).not.toBe('none')
  await page.waitForTimeout(700)
  await page.keyboard.press('d')
  await expect(page.getByLabel('Deny reason')).toBeVisible()
})

// The type scale: few steps, far enough apart to carry different jobs. The
// session title is a quiet heading, a step above the transcript, not a
// headline; the REQUIRES block leads as the one thing that needs you; the
// chrome uses the scale's sizes and nothing between.
const SCALE = ['11px', '11.5px', '12px', '13px', '14px', '15px', '16px', '18px', '20px', '26px']

test('type keeps to the scale, the session title and the REQUIRES title lead', async ({ page, isMobile }) => {
  await newSession(page)
  await say(page, 'please permission')
  await expect(page.locator('.request.permission')).toBeVisible()
  const size = (sel: string) => page.locator(sel).first().evaluate((el) => parseFloat(getComputedStyle(el).fontSize))
  const transcript = await size('.item.user, .row-user_message .item')
  expect(await size('.chat-heading h2')).toBe(isMobile ? 16 : 18)
  expect(await size('.chat-heading h2')).toBeGreaterThan(transcript)
  expect(await size('.request-title')).toBeGreaterThanOrEqual(18)
  expect(await size('.request-kw')).toBeGreaterThanOrEqual(13)
  const off = await page.evaluate((scale) => {
    const out = new Set<string>()
    for (const el of document.querySelectorAll<HTMLElement>('body *')) {
      if (el.closest('.md, pre, code, kbd, .xterm, svg, .sr-only') || !el.childNodes.length) continue
      const text = [...el.childNodes].some((n) => n.nodeType === Node.TEXT_NODE && n.textContent!.trim())
      if (!text || !el.getClientRects().length) continue
      const fs = getComputedStyle(el).fontSize
      if (!scale.includes(fs)) out.add(`${fs} ${el.tagName.toLowerCase()}.${[...el.classList].join('.')}`)
    }
    return [...out]
  }, SCALE)
  expect(off).toEqual([])
})

// Quiet chrome: the new-session action keeps the form out of the list, and amber
// is rationed to what needs the owner: the REQUIRES block and the counts.
// A waiting session's state word is ink like every other state, and Allow
// inside the block is ink, so the block holds one hue.
test('n opens the shared new-session dialog and focuses the project', async ({ page, isMobile }) => {
  test.skip(isMobile, 'a phone folds it by the same rule; the key is desktop')
  await page.goto(`/?token=${token}`)
  const open = page.locator('.new-session-open')
  await expect(open).toBeVisible()
  await expect(open).toHaveAttribute('aria-haspopup', 'dialog')
  await expect(page.getByRole('dialog', { name: 'New session' })).toHaveCount(0)
  await page.locator('body').press('n')
  await expect(page.getByLabel('Working directory')).toBeFocused()
  await expect(page.getByRole('button', { name: 'New session', exact: true })).toBeVisible()
})

test('amber stays on the REQUIRES block and the counts; waiting and Allow are ink', async ({ page }) => {
  await newSession(page)
  await say(page, 'please permission')
  const card = page.locator('.request.permission')
  await expect(card).toBeVisible()
  const color = (l: Locator, prop: 'color' | 'backgroundColor') => l.evaluate((el, p) => getComputedStyle(el)[p], prop)
  const ink = await page.evaluate(() => getComputedStyle(document.body).color)
  await expect(page.locator('.chat-header .status-waiting')).toBeVisible()
  expect(await color(page.locator('.chat-header .status-waiting'), 'color')).toBe(ink)
  expect(await color(card.getByRole('button', { name: /^Allow/ }).first(), 'backgroundColor')).toBe(ink)
  const tail = page.locator('.working-tail.waiting')
  if (await tail.count()) expect(await color(tail, 'color')).not.toBe(await color(card.locator('.request-kw'), 'color'))
})

// The wide screen's margin: the turns as a table of contents to the right of
// the text column, never over it; a narrower screen has no room and no list.
test('a wide transcript hangs its turns in the right margin', async ({ page, isMobile }) => {
  test.skip(isMobile, 'a phone has no margin')
  await page.setViewportSize({ width: 1680, height: 900 })
  await newSession(page)
  await say(page, 'first question')
  await expect(page.locator('.item.assistant', { hasText: 'echo: first question' })).toBeVisible()
  await say(page, 'second question')
  await expect(page.locator('.item.assistant', { hasText: 'echo: second question' })).toBeVisible()
  const nav = page.getByRole('navigation', { name: 'Turns' })
  await expect(nav.locator('.turn-outline-tick')).toHaveCount(2)
  await nav.locator('.turn-outline-ticks').hover()
  await expect(nav.getByRole('button')).toHaveCount(2)
  const list = await box(nav.locator('ol'))
  const column = await box(page.locator('.items'))
  expect(list.left).toBeGreaterThanOrEqual(column.right)
  await expect(nav.getByRole('button', { name: /second question/ })).toHaveAttribute('aria-current', 'location')
  await nav.getByRole('button', { name: /first question/ }).click()
  await expect(nav.getByRole('button', { name: /first question/ })).toHaveAttribute('aria-current', 'location')
  // the bar says how the fleet stands, beside Overview's word
  await expect(page.getByRole('button', { name: 'Overview', exact: true })).toBeVisible()
  await page.setViewportSize({ width: 1100, height: 900 })
  await expect(nav).toBeHidden()
})

test('Overview reads the fleet while a session waits', async ({ page, isMobile }) => {
  test.skip(isMobile, 'the phone has no room for the line')
  await page.setViewportSize({ width: 1440, height: 900 })
  await newSession(page)
  await say(page, 'please permission')
  await expect(page.locator('.request.permission')).toBeVisible()
  const overview = page.getByRole('button', { name: 'Overview', exact: true })
  await expect(overview).toHaveAccessibleDescription(/\d+ waiting/)
  await expect(overview.locator('.fleet')).toBeVisible()
})

// A phone has one composer action: Stop for an empty running draft, Steer for text.
test('on a phone Stop and Steer share the composer action', async ({ page, isMobile }) => {
  test.skip(!isMobile, 'the phone composer')
  await newSession(page)
  await say(page, 'please permission')
  await expect(page.locator('.request.permission')).toBeVisible()
  const composer = page.locator('.composer')
  const stop = composer.getByRole('button', { name: 'Stop', exact: true })
  await expect(stop).toBeVisible()
  await expect(page.locator('.chat-header .stop')).toHaveCount(0)
  await expect(composer.getByRole('button', { name: 'Steer', exact: true })).toHaveCount(0)
  const stopped = await box(stop)
  expect(stopped.width).toBeGreaterThanOrEqual(44)
  expect(stopped.height).toBeGreaterThanOrEqual(44)
  const input = page.getByLabel('Message', { exact: true })
  await input.fill('check the tests')
  await expect(stop).toHaveCount(0)
  const steer = composer.getByRole('button', { name: 'Steer', exact: true })
  await expect(steer).toBeEnabled()
  const steering = await box(steer)
  expect(steering.width).toBeGreaterThanOrEqual(44)
  expect(steering.height).toBeGreaterThanOrEqual(44)
  expect(Math.abs(steering.right - stopped.right)).toBeLessThanOrEqual(1)
  await input.fill('')
  await expect(stop).toBeVisible()
  await expect(steer).toHaveCount(0)
  await stop.click()
  await expect(stop).toHaveCount(0)
  await expect(composer.getByRole('button', { name: 'Send', exact: true })).toBeVisible()
})

// Stop moved out of the header: the running status mark stays visible there.
test('on a phone the running mark stays in the header and Stop in the composer', async ({ page, isMobile }) => {
  test.skip(!isMobile, 'the phone header')
  // the fake Codex leaves a turn with a busy child running
  const made = await page.request.post('/api/sessions', { headers: { Authorization: `Bearer ${token}` }, data: { agent: 'codex', cwd: '/tmp' } })
  await page.goto(`/s/${((await made.json()) as { id: string }).id}?token=${token}`)
  await say(page, 'start a busy child')
  await expect(page.locator('.composer').getByRole('button', { name: 'Stop', exact: true })).toBeVisible()
  await expect(page.locator('.chat-header .stop')).toHaveCount(0)
  const status = page.locator('.chat-header .status-running')
  await expect(status).toBeAttached()
  await expect(status.locator('.status-word')).toHaveText('running')
  expect(await status.evaluate((el) => getComputedStyle(el, '::before').display)).not.toBe('none')
})

// The REQUIRES block's signature: a request that arrives draws its amber
// rule across from the margin; one already there when the session opens
// simply is there.
test('an arriving request draws its rule; an open one does not', async ({ page }) => {
  const dir = realpathSync(mkdtempSync(path.join(tmpdir(), 'gc-rule-')))
  await page.goto(`/?token=${token}`)
  await openNewSession(page)
  await page.getByLabel('Working directory').fill(dir)
  await page.getByRole('button', { name: 'New session', exact: true }).click()
  await page.getByLabel('Message', { exact: true }).fill('please permission')
  await page.getByRole('button', { name: 'Send', exact: true }).click()
  const slot = page.locator('.request-slot').first()
  await expect(slot).toHaveAttribute('data-arriving')
  const rule = () => slot.locator('.request').evaluate((el) => getComputedStyle(el, '::before').animationName)
  expect(await rule()).toBe('rule-draw')
  // opened a moment before the page is: an open request, not an arriving one
  await page.waitForTimeout(300)
  await page.reload()
  await expect(page.locator('.request-slot').first()).toBeVisible()
  await expect(page.locator('.request-slot').first()).not.toHaveAttribute('data-arriving')
  expect(await page.locator('.request-slot .request').first().evaluate((el) => getComputedStyle(el, '::before').animationName)).toBe('none')
})

// A pressed segment reads as chosen whichever way it says so: the Issues
// board's kind switch is a group of toggle buttons, not radios.
test('the Issues board shows which kind is chosen', async ({ page, isMobile }) => {
  test.skip(isMobile, 'the same rule; one viewport is enough')
  await page.goto(`/?token=${token}`)
  await chooseAppMenu(page, 'Issues & PRs')
  const kinds = page.getByRole('group', { name: 'Item type' })
  const chosen = kinds.locator('button[aria-pressed="true"]')
  const other = kinds.locator('button[aria-pressed="false"]')
  await expect(chosen).toHaveCount(1)
  const fill = (l: Locator) => l.evaluate((el) => getComputedStyle(el).backgroundColor)
  expect(await fill(chosen)).not.toBe(await fill(other))
})
