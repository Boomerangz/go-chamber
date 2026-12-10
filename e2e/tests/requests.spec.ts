import { expect, test } from '@playwright/test'
import { mkdtempSync, realpathSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'
import { closeRequestDialog, requestsButton, openNewSession, showPane } from './pane'

async function newSession(page: import('@playwright/test').Page, cwd = '/tmp') {
  await page.goto(`/?token=${token}`)
  await openNewSession(page)
  await page.getByLabel('Working directory').fill(cwd)
  await page.getByRole('button', { name: 'New session', exact: true }).click()
  await expect(page.getByLabel('Message', { exact: true })).toBeVisible()
}

test('approves a permission prompt from the fake agent', async ({ page }) => {
  await newSession(page)
  await page.getByLabel('Message', { exact: true }).fill('please permission')
  await page.getByRole('button', { name: 'Send', exact: true }).click()

  await expect(page.locator('.request-title', { hasText: 'Run command' })).toBeVisible()
  await page.getByRole('button', { name: 'Allow', exact: true }).click()
  await expect(page.locator('.item.assistant', { hasText: /approved: run/ })).toBeVisible()
  await expect(page.locator('.request')).toHaveCount(0)
})

test('denies a permission prompt from the fake agent', async ({ page }) => {
  await newSession(page)
  await page.getByLabel('Message', { exact: true }).fill('please permission')
  await page.getByRole('button', { name: 'Send', exact: true }).click()

  await expect(page.locator('.request-title', { hasText: 'Run command' })).toBeVisible()
  await page.getByRole('button', { name: 'Deny', exact: true }).click()
  await page.getByLabel('Deny reason').fill('not allowed')
  await page.getByRole('button', { name: 'Confirm deny' }).click()
  await expect(page.locator('.item.assistant', { hasText: 'denied: not allowed' })).toBeVisible()
})

test('answers an AskUserQuestion from the fake agent', async ({ page }) => {
  await newSession(page)
  await page.getByLabel('Message', { exact: true }).fill('ask me something')
  await page.getByRole('button', { name: 'Send', exact: true }).click()

  await expect(page.locator('legend', { hasText: 'Which option should we use?' })).toBeVisible()
  await page.getByRole('radio', { name: /Alpha/ }).click()
  await page.getByRole('button', { name: 'Submit' }).click()
  await expect(page.locator('.item.assistant', { hasText: /answered:.*Alpha/ })).toBeVisible()
})

test('approves a permission from the requests tray without opening the session card', async ({ page }, info) => {
  // The tray is shared by every session on the server: find this one's line.
  const text = `tray ${info.project.name} ${info.repeatEachIndex} ${Date.now()}: please permission`
  await newSession(page)
  await page.getByLabel('Message', { exact: true }).fill(text)
  await page.getByRole('button', { name: 'Send', exact: true }).click()
  await expect(page.locator('.request-title', { hasText: 'Run command' })).toBeVisible()

  await requestsButton(page).click()
  const line = page.getByRole('complementary', { name: 'Pending requests' }).getByRole('listitem').filter({ hasText: text })
  await line.getByRole('button', { name: 'Allow', exact: true }).click()
  await expect(line).toHaveCount(0)
  await closeRequestDialog(page)
  await showPane(page, 'Chat')
  await expect(page.locator('.item.assistant', { hasText: /approved: run/ })).toBeVisible()
  await expect(page.locator('.request')).toHaveCount(0)
})

test('the requests tray shows a long command whole: nothing is clipped out of reach', async ({ page }, info) => {
  const lines = Array.from({ length: 14 }, (_, i) => `echo step-${i} && sleep 1 \\`).join('\n')
  const tailMark = `tail-${info.project.name}-${info.repeatEachIndex}-${Date.now()}`
  const text = `long permission\n${lines}\nrm -rf ./${tailMark}`
  await newSession(page)
  await page.getByLabel('Message', { exact: true }).fill(text)
  await page.getByRole('button', { name: 'Send', exact: true }).click()
  await expect(page.locator('.request-title', { hasText: 'Run command' })).toBeVisible()

  await requestsButton(page).click()
  const line = page.getByRole('complementary', { name: 'Pending requests' }).getByRole('listitem').filter({ hasText: tailMark })
  const label = line.locator('.request-label')
  await expect(label).toBeVisible()
  // Either all of it is on the page, or the rest scrolls into view; a line
  // clamp would hide the tail with no way to reach it.
  const state = await label.evaluate((el) => {
    const cs = getComputedStyle(el)
    return { clamp: cs.webkitLineClamp, reachable: el.scrollHeight <= el.clientHeight + 1 || ['auto', 'scroll'].includes(cs.overflowY) }
  })
  expect(state.clamp).toBe('none')
  expect(state.reachable).toBe(true)
  await label.evaluate((el) => el.scrollTo(0, el.scrollHeight))
  const tail = await label.evaluate((el) => {
    const range = document.createRange()
    const node = el.querySelector('code')!.firstChild!
    range.setStart(node, node.textContent!.length - 10)
    range.setEnd(node, node.textContent!.length)
    const r = range.getBoundingClientRect()
    const box = el.getBoundingClientRect()
    return r.bottom <= box.bottom + 1 && r.top >= box.top - 1
  })
  expect(tail).toBe(true)
})

test('a plan is reviewed in its session: the tray offers no Allow for what it cannot show', async ({ page }) => {
  await newSession(page)
  await page.getByLabel('Message', { exact: true }).fill('make a plan')
  await page.getByRole('button', { name: 'Send', exact: true }).click()
  const sessionUrl = page.url()
  await expect(page.locator('.request.permission')).toBeVisible()

  await requestsButton(page).click()
  const id = sessionUrl.match(/\/s\/([^/?]+)/)![1]!
  const line = page.getByRole('complementary', { name: 'Pending requests' }).getByRole('listitem').filter({ has: page.locator(`.tray-row[data-key^="${id}/"]`) })
  await expect(line.getByRole('button', { name: 'Review' })).toBeVisible()
  await expect(line.getByRole('button', { name: 'Allow', exact: true })).toHaveCount(0)
  await expect(line.getByRole('button', { name: 'Deny' })).toBeVisible()
  await line.getByRole('button', { name: 'Review' }).click()
  await showPane(page, 'Chat')
  await expect(page.locator('.request.permission')).toBeVisible()
})

test('in the narrow inbox the command has the whole line, not a column beside its kind', async ({ page, isMobile }, info) => {
  test.skip(!isMobile, 'phones have the narrow inbox')
  await page.setViewportSize({ width: 390, height: 800 })
  const mark = `wide-${info.repeatEachIndex}-${Date.now()}`
  await newSession(page)
  await page.getByLabel('Message', { exact: true }).fill(`permission: find ./some/rather/long/path/to/a/project -name "*.generated.ts" -newer ./${mark} -delete`)
  await page.getByRole('button', { name: 'Send', exact: true }).click()
  await expect(page.locator('.request-title')).toBeVisible()
  await requestsButton(page).click()
  const row = page.getByRole('complementary', { name: 'Pending requests' }).locator('.tray-row').filter({ hasText: mark })
  await expect(row).toBeVisible()
  const share = await row.evaluate((el) => el.querySelector('.request-label')!.getBoundingClientRect().width / el.getBoundingClientRect().width)
  expect(share).toBeGreaterThan(0.85)
})

test('a request answered while another session is open leaves no card behind', async ({ page }, info) => {
  const text = `away ${info.project.name} ${info.repeatEachIndex} ${Date.now()}: please permission`
  const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'gc-request-cache-')))
  await newSession(page, cwd)
  await page.getByLabel('Message', { exact: true }).fill(text)
  await page.getByRole('button', { name: 'Send', exact: true }).click()
  await expect(page.locator('.request-title', { hasText: 'Run command' })).toBeVisible()
  const first = page.url().match(/\/s\/([^/?]+)/)![1]!

  // another session, in the same page: the first chat stays remembered
  await showPane(page, 'Sessions')
  await openNewSession(page)
  await page.getByLabel('Working directory').fill(cwd)
  await page.getByRole('button', { name: 'New session', exact: true }).click()
  await expect(page).not.toHaveURL(new RegExp(first))
  await requestsButton(page).click()
  const line = page.getByRole('complementary', { name: 'Pending requests' }).getByRole('listitem').filter({ hasText: text })
  await line.getByRole('button', { name: 'Allow', exact: true }).click()
  await expect(line).toHaveCount(0)

  await closeRequestDialog(page)
  // from here on, no answered request may come back as a card, even briefly
  await page.evaluate(() => {
    const w = window as unknown as { sawCard: boolean }
    w.sawCard = false
    new MutationObserver(() => { if (document.querySelector('.request-slot .request.permission')) w.sawCard = true })
      .observe(document.body, { childList: true, subtree: true })
  })
  await showPane(page, 'Sessions')
  await page.locator(`button[data-session="${first}"]`).click()
  await showPane(page, 'Chat')
  await expect(page.locator('.item.assistant', { hasText: /approved: run/ })).toBeVisible()
  await expect(page.locator('.request')).toHaveCount(0)
  expect(await page.evaluate(() => (window as unknown as { sawCard: boolean }).sawCard)).toBe(false)
})

