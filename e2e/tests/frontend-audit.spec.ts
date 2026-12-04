import { expect, test, type Locator, type Page } from '@playwright/test'
import { token } from '../playwright.config'
import { showPane } from './pane'

async function session(page: Page) {
  const response = await page.request.post('/api/sessions', {
    headers: { Authorization: `Bearer ${token}` },
    data: { agent: 'claude', cwd: '/tmp' },
  })
  expect(response.ok()).toBe(true)
  const { id } = await response.json() as { id: string }
  await page.goto(`/s/${id}?token=${token}`)
  await expect(page.getByLabel('Message', { exact: true })).toBeVisible()
}

// Measure the actual foreground against its nearest painted surface.
function contrast(locator: Locator) {
  return locator.evaluate((el) => {
    const rgb = (value: string) => (value.match(/[\d.]+/g) ?? []).map(Number)
    const luminance = (values: number[]) => {
      const [r, g, b] = values.map((v) => (v /= 255) <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4)
      return 0.2126 * r! + 0.7152 * g! + 0.0722 * b!
    }
    let surface: Element | null = el
    while (surface && rgb(getComputedStyle(surface).backgroundColor)[3] === 0) surface = surface.parentElement
    if (!surface) throw new Error('No painted surface')
    const a = luminance(rgb(getComputedStyle(el).color).slice(0, 3))
    const b = luminance(rgb(getComputedStyle(surface).backgroundColor).slice(0, 3))
    return (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05)
  })
}

for (const theme of ['light', 'dark'] as const) {
  test(`small session metadata and code labels keep their contrast (${theme})`, async ({ page }) => {
    // Test an explicit choice against the opposite system preference too.
    await page.emulateMedia({ colorScheme: theme === 'light' ? 'dark' : 'light' })
    await page.addInitScript((theme) => localStorage.setItem('gc.appearance', JSON.stringify({ theme })), theme)
    await session(page)
    await page.getByLabel('Message', { exact: true }).fill('contrast sample\n\n```go\npackage main\n```')
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    const language = page.locator('.item.assistant .md-code-lang')
    await expect(language).toBeVisible()
    expect(await contrast(language)).toBeGreaterThanOrEqual(4.5)
    await showPane(page, 'Sessions')
    const age = page.locator('.session.active .session-time')
    await expect(age).toBeVisible()
    expect(await contrast(age)).toBeGreaterThanOrEqual(4.5)
  })
}

for (const width of [320, 390, 768]) {
  test(`a permission's deny form stays inside its card at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 800 })
    await session(page)
    await page.getByLabel('Message', { exact: true }).fill('please permission')
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    const card = page.locator('.request.permission')
    await card.getByRole('button', { name: 'Deny', exact: true }).click()
    await expect(page.getByLabel('Deny reason')).toBeVisible()
    const bounds = await card.evaluate((el) => {
      const card = el.getBoundingClientRect()
      const form = el.querySelector('.deny-form')!.getBoundingClientRect()
      const confirm = el.querySelector('.deny-form button')!.getBoundingClientRect()
      return { sideways: el.scrollWidth - el.clientWidth, formRight: form.right, confirmRight: confirm.right, right: card.right }
    })
    expect(bounds.sideways).toBeLessThanOrEqual(1)
    expect(bounds.formRight).toBeLessThanOrEqual(bounds.right)
    expect(bounds.confirmRight).toBeLessThanOrEqual(bounds.right)
    await page.getByLabel('Deny reason').fill('audit denial')
    await card.getByRole('button', { name: 'Confirm deny' }).click()
    await expect(page.locator('.item.assistant', { hasText: 'denied: audit denial' })).toBeVisible()
  })
}

for (const width of [320, 768, 1440]) {
  test(`diagnostics wraps a long CLI directory at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 800 })
    await page.route('**/api/diagnostics', async (route) => {
      const response = await route.fetch()
      const data = await response.json()
      data.clis = [{ agent: 'claude', found: true, path: `/Users/owner/${'LongDirectory'.repeat(18)}/bin/claude` }]
      await route.fulfill({ response, json: data })
    })
    await page.goto(`/diagnostics?token=${token}`)
    const path = page.locator('.diagnostics-server dd', { hasText: '/Users/owner/' })
    await expect(path).toBeVisible()
    expect(await path.evaluate((el) => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1)
    expect(await page.locator('.diagnostics-page').evaluate((el) => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1)
  })
}

test('diagnostics uses the shared type scale, with mono reserved for CLI paths', async ({ page }) => {
  await page.goto(`/diagnostics?token=${token}`)
  const heading = page.locator('.diagnostics-page h3').first()
  await expect(heading).toBeVisible()
  expect(await heading.evaluate((el) => getComputedStyle(el).fontFamily)).not.toMatch(/PT Mono/)
  const value = page.locator('.diagnostic-value').first()
  expect(await value.evaluate((el) => getComputedStyle(el).fontSize)).toBe(await page.evaluate(() => getComputedStyle(document.documentElement).getPropertyValue('--t-headline').trim()))
  const path = page.locator('.diagnostic-path').first()
  await expect(path).toBeVisible()
  expect(await path.evaluate((el) => getComputedStyle(el).fontFamily)).toMatch(/PT Mono/)
})
