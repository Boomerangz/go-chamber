import { useCallback, useEffect, useLayoutEffect, useRef, type RefObject } from 'react'

interface OlderHistory {
  before: number | null
  loading: boolean
  error: string | null
  load: () => Promise<void>
}

const PREFETCH_DISTANCE = 160

// Keep the same visible row when a page is prepended, including browsers
// that already adjusted scrollTop through their native scroll anchoring.
export function useOlderHistory(ref: RefObject<HTMLDivElement | null>, unpin: () => void, { before, loading, error, load }: OlderHistory, dep: unknown) {
  const anchor = useRef<{ row?: Element; top: number; height: number; scroll: number; before: number } | null>(null)
  const continueLoading = useRef(false)
  const capture = useCallback(() => {
    const el = ref.current
    if (!el || before === null) return
    const edge = el.getBoundingClientRect().top
    const row = Array.from(el.querySelectorAll('[data-row]')).find((row) => row.getBoundingClientRect().bottom > edge)
    anchor.current = { row, top: row?.getBoundingClientRect().top ?? 0, height: el.scrollHeight, scroll: el.scrollTop, before }
  }, [ref, before])
  const more = useCallback(() => {
    if (loading || before === null || anchor.current) return
    capture()
    unpin()
    void load()
  }, [loading, before, capture, unpin, load])
  useEffect(() => {
    const el = ref.current
    if (!el) return
    const scroll = () => {
      if (loading && anchor.current) capture()
      if (el.scrollTop < PREFETCH_DISTANCE && el.scrollHeight > el.clientHeight && !error) more()
    }
    const fits = () => !error && el.scrollHeight <= el.clientHeight
    const wheel = (event: WheelEvent) => {
      if (!event.ctrlKey && event.deltaY < 0 && fits()) more()
    }
    let touchY: number | undefined
    const touchStart = (event: TouchEvent) => {
      touchY = fits() && event.touches.length === 1 ? event.touches[0]?.clientY : undefined
    }
    const touchMove = (event: TouchEvent) => {
      if (event.touches.length !== 1) touchY = undefined
      if (touchY !== undefined && event.touches[0]!.clientY - touchY > 24 && fits()) {
        touchY = undefined
        more()
      }
    }
    el.addEventListener('scroll', scroll, { passive: true })
    el.addEventListener('wheel', wheel, { passive: true })
    el.addEventListener('touchstart', touchStart, { passive: true })
    el.addEventListener('touchmove', touchMove, { passive: true })
    return () => {
      el.removeEventListener('scroll', scroll)
      el.removeEventListener('wheel', wheel)
      el.removeEventListener('touchstart', touchStart)
      el.removeEventListener('touchmove', touchMove)
    }
  }, [ref, more, error, loading, capture])
  useLayoutEffect(() => {
    const saved = anchor.current
    const el = ref.current
    if (!saved || !el || loading || (saved.before === before && !error)) return
    if (!error) {
      el.scrollTop += saved.row?.isConnected
        ? saved.row.getBoundingClientRect().top - saved.top
        : saved.scroll + el.scrollHeight - saved.height - el.scrollTop
    }
    anchor.current = null
    continueLoading.current = !error && before !== null && before < saved.before
  }, [ref, before, loading, error, dep])
  useEffect(() => {
    if (!continueLoading.current) return
    continueLoading.current = false
    const el = ref.current
    if (el && el.clientHeight > 0 && el.scrollTop < PREFETCH_DISTANCE) more()
  }, [ref, more, error, dep])
  return more
}