test('approves a permission from the requests tray with the keyboard', async ({ page }, info) => {
  const text = `tray key ${info.project.name} ${info.repeatEachIndex} ${Date.now()}: please permission`
  await newSession(page)
  await page.getByLabel('Message', { exact: true }).fill(text)
  await page.getByRole('button', { name: 'Send', exact: true }).click()
  await expect(page.locator('.request-title', { hasText: 'Run command' })).toBeVisible()

  await requestsButton(page).click()
  const line = page.getByRole('complementary', { name: 'Pending requests' }).getByRole('listitem').filter({ hasText: text })
  // Leave space on both sides of the answer controls, including before the grant description.
  expect(await line.locator('.tray-row').evaluate((el) => getComputedStyle(el).borderBottomWidth)).toBe('0px')
  // Measured once the line has sprung in.
  await expect
    .poll(() =>
      line.evaluate((li) => {
        const text = Math.max(...[...li.querySelectorAll('.tray-row > *')].map((el) => el.getBoundingClientRect().bottom))
        const actions = li.querySelector('.tray-actions')!.getBoundingClientRect()
        const grants = li.querySelector('.tray-grants')?.getBoundingClientRect()
        const buttons = [...li.querySelectorAll('.tray-actions .btn')].map((el) => el.getBoundingClientRect())
        const top = Math.min(...buttons.map((r) => r.top))
        const bottom = Math.max(...buttons.map((r) => r.bottom))
        return top - text >= 5 && (grants?.top ?? actions.bottom) - bottom >= 5
      }),
    )
    .toBe(true)
  await line.locator('.tray-row').focus()
  await page.keyboard.press('a')
  await expect(line).toHaveCount(0)
  // Focus stays in the tray (the next line, or the tray itself), never the page.
  await expect.poll(() => page.evaluate(() => !!document.activeElement?.closest('.request-tray, .tray-empty'))).toBe(true)
  await closeRequestDialog(page)
  await showPane(page, 'Chat')
  await expect(page.locator('.item.assistant', { hasText: /approved: run/ })).toBeVisible()
})

