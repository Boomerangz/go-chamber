import { supportsImages } from '../../lib/models'
import { modelCatalogKey } from '../../stores/session'
import { useCapabilities } from '../../lib/clis'
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { AnimatePresence, motion, useReducedMotion, type TargetAndTransition } from 'motion/react'
import { ArrowDown, ArrowUp, Square, X } from 'lucide-react'
import ComposerInput, { type ComposerHandle } from '../composer/ComposerInput'
import Attachments from '../composer/Attachments'
import GitReferenceCards from '../composer/GitReferenceCards'
import GitReferencePicker from '../composer/GitReferencePicker'
import WorkspaceFilePicker from '../composer/WorkspaceFilePicker'
import { FileViewer } from '../markdown/FileLink'
import { useAttachments } from '../composer/useAttachments'
import { useGitReferenceDiffs } from '../composer/useGitReferenceDiffs'
import { useGitReferences } from '../composer/useGitReferences'
import InterruptedBanner from './InterruptedBanner'
import FolderGone from './FolderGone'
import CLIMissing from './CLIMissing'
import WorktreeGone from './WorktreeGone'
import ChatHeader, { SessionRunControls } from './ChatHeader'
import NativeHandoffDialog from './NativeHandoffDialog'
import NativeMessageQueue from './NativeMessageQueue'
import { useNativeMessageQueue } from './useNativeMessageQueue'
import NativeReviewExchange from './NativeReviewExchange'
import NativeReviewDialog from '../changes/NativeReviewDialog'
import { GoalDraftField, GoalStrip, GoalTarget } from './NativeGoal'
import { NativeJobsStrip } from './NativeJobsStrip'
import { NativeTeamPanel } from './NativeTeamPanel'
import { ProjectRulesBanner } from './ProjectRulesBanner'
import { AgentPagesPanel } from './AgentPagesPanel'
import { NativeTodo } from './NativeTodo'
import { loadDefaultGoalBudget, loadGoalDraft, parseGoalBudget, saveGoalDraft } from './goalDraft'
import LiveStrip from './LiveStrip'
import UnmergedNote from './UnmergedNote'
import RequestCard from '../requests/RequestCard'
import { lastInput } from '../requests/modality'
import Keys from '../ui/Keys'
import PathText from '../ui/PathText'
import { LoadFailed, Skeleton } from '../ui/Loading'
import { icon } from '../icon'
import { Row } from './Transcript'
import { openMultiRun, openProjectKnowledge } from '../shell/overlay'
import { isMac, matches, useMedia } from './useMedia'
import { useAnnouncement } from './useAnnouncement'
import { useStickToBottom } from './useStickToBottom'
import { useOlderHistory } from './useOlderHistory'
import { useReadingPlace } from './useReadingPlace'
import { useTypingMark } from './useTypingMark'
import { SENT_HOLD_MS, useLiveDropped } from './useLiveDropped'
import { beginAgentView, endAgentView, recordAgentCommit } from '../../lib/diagnostics'
import { fileKind, SessionFiles, SessionFolder } from '../../lib/files'
import { queueMessage, saveProjectMessageNote, type AgentKind, type Item, type QueuedMessage, type RequestAnswerInput, type Session,
  type SessionRequest, type SessionStatus, type TurnResult } from '../../lib/api'
import { browsedTo } from '../../lib/browse'
import { forgetCommands } from '../../lib/complete'
import { basename, displayStatus } from '../../lib/format'
import {
  findGitReferences, gitReferenceDiffBytes, insertGitReferences, MAX_GIT_REFERENCE_DIFF_BYTES, MAX_GIT_REFERENCES,
  messageWithGitReferences, removeGitReference, splitGitReferences, type GitReferenceSnapshot,
} from '../../lib/git-references'
import { enter } from '../../lib/motion'
import { useJustFinished } from '../../lib/finished'
import { useNow } from '../../lib/now'
import { owesAnswer, shownStatus } from '../../lib/status'
import { usePending } from '../../lib/pending'
import { useCLIs } from '../../lib/clis'
import { useUnseen } from '../../lib/seen'
import { itemTree, prune, showsItem, shownFrom, withoutAnsweredQuestions } from '../../lib/tree'
import { groupTools, lastItemId } from '../../lib/group'
import { turnNumbers, turnOutline } from '../../lib/turns'
import TurnOutline from './TurnOutline'
import { appendDraft, loadDraft, refreshDraft, saveDraft, useDrafts, useDraftText } from '../../stores/drafts'
import { enqueue, inFlight as sending, recoverUnsent, registerDispatch, unrecorded, useOutbox, type Outgoing } from '../../stores/outbox'
import { useSessionStore } from '../../stores/session'
import { actionLabel } from '../../stores/attention'
import { insertWorkspaceFile } from '../../lib/workspace-files'
import { inlineAttachmentNames, inlineImageSpans, insertInlineAttachments, mapDraftSelection, removeInlineImage, type InlineAttachment } from '../../lib/inline-attachments'
import { inlineTextFileSpans, previewInlineTextFile, removeInlineTextFile, tooManyLocalTextFiles } from '../../lib/inline-text-files'
import { inlineOfficeFileSpans, removeInlineOfficeFile } from '../../lib/inline-office-files'
import { useLayoutStore } from '../../stores/layout'
import { fail, notify, useNotices } from '../../stores/notices'
import { failedTo } from '../../lib/failed'
import './Chat.css'

// An accepted message makes the chat behave as running until the turn shows
// up; if it never does, give up after this long.
const STARTING_MS = 8000
// Past this many lines the composer says how long the message is.
const LONG_DRAFT_LINES = 20

const NO_PENDING: Outgoing[] = []
const ACTION_KINDS = new Set(['command', 'tool_call', 'file_change', 'subagent'])

// A turn mark tells one turn state apart from the next: the status, and the
// result object a finished turn replaces.
interface TurnMark {
  status: SessionStatus
  result?: TurnResult
}

function currentMark(): TurnMark {
  const s = useSessionStore.getState()
  const session = s.sessions.find((x) => x.id === s.activeId)
  return { status: displayStatus(s.chat, session), result: s.chat.result }
}

const sameMark = (a: TurnMark, b: TurnMark) => a.status === b.status && a.result === b.result

