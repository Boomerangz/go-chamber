import { expect, test } from '@playwright/test'
import { token } from '../playwright.config'
import { openNewSession, showPane } from './pane'

// What the transcript keeps of requests and crashes, and the one text column
// everything in a session shares.

async function newSession(page: import('@playwright/test').Page) {
  await page.goto(`/?token=${token}`)
  await showPane(page, 'Sessions')
  await openNewSession(page)
  await page.getByRole('radio', { name: 'Claude' }).click()
  await page.getByLabel('Working directory').fill('/tmp')
  await page.getByRole('button', { name: 'New session', exact: true }).click()
  await expect(page.getByLabel('Message', { exact: true })).toBeVisible()
}

async function send(page: import('@playwright/test').Page, text: string) {
  await page.getByLabel('Message', { exact: true }).fill(text)
  await page.getByRole('button', { name: 'Send', exact: true }).click()
}

test('a denied command reads "not run", a skipped question "skipped", without raw tool lines', async ({ page }) => {
  await newSession(page)
  await send(page, 'please permission')
  await expect(page.locator('.request-title', { hasText: 'Run command' })).toBeVisible()
  await page.getByRole('button', { name: 'Deny', exact: true }).click()
  await page.getByLabel('Deny reason').fill('not now')
  await page.getByRole('button', { name: 'Confirm deny' }).click()
  await expect(page.locator('.item.assistant', { hasText: 'denied: not now' })).toBeVisible()
  const command = page.locator('.item.command')
  await expect(command.locator('.exit-tag')).toHaveText('not run')
  await expect(command).not.toHaveClass(/state-failed/)
  await expect(page.locator('.exit-bad')).toHaveCount(0)

  await send(page, 'please ask me')
  await expect(page.locator('.request.question')).toBeVisible()
  await page.getByRole('button', { name: 'Skip' }).click()
  await expect(page.locator('.item.decision .decision-kw', { hasText: 'skipped' })).toBeVisible()
  await expect(page.locator('.decision-denied')).toHaveCount(1)
  // The decision record tells the question; the raw tool line would repeat it.
  await expect(page.getByText('AskUserQuestion')).toHaveCount(0)
})

test('a crash keeps what the agent already wrote', async ({ page }, info) => {
  await newSession(page)
  const text = `crash now please ${info.project.name}`
  await send(page, text)
  await expect(page.locator('.banner', { hasText: 'Turn interrupted' })).toBeVisible()
  await expect(page.locator('.item.assistant', { hasText: `echo: ${text}` })).toBeVisible()
  await page.reload()
  await expect(page.locator('.item.assistant', { hasText: `echo: ${text}` })).toBeVisible()
  // The cut-off turn keeps its record once the next one starts.
  await expect(page.locator('.turn-foot', { hasText: 'turn interrupted' })).toHaveText('turn interrupted · the agent exited')
  await send(page, `after the cut ${info.project.name}`)
  await expect(page.locator('.item.assistant', { hasText: `echo: after the cut ${info.project.name}` })).toBeVisible()
  await expect(page.locator('.banner', { hasText: 'Turn interrupted' })).toHaveCount(0)
  await expect(page.locator('.turn-foot', { hasText: 'turn interrupted' })).toHaveText('turn interrupted · the agent exited')
})

test('transcript, working tail, request card and composer share one column', async ({ page }, info) => {
  test.skip(info.project.name === 'mobile', 'one column edge to edge on a phone')
  await newSession(page)
  await send(page, 'please permission')
  await expect(page.locator('.request.permission')).toBeVisible()
  const left = async (selector: string) => (await page.locator(selector).first().boundingBox())!.x
  const text = await left('.items > .row')
  // The outer column with its turn margin: items, composer slot and request slot.
  const column = await left('.composer-slot')
  expect(Math.abs((await left('.items')) - column)).toBeLessThan(1)
  // The card springs in from the margin; measure it once it has settled.
  await expect.poll(async () => Math.abs((await left('.request-slot')) - column)).toBeLessThan(1)
  // The content aligns on one vertical axis: transcript, tail (mono), card and composer.
  const tail = await page.locator('.working-tail').evaluate((el) => el.getBoundingClientRect().left + parseFloat(getComputedStyle(el).paddingLeft))
  expect(Math.abs(tail - text)).toBeLessThan(1)
  expect(Math.abs((await left('.request')) - text)).toBeLessThan(1)
  expect(Math.abs((await left('.composer')) - text)).toBeLessThan(1)

  // A request handed the focus (the one above it answered) rings the card,
  // not the slot with the turn-number margin to its left.
  await page.getByLabel('Message', { exact: true }).focus()
  await page.keyboard.press('Shift')
  await page.locator('.request-slot').first().focus()
  expect(await page.locator('.request-slot').first().evaluate((el) => el.matches(':focus-visible'))).toBe(true)
  const outline = (selector: string) => page.locator(selector).first().evaluate((el) => getComputedStyle(el).outlineStyle)
  expect(await outline('.request-slot')).toBe('none')
  expect(await outline('.request-slot > .request')).toBe('solid')
})
