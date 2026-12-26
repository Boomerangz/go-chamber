import { json, request } from './http'

export interface DevPreviewTarget {
  id: string
  sessionId: string
  host: string
  port: number
  path: string
  inspector: boolean
  nonce: string
  proxyUrl: string
  createdAt: string
}

export function getDevPreview(sessionId: string): Promise<{ target: DevPreviewTarget | null }> {
  return request(`/api/sessions/${encodeURIComponent(sessionId)}/dev-preview`)
}

export function setDevPreview(
  sessionId: string,
  input: { host?: string; port: number; path?: string; inspector?: boolean },
): Promise<{ target: DevPreviewTarget }> {
  return request(`/api/sessions/${encodeURIComponent(sessionId)}/dev-preview`, json(input))
}

export function deleteDevPreview(sessionId: string): Promise<void> {
  return request(`/api/sessions/${encodeURIComponent(sessionId)}/dev-preview`, { method: 'DELETE' })
}

export interface AgentPage {
  id: string
  sessionId: string
  turnId?: string
  requestId?: string
  title: string
  kind: 'html' | 'form'
  body: string
  schema?: unknown
  waitForResponse: boolean
  status: 'open' | 'submitted' | 'dismissed'
  response?: unknown
  createdAt: string
  answeredAt?: string
}

export function listAgentPages(sessionId: string): Promise<{ pages: AgentPage[] }> {
  return request(`/api/sessions/${encodeURIComponent(sessionId)}/pages`)
}

export function respondAgentPage(
  sessionId: string,
  pageId: string,
  action: 'submit' | 'dismiss',
  response?: unknown,
): Promise<{ page: AgentPage }> {
  return request(
    `/api/sessions/${encodeURIComponent(sessionId)}/pages/${encodeURIComponent(pageId)}/respond`,
    json({ action, response }),
  )
}
