import { decodeAttachmentLabel, encodeAttachmentLabel } from './inline-text-files'

export type OfficeMode = 'ask' | 'text' | 'original'
export type OfficeChoice = Exclude<OfficeMode, 'ask'>

export interface InlineOfficeFile {
  id: string
  name: string
  office: true
}

const modeKey = 'gc.office-attachments'
const suffix = /\.(?:docx|xlsx|pptx|odt|ods|odp)$/i

export function isOfficeFile(name: string): boolean { return suffix.test(name) }

export function loadOfficeMode(): OfficeMode {
  try {
    const mode = localStorage.getItem(modeKey)
    if (mode === 'text' || mode === 'original') return mode
  } catch { /* Restricted storage keeps Ask as the default. */ }
  return 'ask'
}

export function saveOfficeMode(mode: OfficeMode): void {
  try { localStorage.setItem(modeKey, mode) } catch { /* The current chooser remains usable. */ }
}

export function inlineOfficeFileMarker({ id, name }: InlineOfficeFile) {
  return `@office(${id},${encodeAttachmentLabel(name)})`
}

export function inlineOfficeFileSpans(text: string): (InlineOfficeFile & { from: number; to: number })[] {
  const files: (InlineOfficeFile & { from: number; to: number })[] = []
  for (const { 0: marker, 1: id, 2: label, index } of text.matchAll(/@office\(([a-f0-9]{32}\.(?:docx|xlsx|pptx|odt|ods|odp)),([A-Za-z0-9+/=]+)\)/g)) {
    try {
      files.push({ id: id!, name: decodeAttachmentLabel(label!), office: true, from: index, to: index + marker.length })
    } catch { /* A malformed attachment stays plain text. */ }
  }
  return files
}

export function removeInlineOfficeFile(text: string, id: string): string {
  const file = inlineOfficeFileSpans(text).find((entry) => entry.id === id)
  return file ? text.slice(0, file.from) + text.slice(file.to) : text
}

export function officeFileURLs(sessionId: string, id: string, name: string) {
  const base = `/api/sessions/${encodeURIComponent(sessionId)}/office/${encodeURIComponent(id)}`
  return { preview: base + '/text', download: base + '?name=' + encodeURIComponent(name) }
}
