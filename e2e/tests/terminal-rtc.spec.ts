import { chooseAppMenu, openSettingsCategory, showTerminals } from './pane'
import { expect, test as base } from '@playwright/test'
import { enableWebRTC, terminalToken, withTerminalServer, type TerminalServer } from './terminal-server'

const test = base.extend<{ rtcServer: TerminalServer }>({
 rtcServer: async ({}, use) => withTerminalServer(use),
})

test('uses a direct DataChannel and restores WebSocket after peer loss', async ({ page, rtcServer }) => {
 await enableWebRTC(rtcServer)
 await page.addInitScript(() => {
  const NativePeer = RTCPeerConnection
  const peers: RTCPeerConnection[] = []
  Object.defineProperty(window, '__testPeers', { value: peers })
  window.RTCPeerConnection = class extends NativePeer {
   constructor(config?: RTCConfiguration) { super(config); peers.push(this) }
  }
 })
 await page.goto(`${rtcServer.url}/?token=${terminalToken}`)
 await showTerminals(page)
 const panel = page.getByRole('region', { name: 'Terminals' })
 await panel.getByLabel('Terminal folder').fill('/tmp')
 await panel.getByRole('button', { name: 'New terminal' }).click()
 // a shell attaches once its view shows: leaving before the open is
 // answered (a busy server) leaves it "Not attached", with no channel at all
 await expect(panel.getByTestId('terminal-view')).toBeVisible()
 await chooseAppMenu(page, 'Diagnostics')
 const table = page.getByRole('region', { name: 'Terminal diagnostics' })
 await expect(table).toContainText('webrtc', { timeout: 15000 })
 await expect(table).toContainText('direct · udp')
 const rtc = page.locator('.diagnostic-metric', { has: page.getByRole('heading', { name: 'WebRTC round trip' }) })
 await expect(rtc.locator('.diagnostic-value')).not.toContainText('—')
 await showTerminals(page)
 const screen = panel.getByTestId('terminal-view')
 await screen.click()
 await page.keyboard.type('echo p2p-$((20+22))\n')
 await expect(screen.locator('.xterm-rows')).toContainText('p2p-42')
 await page.evaluate(() => { (window as unknown as { __testPeers: RTCPeerConnection[] }).__testPeers[0].close() })
 await chooseAppMenu(page, 'Diagnostics')
 await expect(table).toContainText('websocket')
 await showTerminals(page)
 await expect(screen.locator('.xterm-rows')).toContainText('p2p-42')
 await screen.click()
 await page.keyboard.type('echo fallback-$((10+5))\n')
 await expect(screen.locator('.xterm-rows')).toContainText('fallback-15')
 await page.keyboard.type('exit 0\n')
 await expect(screen.locator('.xterm-rows')).toContainText('process exited with code 0')
})

test('keeps the terminal usable when signaling is unavailable', async ({ page, rtcServer }) => {
 await enableWebRTC(rtcServer)
 await page.route('**/api/terminals/*/rtc', (route) => route.fulfill({ status: 503, body: '{}' }))
 await page.goto(`${rtcServer.url}/?token=${terminalToken}`)
 await showTerminals(page)
 const panel = page.getByRole('region', { name: 'Terminals' })
 await panel.getByLabel('Terminal folder').fill('/tmp')
 await panel.getByRole('button', { name: 'New terminal' }).click()
 const screen = panel.getByTestId('terminal-view')
 await screen.click()
 await page.keyboard.type('echo ws-$((1+2))\n')
 await expect(screen.locator('.xterm-rows')).toContainText('ws-3')
 await chooseAppMenu(page, 'Diagnostics')
 await expect(page.getByRole('region', { name: 'Terminal diagnostics' })).toContainText('websocket')
 await expect(page.getByRole('region', { name: 'Terminal diagnostics' })).toContainText('signaling · http · HTTP 503')
})


test('opens a direct channel with available candidates while gathering remains pending', async ({ page, rtcServer }) => {
 await enableWebRTC(rtcServer)
 await page.addInitScript(() => {
  const NativePeer = RTCPeerConnection
  window.RTCPeerConnection = class extends NativePeer {
   override get iceGatheringState(): RTCIceGatheringState { return 'gathering' }
  }
 })
 await page.goto(`${rtcServer.url}/?token=${terminalToken}`)
 await showTerminals(page)
 const panel = page.getByRole('region', { name: 'Terminals' })
 await panel.getByLabel('Terminal folder').fill('/tmp')
 await panel.getByRole('button', { name: 'New terminal' }).click()
 // a shell attaches once its view shows: leaving before the open is
 // answered (a busy server) leaves it "Not attached", with no channel at all
 await expect(panel.getByTestId('terminal-view')).toBeVisible()
 await chooseAppMenu(page, 'Diagnostics')
 const table = page.getByRole('region', { name: 'Terminal diagnostics' })
 await expect(table).toContainText('webrtc', { timeout: 12000 })
 await expect(table).toContainText('direct · udp')
 await expect(table).toContainText('open')
 await showTerminals(page)
 const screen = panel.getByTestId('terminal-view')
 await screen.click()
 await page.keyboard.type('echo gathered-$((6*7))\n')
 await expect(screen.locator('.xterm-rows')).toContainText('gathered-42')
})

test('starts with empty WebRTC settings, saves them and switches an open terminal', async ({ page, rtcServer }) => {
 await page.goto(`${rtcServer.url}/?token=${terminalToken}`)
 await showTerminals(page)
 const panel = page.getByRole('region', { name: 'Terminals' })
 await panel.getByLabel('Terminal folder').fill('/tmp')
 await panel.getByRole('button', { name: 'New terminal' }).click()
 await expect(panel.getByTestId('terminal-view')).toBeVisible()
 await chooseAppMenu(page, 'Diagnostics')
 const table = page.getByRole('region', { name: 'Terminal diagnostics' })
 await expect(table.locator('tbody')).toContainText('websocket')
 const dialog = page.getByRole('dialog', { name: 'Settings', exact: true })
 const settings = dialog.getByRole('region', { name: 'Terminal WebRTC' })
 const toggle = settings.getByRole('checkbox', { name: 'Enable WebRTC for terminals' })
 const ice = settings.getByLabel('ICE servers (JSON)')
 const iface = settings.getByLabel('Server network interface')
 const save = settings.getByRole('button', { name: 'Save WebRTC settings' })
 const open = async () => {
  await openSettingsCategory(page, 'Terminal & keyboard')
  await expect(save).toBeEnabled()
 }
 await open()
 await expect(toggle).not.toBeChecked()
 await expect(ice).toHaveValue('')
 await expect(iface).toHaveValue('')
 await toggle.check()
 await save.click()
 await expect(settings.getByRole('status')).toHaveText('WebRTC settings saved')
 await dialog.getByRole('button', { name: 'Close', exact: true }).click()
 await expect(table.locator('tbody')).toContainText('webrtc', { timeout: 15000 })
 await open()
 await expect(toggle).toBeChecked()
 await toggle.uncheck()
 await ice.fill('[{"urls":["stun:stun.example.org:3478"]}]')
 await iface.fill('example0')
 await save.click()
 await expect(settings.getByRole('status')).toHaveText('WebRTC settings saved')
 await dialog.getByRole('button', { name: 'Close', exact: true }).click()
 await expect(table.locator('tbody')).toContainText('websocket')
 await page.reload()
 await open()
 await expect(toggle).not.toBeChecked()
 await expect(ice).toHaveValue(/stun:stun.example.org:3478/)
 await expect(iface).toHaveValue('example0')
})
