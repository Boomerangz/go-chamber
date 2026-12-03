import { expect, test, type Page } from '@playwright/test'
import { mkdtempSync, realpathSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'

const png = 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg=='

async function openNative(page: Page, cwd: string) {
  const response = await page.request.post('/api/sessions', {
    headers: { Authorization: `Bearer ${token}` }, data: { agent: 'native', cwd, model: 'openrouter:test/native' },
  })
  expect(response.ok()).toBe(true)
  const { id } = await response.json()
  await page.goto(`/s/${id}?token=${token}`)
  return id as string
}

test('Native sends only the images that remain inline after preview, Undo and reload', async ({ page }) => {
  const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-inline-image-')))
  try {
    await openNative(page, cwd)
    const editor = page.getByRole('combobox', { name: 'Message' })
    const prefix = 'native image card probe Before '
    await editor.fill(prefix + ' after')
    await editor.evaluate((el: HTMLTextAreaElement, caret) => el.setSelectionRange(caret, caret), prefix.length)
    await page.getByLabel('Attach images', { exact: true }).setInputFiles({ buffer: Buffer.from(png, 'base64'), mimeType: 'image/png', name: 'discard.png' })
    const discard = editor.getByRole('button', { name: 'discard.png', exact: true })
    await expect(discard).toBeVisible()
    await expect(editor).toHaveText(prefix + 'discard.png after')
    await discard.click()
    const preview = page.getByRole('dialog', { name: 'discard.png', exact: true })
    const photo = preview.getByRole('img', { name: 'discard.png' })
    await expect.poll(() => photo.evaluate((el: HTMLImageElement) => el.naturalWidth)).toBe(1)
    await preview.getByRole('button', { name: 'Remove from draft' }).click()
    await expect(discard).toHaveCount(0)
    await editor.press('ControlOrMeta+z')
    await expect(discard).toBeVisible()
    await discard.click()
    await preview.getByRole('button', { name: 'Remove from draft' }).click()

    await editor.evaluate((el, source) => {
      // Use the original position in the single text run so the test also
      // checks paste into an editor that has just lost its last card.
      const text = el.querySelector('p')!.firstChild!
      getSelection()!.collapse(text, text.textContent!.indexOf(' after'))
      const clipboardData = new DataTransfer()
      const data = Uint8Array.from(atob(source), (byte) => byte.charCodeAt(0))
      clipboardData.items.add(new File([data], 'chosen.png', { type: 'image/png' }))
      el.dispatchEvent(new ClipboardEvent('paste', { clipboardData, bubbles: true, cancelable: true }))
    }, png)
    const chosen = editor.getByRole('button', { name: 'chosen.png', exact: true })
    await expect(chosen).toBeVisible()
    await expect(editor).toHaveText(prefix + 'chosen.png after')
    await page.reload()
    await expect(chosen).toBeVisible()
    await expect(discard).toHaveCount(0)

    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await expect(page.getByText('Native received the one remaining inline image', { exact: true })).toBeVisible()
    const sent = page.locator('.item.user .user-text')
    await expect(sent.getByRole('link', { name: 'chosen.png', exact: true })).toBeVisible()
    await expect(sent.getByText('discard.png', { exact: true })).toHaveCount(0)
  } finally {
    rmSync(cwd, { recursive: true, force: true })
  }
})

test('Native keeps a dropped image at its original position when the draft changes during upload', async ({ page }) => {
  const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-drop-image-')))
  const upload = Promise.withResolvers<void>()
  try {
    const id = await openNative(page, cwd)
    await page.route(`**/api/sessions/${id}/images`, async (route) => {
      await upload.promise
      await route.continue()
    })
    const editor = page.getByRole('combobox', { name: 'Message' })
    await editor.fill('before  after')
    await editor.evaluate((el: HTMLTextAreaElement, source) => {
      el.setSelectionRange(7, 7)
      const dataTransfer = new DataTransfer()
      const data = Uint8Array.from(atob(source), (byte) => byte.charCodeAt(0))
      dataTransfer.items.add(new File([data], 'drop.png', { type: 'image/png' }))
      el.dispatchEvent(new DragEvent('drop', { dataTransfer, bubbles: true, cancelable: true }))
    }, png)
    await expect(page.getByRole('status', { name: 'Uploading drop.png' })).toBeVisible()
    await editor.evaluate((el: HTMLTextAreaElement) => el.setSelectionRange(el.value.length, el.value.length))
    await page.keyboard.insertText(' updated')
    upload.resolve()
    await expect(editor.getByRole('button', { name: 'drop.png' })).toBeVisible()
    await expect(editor).toHaveText('before drop.png after updated')
    await page.keyboard.insertText('!')
    await expect(editor).toHaveText('before drop.png after updated!')
  } finally {
    upload.resolve()
    rmSync(cwd, { recursive: true, force: true })
  }
})
