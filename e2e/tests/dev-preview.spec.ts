import { expect, test } from '@playwright/test'
import fs from 'node:fs'
import http from 'node:http'
import os from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'
import { dockButton, narrow, showPane, showSessionDetails } from './pane'

const headers = { Authorization: `Bearer ${token}` }

test('PLAN11.2: Dev-server Preview proxies loopback app, captures console errors and picked DOM element into composer draft', async ({ page }) => {
  const cwd = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'gc-plan11-preview-')))
  let sawCookie = ''
  let sawAuth = ''
  const devServer = http.createServer((req, res) => {
    sawCookie = String(req.headers.cookie ?? '')
    sawAuth = String(req.headers.authorization ?? '')
    res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' })
    res.end(`<!doctype html><html><head><title>Local Dev App</title></head><body>
      <main><button id="hero-cta" style="color:rgb(10, 20, 30)">Launch App</button></main>
      <script>console.error('preview-boom-error');</script>
    </body></html>`)
  })
  await new Promise<void>((resolve) => devServer.listen(0, '127.0.0.1', resolve))
  const addr = devServer.address()
  const port = typeof addr === 'object' && addr ? addr.port : 0

  try {
    const res = await page.request.post('/api/sessions', {
      headers,
      data: { agent: 'native', cwd, model: 'openrouter:test/native' },
    })
    expect(res.ok()).toBe(true)
    const session = await res.json()

    await page.goto(`/s/${session.id}?token=${token}`)
    await expect(page.getByLabel('Message', { exact: true })).toBeVisible()

    // Open Preview dock (desktop) or Preview pane (mobile)
    if (narrow(page)) {
      await showSessionDetails(page)
      await page.getByRole('button', { name: 'Preview', exact: true }).click()
    } else {
      await dockButton(page, 'Preview').click()
    }

    const panel = page.getByRole('region', { name: 'Dev-server preview' })
    await expect(panel).toBeVisible()
    await panel.getByLabel('Dev server port').fill(String(port))
    await panel.getByLabel('Dev server path').fill('/')
    await panel.getByRole('button', { name: 'Connect' }).click()

    const frame = panel.frameLocator('iframe.preview-frame')
    await expect(frame.locator('#hero-cta')).toBeVisible({ timeout: 10_000 })
    expect(sawCookie).toBe('')
    expect(sawAuth).toBe('')

    // Bridge captured console.error
    const errBtn = panel.getByRole('button', { name: /Send console errors \(1\)/ })
    await expect(errBtn).toBeVisible({ timeout: 10_000 })
    await errBtn.click()

    // Pick DOM element in iframe
    await panel.getByRole('button', { name: 'Pick element' }).click()
    await frame.locator('#hero-cta').click()

    // Verify both console error and picked DOM element were inserted into composer draft
    if (narrow(page)) {
      await showPane(page, 'Chat')
    }
    const box = page.getByLabel('Message', { exact: true })
    await expect(box).toHaveValue(/preview-boom-error/)
    await expect(box).toHaveValue(/\[Dev Preview element: #hero-cta\]/)
  } finally {
    await new Promise<void>((resolve) => devServer.close(() => resolve()))
    fs.rmSync(cwd, { recursive: true, force: true })
  }
})
