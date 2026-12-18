import { expect, test } from '@playwright/test'
import { token } from '../playwright.config'
import { dockButton, openNewSession } from './pane'

test('Files, Preview and Trajectory docks fit alongside sidebar and chat on desktop and tablet', async ({ page, isMobile }) => {
  test.skip(isMobile, 'desktop/tablet dock check')
  const errors: string[] = []
  page.on('pageerror', (e) => errors.push(String(e)))

  await page.setViewportSize({ width: 1440, height: 900 })
  await page.goto(`/?token=${token}`)
  await openNewSession(page)
  await page.getByLabel('Working directory').fill('/tmp')
  await page.getByRole('button', { name: 'New session', exact: true }).click()
  // Open Trajectory BEFORE sending any message (only session.state exists -> must not crash with null turns).
  await dockButton(page, 'Trajectory').click()
  await expect(page.getByText('No activity yet')).toBeVisible()
  await page.getByLabel('Message', { exact: true }).fill('hello trajectory')
  await page.getByRole('button', { name: 'Send', exact: true }).click()
  await expect(page.locator('.item.assistant', { hasText: 'echo: hello trajectory' })).toBeVisible()

  for (const width of [1440, 1280, 1024, 800]) {
    await page.setViewportSize({ width, height: 900 })
    for (const name of ['Files', 'Preview', 'Trajectory']) {
      const btn = dockButton(page, name)
      if ((await btn.getAttribute('aria-pressed')) !== 'true') await btn.click()
      await expect(btn).toHaveAttribute('aria-pressed', 'true')

      if (name === 'Trajectory') {
        await expect(page.getByText(/Turn 1/)).toBeVisible()
        await expect(page.getByRole('alert')).toHaveCount(0)
      }

      const geom = await page.evaluate(() => {
        const rect = (sel: string) => {
          const el = document.querySelector(sel)
          if (!el) return null
          const r = el.getBoundingClientRect()
          const cs = getComputedStyle(el)
          return { x: Math.round(r.x), y: Math.round(r.y), w: Math.round(r.width), h: Math.round(r.height), display: cs.display }
        }
        return {
          vw: window.innerWidth,
          vh: window.innerHeight,
          scrollW: document.documentElement.scrollWidth,
          scrollH: document.documentElement.scrollHeight,
          layout: rect('.layout'),
          sidebar: rect('.layout > .sidebar'),
          chat: rect('.layout > .chat'),
          dock: rect('.layout > .dock'),
          dockBody: rect('.dock-body'),
          filesPane: rect('.files-pane'),
          previewPane: rect('.preview-pane'),
          trajectoryPane: rect('.trajectory-pane'),
        }
      })
      expect(geom.filesPane?.display, `${width} ${name} files-pane`).toBe('none')
      expect(geom.previewPane?.display, `${width} ${name} preview-pane`).toBe('none')
      expect(geom.trajectoryPane?.display, `${width} ${name} trajectory-pane`).toBe('none')
      expect(geom.scrollW, `${width} ${name} scrollW`).toBeLessThanOrEqual(width)
      expect(geom.chat?.w ?? 0, `${width} ${name} chat width`).toBeGreaterThanOrEqual(350)
      expect(geom.dock?.w ?? 0, `${width} ${name} dock width`).toBeGreaterThan(200)
      expect(geom.dock?.w ?? 0, `${width} ${name} dock not full screen`).toBeLessThan(width - 200)
      expect(geom.sidebar?.y, `${width} ${name} sidebar top`).toBe(geom.chat?.y)
      expect(geom.dock?.y, `${width} ${name} dock top`).toBe(geom.chat?.y)
    }
  }
  expect(errors).toEqual([])
})
