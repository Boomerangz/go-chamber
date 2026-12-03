import { expect, test, type Page } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'

const headers = { Authorization: `Bearer ${token}` }

function reviewRepository(cwd: string): string {
  const git = (...args: string[]) => execFileSync('git', args, { cwd })
  const file = path.join(cwd, 'README.md')
  git('init', '-q', '-b', 'main')
  writeFileSync(file, 'baseline\n')
  git('add', '.')
  git('-c', 'user.name=Test', '-c', 'user.email=test@example.test', 'commit', '-qm', 'initial')
  writeFileSync(file, 'auto review issue\n')
  return file
}

async function openAutoReview(page: Page, cwd: string, mobile: boolean): Promise<string> {
  const created = await page.request.post('/api/sessions', {
    headers, data: { agent: 'native', cwd, model: 'openrouter:test/native', permissionMode: 'auto' },
  })
  expect(created.ok()).toBe(true)
  const source = await created.json()
  await page.goto(`/s/${source.id}?token=${token}`)
  if (mobile) await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: /^Changes/ }).click()
  else await page.getByRole('toolbar', { name: 'Dock' }).getByRole('button', { name: 'Changes' }).click()
  await page.getByRole('region', { name: 'Changes' }).getByRole('button', { name: 'Review', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: 'Review changes' })
  await dialog.getByLabel('Run auto-review').check()
  await dialog.getByRole('button', { name: 'Start review' }).click()
  await page.getByRole('button', { name: 'Open implementation session' }).click()
  await expect(page).toHaveURL(new RegExp(`/s/${source.id}`))
  return source.id
}

test('Native auto-review honors approvals and verifies the updated diff after the page closes', async ({ page, context, isMobile }) => {
  const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-auto-review-')))
  try {
    const file = reviewRepository(cwd)
    const sourceId = await openAutoReview(page, cwd, isMobile)
    const allow = page.locator('.chat .request.permission').getByRole('button', { name: 'Allow', exact: true })
    await expect(allow).toBeVisible()
    expect(readFileSync(file, 'utf8')).toBe('auto review issue\n')
    const ordinaryMessage = await page.request.post(`/api/sessions/${sourceId}/messages`, {
      headers, data: { text: 'An unrelated message' },
    })
    expect(ordinaryMessage.status()).toBe(409)
    const links = async () => (await (await context.request.get(`/api/sessions/${sourceId}/changes/review`, { headers })).json())
    const [link] = await links()
    await allow.click()
    await page.close()
    await expect.poll(links).toMatchObject([{ reviewId: link.reviewId, auto: { status: 'approved', rounds: [
      { findings: expect.stringContaining('Fix the review wording'), response: 'Updated the review wording.' },
      { findings: 'The updated diff contains the fix.' },
    ] } }])
    expect(readFileSync(file, 'utf8')).toBe('auto review repaired\n')

    const reopened = await context.newPage()
    await reopened.goto(`/s/${link.reviewId}?token=${token}`)
    await expect(reopened.getByRole('group', { name: 'Review sessions' })).toContainText('Auto-review approved')
    await expect(reopened.getByRole('button', { name: 'Stop auto-review' })).toHaveCount(0)
  } finally {
    rmSync(cwd, { recursive: true, force: true })
  }
})

