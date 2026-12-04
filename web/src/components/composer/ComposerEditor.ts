import { baseKeymap } from 'prosemirror-commands'
import { closeHistory, history, redo, undo } from 'prosemirror-history'
import { keymap } from 'prosemirror-keymap'
import { Fragment, Schema, Slice, type Node } from 'prosemirror-model'
import { EditorState, Plugin, TextSelection, type Command } from 'prosemirror-state'
import { EditorView } from 'prosemirror-view'
import { gitReferenceLabel, gitReferenceSpans, type GitReferenceSnapshot } from '../../lib/git-references'
import { inlineImageSpans } from '../../lib/inline-attachments'
import { inlineTextFileSpans } from '../../lib/inline-text-files'
import { inlineOfficeFileSpans } from '../../lib/inline-office-files'
import { workspaceFileSpans } from '../../lib/workspace-files'
import 'prosemirror-view/style/prosemirror.css'

const schema = new Schema({
  nodes: {
    doc: { content: 'line' },
    line: { content: 'inline*', parseDOM: [{ tag: 'p' }], toDOM: () => ['p', 0] },
    text: { group: 'inline' },
    break: { group: 'inline', inline: true, leafText: () => '\n', parseDOM: [{ tag: 'br' }], toDOM: () => ['br'] },
    reference: {
      group: 'inline', inline: true, selectable: false,
      attrs: { kind: {}, id: {}, source: {}, label: {} },
      leafText: (node) => node.attrs.source as string,
      toDOM: (node) => ['button', {
        type: 'button', class: 'composer-chip', 'data-reference': node.attrs.id,
        'data-reference-kind': node.attrs.kind, contenteditable: 'false',
      }, node.attrs.label as string],
    },
  },
})

type ReferenceKind = 'git' | 'file' | 'image' | 'local-text' | 'office'

export interface ComposerReference {
  kind: ReferenceKind
  id: string
  label: string
  from: number
  to: number
}

export function composerReferences(text: string, git: GitReferenceSnapshot[] | undefined, files: boolean, images: boolean): ComposerReference[] {
  const entries: ComposerReference[] = files ? workspaceFileSpans(text).map(({ path, from, to }) => ({
    kind: 'file', id: path, label: path, from, to,
  })) : []
  if (images) {
    for (const { id, name, from, to } of inlineImageSpans(text)) {
      entries.push({ kind: 'image', id, label: name, from, to })
    }
    if (text.includes('@text(')) {
      for (const { id, name, from, to } of inlineTextFileSpans(text)) {
        entries.push({ kind: 'local-text', id, label: name, from, to })
      }
    }
    if (text.includes('@office(')) {
      for (const { id, name, from, to } of inlineOfficeFileSpans(text)) {
        entries.push({ kind: 'office', id, label: name, from, to })
      }
    }
  }
  const byURL = new Map(git?.map((item) => [item.url, item]))
  for (const { url, from, to } of byURL.size ? gitReferenceSpans(text) : []) {
    const item = byURL.get(url)
    if (item && !entries.some((entry) => entry.from < to && from < entry.to)) {
      entries.push({ kind: 'git', id: url, label: gitReferenceLabel(item) + (item.diff ? ' · diff' : ''), from, to })
    }
  }
  return entries.sort((a, b) => a.from - b.from)
}

function inline(text: string, items: ComposerReference[] = []): Fragment {
  const nodes: Node[] = []
  const addText = (value: string) => {
    const lines = value.split('\n')
    for (const [i, line] of lines.entries()) {
      if (i) nodes.push(schema.nodes.break!.create())
      if (line) nodes.push(schema.text(line))
    }
  }
  let previous = 0
  for (const { kind, id, label, from, to } of items) {
    addText(text.slice(previous, from))
    nodes.push(schema.nodes.reference!.create({ kind, id, source: text.slice(from, to), label }))
    previous = to
  }
  addText(text.slice(previous))
  return Fragment.fromArray(nodes)
}

