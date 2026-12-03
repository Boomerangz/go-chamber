import { inlineTextFileMarker, inlineTextFileSpans, type InlineTextFile } from './inline-text-files'
import { inlineOfficeFileMarker, inlineOfficeFileSpans, type InlineOfficeFile } from './inline-office-files'

export interface InlineImage {
  id: string
  name: string
}

export type InlineAttachment = InlineImage | InlineTextFile | InlineOfficeFile

interface Selection {
  from: number
  to: number
}

export function inlineImageMarker({ id, name }: InlineImage): string {
  return `@image(${id},${JSON.stringify(name)})`
}

export function inlineImageSpans(text: string): (InlineImage & Selection)[] {
  const entries: (InlineImage & Selection)[] = []
  for (const { 0: marker, 1: id, 2: label, index } of text.matchAll(/@image\(([0-9a-f]{32}\.(?:png|jpg|gif|webp)),("(?:[^"\\\r\n]|\\.)*")\)/g)) {
    try {
      const name = JSON.parse(label!) as string
      entries.push({ id: id!, name, from: index, to: index + marker.length })
    } catch { /* A malformed image marker is plain text. */ }
  }
  return entries
}

export function insertInlineAttachments(text: string, attachments: InlineAttachment[], { from, to }: Selection) {
  const before = text.slice(0, from)
  const after = text.slice(to)
  const markers = attachments.map((entry) => 'text' in entry ? inlineTextFileMarker(entry)
    : 'office' in entry ? inlineOfficeFileMarker(entry) : inlineImageMarker(entry))
  const head = before + (before && !/\s$/.test(before) ? ' ' : '') + markers.join(' ')
  const gap = after && !/^\s/.test(after) ? ' ' : ''
  return { text: head + gap + after, caret: head.length + (gap || after.startsWith(' ') ? 1 : 0) }
}

// Track the requested position while a batch uploads. If an edit overlaps
// the selection, place the images after the edit instead of replacing it.
export function mapDraftSelection(previous: string, next: string, { from, to }: Selection): Selection {
  if (previous === next) return { from, to }
  let start = 0
  let end = previous.length
  let nextEnd = next.length
  while (start < end && start < nextEnd && previous[start] === next[start]) start++
  while (end > start && nextEnd > start && previous[end - 1] === next[nextEnd - 1]) {
    end--
    nextEnd--
  }
  if (start < to && end > from) return { from: nextEnd, to: nextEnd }
  const map = (offset: number) => offset < start ? offset : nextEnd + Math.max(0, offset - end)
  return { from: map(from), to: map(to) }
}

export function removeInlineImage(text: string, id: string): string {
  let result = ''
  let from = 0
  for (const image of inlineImageSpans(text)) {
    if (image.id !== id) continue
    result += text.slice(from, image.from)
    from = image.to
  }
  return result + text.slice(from)
}

export function inlineAttachmentNames(text: string): string {
  let result = ''
  let from = 0
  const entries = [...inlineImageSpans(text), ...inlineTextFileSpans(text), ...inlineOfficeFileSpans(text)].sort((a, b) => a.from - b.from)
  for (const entry of entries) {
    result += text.slice(from, entry.from) + '[' + entry.name + ']'
    from = entry.to
  }
  return result + text.slice(from)
}