test('the requests inbox says it failed to load instead of looking empty', async ({ page }) => {
  let failing = true
  await page.route('**/api/requests', (route) =>
    failing ? route.fulfill({ status: 500, body: 'requests broke' }) : route.fallback(),
  )
  await page.goto(`/?token=${token}`)
  // Before the tray is opened, the way to it already says it failed.
  await expect(requestsButton(page)).toHaveAccessibleName(/couldn't load/)
  await requestsButton(page).click()
  const failed = page.locator('.load-failed', { hasText: "Couldn't load requests" })
  await expect(failed).toBeVisible()
  await expect(page.getByText('No pending requests')).toHaveCount(0)
  // shown in place: no notice repeats it
  await expect(page.getByText('requests broke', { exact: true })).toHaveCount(0)
  failing = false
  await failed.getByRole('button', { name: 'Retry' }).click()
  await expect(failed).toHaveCount(0)
  await closeRequestDialog(page)
  await expect(requestsButton(page)).not.toHaveAccessibleName(/couldn't load/)
})

test('a tray answer on its way names itself', async ({ page }, info) => {
  const text = `tray busy ${info.project.name} ${info.repeatEachIndex} ${Date.now()}: please permission`
  await newSession(page)
  await page.getByLabel('Message', { exact: true }).fill(text)
  await page.getByRole('button', { name: 'Send', exact: true }).click()
  await expect(page.locator('.request-title', { hasText: 'Run command' })).toBeVisible()

  let release: () => void = () => {}
  const held = new Promise<void>((r) => (release = r))
  await page.route('**/api/sessions/*/requests/*', async (route) => {
    await held
    await route.fallback()
  })
  await requestsButton(page).click()
  const line = page.getByRole('complementary', { name: 'Pending requests' }).getByRole('listitem').filter({ hasText: text })
  // Deny takes a reason here as on the request's block; nothing is sent before it
  await line.getByRole('button', { name: 'Deny', exact: true }).click()
  await line.getByLabel('Deny reason').fill('wrong branch')
  await line.getByRole('button', { name: 'Confirm deny' }).click()
  await expect(line.getByRole('button', { name: 'Denying…' })).toBeVisible()
  await expect(line.getByRole('button', { name: 'Allow', exact: true })).toBeDisabled()
  release()
  await expect(line).toHaveCount(0)
  await closeRequestDialog(page)
  await showPane(page, 'Chat')
  // the agent was told why
  await expect(page.locator('.item.assistant', { hasText: 'denied: wrong branch' })).toHaveCount(1)
})

// A turn cut off while a permission waited (the agent process died) still
// waits for the owner: the header says so, and the inbox offers to continue.
test('a turn cut off with a permission open still waits in the inbox', async ({ page }, info) => {
  const text = `cut ${info.project.name} ${Date.now()}: crash while asking`
  await newSession(page)
  await page.getByLabel('Message', { exact: true }).fill(text)
  await page.getByRole('button', { name: 'Send', exact: true }).click()
  await expect(page.locator('.banner', { hasText: 'Turn interrupted' })).toContainText('waiting for your answer')
  await expect(page.locator('.chat-meta .status')).toHaveText(/waiting for you/)
  // Nothing of the cut-off turn still reads as running.
  await expect(page.locator('main.chat .stop')).toHaveCount(0)
  // It is kept: a reload (a fresh list from the server) still knows.
  await page.reload()
  await expect(page.locator('.chat-meta .status')).toHaveText(/waiting for you/)

  await requestsButton(page).click()
  const line = page.getByRole('complementary', { name: 'Pending requests' }).getByRole('listitem').filter({ hasText: text })
  // It names what the stopped permission asked (the fake runs the message).
  await expect(line.locator('.request-kind')).toHaveText(/interrupted/i)
  await expect(line.locator('.request-label')).toHaveText(text)
  await line.getByRole('button', { name: 'Continue', exact: true }).click()
  await expect(line).toHaveCount(0)
})