function documentWith(text: string, items: ComposerReference[]) {
  return schema.nodes.doc!.create(null, schema.nodes.line!.create(null, inline(text, items)))
}

function contentText(content: Fragment, end = content.size): string {
  return content.textBetween(0, end, '', plainNode)
}

function plainNode(node: Node) {
  return node.text ?? node.type.spec.leafText?.(node) ?? ''
}

// Keep each chip's source parseable when typing next to it. A required
// separator is inserted in the same undo step as the surrounding edit.
const preserveReferenceBoundaries = new Plugin({
  appendTransaction(transactions, _before, state) {
    if (!transactions.some((transaction) => transaction.docChanged)) return null
    const content = state.doc.firstChild!.content
    const spaces = new Set<number>()
    content.forEach((node, offset, index) => {
      if (node.type !== schema.nodes.reference || (node.attrs.kind !== 'file' && node.attrs.kind !== 'git')) return
      const source = plainNode(node)
      const before = content.maybeChild(index - 1)
      const after = content.maybeChild(index + 1)
      const left = before ? plainNode(before).slice(-1) : ''
      const right = after ? plainNode(after) : ''
      const spans = node.attrs.kind === 'file' ? workspaceFileSpans : gitReferenceSpans
      if (left && !spans(left + source).some(({ from }) => from === left.length)) spaces.add(offset + 1)
      if (right && !spans(source + right).some(({ to }) => to === source.length)) spaces.add(offset + 2)
    })
    if (!spaces.size) return null
    const tr = state.tr
    for (const pos of [...spaces].sort((a, b) => b - a)) tr.insertText(' ', pos)
    return tr
  },
})

// The rest of the composer uses UTF-16 offsets in the plain draft. In the
// editor a line break or a reference takes one position.
function editorPosition(content: Fragment, offset: number) {
  let position = 1
  let remaining = offset
  for (let i = 0; i < content.childCount && remaining > 0; i++) {
    const node = content.child(i)
    if (node.isText && remaining < node.nodeSize) return position + remaining
    remaining -= plainNode(node).length
    position += node.nodeSize
  }
  return position
}

const historyCommand = (command: Command): Command => (state, dispatch, view) =>
  command(state, dispatch && ((tr) => dispatch(tr.setMeta('restoreReferences', command === undo))), view)

const lineBreak: Command = (state, dispatch) => {
  dispatch?.(state.tr.replaceSelectionWith(schema.nodes.break!.create()).scrollIntoView())
  return true
}

function deleteReference(backward: boolean): Command {
  return (state, dispatch) => {
    if (!state.selection.empty) return false
    const at = state.selection.$from
    const adjacent = backward ? at.nodeBefore : at.nodeAfter
    if (adjacent?.type !== schema.nodes.reference) return false
    const from = backward ? at.pos - 1 : at.pos
    dispatch?.(closeHistory(state.tr.delete(from, from + 1)).scrollIntoView())
    return true
  }
}

interface Events {
  change: (text: string, from: number, changed: boolean, restoreReferences: boolean) => void
  keyDown: (event: KeyboardEvent, from: number, to: number) => void
  preview: (kind: ReferenceKind, id: string) => void
  blur: () => void
  compositionEnd: () => void
}

function chipButton(event: Event) {
  return event.target instanceof Element ? event.target.closest<HTMLElement>('button[data-reference]') : null
}

