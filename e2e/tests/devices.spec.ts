import { devices, expect, test as base, type APIRequestContext, type Page } from '@playwright/test'
import { spawn } from 'node:child_process'
import { once } from 'node:events'
import { createServer } from 'node:net'
import path from 'node:path'
import fs from 'node:fs'
import os from 'node:os'
import { e2eServerBinary, token } from '../playwright.config'
import { showPane } from './pane'

// The owner works from a laptop and a phone at once: what they read on one
// is not news on the other, and what nobody has read is news on both.

const headers = { Authorization: `Bearer ${token}` }
const ownDir = () => fs.realpathSync(fs.mkdtempSync(`${os.tmpdir()}/gc-devices-`))

// Presence belongs to the whole server: other specs must not take this test's focus.
const test = base.extend<{ chime: { url: string; request: APIRequestContext } }>({
  chime: async ({ playwright }, use) => {
    const dir = ownDir()
    fs.writeFileSync(path.join(dir, 'token'), token)
    const probe = createServer()
    await new Promise<void>((resolve) => probe.listen(0, '127.0.0.1', resolve))
    const { port } = probe.address() as { port: number }
    await new Promise<void>((resolve) => probe.close(() => resolve()))
    const url = `http://127.0.0.1:${port}`
    const server = spawn(e2eServerBinary, ['-addr', `127.0.0.1:${port}`, '-data', dir, '-tmux=false', '-rtc-ice', '[]'], {
      env: { ...process.env, PATH: `${path.resolve('../bin/fakes')}:${process.env.PATH}`, CLAUDE_CONFIG_DIR: path.join(dir, 'claude') }, stdio: 'ignore',
    })
    try {
      await expect.poll(async () => { try { return (await fetch(`${url}/api/health`)).status } catch { return 0 } }).toBe(401)
      const request = await playwright.request.newContext({ baseURL: url })
      try { await use({ url, request }) } finally { await request.dispose() }
    } finally {
      if (server.exitCode === null) {
        const exited = once(server, 'exit')
        server.kill('SIGTERM')
        await exited
      }
    }
  },
})

interface Snap {
  id: string
  status: string
  endedAt?: string
  seen?: { item?: string; at?: string }
}

async function newSession(request: APIRequestContext): Promise<string> {
  const res = await request.post('/api/sessions', { headers, data: { agent: 'claude', cwd: ownDir() } })
  return ((await res.json()) as Snap).id
}

async function snapshot(request: APIRequestContext, id: string): Promise<Snap> {
  return (await (await request.get(`/api/sessions/${id}`, { headers })).json()) as Snap
}

// looked tells the server has heard of a look after the last turn ended.
async function looked(request: APIRequestContext, id: string): Promise<boolean> {
  const s = await snapshot(request, id)
  return s.status !== 'running' && !!s.endedAt && Date.parse(s.seen?.at ?? '') >= Date.parse(s.endedAt)
}

const row = (page: Page, title: string) => page.locator('button.session', { hasText: title })

test('what the owner read on one device is not new on the other', async ({ page, browser }, info) => {
  const title = `two devices ${info.project.name} ${Date.now()}`
  const shared = await newSession(page.request)
  const other = await newSession(page.request)

  // The laptop sits on another session while the phone works.
  await page.goto(`/s/${other}?token=${token}`)
  const phoneContext = await browser.newContext({ ...devices['Pixel 7'] })
  const phone = await phoneContext.newPage()
  await phone.goto(`/s/${shared}?token=${token}`)
  await phone.getByLabel('Message', { exact: true }).fill(title)
  await phone.getByRole('button', { name: 'Send', exact: true }).click()
  await expect(phone.locator('.item.assistant', { hasText: `echo: ${title}` })).toBeVisible()
  await expect.poll(() => looked(page.request, shared)).toBe(true)

  // The laptop watched the turn end, but the phone read it.
  await showPane(page, 'Sessions')
  await expect(row(page, title)).toBeVisible()
  await expect(row(page, title)).not.toContainText('working')
  await expect(row(page, title).locator('.session-unseen')).toHaveCount(0)
  await expect(page.locator('.group', { has: row(page, title) }).locator('.group-unseen')).toHaveCount(0)
  await row(page, title).click()
  await expect(page.locator('.item.assistant', { hasText: `echo: ${title}` })).toBeVisible()
  await expect(page.locator('.unseen-mark')).toHaveCount(0)

  // Nobody looks while a turn ends: news on both.
  await page.goto(`/s/${other}?token=${token}`)
  await phone.goto(`/s/${other}?token=${token}`)
  const more = await page.request.post(`/api/sessions/${shared}/messages`, { headers, data: { text: 'more please' } })
  expect(more.ok()).toBe(true)
  await expect.poll(async () => (await snapshot(page.request, shared)).status).toBe('idle')
  for (const p of [page, phone]) {
    await showPane(p, 'Sessions')
    await expect(row(p, title).locator('.session-unseen')).toHaveText('new')
  }

  // The phone reads it; the laptop's mark goes without a reload.
  await row(phone, title).click()
  await expect(phone.locator('.item.assistant', { hasText: 'echo: more please' })).toBeVisible()
  await expect(row(page, title).locator('.session-unseen')).toHaveCount(0)
  await phoneContext.close()
})

