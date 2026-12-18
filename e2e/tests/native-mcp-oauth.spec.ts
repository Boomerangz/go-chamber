import { expect, test } from '@playwright/test'
import crypto from 'node:crypto'
import fs from 'node:fs'
import http from 'node:http'
import os from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'
import { openSettingsCategory } from './pane'

const headers = { Authorization: `Bearer ${token}` }

test('PLAN11.4: connect remote HTTP MCP server via OAuth 2.0 PKCE + DCR in Settings', async ({ page, context }) => {
  const cwd = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'gc-plan11-mcpoauth-')))
  let expectedChallenge = ''
  let issuedToken = ''

  const mockAuthMCP = http.createServer((req, res) => {
    const u = new URL(req.url ?? '/', `http://${req.headers.host}`)
    if (u.pathname === '/.well-known/oauth-protected-resource' || u.pathname === '/.well-known/oauth-protected-resource/mcp') {
      res.writeHead(200, { 'Content-Type': 'application/json' })
      res.end(JSON.stringify({ authorization_servers: [`http://${req.headers.host}`] }))
      return
    }
    if (u.pathname === '/.well-known/oauth-authorization-server') {
      res.writeHead(200, { 'Content-Type': 'application/json' })
      res.end(JSON.stringify({
        issuer: `http://${req.headers.host}`,
        authorization_endpoint: `http://${req.headers.host}/authorize`,
        token_endpoint: `http://${req.headers.host}/token`,
        registration_endpoint: `http://${req.headers.host}/register`,
      }))
      return
    }
    if (u.pathname === '/register' && req.method === 'POST') {
      res.writeHead(201, { 'Content-Type': 'application/json' })
      res.end(JSON.stringify({ client_id: 'e2e-dcr-client' }))
      return
    }
    if (u.pathname === '/authorize') {
      expectedChallenge = u.searchParams.get('code_challenge') ?? ''
      const redirectUri = u.searchParams.get('redirect_uri') ?? ''
      const state = u.searchParams.get('state') ?? ''
      res.writeHead(302, { Location: `${redirectUri}?code=e2e-auth-code&state=${encodeURIComponent(state)}` })
      res.end()
      return
    }
    if (u.pathname === '/token' && req.method === 'POST') {
      let body = ''
      req.on('data', (c) => { body += c })
      req.on('end', () => {
        const params = new URLSearchParams(body)
        const verifier = params.get('code_verifier') ?? ''
        const digest = crypto.createHash('sha256').update(verifier).digest('base64url')
        if (digest !== expectedChallenge || params.get('client_id') !== 'e2e-dcr-client') {
          res.writeHead(400)
          res.end('bad pkce')
          return
        }
        issuedToken = 'e2e-mcp-access-token'
        res.writeHead(200, { 'Content-Type': 'application/json' })
        res.end(JSON.stringify({
          access_token: issuedToken,
          refresh_token: 'e2e-mcp-refresh-token',
          token_type: 'Bearer',
          expires_in: 3600,
        }))
      })
      return
    }
    res.writeHead(404)
    res.end()
  })

  await new Promise<void>((resolve) => mockAuthMCP.listen(0, '127.0.0.1', resolve))
  const addr = mockAuthMCP.address()
  const port = typeof addr === 'object' && addr ? addr.port : 0
  const mcpUrl = `http://127.0.0.1:${port}/mcp`

  try {
    const res = await page.request.post('/api/sessions', {
      headers,
      data: { agent: 'native', cwd, model: 'openrouter:test/native' },
    })
    expect(res.ok()).toBe(true)
    const session = await res.json()

    await page.goto(`/s/${session.id}?token=${token}`)
    const dialog = await openSettingsCategory(page, 'Integrations & permissions')

    // Expand MCP servers section and add remote HTTP MCP server
    await dialog.getByRole('button', { name: 'MCP servers' }).click()
    await dialog.getByRole('button', { name: 'Add MCP server' }).click()
    await dialog.getByLabel('Server name').fill('oauth-demo')
    await dialog.getByLabel('Scope').selectOption('project')
    await dialog.getByLabel('Transport').selectOption('remote')
    await dialog.getByLabel('Server URL').fill(mcpUrl)
    await dialog.getByRole('button', { name: 'Save server' }).click()

    const row = dialog.getByRole('group', { name: 'oauth-demo, project' })
    await expect(row).toBeVisible()

    // Click Connect OAuth -> popup hits mock /authorize -> redirects to /api/native/mcp/oauth-demo/oauth/callback -> exchanges PKCE token
    const [popup] = await Promise.all([
      context.waitForEvent('page'),
      row.getByRole('button', { name: 'Connect OAuth' }).click(),
    ])
    await expect(popup.getByText(/Connected MCP server oauth-demo/)).toBeVisible({ timeout: 10_000 })
    await popup.close()

    await expect(row.getByText(/OAuth connected/)).toBeVisible({ timeout: 10_000 })
    expect(issuedToken).toBe('e2e-mcp-access-token')

    // Verify API does NOT leak raw access token in GET /api/native/mcp
    const mcpListRes = await page.request.get(`/api/native/mcp?session=${session.id}`, { headers })
    const rawText = await mcpListRes.text()
    expect(rawText).not.toContain('e2e-mcp-access-token')
    expect(rawText).not.toContain('e2e-mcp-refresh-token')

    // Disconnect OAuth removes status
    await row.getByRole('button', { name: 'Disconnect OAuth' }).click()
    await expect(row.getByRole('button', { name: 'Connect OAuth' })).toBeVisible()
  } finally {
    await new Promise<void>((resolve) => mockAuthMCP.close(() => resolve()))
    fs.rmSync(cwd, { recursive: true, force: true })
  }
})
