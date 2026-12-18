import { expect, test } from '@playwright/test'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'
import { narrow } from './pane'

const headers = { Authorization: `Bearer ${token}` }

test('PLAN11.3: Native render_page displays strictly sandboxed iframe and returns user submission to agent turn', async ({ page }) => {
  const cwd = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'gc-plan11-pages-')))
  try {
    const res = await page.request.post('/api/sessions', {
      headers,
      data: { agent: 'native', cwd, model: 'openrouter:test/native' },
    })
    expect(res.ok()).toBe(true)
    const session = await res.json()

    await page.goto(`/s/${session.id}?token=${token}`)
    const box = page.getByLabel('Message', { exact: true })
    await expect(box).toBeVisible()

    await box.fill('agent page form probe')
    await page.getByRole('button', { name: 'Send', exact: true }).click()

    const iframeEl = page.locator('iframe.agent-page-frame[title="Pick Release Layout"]')
    await expect(iframeEl).toBeVisible({ timeout: 15_000 })
    const sandbox = await iframeEl.getAttribute('sandbox')
    expect(sandbox).toBe('allow-scripts allow-forms')
    const srcdoc = await iframeEl.getAttribute('srcdoc')
    expect(srcdoc).toContain("default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; img-src data:;")

    const frame = page.frameLocator('iframe.agent-page-frame[title="Pick Release Layout"]')
    await expect(page.locator('.request-slot')).toHaveCSS('opacity', '1')
    await frame.locator('#notes').fill('ship it')
    if (narrow(page)) {
      // Chromium mobile emulation CDP pointer hit-testing misses opaque-origin sandboxed OOPIFs;
      // activate the button via keyboard focus + Enter on Pixel 7.
      await frame.locator('#pick-b').focus()
      await frame.locator('#pick-b').press('Enter')
    } else {
      await frame.locator('#pick-b').click()
    }

    await expect(page.getByText('Page answered: layout-b / ship it')).toBeVisible({ timeout: 15_000 })

    // Verify GET /api/sessions/{id}/pages records the submitted response
    const listRes = await page.request.get(`/api/sessions/${session.id}/pages`, { headers })
    expect(listRes.ok()).toBe(true)
    const listed = await listRes.json()
    expect(listed.pages).toHaveLength(1)
    expect(listed.pages[0].status).toBe('submitted')
    expect(listed.pages[0].response).toEqual({ choice: 'layout-b', notes: 'ship it' })
  } finally {
    fs.rmSync(cwd, { recursive: true, force: true })
  }
})