// Sounds on everywhere, the chime plays once on the last-used device.
// Its backend is isolated because presence is server-wide.
test('a finished turn chimes only where the owner was last', async ({ page, browser, isMobile, chime }) => {
  // It brings its own phone; two runs at once would take "last" from each other.
  test.skip(isMobile, 'the desktop run has a phone of its own')
  let id = ''
  const presence = new Map<Page, {client: string; active: string}>()
  const listen = async (p: Page) => {
    const seen = {client: '', active: ''}; presence.set(p, seen)
    // Count only this session's notification events in both views.
    await p.routeWebSocket('**/api/ws', (ws) => {
      const server = ws.connectToServer()
      ws.onMessage((message) => {
        const frame = JSON.parse(String(message)) as {type: string; client?: string}
        if (frame.type === 'presence' && frame.client) seen.client = frame.client
        server.send(message)
      })
      server.onMessage((message) => {
        const event = JSON.parse(String(message)) as {type: string; sessionId?: string; active?: string}
        if (event.type === 'presence') seen.active = event.active ?? ''
        if ((event.type === 'turn.ended' || event.type === 'request.opened') && event.sessionId !== id) return
        ws.send(message)
      })
    })
    await p.addInitScript(() => {
      localStorage.setItem('gc.sound', 'on')
      const w = window as unknown as { tones: number }
      w.tones = 0
      // This scenario verifies routing between devices, independently of the
      // headless browser's audio device/autoplay implementation.
      const parameter = () => ({ setValueAtTime() {}, linearRampToValueAtTime() {}, exponentialRampToValueAtTime() {} })
      Object.defineProperty(window, 'AudioContext', { value: class {
        state = 'running'
        currentTime = 0
        destination = {}
        resume() { return Promise.resolve() }
        createOscillator() { w.tones++; return { type: 'sine', frequency: parameter(), connect() {}, start() {}, stop() {} } }
        createGain() { return { gain: parameter(), connect() {} } }
      } })
    })
    await p.goto(`${chime.url}/?token=${token}`)
  }
  const tones = (p: Page) => p.evaluate(() => (window as unknown as { tones: number }).tones)
  // A focus event says "the owner is here", as switching to the page does.
  const focus = async (p: Page) => {
    // Wait for the server's ownership broadcast on both sockets before the
    // turn ends; dispatching focus alone doesn't await that round trip.
    await expect.poll(async () => {
      await p.bringToFront()
      await p.evaluate(() => window.dispatchEvent(new Event('focus')))
      const client = presence.get(p)?.client
      return !!client && [...presence.values()].every((state) => state.active === client)
    }).toBe(true)
  }
  const phoneContext = await browser.newContext({ ...devices['Pixel 7'] })
  const phone = await phoneContext.newPage()
  await listen(page)
  await listen(phone)
  id = await newSession(chime.request)
  let turns = 0
  const finish = async () => {
    const was = (await snapshot(chime.request, id)).endedAt ?? ''
    const sent = await chime.request.post(`/api/sessions/${id}/messages`, { headers, data: { text: `chime check ${++turns}` } })
    expect(sent.ok()).toBe(true)
    await expect.poll(async () => (await snapshot(chime.request, id)).endedAt ?? '').not.toBe(was)
  }
  const chimesOn = async (here: Page, silent: Page) => {
    const quiet = await tones(silent)
    await expect
      .poll(async () => {
        await focus(here)
        const before = await tones(here)
        await finish()
        // Chimes within 600ms of each other make one sound.
        await here.waitForTimeout(700)
        return (await tones(here)) > before
      }, { timeout: 20_000 })
      .toBe(true)
    expect(await tones(silent)).toBe(quiet)
  }

  await chimesOn(page, phone)
  // The owner picks up the phone.
  await chimesOn(phone, page)
  await phoneContext.close()
})
