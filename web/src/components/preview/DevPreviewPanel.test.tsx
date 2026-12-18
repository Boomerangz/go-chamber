import { act, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import * as api from '../../lib/api'
import { loadDraft, resetDrafts } from '../../stores/drafts'
import DevPreviewPanel from './DevPreviewPanel'

describe('DevPreviewPanel', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
    resetDrafts()
    localStorage.clear()
  })

  it('connects to loopback dev server, collects errors, inserts picked element and errors into composer draft', async () => {
    vi.spyOn(api, 'getDevPreview').mockResolvedValue({ target: null })
    const target: api.DevPreviewTarget = {
      id: 't1',
      sessionId: 's1',
      host: '127.0.0.1',
      port: 4173,
      path: '/demo',
      inspector: true,
      nonce: 'nonce-123',
      proxyUrl: '/api/preview-proxy/t1/demo',
      createdAt: '2026-01-01T00:00:00Z',
    }
    const setSpy = vi.spyOn(api, 'setDevPreview').mockResolvedValue({ target })
    const delSpy = vi.spyOn(api, 'deleteDevPreview').mockResolvedValue(undefined)

    render(<DevPreviewPanel sessionId="s1" />)
    await userEvent.clear(screen.getByLabelText('Dev server port'))
    await userEvent.type(screen.getByLabelText('Dev server port'), '4173')
    await userEvent.clear(screen.getByLabelText('Dev server path'))
    await userEvent.type(screen.getByLabelText('Dev server path'), '/demo')
    await userEvent.click(screen.getByRole('button', { name: 'Connect' }))

    expect(setSpy).toHaveBeenCalledWith('s1', { host: '127.0.0.1', port: 4173, path: '/demo', inspector: true })
    const iframe = await screen.findByTitle('Dev preview 127.0.0.1:4173/demo') as HTMLIFrameElement
    expect(iframe.getAttribute('src')).toBe('/api/preview-proxy/t1/demo')

    // Viewport switch
    await userEvent.click(screen.getByRole('button', { name: 'Mobile' }))
    expect(iframe.style.width).toBe('390px')

    // Simulate postMessage from iframe with matching nonce (and verify wrong nonce is ignored)
    const fakeWin = {} as Window
    Object.defineProperty(iframe, 'contentWindow', { value: fakeWin, configurable: true })
    const uploadSpy = vi.spyOn(api, 'uploadImage')
    act(() => {
      window.dispatchEvent(new MessageEvent('message', {
        origin: window.location.origin,
        source: fakeWin,
        data: { type: 'chamber-preview:error', nonce: 'wrong-nonce', payload: { kind: 'error', message: 'ignored' } },
      }))
      window.dispatchEvent(new MessageEvent('message', {
        origin: 'https://evil.example',
        source: fakeWin,
        data: { type: 'chamber-preview:error', nonce: 'nonce-123', payload: { kind: 'error', message: 'cross-origin-ignored' } },
      }))
      window.dispatchEvent(new MessageEvent('message', {
        origin: window.location.origin,
        source: fakeWin,
        data: { type: 'chamber-preview:captured', nonce: 'nonce-123', payload: { requestId: 'unsolicited', width: 400, height: 300, title: 'x', path: '/', text: 'x' } },
      }))
      window.dispatchEvent(new MessageEvent('message', {
        origin: window.location.origin,
        source: fakeWin,
        data: { type: 'chamber-preview:error', nonce: 'nonce-123', payload: { kind: 'console.error', message: 'Boom 500' } },
      }))
    })
    expect(uploadSpy).not.toHaveBeenCalled()

    const errBtn = screen.getByRole('button', { name: 'Send console errors (1)' })
    await userEvent.click(errBtn)
    expect(loadDraft('s1')).toContain('Boom 500')

    act(() => {
      window.dispatchEvent(new MessageEvent('message', {
        origin: window.location.origin,
        source: fakeWin,
        data: {
          type: 'chamber-preview:picked',
          nonce: 'nonce-123',
          payload: {
            selector: '#cta',
            tag: 'button',
            text: 'Launch',
            rect: { x: 10, y: 20, width: 100, height: 32 },
            styles: { color: 'rgb(0, 0, 0)' },
          },
        },
      }))
    })
    expect(loadDraft('s1')).toContain('[Dev Preview element: #cta]')

    await userEvent.click(screen.getByRole('button', { name: 'Disconnect' }))
    expect(delSpy).toHaveBeenCalledWith('s1')
  })
})
