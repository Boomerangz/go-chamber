import { expect, test } from '@playwright/test'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'
import { openSettingsCategory } from './pane'

const headers = { Authorization: `Bearer ${token}` }

test('Native foreground bash works when optional reminder is supplied', async ({ page }) => {
  const cwd = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'gc-foreground-reminder-')))
  try {
    const res = await page.request.post('/api/sessions', {
      headers,
      data: { agent: 'native', cwd, model: 'openrouter:test/native' },
    })
    expect(res.ok()).toBe(true)
    const session = await res.json()
    await page.goto(`/s/${session.id}?token=${token}`)
    await page.getByLabel('Message', { exact: true }).fill('native foreground optional reminder probe')
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await page.getByRole('button', { name: 'Allow', exact: true }).click()
    await expect(page.getByText('foreground result: foreground-ok', { exact: true })).toBeVisible({ timeout: 20_000 })
  } finally {
    fs.rmSync(cwd, { recursive: true, force: true })
  }
})

test('Native wakes on a background bash reminder and stops the running job', async ({ page }) => {
  const cwd = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'gc-job-reminder-')))
  try {
    const res = await page.request.post('/api/sessions', {
      headers,
      data: { agent: 'native', cwd, model: 'openrouter:test/native' },
    })
    expect(res.ok()).toBe(true)
    const session = await res.json()
    await page.goto(`/s/${session.id}?token=${token}`)
    await page.getByLabel('Message', { exact: true }).fill('native job reminder probe')
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await page.getByRole('button', { name: 'Allow', exact: true }).click()
    await expect(page.getByText('reminder inspected running job and stopped it', { exact: true })).toBeVisible({ timeout: 20_000 })
    await expect(page.getByLabel('Background jobs').getByText('killed', { exact: true })).toBeVisible()
  } finally {
    fs.rmSync(cwd, { recursive: true, force: true })
  }
})

test('Native todo_write, goal tools, schedule tools, background jobs, persistent shell, and repeat reminder', async ({ page }) => {
  const cwd = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'gc-plan3-')))
  fs.writeFileSync(path.join(cwd, 'hello.txt'), 'hi\n')

  let createdScheduleId = ''
  try {
    const res = await page.request.post('/api/sessions', {
      headers,
      data: { agent: 'native', cwd, model: 'openrouter:test/native' },
    })
    expect(res.ok()).toBe(true)
    const session = await res.json()

    await page.goto(`/s/${session.id}?token=${token}`)
    const box = page.getByLabel('Message', { exact: true })
    await expect(box).toBeVisible()

    // 1. todo_write updates UI checklist and persists across reload, then clears.
    await box.fill('native todo probe')
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await expect(page.getByRole('button', { name: 'Todos 1/2' })).toBeVisible()
    await page.reload()
    await expect(page.getByRole('button', { name: 'Todos 1/2' })).toBeVisible()
    await box.fill('native todo clear probe')
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await expect(page.getByText(/todo cleared:/)).toBeVisible()
    await expect(page.getByRole('button', { name: 'Todos 1/2' })).toHaveCount(0)

    // 2. create_goal with approval updates goal strip.
    await box.fill('native goal tools probe')
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await page.getByRole('button', { name: 'Allow', exact: true }).click()
    await expect(page.getByText(/goal tool result:/)).toBeVisible()

    // 3. schedule_create with approval + schedule_list.
    await box.fill('native schedule tools probe')
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await page.getByRole('button', { name: 'Allow', exact: true }).click()
    await expect(page.getByText(/schedule result:.*E2E schedule/)).toBeVisible()
    const schedListRes = await page.request.get('/api/scheduled-tasks', { headers })
    const schedList = await schedListRes.json()
    const found = schedList.find((t: { name: string }) => t.name === 'E2E schedule')
    expect(found).toBeTruthy()
    createdScheduleId = found.id

    // 4. bash background:true + job_output(wait:true).
    await box.fill('native bg job probe')
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await page.getByRole('button', { name: 'Allow', exact: true }).click()
    await expect(page.getByText(/job output result:[\s\S]*job-done/)).toBeVisible()

    await box.fill('native automatic job probe')
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await page.getByRole('button', { name: 'Allow', exact: true }).click()
    await expect(page.getByText('automatic failure received', { exact: true })).toBeVisible()
    await expect(page.getByLabel('Background jobs').getByText('failed', { exact: true })).toBeVisible()
    await expect(page.getByText(/^Background job .*finished/)).toHaveCount(0)

    // 5. repeat-tool-reminder triggers after 3 identical ls calls.
    await box.fill('native repeat reminder probe')
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await expect(page.getByText('repeat reminder received', { exact: true })).toBeVisible()

    // 6. Persistent shell setting persists env across bash calls.
    const dialog = await openSettingsCategory(page, 'Native agent')
    const psCheckbox = dialog.getByLabel('Persistent bash shell')
    await psCheckbox.check()
    await dialog.getByRole('button', { name: 'Save turn limit' }).click()
    await expect(dialog.getByText('Turn limit saved')).toBeVisible()
    await dialog.getByRole('button', { name: 'Close', exact: true }).click()

    await box.fill('native persistent shell step 1')
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await page.getByRole('button', { name: 'Allow', exact: true }).click()
    await expect(page.getByText('ps step 1 done', { exact: true })).toBeVisible()

    await box.fill('native persistent shell step 2')
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await page.getByRole('button', { name: 'Allow', exact: true }).click()
    await expect(page.getByText('ps step 2: ps=persisted_42', { exact: true })).toBeVisible()
  } finally {
    if (createdScheduleId) {
      await page.request.delete(`/api/scheduled-tasks/${createdScheduleId}`, { headers }).catch(() => {})
    }
    await page.request.put('/api/settings/native', {
      headers,
      data: { turnStepLimit: 100, persistentShell: false },
    }).catch(() => {})
    fs.rmSync(cwd, { recursive: true, force: true })
  }
})