test('Native delivers queued follow-ups in order after auto-review with the browser closed', async ({ page, context, isMobile }) => {
  const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-review-queue-')))
  try {
    reviewRepository(cwd)
    const sourceId = await openAutoReview(page, cwd, isMobile)
    const permission = page.locator('.chat .request.permission')
    const allow = permission.getByRole('button', { name: 'Allow', exact: true })
    await expect(allow).toBeVisible()
    const composer = page.getByLabel('Message', { exact: true })
    const queue = page.getByRole('region', { name: 'Queued messages' })
    const enqueue = async (text: string) => {
      await composer.fill(text)
      await page.getByRole('button', { name: 'Queue message', exact: true }).click()
      await expect(queue.getByText(text, { exact: true })).toBeVisible()
      await expect(composer).toHaveValue('')
    }
    await enqueue('First follow-up')
    await enqueue('Only an editable draft')
    await queue.getByRole('listitem').filter({ hasText: 'Only an editable draft' }).getByRole('button', { name: 'Edit', exact: true }).click()
    await expect(composer).toHaveValue('Only an editable draft')
    await expect(queue.getByText('Only an editable draft', { exact: true })).toHaveCount(0)
    await enqueue('Discard this follow-up')
    await queue.getByRole('listitem').filter({ hasText: 'Discard this follow-up' }).getByRole('button', { name: 'Remove', exact: true }).click()
    await expect(queue.getByText('Discard this follow-up', { exact: true })).toHaveCount(0)
    const png = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==', 'base64')
    await composer.fill('Second follow-up')
    await page.getByLabel('Attach images').setInputFiles({ name: 'reference.png', mimeType: 'image/png', buffer: png })
    await expect(composer.getByRole('button', { name: 'reference.png' })).toBeVisible()
    await page.getByRole('button', { name: 'Queue message', exact: true }).click()
    await expect(queue.getByRole('listitem').filter({ hasText: 'Second follow-up' })).toContainText('1 image')
    await page.reload()
    await expect(queue.getByRole('listitem')).toHaveCount(2)
    await expect(queue.getByRole('listitem').filter({ hasText: 'Second follow-up' })).toContainText('1 image')

    const events = async () => (await (await context.request.get(`/api/sessions/${sourceId}/events`, { headers })).json()) as {
      item?: { kind: string; text: string; turnId: string; status: string }
    }[]
    const submitted = async () => (await events()).flatMap((event) => event.item?.kind === 'user_message' ? [event.item.text] : [])
    expect(await submitted()).not.toContain('First follow-up')
    expect(await submitted()).not.toContain('Second follow-up')
    await allow.click()
    await page.close()
    const replies = async () => (await events()).flatMap((event) => event.item?.kind === 'assistant_message' && event.item.status === 'completed' && event.item.text?.includes('follow-up')
      ? [event.item] : [])
    await expect.poll(replies).toMatchObject([{ text: 'native: First follow-up' }, { text: 'native: Second follow-up with image' }])
    const [first, second] = await replies()
    expect(first!.turnId).not.toBe(second!.turnId)
    expect(await submitted()).not.toContain('Only an editable draft')
    expect(await submitted()).not.toContain('Discard this follow-up')
    const after = await context.request.get(`/api/sessions/${sourceId}/queue`, { headers })
    expect(await after.json()).toEqual([])
  } finally {
    rmSync(cwd, { recursive: true, force: true })
  }
})

for (const outcome of ['disputed', 'stopped'] as const) {
  test(`Native auto-review shows the ${outcome} outcome and preserves the original file`, async ({ page, isMobile }) => {
    const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-auto-review-end-')))
    try {
      const file = reviewRepository(cwd)
      const sourceId = await openAutoReview(page, cwd, isMobile)
      const permission = page.locator('.chat .request.permission')
      await expect(permission).toBeVisible()
      const review = page.getByRole('group', { name: 'Review sessions' })
      if (outcome === 'disputed') {
        await permission.getByRole('button', { name: 'Deny', exact: true }).click()
        await permission.getByRole('button', { name: 'Confirm deny' }).click()
      } else {
        await review.getByRole('button', { name: 'Stop auto-review' }).click()
      }
      await expect(review.getByRole('status')).toHaveText(`Auto-review ${outcome}`)
      await expect(permission).toHaveCount(0)
      expect(readFileSync(file, 'utf8')).toBe('auto review issue\n')
      if (outcome === 'disputed') {
        await expect(review).toContainText('Fix the review wording.')
        await expect(review).toContainText('The requested change was not applied.')
      }
      // Neither ending leaves the implementation session reserved.
      const available = await page.request.post(`/api/sessions/${sourceId}/messages`, {
        headers, data: { text: 'Continue after review' },
      })
      expect(available.ok()).toBe(true)
      await expect(page.getByText('native: Continue after review', { exact: true })).toBeVisible()
    } finally {
      rmSync(cwd, { recursive: true, force: true })
    }
  })
}
