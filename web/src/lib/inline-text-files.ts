export interface InlineTextFile {
  id: string
  name: string
  text: string
}

const MAX_TEXT_BYTES = 32 * 1024
const MAX_FILENAME_BYTES = 1024
const encoder = new TextEncoder()
const decoder = new TextDecoder('utf-8', { fatal: true, ignoreBOM: true })

function encode(text: string) {
  return btoa(String.fromCharCode(...encoder.encode(text)))
}

function decode(data: string, maxBytes: number) {
  if (data.length > 4 * Math.ceil(maxBytes / 3)) throw new Error('File exceeds the attachment size limit.')
  const bytes = Uint8Array.from(atob(data), (char) => char.charCodeAt(0))
  if (bytes.length > maxBytes) throw new Error('File exceeds the attachment size limit.')
  return decoder.decode(bytes)
}

export function inlineTextFileMarker({ id, name, text }: InlineTextFile) {
  return `@text(${id},${encode(name)}.${encode(text)})`
}

export function encodeAttachmentLabel(name: string) { return encode(name) }
export function decodeAttachmentLabel(label: string) { return decode(label, MAX_FILENAME_BYTES).trim() || 'Local file' }

export function inlineTextFileSpans(text: string) {
  const files: { id: string; name: string; encoded: string; from: number; to: number }[] = []
  for (const { 0: marker, 1: id, 2: label, 3: encoded, index } of text.matchAll(/@text\(([a-f0-9]{32}),([A-Za-z0-9+/=]+)\.([A-Za-z0-9+/=]*)\)/g)) {
    try {
      const name = decodeAttachmentLabel(label!)
      files.push({ id: id!, name, encoded: encoded!, from: index, to: index + marker.length })
    } catch { /* Ignore invalid marker labels. */ }
  }
  return files
}

export function previewInlineTextFile(encoded: string) {
  try {
    return decode(encoded, MAX_TEXT_BYTES)
  } catch {
    return undefined
  }
}

export async function readInlineTextFile(file: Pick<File, 'size' | 'name' | 'arrayBuffer'>): Promise<InlineTextFile> {
  if (file.size > MAX_TEXT_BYTES) throw new Error('Text files must be at most 32 KiB.')
  const name = file.name || 'Local file'
  if (encoder.encode(name).length > MAX_FILENAME_BYTES) throw new Error('The file name is too long.')
  let text: string
  try {
    const bytes = new Uint8Array(await file.arrayBuffer())
    if (bytes.includes(0)) throw new Error('Unexpected NUL byte')
    text = decoder.decode(bytes)
  } catch {
    throw new Error('The attachment must be a UTF-8 text file.')
  }
  return makeInlineTextFile(name, text)
}

export function makeInlineTextFile(name: string, text: string): InlineTextFile {
  const id = Array.from(crypto.getRandomValues(new Uint8Array(16)), (byte) => byte.toString(16).padStart(2, '0')).join('')
  return { id, name, text }
}

export function removeInlineTextFile(text: string, id: string) {
  const file = inlineTextFileSpans(text).find((entry) => entry.id === id)
  return file ? text.slice(0, file.from) + text.slice(file.to) : text
}

export function tooManyLocalTextFiles(files: { id: string; encoded: string }[]) {
  const unique = [...new Map(files.map(({ id, encoded }) => [id, encoded])).values()]
  const bytes = unique.reduce((total, encoded) => total + Math.floor(encoded.length * 3 / 4) - (encoded.endsWith('==') ? 2 : encoded.endsWith('=') ? 1 : 0), 0)
  return unique.length > 8 || bytes > 64 * 1024
}