export default function Chat() {
  const chat = useSessionStore((s) => s.chat)
  const history = useSessionStore((s) => s.history)
  const historyReason = useSessionStore((s) => s.historyError?.reason)
  const olderBefore = useSessionStore((s) => s.olderBefore)
  const olderLoading = useSessionStore((s) => s.olderLoading)
  const olderError = useSessionStore((s) => s.olderError)
  const loadOlder = useSessionStore((s) => s.loadOlder)
  const messageFocus = useSessionStore((s) => s.messageFocus)
  const session = useSessionStore((s) => s.sessions.find((x) => x.id === s.activeId))
  const activeId = useSessionStore((s) => s.activeId)
  const pane = useSessionStore((s) => s.pane)
  const sessionsStatus = useSessionStore((s) => s.sessionsStatus)
  const dropped = useLiveDropped()
  const send = useSessionStore((s) => s.send)
  const steer = useSessionStore((s) => s.steer)
  const interrupt = useSessionStore((s) => s.interrupt)
  const respond = useSessionStore((s) => s.respond)
  const stopTask = useSessionStore((s) => s.stopTask)
  const continueSession = useSessionStore((s) => s.continueSession)
  const setAutoContinue = useSessionStore((s) => s.setAutoContinue)
  const forkSession = useSessionStore((s) => s.forkSession)
  const sessionId = session?.id
  const saveNote = useCallback(async (item: Item) => {
    try {
      const { folder, note } = await saveProjectMessageNote(item.sessionId, item.id)
      openProjectKnowledge(folder, note.id)
    } catch (err) {
      fail('Could not save the message as a note', err)
    }
  }, [])
  const [handoff, setHandoff] = useState<Item | null>(null)
  const [reviewCommand, setReviewCommand] = useState<{ sessionId: string; draft: string } | null>(null)
  const [reviewState, setReviewState] = useState<{ sessionId: string; running: boolean }>()
  const onReviewRunningChange = useCallback((id: string, running: boolean) => {
    setReviewState((current) => current?.sessionId === id && current.running === running ? current : { sessionId: id, running })
  }, [])
  const serverQueue = useNativeMessageQueue(session?.agent === 'native' ? session.id : undefined)
  const queueMode = (reviewState?.sessionId === sessionId && !!reviewState?.running) || serverQueue.messages.length > 0
  const [goalDraft, setGoalDraft] = useState<string | null>(() => {
    const id = useSessionStore.getState().activeId
    return id ? loadGoalDraft(id) : null
  })
  const canStartGoal = session?.agent === 'native' && !session.parentId && !session.archivedAt && !session.goal
  const goalArmed = canStartGoal && goalDraft !== null
  const goalBudget = goalArmed ? parseGoalBudget(goalDraft) : undefined
  const changeGoalDraft = (draft: string | null) => {
    if (sessionId) saveGoalDraft(sessionId, draft)
    setGoalDraft(draft)
  }
  const rawDraft = useDraftText(activeId)
  const { text, references: savedReferences } = useMemo(() => splitGitReferences(rawDraft), [rawDraft])
  const nativeImages = session?.agent === 'native'
  const imageCards = useMemo(() => nativeImages ? inlineImageSpans(text) : [], [nativeImages, text])
  const localTextCards = useMemo(() => nativeImages && text.includes('@text(') ? inlineTextFileSpans(text) : [], [nativeImages, text])
  const officeCards = useMemo(() => nativeImages && text.includes('@office(') ? inlineOfficeFileSpans(text) : [], [nativeImages, text])
  const oversizedLocalText = tooManyLocalTextFiles(localTextCards)
  const referenceSession = session?.agent === 'native' && !session.archivedAt && !session.folderGone &&
    !session.worktree?.removed && !goalArmed && !text.trimStart().startsWith('/') ? sessionId : undefined
  const references = useGitReferences(referenceSession, text, savedReferences)
  const referenceDiffs = useGitReferenceDiffs(referenceSession, text)
  const diffBytes = useMemo(() => gitReferenceDiffBytes(savedReferences), [savedReferences])
  const oversizedDiffs = !!referenceSession && diffBytes > MAX_GIT_REFERENCE_DIFF_BYTES
  const waitingReferences = references.loading || referenceDiffs.loading
  const [draftRevision, setDraftRevision] = useState(0)
  const [gitPreview, setGitPreview] = useState<string>()
  const [filePreview, setFilePreview] = useState<string>()
  const [imagePreview, setImagePreview] = useState<string>()
  const [localFilePreview, setLocalFilePreview] = useState<string>()
  const [officeFilePreview, setOfficeFilePreview] = useState<string>()
  const previewedImage = imageCards.find((image) => image.id === imagePreview)
  if (imagePreview && !previewedImage) setImagePreview(undefined)
  const previewedText = localTextCards.find((file) => file.id === localFilePreview)
  if (localFilePreview && !previewedText) setLocalFilePreview(undefined)
  const localSnapshot = previewedText && previewInlineTextFile(previewedText.encoded)
  const previewedOffice = officeCards.find((file) => file.id === officeFilePreview)
  if (officeFilePreview && !previewedOffice) setOfficeFilePreview(undefined)
  const removedDiffs = useRef(new Map<string, GitReferenceSnapshot>())
  const [referencePicker, setReferencePicker] = useState<{ kind: 'git' | 'file'; session: string; draft: string; from: number; to: number }>()
  if (referencePicker && referencePicker.session !== referenceSession) setReferencePicker(undefined)
  const pickingReference = referencePicker?.session === referenceSession ? referencePicker : undefined
  const previewed = references.items.find((item) => item.url === gitPreview)
  if (gitPreview && !previewed) setGitPreview(undefined)
  const showReferences = references.errors.length > 0 || references.loading || references.extra > 0 || oversizedDiffs
  // A message a reload caught on its way is back in the draft.
  useLayoutEffect(() => {
    removedDiffs.current.clear()
    if (!activeId) return
    refreshDraft(activeId)
    recoverUnsent(activeId)
  }, [activeId])
  const setText = useCallback(
    (next: string, restoreReferences?: boolean) => {
      if (activeId) {
        const pinned = splitGitReferences(loadDraft(activeId)).references.filter((item) => item.diff)
        if (pinned.length || removedDiffs.current.size) {
          const present = new Set(findGitReferences(next))
          for (const item of pinned) {
            if (!present.has(item.url)) removedDiffs.current.set(item.url, item)
          }
          for (const url of present) {
            const removed = removedDiffs.current.get(url)
            if (restoreReferences && removed) pinned.push(removed)
            removedDiffs.current.delete(url)
          }
          while (removedDiffs.current.size > MAX_GIT_REFERENCES) removedDiffs.current.delete(removedDiffs.current.keys().next().value!)
        }
        saveDraft(activeId, messageWithGitReferences(next, pinned))
      }
    },
    [activeId],
  )
  const openReferencePicker = (kind: 'git' | 'file') => {
    if (!referenceSession) return
    setReferencePicker({ kind, session: referenceSession, draft: text, from: input.current?.selectionStart ?? text.length,
      to: input.current?.selectionEnd ?? text.length })
  }
  const finishReferencePicker = (selection: { urls: string[] } | { path: string } | undefined = undefined) => {
    setReferencePicker(undefined)
    if (!pickingReference) return
    const { session, draft, from, to } = pickingReference
    const current = splitGitReferences(loadDraft(session)).text
    const start = current === draft ? from : current.length
    const end = current === draft ? to : current.length
    let next: { text: string; caret: number } | undefined
    if (selection && 'path' in selection) {
      if (fileKind(selection.path) === 'image') void attachments.addWorkspaceImage(selection.path, { from: start, to: end })
      else {
        input.current?.rememberBeforeAttachment(current, start, end)
        next = insertWorkspaceFile(current, selection.path, start, end)
      }
    } else if (selection) {
      next = insertGitReferences(current, selection.urls, start, end)
    }
    if (next) setText(next.text)
    requestAnimationFrame(() => {
      if (useSessionStore.getState().activeId !== session) return
      input.current?.focus({ preventScroll: true })
      if (next) input.current?.setSelectionRange(next.caret, next.caret)
    })
  }
  const retainedLinks = pickingReference ? findGitReferences(
    `${pickingReference.draft.slice(0, pickingReference.from)} ${pickingReference.draft.slice(pickingReference.to)}`,
  ) : []
  const status = displayStatus(chat, session)
  const failedTurn = !!(chat.lastTurnFailed ?? session?.lastTurnFailed) && (status === 'idle' || status === 'detached')
  const finished = useJustFinished(status, failedTurn)
  // The header shows what the sessions list shows: a waiting request first;
  // a failed turn doesn't flash "done", it says it failed until the next turn.
  const shown = shownStatus({
    status, started: !!session?.nativeId, waiting: Object.keys(chat.requests).length, failed: failedTurn, finished,
    owed: !!session && owesAnswer({ status, interruption: session.interruption }),
  })
  const running = status === 'running'
  const reduced = useReducedMotion() ?? false
  const compactWorkflows = useMedia('(max-height: 700px)')
  const narrow = useMedia('(max-width: 720px)')
  // On a touch screen Enter is the keyboard's newline; Send is a tap away.
  const touch = useMedia('(pointer: coarse)')
  const hooks = useLayoutStore((s) => s.hooks)
  const nodes = useMemo(
    () => withoutAnsweredQuestions(prune(itemTree(chat.order, chat.items), (item) => showsItem(item, hooks, session?.agent === 'native'))),
    [chat.order, chat.items, hooks, session?.agent],
  )
  const turns = useMemo(() => turnNumbers(nodes), [nodes])
  const outline = useMemo(() => turnOutline(nodes), [nodes])
  const askAnother = useCallback(() => {
    if (sessionId && session?.cwd) openMultiRun(session.cwd, sessionId)
  }, [sessionId, session?.cwd])
  const canAskAnother = session?.agent === 'native' && !session.parentId && !session.archivedAt &&
    !session.worktree?.removed && !session.folderGone && !running && history === 'ready' &&
    turns.size <= 1 && (turns.size === 1 || olderBefore !== null)
  // What the "latest" button counts: replies and requests, not tool lines.
  const news = useMemo(() => {
    const keys = chat.order.filter((id) => {
      const item = chat.items[id]
      return item?.kind === 'assistant_message' && !item.parentItemId && !chat.historicalItems?.has(id)
    })
    for (const id of Object.keys(chat.requests)) keys.push(`request:${id}`)
    return keys
  }, [chat.order, chat.items, chat.requests, chat.historicalItems])
  const [scrollRef, stick] = useStickToBottom(chat, news)
  const moreHistory = useOlderHistory(scrollRef, stick.unpin, { before: history === 'ready' ? olderBefore : null, loading: olderLoading, error: olderError, load: loadOlder }, chat)
  // A phone shows one pane at a time: the chat is looked at only in front.
  const inFront = !narrow || pane === 'chat'
  const firstNew = useUnseen({
    sessionId, session, shown: inFront, order: chat.order, items: chat.items, ready: history === 'ready', pinned: stick.pinned, isPinned: stick.isPinned,
  })
  const unseen = useMemo(() => shownFrom(chat.order, nodes, firstNew), [chat.order, nodes, firstNew])
  const lastItem = chat.order.length ? chat.items[chat.order[chat.order.length - 1]!] : undefined
  const streaming = lastItem?.status === 'streaming'
  // Words on their way speak for themselves; a running tool or subagent
  // shows none, so the tail still says the turn is working.
  const wording = streaming && lastItem?.kind === 'assistant_message'
  // What the agent is doing now: its latest tool, command or subagent at work.
  // Skip repeating it in the working tail when that exact running item is
  // already the final visible line directly above the tail.
  const activeAction = useMemo(() => {
    for (let i = chat.order.length - 1; i >= 0; i--) {
      const item = chat.items[chat.order[i]!]
      if (item && ACTION_KINDS.has(item.kind) && (item.status === 'pending' || item.status === 'streaming')) return item
    }
    return undefined
  }, [chat.order, chat.items])
  // The owner's messages, oldest first: ArrowUp walks back through them.
  const sent = useMemo(() => {
    const texts: string[] = []
    for (const { item } of nodes) {
      if (item.kind === 'user_message' && !item.parentItemId) texts.push(splitGitReferences(item.text ?? '').text)
    }
    return texts
  }, [nodes])

  // A message shows as on its way from submit until the agent records that
  // very message (the session's outbox keeps it across a session switch).
  const outbox = useOutbox((s) => (sessionId ? s.pending[sessionId] : undefined) ?? NO_PENDING)
  const pendingSends = useMemo(() => unrecorded(outbox, chat), [outbox, chat])

  // Between an accepted message and the turn showing up the chat already
  // behaves as running, so a quick second message steers.
  const [starting, setStarting] = useState<TurnMark | null>(null)
  const mark: TurnMark = { status, result: chat.result }
  if (starting && !sameMark(starting, mark)) setStarting(null)
  useEffect(() => {
    if (!starting) return
    const timer = setTimeout(() => setStarting(null), STARTING_MS)
    return () => clearTimeout(timer)
  }, [starting])
  const busy = running || starting !== null
  const pendingSend = outbox.some((out) => out.state !== 'sent')
  const queueMessageNow = !goalArmed && (queueMode || (imageCards.length > 0 && (busy || pendingSend)))
  const caps = useCapabilities(session?.agent ?? 'claude')
  const steerBlocked = !queueMessageNow && (busy || pendingSend) && !caps.steer
  const models = useSessionStore((s) => session ? s.models?.[modelCatalogKey(session.agent, session.agent === 'opencode' ? session.cwd : undefined)] : undefined)
  const canAttach = caps.images && supportsImages(session?.agent ?? 'claude', models, session?.model ?? '')
  const attachmentsLocked = (busy && !nativeImages && !queueMessageNow) || !canAttach
  const attachments = useAttachments(sessionId, attachmentsLocked, nativeImages ? prepareAttachmentPlacement : undefined, !!referenceSession)
  const draftImageIDs = nativeImages ? [...new Set([...imageCards.map(({ id }) => id), ...attachments.ids])] : attachments.ids
  const imageModelBlocked = nativeImages && draftImageIDs.length > 0 && !canAttach
  const uploadBlocking = attachments.uploading && (nativeImages || !attachmentsLocked)
  // When this turn started, for the working clock: now for a turn sent from
  // here, else when the session last started one (a turn already running
  // when the page opened keeps its clock across a reload).
  const [turnStart, setTurnStart] = useState<number | null>(null)
  // A turn this view sent starts now, whatever the session list says yet.
  const sentHere = useRef(false)
  const activeAt = session?.activeAt
  useEffect(() => {
    const now = Date.now()
    const at = activeAt ? Date.parse(activeAt) : NaN
    const start = starting === null && !sentHere.current && at <= now ? at : now
    // eslint-disable-next-line react/set-state-in-effect
    setTurnStart(busy ? start : null)
    // eslint-disable-next-line react-hooks/exhaustive-deps -- read when the turn shows up
  }, [busy])

  // Commands and skills may have changed during the turn; ask again next time.
  useEffect(() => {
    if (sessionId && status === 'idle') forgetCommands(sessionId)
  }, [sessionId, status])

  // Rows of the loaded history appear at once; later ones animate in.
  const [listed, setListed] = useState<{ id?: string; at: number }>()
  const listedFor = listed?.id
  // After the commit on purpose: rows mounted with the history must not animate.
  // eslint-disable-next-line react/set-state-in-effect
  useEffect(() => { if (history === 'ready') setListed({ id: sessionId, at: Date.now() }) }, [sessionId, history])
  // A request arrives when it opened after the session was listed here; the
  // inbox may load an older one a moment after the history.
  // (Before the route names the session, sessionId and listedFor are both
  // undefined: that is not "listed".)
  const arrivedNow = (r: SessionRequest) =>
    !!listed && listed.id === sessionId && !!sessionId && (!r.openedAt || Date.parse(r.openedAt) >= listed.at)
  useLayoutEffect(() => {
    if (!sessionId) return
    beginAgentView(sessionId)
    return () => endAgentView(sessionId)
  }, [sessionId])
  useLayoutEffect(() => { recordAgentCommit(sessionId) }, [chat, sessionId])

  // Back in a session read halfway, the owner is where they left it.
  const restored = useReadingPlace(sessionId, scrollRef, stick, chat.order.length > 0, history === 'ready')
  // Opening a session with news lands on the "new since you left" mark.
  const landed = useRef(false)
  useLayoutEffect(() => {
    if (landed.current || history !== 'ready' || chat.order.length === 0) return
    landed.current = true
    if (!unseen || restored.current) return
    const markEl = scrollRef.current?.querySelector('.unseen-mark')
    if (!markEl) return
    stick.unpin()
    markEl.scrollIntoView?.({ block: 'start' })
    // A chat too short to scroll is all in view: read, and nothing below.
    stick.recheck()
  }, [history, chat.order.length, unseen, stick, scrollRef, restored])

  useLayoutEffect(() => {
    if (messageFocus?.sessionId !== sessionId || !messageFocus || pane !== 'chat' || history === 'loading') return
    const row = scrollRef.current?.querySelector<HTMLElement>(`[data-row="${CSS.escape(messageFocus.itemId)}"]`)
    if (row) {
      stick.unpin()
      row.tabIndex = -1
      row.focus({ preventScroll: true })
      row.scrollIntoView?.({ block: 'center' })
    } else if (history === 'ready' && olderBefore !== null && !olderError) {
      if (!olderLoading) void loadOlder()
      return
    } else {
      notify({ kind: 'error', text: olderError || 'Could not find the source message.', sessionId })
    }
    useSessionStore.setState({ messageFocus: undefined })
  }, [messageFocus, sessionId, pane, history, chat.order, olderBefore, olderError, olderLoading, loadOlder, scrollRef, stick])

  const input = useRef<ComposerHandle>(null)
  const restorePreviewFocus = useCallback((opener: HTMLElement) => {
    if (input.current?.element === opener) input.current.focus({ preventScroll: true })
    else opener.focus({ preventScroll: true })
  }, [])
  useEffect(() => {
    // Stepping through the list with j/k only looks: the next j must step on.
    if (browsedTo(useSessionStore.getState().activeId ?? '')) return
    // A request card that took focus on arrival keeps it, so its keys answer.
    if (matches('(pointer: fine)') && !document.activeElement?.closest('.request, [data-row]:focus')) input.current?.focus()
  }, [])

  function prepareAttachmentPlacement(selection?: { from: number; to: number }) {
    if (!sessionId) return () => {}
    const id = sessionId
    let current = splitGitReferences(loadDraft(id)).text
    let position = selection ?? { from: input.current?.selectionStart ?? current.length, to: input.current?.selectionEnd ?? current.length }
    const unsubscribe = useDrafts.subscribe((next, previous) => {
      if (next.texts[id] === previous.texts[id]) return
      const updated = splitGitReferences(loadDraft(id)).text
      position = mapDraftSelection(current, updated, position)
      current = updated
    })
    return (files: InlineAttachment[]) => {
      unsubscribe()
      if (!files.length) return
      const control = input.current
      const next = insertInlineAttachments(current, files, position)
      const focused = document.activeElement
      const editing = !!control?.element && focused === control.element
      const selection = { from: control?.selectionStart ?? position.from, to: control?.selectionEnd ?? position.to }
      const stayed = selection.from === position.from && selection.to === position.to
      const caret = !editing || stayed ? { from: next.caret, to: next.caret } : mapDraftSelection(current, next.text, selection)
      control?.rememberBeforeAttachment(current, position.from, position.to)
      const keepFocus = editing || focused === document.body || !!focused?.closest('.composer-attach-picker')
      if (useSessionStore.getState().activeId === id) control?.selectAfterChange(caret, keepFocus)
      setText(next.text)
    }
  }

  // Transcript hook-ups: runs of tool lines fold, a failed turn's message can
  // be sent again, a message of the owner's can be taken back to the composer.
  const rows = useMemo(() => groupTools(nodes, unseen), [nodes, unseen])
  const lastVisibleRow = rows.length ? rows[rows.length - 1] : undefined
  const actionAlreadyVisible = !!activeAction && !!lastVisibleRow && !lastVisibleRow.group && lastVisibleRow.item.id === activeAction.id
  const action = activeAction && !actionAlreadyVisible ? actionLabel(activeAction) : undefined
  const lastUser = useMemo(() => nodes.findLast(({ item }) => item.kind === 'user_message' && !item.parentItemId)?.item, [nodes])
  const lastReviewResponse = useMemo(() => {
    const latest = chat.order.findLast((id) => {
      const item = chat.items[id]
      return item && !item.parentItemId && (item.kind === 'user_message' || item.kind === 'assistant_message')
    })
    const item = latest && chat.items[latest]
    if (item && item.kind === 'assistant_message' && item.status === 'completed' && item.name !== 'review_handoff') return item.text?.trim()
    return undefined
  }, [chat.order, chat.items])
  const stickToEnd = stick.stick
  const retry = useCallback(async () => {
    const ok = lastUser ? await send(lastUser.text ?? '', lastUser.images ?? []) : false
    if (ok) stickToEnd()
    return ok
  }, [lastUser, send, stickToEnd])
  const editMessage = useCallback((message: string) => {
    if (activeId) appendDraft(activeId, message)
    input.current?.focus()
  }, [activeId])

  const editQueued = (message: QueuedMessage) => {
    if (!sessionId) return
    const { text: queuedText, references: queuedRefs } = splitGitReferences(message.text || '')
    const present = new Set(inlineImageSpans(queuedText).map((image) => image.id))
    const missing = [...new Set(message.images)].filter((id) => !present.has(id)).map((id) => ({ id, name: 'Queued image' }))
    const restored = missing.length ? insertInlineAttachments(queuedText, missing, { from: queuedText.length, to: queuedText.length }).text : queuedText
    if (restored) appendDraft(sessionId, messageWithGitReferences(restored, queuedRefs))
    input.current?.focus()
  }

  // Messages go out one at a time, in the order they were sent; one sent
  // while another is on its way waits its turn (never merged, never lost).
  // The session's outbox keeps them and sends each through dispatch.
  // Whether the next message steers: the turn runs, or one just sent starts it.
  const live = useRef(busy)
  useLayoutEffect(() => {
    live.current = busy
  })
  const inFlight = sending(outbox)

  const dispatch = async (out: Outgoing): Promise<boolean | 'queued'> => {
    const queued = () => {
      out.images.forEach(attachments.remove)
      serverQueue.refresh()
      return 'queued' as const
    }
    if (sessionId && (out.deferUntilIdle || (nativeImages && out.images.length > 0 && live.current && out.goalBudget === undefined))) {
      try {
        await queueMessage(sessionId, out.value, out.images)
        return queued()
      } catch (err) {
        fail("Couldn't queue the message", err, 'send')
        return false
      }
    }
    const steerIt = out.goalBudget === undefined && live.current
    if (sessionId) useOutbox.getState().mark(sessionId, out.key, steerIt)
    const before = currentMark()
    let deferred = false
    const onQueued = () => { deferred = true }
    let accepted: boolean
    if (out.goalBudget !== undefined) accepted = await send(out.value, out.images, out.goalBudget)
    else if (session?.agent === 'native') {
      accepted = steerIt ? await steer(out.value, onQueued) : await send(out.value, out.images, undefined, onQueued)
    } else {
      accepted = steerIt ? await steer(out.value) : await send(out.value, out.images)
    }
    if (!accepted) return false
    if (deferred) return queued()
    if (out.goalBudget !== undefined) changeGoalDraft(null)
    if (!steerIt) {
      out.images.forEach(attachments.remove)
      live.current = true
      const after = currentMark()
      // The turn may already have started (or even ended) meanwhile.
      if (sameMark(before, after) && after.status !== 'running') setStarting(after)
    }
    if (useSessionStore.getState().activeId === sessionId) {
      stick.stick()
      // On a touch screen the keyboard goes, so the reply has the screen.
      if (!matches('(pointer: coarse)') && !document.activeElement?.closest('.request')) input.current?.focus()
    }
    return true
  }

  const dispatchRef = useRef(dispatch)
  useLayoutEffect(() => {
    dispatchRef.current = dispatch
  })
  useEffect(() => (sessionId ? registerDispatch(sessionId, (out) => dispatchRef.current(out)) : undefined), [sessionId])

  const submit = () => {
    if (!sessionId || steerBlocked || waitingReferences || oversizedDiffs || oversizedLocalText || imageModelBlocked) return
    const plain = text.trim()
    const value = messageWithGitReferences(plain, references.items)
    if (!goalArmed && session?.agent === 'native' && !session.archivedAt && value === '/handoff-review') {
      setReviewCommand({ sessionId, draft: text })
      return
    }
    // Behind a message on its way, this one may well steer: text only.
    const textOnly = !queueMessageNow && (busy || pendingSend)
    const images = textOnly ? [] : draftImageIDs
    // A message sent mid-upload would go without the images still on their way.
    if ((!textOnly || nativeImages) && uploadBlocking) return
    if (goalArmed && (!value || textOnly || queueMode || goalBudget === undefined)) return
    if (!value && images.length === 0) return
    const shown = (nativeImages ? inlineAttachmentNames(plain) : plain) || (images.length === 1 ? '[1 image]' : `[${images.length} images]`)
    // The message shows once: on its way in the transcript, not also here.
    if (value) {
      setText('')
      removedDiffs.current.clear()
      setDraftRevision((revision) => revision + 1)
    }
    sentHere.current = true
    enqueue(sessionId, { value, raw: rawDraft, images, shown, after: lastUser?.id, goalBudget, deferUntilIdle: queueMessageNow })
    // The owner's own message is in view at once, even one that waits.
    stick.stick()
  }
  const submitting = inFlight !== null

  // Stop stays "Stopping…" from an accepted interrupt until the turn changes,
  // but not forever: with the agent quiet or the live socket down it lets go
  // and says the stop was sent.
  const [stopHeld, setStopHeld] = useState<TurnMark | null>(null)
  const [stopSent, setStopSent] = useState<TurnMark | null>(null)
  if (stopHeld && !sameMark(stopHeld, mark)) setStopHeld(null)
  if (stopSent && !sameMark(stopSent, mark)) setStopSent(null)
  if (stopHeld && sameMark(stopHeld, mark) && dropped) {
    setStopSent(stopHeld)
    setStopHeld(null)
  }
  useEffect(() => {
    if (!stopHeld) return
    const timer = setTimeout(() => {
      setStopSent(stopHeld)
      setStopHeld(null)
    }, SENT_HOLD_MS)
    return () => clearTimeout(timer)
  }, [stopHeld])
  const [stop, stopPending] = usePending(async () => {
    const before = currentMark()
    const ok = await interrupt()
    if (ok && sameMark(before, currentMark())) setStopHeld(before)
    return ok
  })
  const stopping = stopPending || stopHeld !== null
  const stopRef = useRef<(escape?: boolean) => void>(() => {})
  useEffect(() => {
    stopRef.current = (escape = false) => {
      if (busy && !stopping) void stop()
      // Nothing (more) to stop: Escape leaves the composer, so single-key
      // shortcuts (j/k, ?, r) answer again. A stop already on its way
      // counts as nothing more to stop.
      else if (!busy || escape) (document.activeElement as HTMLElement | null)?.blur()
    }
  })
  // ⌘. / Ctrl+. stops the turn from anywhere but a terminal.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== '.' || !(e.metaKey || e.ctrlKey) || e.altKey || e.shiftKey) return
      if (e.target instanceof Element && e.target.closest('.xterm')) return
      e.preventDefault()
      stopRef.current()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [])

  // Back in touch: a "not sent" from the outage is stale, what waited goes.
  const wasDropped = useRef(dropped)
  useEffect(() => {
    if (wasDropped.current && !dropped) useNotices.getState().dismissKey('send')
    wasDropped.current = dropped
  }, [dropped])

  const [fork, forking] = usePending((agent?: AgentKind) => agent ? forkSession(sessionId!, agent) : forkSession(sessionId!), { holdOnSuccess: true })
  // A session whose worktree folder is gone takes no more turns.
  const gone = session?.worktree?.removed ? session.worktree : undefined
  // Nor does one whose folder isn't there any more.
  const folderGone = !gone && Boolean(session?.folderGone)
  // Nor one whose agent CLI the server can't find (GET /api/agents).
  const noCLI = useCLIs((s) => s.clis.find((c) => c.agent === session?.agent && !c.found))
  const cliMissing = !gone && !folderGone ? noCLI : undefined

  // An answer that went through moves focus on: to the next request waiting,
  // or back to the composer, instead of dropping it on the page. One given
  // from the keyboard stays off the composer, so the next keys stay shortcuts.
  const answer = useCallback(
    async (sid: string, requestId: string, reply: RequestAnswerInput) => {
      const via = lastInput()
      const ok = await respond(sid, requestId, reply)
      if (ok) focusAfterAnswer(scrollRef.current, requestId, via === 'keyboard' ? scrollRef.current : input.current?.element ?? null)
      return ok
    },
    [respond, scrollRef],
  )

  // The sessions list has every session (subagents too); one it lacks once
  // loaded, with nothing in its transcript, doesn't exist (the server answers
  // an unknown session's events with an empty list).
  const notFound = !session && sessionsStatus === 'ready' && history !== 'loading' && chat.order.length === 0
  const announcement = useAnnouncement(chat, history, status)

  const empty = goalArmed ? !text.trim() || goalBudget === undefined || busy || queueMode : !text.trim() && (attachmentsLocked || draftImageIDs.length === 0)
  const sendAction = queueMessageNow ? 'Queue message' : goalArmed ? 'Start goal' : busy && caps.steer ? 'Steer' : 'Send'
  const sendLabel = uploadBlocking ? 'Uploading…' : submitting && queueMessageNow ? 'Queueing…'
    : inFlight === 'steer' ? 'Steering…' : inFlight === 'send' ? 'Sending…' : sendAction
  const sendBusy = submitting || uploadBlocking
  // On phones the composer has one action: stop an empty turn, or send the draft.
  const mobileStop = narrow && busy && empty && !sendBusy
  const mod = isMac() ? '⌘' : 'Ctrl+'
  const composerShown = !notFound && !gone && !folderGone && !cliMissing
  const placeholder = shown === 'waiting' ? 'Respond in the request above' : queueMessageNow ? 'Queue a follow-up…' : busy ? (caps.steer ? 'Steer the running turn…' : 'Wait for the turn to finish…') : 'Message the agent…'
  // A long message says how long it is; the box itself stops growing.
  const lines = text ? text.split('\n').length : 0
  const multiline = useMultiline(input, text)
  const section = useRef<HTMLElement>(null)
  useTypingMark(section)

  const stopControl = busy && (
    <button type="button" className="btn btn-danger stop" aria-busy={stopping}
      title={`Stop (Esc, ${mod}.)`} onClick={() => stopRef.current()}>
      <span className="btn-label">{stopping ? 'Stopping…' : 'Stop'}</span>
      <Square {...icon(12)} fill="currentColor" className="btn-glyph" />
    </button>
  )

  const goalStrip = !notFound && session?.agent === 'native' && session.goal && !session.parentId &&
    <GoalStrip compact={compactWorkflows} sessionId={session.id} goal={session.goal} busy={busy} archived={!!session.archivedAt || !!gone || !!folderGone} />
  const nativeStrips = !notFound && session?.agent === 'native' && (
    <>
      <NativeTodo todos={session.todos} />
      <ProjectRulesBanner sessionId={session.id} enabled={session.agent === 'native' && !session.chatWorkspace} />
      <NativeTeamPanel sessionId={session.id} revision={chat?.teamRevision} />
      {session.agent === 'native' && <AgentPagesPanel sessionId={session.id} revision={chat?.lastSeq} />}
      <NativeJobsStrip sessionId={session.id} jobs={session.jobs} />
    </>
  )
  return (
    <main className="chat panel" aria-label="Chat" ref={section}>
      <ChatHeader
        session={session}
        status={shown}
        unsettled={dropped}
        loading={!session && sessionsStatus === 'loading'}
        notFound={notFound}
        forking={forking}
        composerShown={composerShown}
        onFork={(agent) => void fork(agent)}
      />
      {session?.agent === 'native' && <div className="native-workflows">
        <NativeReviewExchange key={session.id} compact={compactWorkflows} sessionId={session.id} onRunningChange={onReviewRunningChange}
          response={history === 'ready' && !busy && !failedTurn && !chat.result?.stopped ? lastReviewResponse : undefined} />
        <NativeMessageQueue compact={compactWorkflows} sessionId={session.id}
          messages={serverQueue.messages} onEdit={editQueued} focusComposer={() => input.current?.focus()} refresh={serverQueue.refresh} />
        {compactWorkflows && goalStrip}
        {compactWorkflows && nativeStrips}
      </div>}
      <div className="sr-only chat-announce" role="status" aria-live="polite">
        <span key={announcement.n}>{announcement.text}</span>
      </div>
      {/* Focusable: a keyboard answer leaves focus here, where arrows scroll. */}
      <div className="scroll" ref={scrollRef} tabIndex={-1}>
        {!notFound && <TurnOutline entries={outline} scrollRef={scrollRef} reduced={reduced} />}
        {!notFound && history === 'ready' && olderBefore !== null && (
          <div className="older-history">
            {olderError ? <LoadFailed onRetry={moreHistory}>{failedTo('load older messages', olderError)}</LoadFailed> : (
              <button type="button" className="btn" disabled={olderLoading} onClick={moreHistory}>
                {olderLoading ? 'Loading older messages…' : 'Load older messages'}
              </button>
            )}
          </div>
        )}
        {notFound ? null : history === 'loading' && chat.order.length === 0 ? (
          <div className="chat-loading">
            <Skeleton rows={4} label="Loading transcript" />
          </div>
        ) : (
          <SessionFiles.Provider value={sessionId}>
            <SessionFolder.Provider value={session?.cwd}>
              <ol className="items" aria-label="Transcript" aria-busy={streaming}>
                {rows.map((node, i) => (
                  <Row
                    key={node.item.id}
                    node={node}
                    turn={turns.get(node.item.id)}
                    unseen={node.item.id === unseen}
                    reduced={reduced}
                    animateIn={listedFor === sessionId && !chat.historicalItems?.has(node.item.id)}
                    onStopTask={stopTask}
                    onRetry={i === rows.length - 1 && node.item.kind === 'error' && !busy ? retry : undefined}
                    onEdit={editMessage}
                    result={chat.turnResults?.[lastItemId(node)]}
                    onAskAnother={canAskAnother && i === rows.length - 1 ? askAnother : undefined}
                    onHandoff={session?.agent === 'native' ? setHandoff : undefined}
                    onSaveNote={session?.agent === 'native' && !session.chatWorkspace && (!session.folderGone || session.worktree) ? saveNote : undefined}
                  />
                ))}
                {pendingSends.map((p) => (
                  <li key={p.key} className="row row-user_message row-pending">
                    <div className="item user pending">
                      <div className="user-text">{p.shown}</div>
                      <span className="pending-label">
                        {p.state === 'sending' ? 'sending…' : p.state === 'queued' && dropped ? 'queued · waits for DSX' : p.state}
                      </span>
                    </div>
                  </li>
                ))}
              </ol>
            </SessionFolder.Provider>
          </SessionFiles.Provider>
        )}
        {notFound ? (
          <div className="chat-loading chat-missing">
            <p>No session lives at this address; it may have been removed.</p>
            <button type="button" className="btn" onClick={backToSessions}>
              Back to sessions
            </button>
          </div>
        ) : history === 'error' && (
          <div className="chat-loading">
            <LoadFailed onRetry={() => sessionId && void useSessionStore.getState().selectSession(sessionId)}>
              {failedTo('load the transcript', historyReason)}
            </LoadFailed>
          </div>
        )}
        {!notFound && !gone && !folderGone && history === 'ready' && chat.order.length === 0 && pendingSends.length === 0 && status !== 'interrupted' && !busy && (
          <div className="chat-hint">
            <p className="chat-hint-where">
              Send a message to start. The agent runs in <HintWhere session={session} />.
            </p>
            <p className="chat-hint-keys">
              {touch ? '@ file · / commands' : <><Keys keys="@" label="file" /> · <Keys keys="/" label="commands" /></>} · paste or {touch ? 'attach' : 'drop'} images
            </p>
          </div>
        )}
        {busy && (
          <WorkingTail
            since={turnStart}
            waiting={Object.keys(chat.requests).length > 0}
            streaming={wording}
            action={action}
            live={!dropped}
            reduced={reduced}
          />
        )}
        <AnimatePresence initial={false}>
          {Object.values(chat.requests).map((request, i, all) => (
            <RequestSlot key={request.id} id={request.id} arriving={arrivedNow(request)} reduced={reduced}>
              <RequestCard request={request} agent={session?.agent} onRespond={answer} position={{ index: i + 1, count: all.length }} />
            </RequestSlot>
          ))}
        </AnimatePresence>
        {!stick.pinned && (
          <div className="jump-latest">
            <button type="button" className="btn btn-xs" onClick={stick.stick}>
              latest <ArrowDown {...icon(12)} />
              {stick.unread > 0 && ` ${stick.unread}`}
            </button>
          </div>
        )}
      </div>
      {status === 'interrupted' && session && !gone && !folderGone && (
        <InterruptedBanner
          session={session}
          blocked={cliMissing ? 'The agent’s CLI is not installed' : undefined}
          onContinue={continueSession}
          onAutoContinue={(on) => setAutoContinue(session.id, on)}
        />
      )}
      <LiveStrip note={stopSent ? 'stop sent · waiting for the agent' : undefined} />
      {!notFound && session && !gone && <UnmergedNote session={session} />}
      {!notFound && session && gone && <WorktreeGone session={session} worktree={gone} />}
      {!notFound && session && folderGone && <FolderGone session={session} />}
      {!notFound && session && cliMissing && <CLIMissing cli={cliMissing} />}
      {!compactWorkflows && goalStrip}
      {!compactWorkflows && nativeStrips}
      {goalArmed && !gone && !folderGone && !cliMissing && <GoalDraftField budget={goalDraft} onChange={changeGoalDraft} />}
      {composerShown && (
      <div className="composer-slot">
      <form
        className={['composer', attachments.dragging && 'dragging', (multiline || showReferences) && 'multiline'].filter(Boolean).join(' ')}
        data-busy={busy || undefined}
        {...attachments.dropProps}
        onSubmit={(e) => {
          e.preventDefault()
          submit()
        }}
      >
        <ComposerInput
          inputRef={input}
          sessionId={sessionId}
          agent={session?.agent}
          value={text}
          onChange={setText}
          onSubmit={() => submit()}
          onEscape={() => {
            if (text) return
            // The agent waits for an answer: Escape goes to the request and
            // stops nothing (Stop and its own chord still do). Stopping here
            // would throw the turn away on the way to answering it.
            const slot = document.querySelector<HTMLElement>('.request-slot[data-request-id]')
            const card = slot?.querySelector<HTMLElement>('.option input, .request[tabindex]') ?? slot
            if (card) card.focus()
            else stopRef.current(true)
          }}
          history={sent}
          enterSends={!touch}
          placeholder={placeholder}
          attachments={sessionId && (referenceSession || nativeImages) ? { scope: `${sessionId}:${draftRevision}`, git: references.items,
            files: !!referenceSession, images: nativeImages,
            previewGit: (url) => setGitPreview((previous) => previous === url ? undefined : url),
            previewFile: setFilePreview, previewImage: setImagePreview, previewLocalFile: setLocalFilePreview, previewOfficeFile: setOfficeFilePreview,
            addWorkspaceImage: (path, selection) => { void attachments.addWorkspaceImage(path, selection) } } : undefined}
        />
        {imageModelBlocked && <p className="git-reference-status" role="alert">Choose a model that accepts images or remove the image cards.</p>}
        {oversizedLocalText && <p className="git-reference-status" role="alert">Attach up to eight local text files and 64 KiB total.</p>}
        {showReferences && <div className="git-reference-cards" role="group" aria-label="Git references in draft">
          {references.loading && <span className="git-reference-status" role="status">Reading Git references…</span>}
          {references.errors.map(({ url, message }) => <span key={url} className="git-reference-status" role="status" title={message}>
            Couldn’t read {url}. The link will be sent as text.
          </span>)}
          {references.extra > 0 && <span className="git-reference-status" role="status">Additional links will be sent as text.</span>}
          {oversizedDiffs && <span className="git-reference-status" role="alert">The attached diffs exceed 96 KiB. Remove a diff before sending.</span>}
        </div>}
        <div className="composer-bar">
          <div className="composer-controls">
            {(canAttach || referenceSession) && <Attachments state={attachments} locked={attachmentsLocked}
              images={canAttach} localFiles={!!referenceSession} onGitReference={referenceSession && !session?.chatWorkspace ? () => openReferencePicker('git') : undefined}
              onProjectFile={referenceSession ? () => openReferencePicker('file') : undefined} />}
            {canStartGoal && <GoalTarget armed={goalArmed} disabled={submitting || ((busy || queueMode) && !goalArmed)}
              onToggle={() => changeGoalDraft(goalArmed ? null : loadDefaultGoalBudget())} />}
            {!narrow && session && (
              <>
                {(canAttach || referenceSession || canStartGoal) && <span className="composer-sep" aria-hidden="true" />}
                <SessionRunControls session={session} />
              </>
            )}
          </div>
          <div className="composer-actions">
            {!narrow && !touch && (
              <span className="composer-hint" aria-hidden="true">
                {queueMessageNow ? '↵ queue' : busy ? (caps.steer ? '↵ steer' : 'wait or stop') : '↵ send'}
              </span>
            )}
            {lines > LONG_DRAFT_LINES && <span className="composer-note composer-lines">{lines} lines</span>}
            {!narrow && stopControl}
            {mobileStop ? stopControl : <button
              type="submit"
              className="btn btn-primary"
              aria-busy={sendBusy}
              disabled={steerBlocked || waitingReferences || oversizedDiffs || oversizedLocalText || imageModelBlocked || (empty && !sendBusy)}
              title={`${sendAction} (${touch ? `${mod}↵` : '↵'})`}
              aria-keyshortcuts={touch ? (isMac() ? 'Meta+Enter' : 'Control+Enter') : 'Enter'}
            >
              <span className="btn-label">{sendLabel}</span>
              <ArrowUp {...icon(18)} className="btn-glyph" />
            </button>}
          </div>
        </div>
      </form>
      </div>
      )}
      {previewed && <dialog className="settings git-draft-preview" aria-label="Git reference"
        ref={(node) => { if (node && !node.open) node.showModal() }}
        onClose={() => { setGitPreview(undefined); input.current?.focus({ preventScroll: true }) }}>
        <header className="shortcut-head">
          <h2>Git reference</h2>
          <button type="button" className="btn btn-ghost btn-icon" aria-label="Close preview"
            onClick={(event) => event.currentTarget.closest('dialog')?.close()}><X {...icon(16)} /></button>
        </header>
        <div className="settings-body"><GitReferenceCards items={[previewed]} diffs={referenceDiffs} initiallyOpen onRemove={(url) => {
          setText(removeGitReference(text, url))
          setGitPreview(undefined)
          requestAnimationFrame(() => input.current?.focus({ preventScroll: true }))
        }} /></div>
      </dialog>}
      {referenceSession && filePreview && <FileViewer sessionId={referenceSession} path={filePreview}
        restoreFocus={restorePreviewFocus} onClose={() => setFilePreview(undefined)} />}
      {sessionId && previewedImage && <FileViewer sessionId={sessionId} path={previewedImage.name} imageId={previewedImage.id}
        restoreFocus={restorePreviewFocus} onClose={() => setImagePreview(undefined)} onRemove={() => setText(removeInlineImage(text, previewedImage.id))} />}
      {sessionId && previewedText && localSnapshot !== undefined && <FileViewer sessionId={sessionId} path={previewedText.name} snapshot={localSnapshot}
        restoreFocus={restorePreviewFocus} onClose={() => setLocalFilePreview(undefined)} onRemove={() => setText(removeInlineTextFile(text, previewedText.id))} />}
      {sessionId && previewedOffice && <FileViewer sessionId={sessionId} path={previewedOffice.name} officeId={previewedOffice.id}
        restoreFocus={restorePreviewFocus} onClose={() => setOfficeFilePreview(undefined)} onRemove={() => setText(removeInlineOfficeFile(text, previewedOffice.id))} />}
      {session && pickingReference?.kind === 'git' && <GitReferencePicker key={session.id} cwd={session.worktree?.repo ?? session.cwd}
        alreadyLinked={retainedLinks} limit={Math.max(0, MAX_GIT_REFERENCES - retainedLinks.length)}
        onAttach={(urls) => finishReferencePicker({ urls })} onClose={() => finishReferencePicker()} />}
      {pickingReference?.kind === 'file' && <WorkspaceFilePicker sessionId={pickingReference.session}
        onAttach={(path) => finishReferencePicker({ path })} onClose={() => finishReferencePicker()} />}
      {handoff && session && <NativeHandoffDialog session={session} item={handoff} onClose={() => setHandoff(null)} />}
      {session && reviewCommand?.sessionId === session.id && <NativeReviewDialog session={session}
        scope={session.worktree ? '' : 'uncommitted'} viaHandoff onClose={() => setReviewCommand(null)}
        onStarted={() => {
          if (loadDraft(session.id) === reviewCommand.draft) saveDraft(session.id, '')
        }} />}
    </main>
  )
}

