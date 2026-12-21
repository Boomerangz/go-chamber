import { expect, test } from '@playwright/test'
import { token } from '../playwright.config'

for (const mode of ['read-only', 'auto', 'safety-net', 'full-access']) {
  const expected = mode === 'auto' ? 'read-only' : mode
  test(`Native subagent defaults to ${expected} under ${mode}`, async ({ page }) => {
    const headers = { Authorization: `Bearer ${token}` }
    const created = await page.request.post('/api/sessions', {
      headers, data: { agent: 'native', cwd: '/tmp', model: 'openrouter:test/native', permissionMode: mode },
    })
    expect(created.ok()).toBe(true)
    const parent = await created.json()
    await page.goto(`/s/${parent.id}?token=${token}`)
    await page.getByLabel('Message', { exact: true }).fill('native spawn')
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await expect(page.getByText('native: native spawn', { exact: true })).toBeVisible()
    const sessions = await (await page.request.get('/api/sessions', { headers })).json()
    const child = sessions.find((session: { parentId?: string }) => session.parentId === parent.id)
    expect(child).toMatchObject({ permissionMode: expected, parentId: parent.id })
    await page.goto(`/s/${child.id}?token=${token}`)
    await expect(page.getByText('native: child task', { exact: true })).toBeVisible()
    await page.reload()
    const saved = await (await page.request.get('/api/sessions', { headers })).json()
    expect(saved.find((session: { id: string }) => session.id === child.id)).toMatchObject({ permissionMode: expected })
  })
}
