import { act, render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { AGENT_PAGE_CSP, AGENT_PAGE_SANDBOX, AgentPageFrame, buildAgentPageSrcDoc } from './AgentPageFrame'

describe('AgentPageFrame', () => {
  it('enforces strict iframe sandbox without allow-same-origin and strict offline CSP', () => {
    const doc = buildAgentPageSrcDoc('<p>Hello</p>', 'n1')
    expect(doc).toContain(AGENT_PAGE_CSP)
    expect(doc).toContain('window.chamber = Object.freeze')

    const onSubmit = vi.fn()
    const onDismiss = vi.fn()
    render(<AgentPageFrame title="Choice" body="<p>Hello</p>" interactive onSubmit={onSubmit} onDismiss={onDismiss} />)
    const iframe = screen.getByTitle('Choice') as HTMLIFrameElement
    expect(iframe.getAttribute('sandbox')).toBe(AGENT_PAGE_SANDBOX)
    expect(iframe.getAttribute('sandbox')).not.toContain('allow-same-origin')
    expect(iframe.getAttribute('sandbox')).not.toContain('allow-top-navigation')

    const srcDoc = iframe.getAttribute('srcdoc') ?? ''
    const m = /var NONCE = "([^"]+)"/.exec(srcDoc)
    expect(m).not.toBeNull()
    const nonce = m![1]!

    const fakeWin = {} as Window
    Object.defineProperty(iframe, 'contentWindow', { value: fakeWin, configurable: true })

    act(() => {
      window.dispatchEvent(new MessageEvent('message', { source: fakeWin, data: { type: 'agent-page:submit', nonce: 'bad', payload: { x: 1 } } }))
    })
    expect(onSubmit).not.toHaveBeenCalled()

    act(() => {
      window.dispatchEvent(new MessageEvent('message', { source: fakeWin, data: { type: 'agent-page:submit', nonce, payload: { pick: 'B' } } }))
    })
    expect(onSubmit).toHaveBeenCalledWith({ pick: 'B' })

    act(() => {
      window.dispatchEvent(new MessageEvent('message', { source: fakeWin, data: { type: 'agent-page:dismiss', nonce } }))
    })
    expect(onDismiss).toHaveBeenCalledTimes(1)
  })
})
