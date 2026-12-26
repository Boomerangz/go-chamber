import { useContext, useEffect, useRef, useState, type ReactNode } from 'react'
import { Download, WrapText, X } from 'lucide-react'
import CodeView from './CodeView'
import CopyButton from './CopyButton'
import { icon } from '../icon'
import { getOfficeCapabilities, imageUrl } from '../../lib/api'
import { downloadText } from '../../lib/download'
import { officeFileURLs } from '../../lib/inline-office-files'
import { LoadingLine } from '../ui/Loading'
import PathText from '../ui/PathText'
import { fetchFile, fileKind, fileLine, filePath, fileUrl, langOf, PREVIEW_LIMIT, previewUrl, SessionFiles, type FetchedFile } from '../../lib/files'
import { decodeSessionRefURI } from '../../lib/session-refs'
import { useLayoutStore } from '../../stores/layout'
import { useSessionStore } from '../../stores/session'
import Markdown from './Markdown'

export function MdLink({ href, children }: { href?: string; children?: ReactNode }) {
  const sessionId = useContext(SessionFiles)
  const [open, setOpen] = useState(false)
  const targetSession = href ? decodeSessionRefURI(href) : null
  if (targetSession) {
    return (
      <button
        type="button"
        className="file-link session-ref-chip"
        onClick={() => void useSessionStore.getState().selectSession(targetSession)}
      >
        {children}
      </button>
    )
  }
  const path = filePath(href)
  if (!sessionId || !path) {
    return (
      <a href={href} target="_blank" rel="noopener noreferrer">
        {children}
      </a>
    )
  }
  const kind = fileKind(path)
  if (kind === 'download') {
    return (
      <a href={fileUrl(sessionId, path, true)} download className="file-link">
        {children}
      </a>
    )
  }
  return (
    <>
      <a
        href={fileUrl(sessionId, path)}
        className="file-link"
        onClick={(e) => {
          if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return
          e.preventDefault()
          setOpen(true)
        }}
      >
        {children}
      </a>
      {open && <FileViewer sessionId={sessionId} path={path} line={fileLine(href)} onClose={() => setOpen(false)} />}
    </>
  )
}

type Loaded = FetchedFile | { error: string }

// useBackStep makes an open viewer a Back step on phones, where it covers
// the whole screen: Back closes it, and closing it takes the step back.
function useBackStep(onClose: () => void) {
  const close = useRef(onClose)
  useEffect(() => {
    close.current = onClose
  })
  useEffect(() => {
    if (typeof window.matchMedia !== 'function' || !window.matchMedia('(max-width: 720px)').matches) return
    // A remount right after an unmount (React's strict mode) keeps the step.
    if (leaving !== undefined) clearTimeout(leaving)
    else history.pushState({ ...(history.state as object | null), viewer: true }, '', location.href)
    leaving = undefined
    const onPop = () => close.current()
    window.addEventListener('popstate', onPop)
    return () => {
      window.removeEventListener('popstate', onPop)
      if (!(history.state as { viewer?: boolean } | null)?.viewer) return
      leaving = setTimeout(() => {
        leaving = undefined
        history.back()
      })
    }
  }, [])
}

let leaving: ReturnType<typeof setTimeout> | undefined

const kib = (bytes: number) => (bytes >= 1048576 ? `${(bytes / 1048576).toFixed(1)} MB` : `${Math.round(bytes / 1024)} KB`)

