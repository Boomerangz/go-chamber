import { expect, test, type Page } from '@playwright/test'
import fs from 'node:fs'
import os from 'node:os'
import { token } from '../playwright.config'
import { openNewSession, showPane, showSessionDetails } from './pane'

async function newSession(page: Page, agent: 'Claude' | 'Codex') {
  const dir = fs.realpathSync(fs.mkdtempSync(`${os.tmpdir()}/gc-model-`))
  await showPane(page, 'Sessions')
  await openNewSession(page)
  await page.getByRole('radio', { name: agent }).click()
  await page.getByLabel('Working directory').fill(dir)
  const created = page.waitForResponse((response) => response.url().endsWith('/api/sessions') && response.request().method() === 'POST')
  await page.getByRole('button', { name: 'New session', exact: true }).click()
  const { id } = await (await created).json() as { id: string }
  await page.waitForURL(new RegExp(`/s/${id}(?:\\?|$)`))
  await expect(page.getByLabel('Message', { exact: true })).toBeVisible()
}

async function pick(page: Page, group: 'model' | 'effort', name: RegExp | string) {
  const menu = page.getByRole('dialog', { name: 'Choose model' })
  await showSessionDetails(page)
  if (!(await menu.isVisible())) await page.getByRole('button', { name: /^Model:/ }).click()
  await menu.getByRole('radiogroup', { name: group }).getByRole('radio', { name, exact: typeof name === 'string' }).click()
}

async function ask(page: Page, expected: string) {
  await page.getByLabel('Message', { exact: true }).fill('which model?')
  await page.getByRole('button', { name: 'Send', exact: true }).click()
  await expect(page.locator('.item.assistant', { hasText: expected }).last()).toBeVisible()
}

test('chooses the Claude model before and during a session', async ({ page }) => {
  await page.goto(`/?token=${token}`)
  await newSession(page, 'Claude')
  await pick(page, 'model', /^Opus/)
  await expect(page.getByRole('button', { name: 'Model: Opus' })).toBeVisible()
  await ask(page, 'model: opus effort: ')

  // Model and effort switch live in the running CLI.
  await pick(page, 'model', /^Sonnet/)
  await ask(page, 'model: sonnet effort: ')
  await pick(page, 'effort', 'high')
  await expect(page.getByRole('button', { name: 'Model: Sonnet · high' })).toBeVisible()
  await page.keyboard.press('Escape')
  await ask(page, 'model: sonnet effort: high')
})

test('chooses the Codex model and remembers it for new sessions', async ({ page }) => {
  await page.goto(`/?token=${token}`)
  await newSession(page, 'Codex')
  await ask(page, 'model:  effort: ')
  await pick(page, 'model', /^Fake-small/)
  await pick(page, 'effort', 'low')
  await page.keyboard.press('Escape')
  await ask(page, 'model: fake-small effort: low')

  await newSession(page, 'Codex')
  await showSessionDetails(page)
  await expect(page.getByRole('button', { name: 'Model: Fake-small · low' })).toBeVisible()
  await ask(page, 'model: fake-small effort: low')
})

test('refreshes the Codex model picker in an existing session', async ({ page }) => {
  await page.goto(`/?token=${token}`)
  await newSession(page, 'Codex')
  await ask(page, 'model:  effort: ')
  await showSessionDetails(page)
  await page.getByRole('button', { name: /^Model:/ }).click()
  const menu = page.getByRole('dialog', { name: 'Choose model' })
  await expect(menu.getByRole('radio', { name: /^Fake-small/ })).toBeVisible()
  await page.route('**/api/agents/codex/models?refresh=true', async (route) => {
    const response = await route.fetch()
    const models = await response.json()
    await route.fulfill({ response, json: [...models, { id: 'fake-new', name: 'Fake-new' }] })
  })
  await menu.getByRole('button', { name: 'Refresh models' }).click()
  await menu.getByRole('radio', { name: 'Fake-new' }).click()
  await ask(page, 'model: fake-new effort: ')
})

test('names the default model once', async ({ page }) => {
  await page.goto(`/?token=${token}`)
  await newSession(page, 'Codex')
  await showSessionDetails(page)
  await page.getByRole('button', { name: /^Model:/ }).click()
  const menu = page.getByRole('dialog', { name: 'Choose model' })
  await expect(menu.getByRole('radio', { name: /^Default/ })).toContainText('Fake-large, from Codex config')
  await expect(menu.locator('.model-tag')).toHaveCount(0)
  // Each effort word keeps clear of its segment's borders.
  for (const radio of await menu.getByRole('radiogroup', { name: 'Effort' }).getByRole('radio').all()) {
    expect(await radio.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true)
  }
  // Effort stays pinned inside the popover footer even when the model list scrolls.
  const menuBox = await menu.boundingBox()
  const effortBox = await menu.getByRole('radiogroup', { name: 'Effort' }).boundingBox()
  expect(menuBox && effortBox).toBeTruthy()
  expect(effortBox!.y + effortBox!.height).toBeLessThanOrEqual(menuBox!.y + menuBox!.height + 1)
})
