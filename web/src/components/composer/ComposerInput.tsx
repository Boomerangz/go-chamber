import { useCallback, useEffect, useId, useImperativeHandle, useLayoutEffect, useMemo, useRef, useState, type Ref } from 'react'
import type { EditorView } from 'prosemirror-view'
import { completeSessions, type AgentKind } from '../../lib/api'
import { applyCompletion, completeFiles, filterCommands, findToken, listCommands, type Token } from '../../lib/complete'
import { failedTo } from '../../lib/failed'
import { fileKind } from '../../lib/files'
import type { GitReferenceSnapshot } from '../../lib/git-references'
import { workspaceFileMarker } from '../../lib/workspace-files'
import { describeError } from '../../stores/notices'
import { composerReferences, createComposerEditor, editorSelection, selectEditor, syncComposerEditor } from './ComposerEditor'
import './ComposerInput.css'

interface Option {
  key: string
  label: string
  detail?: string
  insert: string
  dir: boolean
}

interface Props {
  sessionId?: string
  agent?: AgentKind
  value: string
  onChange: (text: string, restoreReferences?: boolean) => void
  onSubmit: () => void
  // onEscape gets Escape when no popup took it (the chat stops a turn with it).
  onEscape?: () => void
  // history is what the owner sent in this session, oldest first: ArrowUp
  // walks back through it, ArrowDown forward and then to the draft.
  history?: string[]
  placeholder: string
  // enterSends: Enter sends and Shift+Enter breaks the line. Off on touch
  // screens, where Enter is the keyboard's newline and Send is a tap away.
  // ⌘↵ / Ctrl+↵ sends either way.
  enterSends?: boolean
  inputRef?: Ref<ComposerHandle>
  attachments?: {
    scope: string; git: GitReferenceSnapshot[]; files: boolean; images: boolean
    previewGit: (url: string) => void; previewFile: (path: string) => void; previewImage: (id: string) => void
    previewLocalFile: (id: string) => void
    previewOfficeFile: (id: string) => void
    addWorkspaceImage: (path: string, selection: { from: number; to: number }) => void
  }
}

export interface ComposerHandle {
  element: HTMLElement | null
  selectionStart: number
  selectionEnd: number
  focus: (options?: FocusOptions) => void
  setSelectionRange: (from: number, to: number) => void
  selectAfterChange: (selection: { from: number; to: number }, focus: boolean) => void
  rememberBeforeAttachment: (text: string, from: number, to: number) => void
}

// Walk is a trip through the sent messages: which one shows, and the draft
// to come back to. Editing the shown message ends the trip.
interface Walk {
  index: number
  draft: string
  shown: string
}

// Browsers without field-sizing (Firefox) get the box grown by script.
const sizesItself = () => typeof CSS !== 'undefined' && !!CSS.supports?.('field-sizing', 'content')

