// An explicit attachment uses a JSON-quoted path so whitespace and quotes
// in a filename round-trip through the draft and the Native runtime.
export function workspaceFileMarker(path: string): string {
  return '@' + JSON.stringify(path)
}

export function workspaceFileSpans(text: string): { path: string; from: number; to: number }[] {
  const spans: { path: string; from: number; to: number }[] = []
  for (const { 0: marker, index } of text.matchAll(/@"(?:[^"\\\r\n]|\\.)*"/g)) {
    if (index > 0 && !/[ \t\r\n([{]/.test(text[index - 1]!)) continue
    try {
      const path = JSON.parse(marker.slice(1)) as string
      if (path) spans.push({ path, from: index, to: index + marker.length })
    } catch { /* Leave malformed markers in plain text. */ }
  }
  return spans
}

export function insertWorkspaceFile(text: string, path: string, from: number, to: number) {
  const before = text.slice(0, from)
  const after = text.slice(to)
  const head = before + (before && !/[ \t\r\n([{]$/.test(before) ? ' ' : '') + workspaceFileMarker(path)
  const tail = after.startsWith(' ') ? after : ' ' + after
  return { text: head + tail, caret: head.length + 1 }
}
