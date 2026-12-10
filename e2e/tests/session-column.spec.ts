import { showAccounts } from './pane'
import { expect, test } from '@playwright/test'
import { token } from '../playwright.config'

for (const size of [{ width: 1920, height: 1080 }, { width: 1280, height: 720 }, { width: 960, height: 540 }]) {
  test(`sessions keep a bounded, primary column at ${size.width}x${size.height}`, async ({ page, isMobile }) => {
    test.skip(isMobile, 'desktop and DeX window sizes')
    await page.setViewportSize(size)
    await page.route('**/api/sessions', (route) => route.fulfill({ json: Array.from({ length: 80 }, (_, i) => ({
      id: `column-${i}`, agent: 'claude', cwd: '/tmp/column', title: `Session ${i}`,
      status: 'idle', endedAt: '2026-01-02T00:00:00Z', createdAt: '2026-01-01T00:00:00Z', activeAt: '2026-01-01T00:00:00Z',
    })) }))
    await page.goto(`/?token=${token}`)
    const body = page.locator('.sidebar-body')
    const sidebar = page.locator('aside.sidebar')
    await expect(page.getByRole('region', { name: 'Project column', exact: true })).toBeVisible()
    const room = async () => {
      const b = await body.boundingBox()
      const s = await sidebar.boundingBox()
      return b!.height / s!.height
    }
    expect(await room()).toBeGreaterThan(0.5)
    await showAccounts(page)
    await page.keyboard.press('Escape')
    await expect.poll(() => body.evaluate((el) => getComputedStyle(el).overflowY)).toBe('auto')
    expect(await room()).toBeGreaterThan(0.5)
    const group = page.getByRole('region', { name: 'Project column', exact: true })
    const rows = group.locator(':scope > .sessions')
    await expect(rows.locator('button.session')).toHaveCount(5)
    expect(await rows.evaluate((el) => getComputedStyle(el).overflowY)).toBe('visible')
    await group.getByRole('button', { name: 'Show 5 more', exact: true }).click()
    await expect(rows.locator('button.session')).toHaveCount(10)
    await group.getByRole('button', { name: 'Show 5 more', exact: true }).click()
    await expect(rows.locator('button.session')).toHaveCount(15)
    const toggle = group.getByRole('button', { name: /^column/ })
    await group.getByRole('button', { name: 'Show less', exact: true }).click()
    await expect(toggle).toBeFocused()
    await expect(rows.locator('button.session')).toHaveCount(5)
    await toggle.click()
    await expect(rows.locator('button.session')).toHaveCount(0)
    await expect(group.getByText('80 new')).toBeVisible()
    await page.reload()
    await expect(toggle).toHaveAttribute('aria-expanded', 'false')
    await toggle.click()
    await expect(rows.locator('button.session')).toHaveCount(5)
    expect(await sidebar.evaluate((el) => el.scrollHeight - el.clientHeight)).toBeLessThanOrEqual(1)
    await expect(page.getByRole('button', { name: 'App menu', exact: true })).toBeInViewport()
  })
}

test('subsessions stay folded until requested, including on a phone', async ({ page, isMobile }) => {
  await page.route('**/api/sessions', (route) => route.fulfill({ json: [
    { id: 'fold-parent', title: 'Parent conversation', agent: 'claude', cwd: '/tmp/fold', status: 'idle' },
    ...Array.from({ length: 25 }, (_, i) => ({ id: `fold-child-${i}`, parentId: 'fold-parent', title: `Child conversation ${i}`, agent: 'claude', cwd: '/tmp/fold', status: 'idle' })),
  ] }))
  await page.goto(`/?token=${token}`)
  if (isMobile) await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: /^Sessions/ }).click()
  const toggle = page.getByRole('button', { name: '25 subsessions', exact: true })
  await expect(toggle).toHaveAttribute('aria-expanded', 'false')
  await expect(page.locator('.session-child')).toHaveCount(0)
  await toggle.click()
  await expect(page.locator('.session-child')).toHaveCount(25)
  await toggle.click()
  await expect(page.locator('.session-child')).toHaveCount(0)
})
