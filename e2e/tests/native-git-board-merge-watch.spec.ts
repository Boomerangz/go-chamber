import { chooseAppMenu } from './pane'
import { expect, test } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { createDecipheriv, createECDH, hkdfSync, randomBytes } from 'node:crypto'
import { mkdtempSync, realpathSync, rmSync, writeFileSync } from 'node:fs'
import { createServer } from 'node:http'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'

test('Native sends the GitHub merge outcome with the browser closed', async ({ page, isMobile, request }) => {
  const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-github-merge-watch-')))
  const title = `Watch merge ${path.basename(cwd)}`
  const repository = `acme/${path.basename(cwd).toLowerCase()}`
  const queueFile = path.join(cwd, '.git', 'board-merge-queue')
  const auth = randomBytes(16)
  const ecdh = createECDH('prime256v1')
  const receiverKey = ecdh.generateKeys()
  const notifications: { title: string; body: string; url: string }[] = []
  const sink = createServer(async (req, res) => {
    try {
      const chunks: Buffer[] = []
      for await (const chunk of req) chunks.push(chunk)
      const record = Buffer.concat(chunks)
      // RFC 8291. Decode the single Web Push record using the test subscription.
      const salt = record.subarray(0, 16)
      const senderKey = record.subarray(21, 21 + record[20]!)
      const message = record.subarray(21 + senderKey.length)
      const info = Buffer.concat([Buffer.from('WebPush: info\0'), receiverKey, senderKey])
      const ikm = Buffer.from(hkdfSync('sha256', ecdh.computeSecret(senderKey), auth, info, 32))
      const key = Buffer.from(hkdfSync('sha256', ikm, salt, 'Content-Encoding: aes128gcm\0', 16))
      const nonce = Buffer.from(hkdfSync('sha256', ikm, salt, 'Content-Encoding: nonce\0', 12))
      const decipher = createDecipheriv('aes-128-gcm', key, nonce)
      decipher.setAuthTag(message.subarray(-16))
      const plain = Buffer.concat([decipher.update(message.subarray(0, -16)), decipher.final()])
      notifications.push(JSON.parse(plain.subarray(0, plain.lastIndexOf(2)).toString()))
      res.writeHead(201).end()
    } catch {
      res.writeHead(400).end()
    }
  })
  const headers = { Authorization: `Bearer ${token}` }
  let endpoint: string | undefined
  try {
    await new Promise<void>((resolve, reject) => {
      sink.once('error', reject)
      sink.listen(0, '127.0.0.1', resolve)
    })
    const address = sink.address()
    if (!address || typeof address === 'string') throw new Error('Could not open the local push receiver')
    endpoint = `http://127.0.0.1:${address.port}/push`
    const subscription = await request.post('/api/push/subscriptions', { headers, data: {
      endpoint, keys: { p256dh: receiverKey.toString('base64url'), auth: auth.toString('base64url') },
    } })
    expect(subscription.ok()).toBe(true)

    execFileSync('git', ['init', '-q', '-b', 'main'], { cwd })
    execFileSync('git', ['remote', 'add', 'origin', `git@github.com:${repository}.git`], { cwd })
    writeFileSync(path.join(cwd, '.git', 'board-merge'), '')
    writeFileSync(path.join(cwd, '.git', 'board-merge-watch-repository'), repository)
    writeFileSync(path.join(cwd, '.git', 'board-merge-watch-title'), title)
    writeFileSync(queueFile, JSON.stringify({ required: true }))
    const response = await request.post('/api/sessions', { headers, data: { agent: 'native', cwd } })
    expect(response.ok()).toBe(true)
    const session = await response.json()
    await page.goto(`/s/${session.id}?token=${token}`)
    if (isMobile) await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: /^Sessions/ }).click()
    await chooseAppMenu(page, 'Issues & PRs')
    const board = page.getByRole('main', { name: 'Issues & PRs' })
    await expect(board.getByRole('combobox', { name: 'Project' })).toHaveValue(cwd)
    await board.getByRole('button', { name: 'Pull requests', exact: true }).click()
    await board.getByRole('region', { name: 'Board results' }).getByRole('button', { name: new RegExp(title) }).click()
    const preview = board.getByRole('region', { name: 'Item preview' })
    await preview.getByRole('button', { name: 'Enable auto-merge' }).click()
    await page.getByRole('dialog', { name: 'Confirm auto-merge' }).getByRole('button', { name: 'Confirm auto-merge' }).click()
    await expect(preview.getByText('Auto-merge on', { exact: true })).toBeVisible()
    expect(notifications.filter((note) => note.body === title)).toHaveLength(0)
    await page.close()
    writeFileSync(queueFile, JSON.stringify({ required: true, merged: true }))
    await expect.poll(() => notifications.filter((note) => note.body === title), { timeout: 12_000 }).toEqual([
      expect.objectContaining({ title: 'GitHub PR #17 merged', body: title, url: `https://github.com/${repository}/pull/17` }),
    ])
  } finally {
    if (endpoint) await request.delete('/api/push/subscriptions', { headers, data: { endpoint }, timeout: 1500 }).catch(() => undefined)
    await new Promise<void>((resolve) => sink.close(() => resolve()))
    rmSync(cwd, { recursive: true, force: true })
  }
})
