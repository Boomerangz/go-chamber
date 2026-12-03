import { expect, test } from '@playwright/test'
import { token } from '../playwright.config'
import { showPane } from './pane'

test('Native usage shows token history and separates reported from unknown cost', async ({ page }, info) => {
  const headers = { Authorization: `Bearer ${token}` }
  const send = async (model: string, prompt: string) => {
    const response = await page.request.post('/api/chats', {
      headers, data: { agent: 'native', model: `openrouter:${model}`, effort: '' },
    })
    expect(response.ok()).toBe(true)
    const session = await response.json()
    await page.goto(`/s/${session.id}?token=${token}`)
    await page.getByLabel('Message', { exact: true }).fill(prompt)
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await expect(page.getByText(`native: ${prompt}`, { exact: true })).toBeVisible()
  }

  const pricedModel = `test/usage-priced-${info.project.name}`
  const unpricedModel = `test/usage-unpriced-${info.project.name}`
  await send(pricedModel, 'native usage priced')
  await send(unpricedModel, 'native usage unpriced')
  await showPane(page, 'Sessions')
  await page.getByRole('button', { name: 'Settings', exact: true }).click()
  const settings = page.getByRole('dialog', { name: 'Settings' })
  await settings.getByRole('button', { name: 'Native usage', exact: true }).click({ timeout: 3000 })
  await settings.getByLabel('Usage period').selectOption('7')
  const chart = settings.getByRole('img', { name: /Daily Native token usage/ })
  await expect(chart).toBeVisible()
  await expect(chart.locator('.native-usage-column')).toHaveCount(7)
  const heights = await chart.locator('.native-usage-input').evaluateAll((bars) => bars.map((bar) => bar.getBoundingClientRect().height))
  expect(Math.max(...heights)).toBeGreaterThan(0)
  const models = settings.getByRole('table', { name: 'Usage by model' })
  const priced = models.getByRole('row').filter({ hasText: pricedModel })
  await expect(priced).toContainText('OpenRouter')
  await expect(priced).toContainText('$0.0123')
  const unpriced = models.getByRole('row').filter({ hasText: unpricedModel })
  await expect(unpriced).toContainText('Not reported')
  await expect(settings.getByRole('table', { name: 'Usage by provider' })).toContainText('OpenRouter')
  await expect(settings.getByText('UTC', { exact: false })).toBeVisible()
})
