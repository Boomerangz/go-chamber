import { useEffect, useMemo, useState, type CSSProperties, type ReactNode } from 'react'
import type { ThemedToken } from 'shiki/core'
import { MessageSquarePlus } from 'lucide-react'
import { parseDiff, SIGNS, type DiffLine } from '../../lib/diff'
import { langOf } from '../../lib/files'
import { diffBody } from './diffBody'
import { icon } from '../icon'
import type { DiffCommentLine } from './DiffCommentDialog'

// React renders each line separately, so long diffs expand on request.
const DIFF_LINE_LIMIT = 2000
const count = (n: number) => n.toLocaleString('en-US')

function CommentLine({ line, onComment }: { line: DiffLine; onComment: (line: DiffCommentLine) => void }) {
  const old = line.kind === 'del'
  const number = old ? line.old : line.new
  if (!number) return <span className="diff-comment-gutter" aria-hidden="true" />
  const label = `Comment on ${old ? 'deleted ' : line.kind === 'add' ? 'added ' : ''}line ${number}`
  return <button type="button" className="diff-comment-gutter" aria-label={label} title={label}
    onClick={() => onComment({ number, side: old ? 'old' : 'new', excerpt: SIGNS[line.kind] + line.text })}>
    <MessageSquarePlus {...icon(14)} />
  </button>
}

// BinaryLine stands in for a diff git can't print.
export function BinaryLine({ onView }: { onView?: () => void }) {
  return (
    <p className="diff-none">
      <span>binary file</span>
      {onView && (
        <>
          {' · '}
          <button type="button" className="act-link diff-view-link" onClick={onView}>
            View
          </button>
        </>
      )}
    </p>
  )
}

// useTokens colours the code of a diff's lines in the file's language once
// its grammar loads; until then (or for an unknown language) lines stay ink.
function useTokens(lines: DiffLine[], lang: string | undefined): (ThemedToken[] | undefined)[] | undefined {
  const code = useMemo(() => lines.filter((l) => l.kind !== 'meta' && l.kind !== 'hunk').map((l) => l.text).join('\n'), [lines])
  const [result, setResult] = useState<{ code: string; tokens: ThemedToken[][] }>()
  useEffect(() => {
    if (!lang || !code) return
    let live = true
    import('../../lib/highlight')
      .then(({ tokenize }) => tokenize(code, lang))
      .then((t) => live && t && setResult({ code, tokens: t }))
      // Syntax highlighting is optional; fall back to plain text on load failure.
      .catch(() => {})
    return () => {
      live = false
    }
  }, [code, lang])
  return useMemo(() => {
    if (result?.code !== code) return undefined
    let i = 0
    return lines.map((l) => (l.kind === 'meta' || l.kind === 'hunk' ? undefined : result.tokens[i++]))
  }, [lines, result, code])
}

// DiffView renders a unified diff with old and new line numbers and a sign
// column, the first DIFF_LINE_LIMIT lines until asked for all.
export function DiffView({ diff, path = '', wrap = false, onView, onComment }: {
  diff: string
  path?: string
  wrap?: boolean
  onView?: () => void
  onComment?: (line: DiffCommentLine) => void
}) {
  const [all, setAll] = useState(false)
  const body = useMemo(() => diffBody(parseDiff(diff)), [diff])
  const lines = body.lines
  const shown = useMemo(() => (all ? lines : lines.slice(0, DIFF_LINE_LIMIT)), [all, lines])
  const tokens = useTokens(shown, langOf(path))
  if (body.binary) return <BinaryLine onView={onView} />
  const note = body.note && <p className="diff-note">{body.note}</p>
  if (lines.length === 0) return note || <p className="diff-none">No textual difference</p>
  const widest = shown.reduce((n, l) => Math.max(n, l.old ?? 0, l.new ?? 0), 0)
  const style = { '--ln': `${Math.max(2, String(widest).length)}ch` } as CSSProperties
  return (
    <>
      {note}
      <pre className="diff-view" data-wrap={wrap || undefined} style={style}>
        {shown.map((line, i) => (
          <div key={i} className={`diff-${line.kind === 'meta' ? 'meta' : line.kind === 'hunk' ? 'hunk' : line.kind}`}>
            {line.kind === 'meta' || line.kind === 'hunk' ? (
              <span className="diff-code diff-wide">{line.text}</span>
            ) : (
              <>
                {onComment && <CommentLine line={line} onComment={onComment} />}
                <span className="diff-ln" aria-hidden="true">{line.old ?? ''}</span>
                <span className="diff-ln" aria-hidden="true">{line.new ?? ''}</span>
                <span className="diff-sign">{SIGNS[line.kind]}</span>
                <span className="diff-code">{colour(line.text, tokens?.[i])}</span>
              </>
            )}
          </div>
        ))}
      </pre>
      {shown.length < lines.length && (
        <p className="diff-more">
          <span>{`showing ${count(shown.length)} of ${count(lines.length)} lines`}</span>
          {' · '}
          <button type="button" className="act-link" onClick={() => setAll(true)}>
            show all {count(lines.length)} lines
          </button>
        </p>
      )}
    </>
  )
}

function colour(text: string, tokens: ThemedToken[] | undefined): ReactNode {
  if (!tokens) return text
  return tokens.map((t, j) => (
    <span key={j} style={t.htmlStyle as CSSProperties}>
      {t.content}
    </span>
  ))
}
