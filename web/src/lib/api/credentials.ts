import { json, request } from './http'

export interface NativeCodexGatewayStatus {
  baseUrl?: string
  importBaseUrl?: string
  unreadable?: boolean
}

export interface NativeCredentialState {
  openrouter: {
    configured: boolean
    source: 'managed' | 'file' | 'env' | 'none'
    managed: boolean
    canImport: boolean
  }
  codex: {
    configured: boolean
    source: 'managed' | 'none'
  }
  codexGateway?: NativeCodexGatewayStatus
}

export function getNativeCredentials(signal?: AbortSignal): Promise<NativeCredentialState> {
  return request<NativeCredentialState>('/api/settings/native/credentials', { signal })
}

export function saveOpenRouterCredential(key: string): Promise<NativeCredentialState> {
  return request<NativeCredentialState>('/api/settings/native/credentials/openrouter', {
    ...json({ key }),
    method: 'PUT',
  })
}

export function clearOpenRouterCredential(): Promise<NativeCredentialState> {
  return request<NativeCredentialState>('/api/settings/native/credentials/openrouter', {
    method: 'DELETE',
  })
}

export function importOpenRouterCredential(): Promise<NativeCredentialState> {
  return request<NativeCredentialState>('/api/settings/native/credentials/openrouter/import', {
    method: 'POST',
  })
}

export function disconnectCodexCredential(): Promise<NativeCredentialState> {
  return request<NativeCredentialState>('/api/settings/native/credentials/codex', {
    method: 'DELETE',
  })
}

const nativeCodexGatewayPath = '/api/settings/native/credentials/codex/gateway'

export function saveNativeCodexGateway(baseUrl: string, token: string): Promise<NativeCredentialState> {
  return request<NativeCredentialState>(nativeCodexGatewayPath, { ...json({ baseUrl, token }), method: 'PUT' })
}

export function importNativeCodexGateway(baseUrl: string): Promise<NativeCredentialState> {
  return request<NativeCredentialState>(`${nativeCodexGatewayPath}/import`, json({ baseUrl }))
}

export function clearNativeCodexGateway(): Promise<NativeCredentialState> {
  return request<NativeCredentialState>(nativeCodexGatewayPath, { method: 'DELETE' })
}