export function createComposerEditor(host: HTMLElement, text: string, items: ComposerReference[], events: Events): EditorView {
  const undoReference = historyCommand(undo)
  const redoReference = historyCommand(redo)
  let view: EditorView
  view = new EditorView(host, {
    state: EditorState.create({
      doc: documentWith(text, items),
      plugins: [history(), preserveReferenceBoundaries, keymap({
        'Mod-z': undoReference, 'Shift-Mod-z': redoReference, 'Mod-y': redoReference,
        Enter: lineBreak, 'Shift-Enter': lineBreak, 'Alt-Enter': lineBreak,
        Backspace: deleteReference(true), Delete: deleteReference(false),
      }), keymap(baseKeymap)],
    }),
    dispatchTransaction(tr) {
      view.updateState(view.state.apply(tr))
      if (tr.getMeta('syncDraft')) return
      const content = view.state.doc.firstChild!.content
      events.change(contentText(content), editorSelection(view).from, tr.docChanged, !!tr.getMeta('restoreReferences'))
    },
    handleKeyDown(view, event) {
      const { from, to } = editorSelection(view)
      events.keyDown(event, from, to)
      return event.defaultPrevented
    },
    handleDOMEvents: {
      keydown(_view, event) {
        return !!chipButton(event) && (event.key === ' ' || event.key === 'Enter')
      },
      mousedown(_view, event) {
        if (!chipButton(event)) return false
        event.preventDefault()
        return true
      },
      click(_view, event) {
        const chip = chipButton(event)
        const id = chip?.dataset.reference
        if (!id) return false
        const kind = chip.dataset.referenceKind
        if (kind !== 'file' && kind !== 'git' && kind !== 'image' && kind !== 'local-text' && kind !== 'office') return false
        events.preview(kind, id)
        event.preventDefault()
        return true
      },
      blur() {
        events.blur()
        return false
      },
      compositionend() {
        events.compositionEnd()
        return false
      },
      beforeinput(view, event) {
        const command = event.inputType === 'historyUndo' ? undoReference : event.inputType === 'historyRedo' ? redoReference : null
        if (!command) return false
        event.preventDefault()
        command(view.state, view.dispatch, view)
        return true
      },
    },
    handlePaste(view, event) {
      const data = event.clipboardData
      if (!data || data.files.length) return false
      const text = data.getData('text/plain')
      if (!text) return true
      view.dispatch(closeHistory(view.state.tr.replaceSelection(
        new Slice(inline(text.replace(/\r\n?/g, '\n')), 0, 0),
      )).scrollIntoView())
      return true
    },
    clipboardTextSerializer: (slice) => slice.content.textBetween(0, slice.content.size, '', (node) =>
      node.attrs.kind === 'local-text' ? '[' + String(node.attrs.label) + ']' : plainNode(node)),
  })
  return view
}

export function editorSelection(view: EditorView) {
  const { from, to } = view.state.selection
  const content = view.state.doc.firstChild!.content
  return { from: contentText(content, from - 1).length, to: contentText(content, to - 1).length }
}

export function selectEditor(view: EditorView, from: number, to: number) {
  const { doc } = view.state
  const content = doc.firstChild!.content
  view.dispatch(view.state.tr.setSelection(TextSelection.create(doc, editorPosition(content, from), editorPosition(content, to))))
}

// Replace the changed range so the editor retains undo history for edits
// elsewhere. Converting an asynchronously resolved URL is presentation only.
export function syncComposerEditor(view: EditorView, text: string, items: ComposerReference[]) {
  if (view.composing) return
  const previous = view.state.doc.firstChild!.content
  const next = inline(text, items)
  const start = previous.findDiffStart(next)
  if (start === null) return
  const end = previous.findDiffEnd(next)!
  const overlap = start - Math.min(end.a, end.b)
  const extend = Math.max(0, overlap)
  const currentText = contentText(previous)
  const selection = editorSelection(view)
  const tr = view.state.tr.replaceWith(start + 1, end.a + extend + 1, next.cut(start, end.b + extend))
    .setMeta('syncDraft', true)
  if (currentText === text) {
    const content = tr.doc.firstChild!.content
    tr.setSelection(TextSelection.create(tr.doc, editorPosition(content, selection.from), editorPosition(content, selection.to)))
    tr.setMeta('addToHistory', false)
  } else {
    closeHistory(tr)
  }
  view.dispatch(tr)
}