// ComposerInput is the message box with a completion popup: "@" for files
// in the session folder, "/" (and "$" for Codex) for the agent's commands.
export default function ComposerInput({ sessionId, agent, value, onChange, onSubmit, onEscape, history, placeholder, enterSends = true, inputRef, attachments }: Props) {
  const ref = useRef<HTMLTextAreaElement>(null)
  const host = useRef<HTMLDivElement>(null)
  const editor = useRef<EditorView>(null)
  const transfer = useRef<{ from: number; to: number } | null>(null)
  const afterChange = useRef<{ from: number; to: number; focus: boolean } | null>(null)
  const firstEdit = useRef<{ text: string; from: number; to: number } | null>(null)
  const [richScope, setRichScope] = useState<string>()
  const scope = attachments?.scope
  const items = composerReferences(value, attachments?.git, !!attachments?.files, !!attachments?.images)
  if (scope !== richScope && (items.length || richScope)) setRichScope(items.length ? scope : undefined)
  const rich = !!scope && (scope === richScope || items.length > 0)
  const inputElement = () => editor.current?.dom ?? ref.current
  const selection = () => editor.current ? editorSelection(editor.current) : {
    from: ref.current?.selectionStart ?? 0, to: ref.current?.selectionEnd ?? 0,
  }
  const setSelectionRange = (from: number, to: number) => {
    if (editor.current) selectEditor(editor.current, from, to)
    else ref.current?.setSelectionRange(from, to)
  }
  const rememberBeforeAttachment = (text: string, from: number, to: number) => {
    if (!editor.current) firstEdit.current = { text, from, to }
  }
  const focus = (options?: FocusOptions) => {
    if (editor.current) editor.current.focus()
    else ref.current?.focus(options)
  }
  useImperativeHandle(inputRef, () => ({
    get element() { return inputElement() },
    get selectionStart() { return selection().from },
    get selectionEnd() { return selection().to },
    focus,
    setSelectionRange,
    selectAfterChange: (selection, keepFocus) => { afterChange.current = { ...selection, focus: keepFocus } },
    rememberBeforeAttachment,
  }), [])
  const attachTextarea = useCallback((element: HTMLTextAreaElement | null) => {
    ref.current = element
    if (!element) return
    return () => {
      if (element === document.activeElement) transfer.current = { from: element.selectionStart, to: element.selectionEnd }
      ref.current = null
    }
  }, [])
  const listId = useId()
  const [tracked, setToken] = useState<Token | null>(null)
  const [result, setResult] = useState<{ key: string; options: Option[]; failed?: string }>({ key: '', options: [] })
  const [active, setActive] = useState(0)
  const caret = useRef<number | null>(null)
  // A cleared composer (after send) has nothing to complete.
  const token = value ? tracked : null
  const key = token ? `${token.kind}:${token.query}` : ''
  // Show suggestions fetched for the text under the caret right now; while
  // the next lookup runs, the last ones of the same kind stay, dimmed, so the
  // list doesn't blink with every key.
  const answered = !!token && result.key === key
  const stale = !!token && !answered && result.failed === undefined && result.key.startsWith(`${token.kind}:`) && result.options.length > 0
  const options = answered || stale ? result.options : []
  const open = options.length > 0
  // A lookup on its way, one that found nothing, or one that failed says so
  // in place of the list.
  const note = !token || open
    ? null
    : !answered
      ? 'searching…'
      : result.failed !== undefined
        ? failedTo(`list ${token.kind === 'file' ? 'files' : 'commands'}`, result.failed)
        : 'no matches'
  const [walk, setWalk] = useState<Walk | null>(null)
  const sent = useMemo(() => (history ?? []).filter((t) => t), [history])
  // A walk lasts while its message shows unedited.
  const walking = walk && walk.shown === value ? walk : null

  const track = (text: string, from: number) => setToken(sessionId ? findToken(text, from, agent) : null)

  const kind = token?.kind
  const query = token?.query
  useEffect(() => {
    if (!kind || !sessionId) return
    let cancelled = false
    const load = (): Promise<Option[]> =>
      kind === 'file'
        ? Promise.all([
            completeFiles(sessionId, query ?? ''),
            // Session autocomplete is optional; still show file completions if it fails.
            completeSessions(sessionId, query ?? '').catch(() => []),
          ]).then(([files, sessions]) => [
            ...files.map((f) => ({ key: f.path, label: f.path, insert: '@' + f.path, dir: !!f.dir })),
            ...sessions.map((s) => ({
              key: 'session:' + s.id,
              label: '@' + s.title,
              detail: s.cwd,
              insert: s.mention,
              dir: false,
            })),
          ])
        : listCommands(sessionId).then((cmds) =>
            filterCommands(cmds, query ?? '').map((c) => ({
              key: c.name,
              label: c.insert + (c.argumentHint ? ' ' + c.argumentHint : ''),
              detail: c.description,
              insert: c.insert,
              dir: false,
            })),
          )
    // Files are looked up as the user types; debounce the server round trip.
    const timer = setTimeout(
      () =>
        load().then(
          (next) => {
            if (cancelled) return
            setResult({ key: `${kind}:${query}`, options: next })
            setActive(0)
          },
          (err: unknown) => !cancelled && setResult({ key: `${kind}:${query}`, options: [], failed: describeError(err) }),
        ),
      kind === 'file' ? 80 : 0,
    )
    return () => {
      cancelled = true
      clearTimeout(timer)
    }
  }, [kind, query, sessionId])

  useLayoutEffect(() => {
    const el = ref.current
    if (!el || sizesItself()) return
    if (!value) {
      el.style.height = ''
      return
    }
    el.style.height = 'auto'
    el.style.height = `${el.scrollHeight}px`
  }, [value])

  const accept = (o: Option) => {
    if (!token || !answered) return
    const attach = !!attachments?.files && token.kind === 'file' && !o.dir
    if (attach && fileKind(o.label) === 'image') {
      setToken(null)
      attachments.addWorkspaceImage(o.label, { from: token.start, to: token.end })
      return
    }
    if (attach) {
      const { from, to } = selection()
      rememberBeforeAttachment(value, from, to)
    }
    const next = applyCompletion(value, token, attach ? workspaceFileMarker(o.label) : o.insert, o.dir)
    caret.current = next.caret
    if (!o.dir) setToken(null)
    onChange(next.text)
  }

  const onKeyDown = (e: KeyboardEvent, from: number, to: number) => {
    // The IME owns navigation and commit keys, even with suggestions open.
    if (e.isComposing || e.keyCode === 229) return
    if (open) {
      switch (e.key) {
        case 'ArrowDown':
          e.preventDefault()
          setActive((i) => (i + 1) % options.length)
          return
        case 'ArrowUp':
          e.preventDefault()
          setActive((i) => (i - 1 + options.length) % options.length)
          return
        case 'Tab':
        case 'Enter':
          if (e.metaKey || e.ctrlKey || e.shiftKey) break
          e.preventDefault()
          accept(options[active])
          return
        case 'Escape':
          e.preventDefault()
          setToken(null)
          return
      }
    }
    if (e.key === 'Escape' && note) {
      e.preventDefault()
      setToken(null)
      return
    }
    if (e.key === 'Enter' && !e.shiftKey && !e.altKey) {
      const modified = e.metaKey || e.ctrlKey
      if (modified || enterSends) {
        e.preventDefault()
        // Suggestions still on their way: Enter waits for them, not sends.
        if (!modified && note === 'searching…') return
        onSubmit()
        return
      }
    }
    if (e.key === 'Escape' && onEscape) {
      onEscape()
      return
    }
    if ((e.key === 'ArrowUp' || e.key === 'ArrowDown') && !e.shiftKey && !e.altKey && !e.metaKey && !e.ctrlKey) walkHistory(e, from, to)
  }

  // walkHistory is the shell's history: ArrowUp at the start of the box (or
  // on the first line of a recalled message) goes back, ArrowDown on the last
  // line goes forward and finally back to the draft.
  const walkHistory = (e: KeyboardEvent, from: number, to: number) => {
    const show = (index: number, draft: string) => {
      const text = sent[index]!
      setWalk({ index, draft, shown: text })
      caret.current = text.length
      onChange(text)
    }
    if (e.key === 'ArrowUp') {
      const firstLine = walking ? !value.slice(0, from).includes('\n') : from === 0 && to === 0
      if (!firstLine || !sent.length) return
      e.preventDefault()
      const index = (walking ? walking.index : sent.length) - 1
      if (index >= 0) show(index, walking ? walking.draft : value)
      return
    }
    if (!walking || value.slice(to).includes('\n')) return
    e.preventDefault()
    if (walking.index + 1 < sent.length) {
      show(walking.index + 1, walking.draft)
      return
    }
    setWalk(null)
    caret.current = walking.draft.length
    onChange(walking.draft)
  }

  const optionId = (i: number) => `${listId}-${i}`
  const editorProps = useRef({ value, items, onChange, onKeyDown, attachments, track })
  useLayoutEffect(() => { editorProps.current = { value, items, onChange, onKeyDown, attachments, track } })
  useLayoutEffect(() => {
    if (!rich || !host.current) return
    let composed: ReturnType<typeof setTimeout> | undefined
    const props = editorProps.current
    const initial = firstEdit.current
    firstEdit.current = null
    const view = createComposerEditor(host.current, initial?.text ?? props.value, initial ? [] : props.items, {
      keyDown: (event, from, to) => editorProps.current.onKeyDown(event, from, to),
      change: (text, from, changed, restore) => {
        if (changed) editorProps.current.onChange(text, restore)
        if (view.hasFocus()) editorProps.current.track(text, from)
      },
      preview: (kind, id) => {
        const current = editorProps.current.attachments
        if (kind === 'file') current?.previewFile(id)
        else if (kind === 'image') current?.previewImage(id)
        else if (kind === 'local-text') current?.previewLocalFile(id)
        else if (kind === 'office') current?.previewOfficeFile(id)
        else current?.previewGit(id)
      },
      blur: () => setToken(null),
      compositionEnd: () => {
        clearTimeout(composed)
        composed = setTimeout(() => {
          syncComposerEditor(view, editorProps.current.value, editorProps.current.items)
        }, 25)
      },
    })
    editor.current = view
    if (initial) {
      selectEditor(view, initial.from, initial.to)
      syncComposerEditor(view, props.value, props.items)
    }
    return () => {
      clearTimeout(composed)
      if (view.hasFocus()) transfer.current = editorSelection(view)
      editor.current = null
      view.destroy()
    }
  }, [rich, scope])
  const inputAttributes = {
    'aria-label': 'Message', role: 'combobox', 'aria-autocomplete': 'list' as const, 'aria-expanded': open,
    'aria-controls': open ? listId : undefined, 'aria-activedescendant': open ? optionId(active) : undefined,
  }
  useLayoutEffect(() => {
    const view = editor.current
    if (view) {
      syncComposerEditor(view, value, items)
      view.setProps({ attributes: {
        ...Object.fromEntries(Object.entries(inputAttributes).filter(([, attr]) => attr !== undefined).map(([name, attr]) => [name, String(attr)])),
        class: 'composer-editor', 'aria-placeholder': placeholder,
        'data-placeholder': placeholder, 'data-empty': String(!value),
      } })
    }
    const previous = transfer.current
    if (previous) {
      transfer.current = null
      inputElement()?.focus({ preventScroll: true })
      setSelectionRange(previous.from, previous.to)
    }
    const pending = afterChange.current
    if (pending) {
      afterChange.current = null
      if (pending.focus) focus({ preventScroll: true })
      setSelectionRange(pending.from, pending.to)
    }
    const next = caret.current
    if (next !== null) {
      setSelectionRange(next, next)
      caret.current = null
      track(value, next)
    }
  })
  return (
    <div className="composer-input">
      {open && (
        <ul
          className={stale ? 'completions stale' : 'completions'}
          role="listbox"
          id={listId}
          aria-label={kind === 'file' ? 'Files' : 'Commands'}
          aria-busy={stale || undefined}
        >
          {options.map((o, i) => (
            <li
              key={o.key}
              id={optionId(i)}
              role="option"
              aria-disabled={stale || undefined}
              aria-selected={i === active}
              className={i === active ? 'active' : undefined}
              onMouseDown={(e) => e.preventDefault()}
              onMouseEnter={() => setActive(i)}
              onClick={() => accept(o)}
            >
              <span className="completion-label">{o.label}</span>
              {o.detail && <span className="completion-detail">{o.detail}</span>}
            </li>
          ))}
        </ul>
      )}
      {note && (
        <div className={`completions completions-note${answered ? '' : ' searching'}`} role="status">
          {note}
        </div>
      )}
      {rich ? <div className="composer-editor-host" ref={host} /> : <textarea
        ref={attachTextarea}
        {...inputAttributes}
        value={value}
        rows={1}
        onChange={(e) => {
          onChange(e.target.value)
          track(e.target.value, e.target.selectionStart)
        }}
        onSelect={(e) => track(e.currentTarget.value, e.currentTarget.selectionStart)}
        onBlur={() => setToken(null)}
        onKeyDown={(e) => onKeyDown(e.nativeEvent, e.currentTarget.selectionStart, e.currentTarget.selectionEnd)}
        placeholder={placeholder}
      />}
    </div>
  )
}
