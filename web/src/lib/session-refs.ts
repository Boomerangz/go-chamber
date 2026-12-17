export const SESSION_REF_SCHEME = 'chamber-session:';

export interface SessionRef {
  id: string;
  label: string;
}

function toBase64Url(str: string): string {
  const bytes = new TextEncoder().encode(str);
  let bin = '';
  for (const b of bytes) bin += String.fromCharCode(b);
  return btoa(bin).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
}

function fromBase64Url(b64: string): string {
  const pad = b64.length % 4 === 0 ? '' : '='.repeat(4 - (b64.length % 4));
  const bin = atob(b64.replace(/-/g, '+').replace(/_/g, '/') + pad);
  const bytes = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
  return new TextDecoder().decode(bytes);
}

export function encodeSessionRef(id: string): string {
  return SESSION_REF_SCHEME + toBase64Url(JSON.stringify(id));
}

export function decodeSessionRefURI(uri: string): string | null {
  if (!uri.startsWith(SESSION_REF_SCHEME)) return null;
  const payload = uri.slice(SESSION_REF_SCHEME.length);
  if (!payload) return null;
  try {
    const parsed = JSON.parse(fromBase64Url(payload));
    return typeof parsed === 'string' && parsed.trim() !== '' ? parsed : null;
  } catch {
    return null;
  }
}

export function formatSessionMention(id: string, label: string): string {
  const safeLabel = (label.trim() || id).replace(/\\/g, '\\\\').replace(/\]/g, '\\]');
  return `@[${safeLabel}](${encodeSessionRef(id)})`;
}
