import { expect, test, type Page } from '@playwright/test'
import { token } from '../playwright.config'
import { openNewSession } from './pane'

async function newSession(page: Page) {
  await page.goto(`/?token=${token}`)
  await openNewSession(page)
  await page.getByLabel('Working directory').fill('/tmp')
  await page.getByRole('button', { name: 'New session', exact: true }).click()
  await expect(page.getByLabel('Message', { exact: true })).toBeVisible()
}

// Answered with A, a permission hands focus to the transcript, not the
// composer: the next single keys stay shortcuts instead of becoming text.
test('a keyboard answer leaves the keys as shortcuts', async ({ page, isMobile }) => {
  test.skip(isMobile, 'a phone has no keyboard shortcuts')
  await newSession(page)
  await page.getByLabel('Message', { exact: true }).fill('please permission')
  await page.getByLabel('Message', { exact: true }).press('Enter')
  const card = page.locator('.request.permission')
  await expect(card).toBeFocused()
  // The card ignores keys for a moment after taking focus from the composer.
  await page.waitForTimeout(700)
  await page.keyboard.press('a')
  await expect(page.locator('.item.assistant', { hasText: /approved: run/ })).toBeVisible()
  await expect(page.locator('.chat > .scroll')).toBeFocused()
  await page.keyboard.type('xyz')
  await expect(page.getByLabel('Message', { exact: true })).toHaveValue('')
})

// On a phone, a chat field with the keyboard up marks the page and keeps
// only the header's title row; no request card is focused on its own.
test('typing on a phone makes room for the transcript', async ({ page, isMobile }) => {
  test.skip(!isMobile, 'the on-screen keyboard is a phone matter')
  await newSession(page)
  const header = page.locator('.chat-header')
  const compact = (await header.boundingBox())!.height
  expect(compact).toBeLessThanOrEqual(48)
  await page.getByLabel('Message', { exact: true }).fill('ask me something')
  await page.getByRole('button', { name: 'Send', exact: true }).click()
  const card = page.locator('.request.question')
  await expect(card).toBeVisible()
  // Arrival focuses nothing on touch: no ring before the owner taps.
  expect(await page.evaluate(() => document.activeElement?.closest('.request') == null)).toBe(true)
  const other = card.getByPlaceholder('Other…').first()
  await other.focus()
  await expect(page.locator('html')).toHaveAttribute('data-typing', 'chat')
  await expect(header.locator('.status')).toBeVisible()
  expect((await header.boundingBox())!.height).toBe(compact)
  await expect(other).toBeInViewport()
  await other.blur()
  await expect(page.locator('html')).not.toHaveAttribute('data-typing', 'chat')
  expect((await header.boundingBox())!.height).toBe(compact)
})

// The composer with the keyboard up hides the pane bar; it is back on blur.
test('the pane bar steps aside while the composer has focus on a phone', async ({ page, isMobile }) => {
  test.skip(!isMobile, 'the on-screen keyboard is a phone matter')
  await newSession(page)
  const bar = page.getByRole('navigation', { name: 'Views' })
  await expect(bar).toBeVisible()
  await page.getByLabel('Message', { exact: true }).focus()
  await expect(page.locator('html')).toHaveAttribute('data-typing', 'chat')
  await expect(bar).toBeHidden()
  await page.getByLabel('Message', { exact: true }).blur()
  await expect(page.locator('html')).not.toHaveAttribute('data-typing', 'chat')
  await expect(bar).toBeVisible()
})

// A touch moves the focus only after the finger lifts: the first tap on Send
// must still send, not land where the page grew back to.
test('one tap on Send sends from a phone, and Submit takes a typed answer', async ({ page, isMobile }) => {
  test.skip(!isMobile, 'a touch tap is a phone matter')
  await newSession(page)
  const box = page.getByLabel('Message', { exact: true })
  await box.tap()
  await box.fill('ask me something')
  await page.getByRole('button', { name: 'Send', exact: true }).tap()
  await expect(box).toHaveValue('')
  const card = page.locator('.request.question')
  await expect(card).toBeVisible()
  const other = card.getByPlaceholder('Other…').first()
  await other.tap()
  await other.fill('my own answer')
  await card.getByRole('button', { name: 'Submit' }).tap()
  await expect(card).toHaveCount(0)
})