// FileViewer shows one file of the session folder in a dialog: images as
// images, markdown rendered, anything else as text unless it is binary.
// label is the path shown when path itself is longer (an absolute one).
export function FileViewer({
  sessionId,
  path,
  label = path,
  line,
  imageId,
  officeId,
  snapshot,
  onRemove,
  onClose,
  restoreFocus,
}: {
  sessionId: string
  path: string
  label?: string
  line?: number
  imageId?: string
  officeId?: string
  snapshot?: string
  onRemove?: () => void
  onClose: () => void
  restoreFocus?: (opener: HTMLElement) => void
}) {
  const ref = useRef<HTMLDialogElement>(null)
  const uploaded = imageId ? imageUrl(sessionId, imageId) : undefined
  const office = officeId ? officeFileURLs(sessionId, officeId, label) : undefined
  const previewURL = office?.preview
  const kind = uploaded ? 'image' : snapshot !== undefined || office ? 'text' : fileKind(path)
  const wrap = useLayoutStore((s) => s.wrap)
  const toggleWrap = useLayoutStore((s) => s.toggleWrap)
  const [fetched, setLoaded] = useState<Loaded>()
  const [officePdf, setOfficePdf] = useState(false)
  const loaded = snapshot === undefined ? fetched : { text: snapshot, truncated: false, size: snapshot.length }
  // opener has the focus before the dialog takes it; it gets it back on close.
  const [opener] = useState(() => (typeof document === 'undefined' ? null : (document.activeElement as HTMLElement | null)))
  useEffect(() => {
    const d = ref.current
    if (d && !d.open) d.showModal?.()
    return () => {
      if (opener && opener !== document.body && opener.isConnected) {
        if (restoreFocus) restoreFocus(opener)
        else opener.focus({ preventScroll: true })
      }
    }
  }, [opener, restoreFocus])
  useBackStep(onClose)
  useEffect(() => {
    setOfficePdf(false)
    setLoaded(undefined)
    if (kind === 'image' || kind === 'html' || kind === 'pdf' || snapshot !== undefined) return
    let live = true
    const controller = new AbortController()
    const loadText = (url?: string) => {
      const loading = url ? fetchFile(sessionId, path, url) : fetchFile(sessionId, path)
      loading.then(
        (l) => live && setLoaded(l),
        (err: unknown) => live && setLoaded({ error: err instanceof Error ? err.message : "Couldn't load the file" }),
      )
    }
    if (kind === 'office' && !previewURL) {
      void getOfficeCapabilities(controller.signal).then(
        (caps) => {
          if (!live) return
          if (caps?.available) {
            setOfficePdf(true)
            return
          }
          loadText(previewUrl(sessionId, path, true))
        },
        () => {
          if (!live) return
          loadText(previewUrl(sessionId, path, true))
        },
      )
    } else {
      loadText(previewURL)
    }
    return () => {
      live = false
      controller.abort()
    }
  }, [sessionId, path, kind, snapshot, previewURL])
  const download = uploaded ?? office?.download ?? fileUrl(sessionId, path, true)
  const failed = Boolean(loaded && 'error' in loaded)
  const text = kind === 'text' && loaded && 'text' in loaded
  return (
    <dialog
      ref={ref}
      className="file-viewer"
      aria-label={label}
      data-wrap={wrap || undefined}
      onClose={onClose}
      onCancel={onClose}
      // A click on the backdrop lands on the dialog itself.
      onMouseDown={(e) => e.target === e.currentTarget && onClose()}
    >
      <header className="file-viewer-bar">
        <span className="file-viewer-path" title={label}>
          <PathText path={label} />
          {line ? <span className="file-viewer-line">:{line}</span> : null}
        </span>
        <span className="file-viewer-tools">
          {!uploaded && !office && snapshot === undefined && <CopyButton text={label} label="Copy path" className="file-viewer-copy" iconOnly />}
          {onRemove && <button type="button" className="btn btn-ghost btn-xs" onClick={onRemove}>Remove from draft</button>}
          {text && (
            <button type="button" className="btn btn-ghost btn-icon" aria-label="Wrap long lines" title="Wrap long lines" aria-pressed={wrap} onClick={toggleWrap}>
              <WrapText {...icon(14)} />
            </button>
          )}
          {snapshot !== undefined ? <button type="button" className="btn btn-ghost btn-icon" aria-label="Download" title="Download"
            onClick={() => downloadText(label, snapshot, 'text/plain;charset=utf-8')}>
            <Download {...icon(14)} />
          </button> : (!failed || office) && (
            <a className="btn btn-ghost btn-icon" href={download} download={uploaded || office ? label : true} aria-label="Download" title="Download">
              <Download {...icon(14)} />
            </a>
          )}
          <button type="button" className="btn btn-ghost btn-icon" aria-label="Close" title="Close (Esc)" onClick={onClose}>
            <X {...icon(16)} />
          </button>
        </span>
      </header>
      <div className="file-viewer-body">
        {kind === 'image' ? (
          <ImageView src={uploaded ?? fileUrl(sessionId, path)} alt={label} />
        ) : kind === 'html' ? (
          <iframe className="file-viewer-frame" title={label} sandbox="" src={previewUrl(sessionId, path)} style={{ width: '100%', height: '70vh', border: 0 }} />
        ) : kind === 'pdf' || officePdf ? (
          <iframe className="file-viewer-frame" title={label} loading="lazy" src={previewUrl(sessionId, path)} style={{ width: '100%', height: '70vh', border: 0 }} />
        ) : !loaded ? (
          <LoadingLine>loading file…</LoadingLine>
        ) : 'error' in loaded ? (
          <p className="file-viewer-note file-viewer-error" role="alert">
            {loaded.error}
          </p>
        ) : 'binary' in loaded ? (
          <p className="file-viewer-note">
            This file is binary. <a href={download} download>Download it</a> to open it.
          </p>
        ) : (
          <>
            {loaded.truncated && (
              <p className="file-viewer-note file-viewer-cut">
                Showing the first {kib(PREVIEW_LIMIT)} of {kib(loaded.size)}. <a href={download} download>Download full file</a>
              </p>
            )}
            {kind === 'markdown' ? (
              <Markdown text={loaded.text} />
            ) : (
              <CodeView text={loaded.text} lang={langOf(path)} mark={line} />
            )}
          </>
        )}
      </div>
    </dialog>
  )
}

function ImageView({ src, alt }: { src: string; alt: string }) {
  const [state, setState] = useState<'loading' | 'ready' | 'error'>('loading')
  if (state === 'error') {
    return (
      <p className="file-viewer-note" role="alert">
        Couldn't load the image
      </p>
    )
  }
  return (
    <>
      {state === 'loading' && <LoadingLine>loading image…</LoadingLine>}
      <img src={src} alt={alt} data-loading={state === 'loading' || undefined} onLoad={() => setState('ready')} onError={() => setState('error')} />
    </>
  )
}
