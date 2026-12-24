import { expect, test } from '@playwright/test'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'

const headers = { Authorization: `Bearer ${token}` }

test('Native child waits for a background job before completing its delegation', async ({ page }) => {
  const cwd = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'gc-child-job-wait-')))
  const gate = path.join(cwd, 'job-gate')
  const key = path.basename(cwd)
  const providerPort = (Number(process.env.E2E_PORT) || 7788) + 1

  try {
    const response = await page.request.post('/api/sessions', {
      headers,
      data: { agent: 'native', cwd, model: 'openrouter:test/native', permissionMode: 'full-access' },
    })
    expect(response.ok()).toBe(true)
    const session = await response.json()
    await page.goto(`/s/${session.id}?token=${token}`)
    await page.getByLabel('Message', { exact: true }).fill(`native child pending job probe ${key}`)
    await page.getByRole('button', { name: 'Send', exact: true }).click()

    await expect.poll(() => fs.existsSync(path.join(cwd, 'job-started')), { timeout: 15_000 }).toBe(true)
    await expect.poll(async () => {
      const res = await page.request.get(`http://127.0.0.1:${providerPort}/gated-job-wait?key=${encodeURIComponent(key)}`)
      return (await res.json()).id
    }, { timeout: 15_000 }).toBeTruthy()
    await expect(page.getByText(/gated parent result:/)).toHaveCount(0)
    await expect(page.locator('.chat-meta .status')).not.toHaveText('idle')

    fs.writeFileSync(gate, '')
    await expect(page.getByText('gated parent result: child finished after gate', { exact: true })).toBeVisible({ timeout: 20_000 })
    await expect(page.getByText(/premature child completed/)).toHaveCount(0)
  } finally {
    fs.writeFileSync(gate, '')
    fs.rmSync(cwd, { recursive: true, force: true })
  }
})

test('Native background child reports completion only after its background job finishes', async ({ page }) => {
  const cwd = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'gc-background-child-job-wait-')))
  const gate = path.join(cwd, 'job-gate')
  const key = path.basename(cwd)
  const providerPort = (Number(process.env.E2E_PORT) || 7788) + 1
  const childState = async () => {
    const res = await page.request.get(`http://127.0.0.1:${providerPort}/gated-background-child?key=${encodeURIComponent(key)}`)
    return res.json() as Promise<{ id: string, status: string, notifications: string[] } | null>
  }

  try {
    const response = await page.request.post('/api/sessions', {
      headers,
      data: { agent: 'native', cwd, model: 'openrouter:test/native', permissionMode: 'full-access' },
    })
    expect(response.ok()).toBe(true)
    const session = await response.json()
    await page.goto(`/s/${session.id}?token=${token}`)
    await page.getByLabel('Message', { exact: true }).fill(`native background child pending job probe ${key}`)
    await page.getByRole('button', { name: 'Send', exact: true }).click()

    await expect(page.getByText('gated background launched: running', { exact: true })).toBeVisible()
    await expect.poll(() => fs.existsSync(path.join(cwd, 'job-started')), { timeout: 15_000 }).toBe(true)
    await expect.poll(async () => {
      const res = await page.request.get(`http://127.0.0.1:${providerPort}/gated-job-wait?key=${encodeURIComponent(key)}`)
      return (await res.json()).id
    }, { timeout: 15_000 }).toBeTruthy()
    await page.waitForTimeout(1_000)
    expect((await childState())?.notifications).toEqual([])
    await expect(page.getByText(/gated background result:/)).toHaveCount(0)

    fs.writeFileSync(gate, '')
    await expect.poll(async () => (await childState())?.notifications.length, { timeout: 20_000 }).toBe(1)
    const child = await childState()
    expect(child?.notifications[0]).toBe(`<subagent id="${child?.id}" status="completed">\nchild finished after gate\n</subagent>`)
    await expect(page.getByText(/gated background result:/)).toHaveCount(1)
    await page.waitForTimeout(1_000)
    expect((await childState())?.notifications).toHaveLength(1)
  } finally {
    fs.writeFileSync(gate, '')
    fs.rmSync(cwd, { recursive: true, force: true })
  }
})
