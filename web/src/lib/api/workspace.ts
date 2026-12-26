import { request } from './http'

export interface WorkspaceEntry {
  name: string
  path: string
  kind: 'dir' | 'file' | 'other'
  size?: number
  modifiedAt?: string
  preview?: 'markdown' | 'code' | 'image' | 'pdf' | 'html' | 'office' | 'binary'
}

export interface WorkspaceList {
  path: string
  entries: WorkspaceEntry[]
  truncated: boolean
}

export function listWorkspaceFiles(id: string, path = '', hidden = false, signal?: AbortSignal): Promise<WorkspaceList> {
  const qs = new URLSearchParams()
  if (path) qs.set('path', path)
  if (hidden) qs.set('hidden', '1')
  const suffix = qs.toString()
  return request<WorkspaceList>(`/api/sessions/${encodeURIComponent(id)}/files${suffix ? '?' + suffix : ''}`, { signal })
}

export interface OfficeCapabilities {
  available: boolean
  version?: string
}

export function getOfficeCapabilities(signal?: AbortSignal): Promise<OfficeCapabilities> {
  return request<OfficeCapabilities>('/api/office/capabilities', { signal })
}