// HintWhere names the session folder in the first-message hint: a worktree
// as the header names it, its repository and branch, the folder on hover.
function HintWhere({ session }: { session: Session | undefined }) {
  const wt = session?.worktree
  if (!wt) return session?.cwd ? <PathText path={session.cwd} /> : <>the session folder</>
  return (
    <span title={wt.path}>
      {basename(wt.repo)} ⎇ {wt.branch.replace(/^chamber\//, '')}
    </span>
  )
}

// WorkingTail ends a running turn's transcript: the running mark and how
// long the turn has taken, or that it waits for the owner. While text streams
// the words speak for themselves and only the clock stays. Without the live
// socket the page can't know the turn still runs, so the clock stops.
function WorkingTail({ since, waiting, streaming, action, live, reduced }: { since: number | null; waiting: boolean; streaming: boolean; action?: string; live: boolean; reduced: boolean }) {
  const [mounted] = useState(() => Date.now())
  const now = useNow(live && !waiting ? 1000 : null)
  const start = since ?? mounted
  const clock = elapsed(Math.max(0, now - start))
  // Live updates paused (the strip above the composer says so): the clock
  // stops rather than run on for a turn the page can't see.
  const text = waiting ? 'waiting for you' : !live ? 'working · paused' : streaming ? clock : action ? `working · ${action} · ${clock}` : `working · ${clock}`
  const cls = ['working-tail', waiting && 'waiting', !live && !waiting && 'stale', streaming && !waiting && live && 'streaming']
  return (
    <motion.div
      className={cls.filter(Boolean).join(' ')}
      aria-hidden="true"
      initial={reduced ? { opacity: 0 } : { opacity: 0, y: 6 }}
      animate={{ opacity: 1, y: 0 }}
      transition={{ duration: reduced ? 0.12 : 0.22, ease: [0.16, 1, 0.3, 1] }}
    >
      <span className="working-pulse" aria-hidden="true">
        <i />
        <i />
        <i />
      </span>
      <span className="working-text">{text}</span>
    </motion.div>
  )
}

// useMultiline tells a draft that takes more than one line, by a newline or
// by wrapping: it then gets the composer's whole width, the actions beneath.
// A wrapped draft stays multiline until it is shorter than where it wrapped,
// so the wider box doesn't flip it back and forth.
function useMultiline(input: React.RefObject<ComposerHandle | null>, text: string): boolean {
  const [wrapAt, setWrapAt] = useState<number | null>(null)
  useLayoutEffect(() => {
    if (wrapAt !== null) {
      // eslint-disable-next-line react/set-state-in-effect -- measured layout
      if (text.length < wrapAt) setWrapAt(null)
      return
    }
    const el = input.current?.element
    if (!el || !text || text.includes('\n')) return
    const line = parseFloat(getComputedStyle(el).lineHeight) || 20
    if (el.scrollHeight > line * 1.6 + 10) setWrapAt(text.length)
  }, [input, text, wrapAt])
  return text.includes('\n') || (wrapAt !== null && text.length >= wrapAt)
}

// elapsed reads a duration as m:ss, or h:mm:ss past an hour.
function elapsed(ms: number): string {
  const total = Math.floor(ms / 1000)
  const h = Math.floor(total / 3600)
  const m = Math.floor((total % 3600) / 60)
  const s = String(total % 60).padStart(2, '0')
  return h ? `${h}:${String(m).padStart(2, '0')}:${s}` : `${m}:${s}`
}

// resolve strikes the answered request through, then folds it away.
const resolve: TargetAndTransition = {
  '--strike': [0, 1, 1],
  opacity: [1, 1, 0],
  height: [null, null, 0],
  transition: { duration: 0.45, times: [0, 0.45, 1], ease: 'easeOut' },
}

// focusAfterAnswer moves focus on from an answered request: to the next
// request still waiting, else to `then` (the composer after a click, the
// transcript after a key; with a mouse only: on a phone the composer would
// pop the keyboard). A touch screen brings the next request into view
// without focusing it. Focus the owner already moved elsewhere stays.
function focusAfterAnswer(root: HTMLElement | null, answered: string, then: HTMLElement | null) {
  const active = document.activeElement
  const card = active instanceof Element ? active.closest('[data-request-id]') : null
  const lost = !active || active === document.body || card?.getAttribute('data-request-id') === answered
  if (!lost || !root) return
  const waiting = useSessionStore.getState().chat.requests
  const next = Array.from(root.querySelectorAll<HTMLElement>('.request-slot[data-request-id]')).find((el) => {
    const id = el.dataset.requestId
    return id && id !== answered && waiting[id]
  })
  if (next && matches('(pointer: coarse)')) next.scrollIntoView?.({ block: 'nearest' })
  else if (next) next.focus()
  else if (matches('(pointer: fine)')) then?.focus()
}

// backToSessions leaves a session that doesn't exist for the sessions list.
function backToSessions() {
  window.history.pushState(null, '', '/' + window.location.search)
  useSessionStore.getState().closeSession()
  useSessionStore.setState({ pane: 'sessions' })
}

// A pending request is the one thing the user must act on: bring all of it
// into view when it arrives or when the session opens.
function scrollOnMount(el: HTMLDivElement | null) {
  el?.scrollIntoView?.({ block: 'nearest' })
}

// RequestSlot holds a request above the composer. One that arrives while the
// session is open is marked arriving for good (its rule draws across, once);
// one already open when the session was opened just is there.
function RequestSlot({ id, arriving, reduced, children }: { id: string; arriving: boolean; reduced: boolean; children: ReactNode }) {
  const [arrived] = useState(arriving)
  return (
    <motion.div
      className="request-slot"
      {...enter(reduced, 'margin')}
      initial={arrived ? enter(reduced, 'margin').initial : false}
      exit={reduced ? { opacity: 0 } : resolve}
      ref={scrollOnMount}
      data-request-id={id}
      data-arriving={arrived || undefined}
      tabIndex={-1}
    >
      {children}
    </motion.div>
  )
}
