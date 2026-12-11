import { expect } from '@playwright/test'
import { spawn } from 'node:child_process'
import { mkdtempSync, realpathSync, rmSync, writeFileSync } from 'node:fs'
import net from 'node:net'
import os from 'node:os'
import path from 'node:path'
import { e2eServerBinary } from '../playwright.config'

export const terminalToken = 'terminal-test-token'
export type TerminalServer = { url: string; dir: string }

export async function withTerminalServer(use: (server: TerminalServer) => Promise<void>, v2 = false) {
  const dir = realpathSync(mkdtempSync(path.join(os.tmpdir(), 'gc-terminal-')))
  writeFileSync(path.join(dir, 'token'), terminalToken)
  const port = await new Promise<number>((resolve) => {
    const probe = net.createServer(); probe.listen(0, '127.0.0.1', () => { const port = (probe.address() as net.AddressInfo).port; probe.close(() => resolve(port)) })
  })
  const url = `http://127.0.0.1:${port}`
  const proc = spawn(e2eServerBinary, ['-addr', `127.0.0.1:${port}`, '-data', dir, '-tmux=false', ...(v2 ? ['-terminal-v2'] : [])], {
    env: { ...process.env, SHELL: '/bin/zsh', HOME: dir, ZDOTDIR: dir }, stdio: 'ignore',
  })
  const exited = new Promise<void>((resolve) => { proc.once('close', () => resolve()) })
  try {
    await expect.poll(async () => { try { return (await fetch(`${url}/api/health`)).status } catch { return 0 } }, { timeout: 15000 }).toBe(401)
    await use({url, dir})
  } finally {
    proc.kill('SIGTERM')
    await exited
    rmSync(dir, {recursive: true, force: true})
  }
}

export async function enableWebRTC({url}: TerminalServer) {
  const response = await fetch(`${url}/api/settings/webrtc`, {
    method: 'PUT', headers: {Authorization: `Bearer ${terminalToken}`, 'Content-Type': 'application/json'},
    body: JSON.stringify({enabled: true, iceServers: [], interface: ''}),
  })
  expect(response.ok).toBe(true)
}
