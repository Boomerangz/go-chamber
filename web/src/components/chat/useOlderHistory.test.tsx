import { act, fireEvent, render } from '@testing-library/react'
import { useEffect, useRef } from 'react'
import { expect, it, vi } from 'vitest'
import { useOlderHistory } from './useOlderHistory'

it('loads near the top once, preserves the visible row and waits for an explicit retry after errors', () => {
  const load = vi.fn(async () => {})
  const unpin = vi.fn()
  let loadMore!: () => void
  function View({ loading = false, error = null as string | null, older = false }) {
    const ref = useRef<HTMLDivElement>(null)
    const more = useOlderHistory(ref, unpin, { before: older ? 2 : 10, loading, error, load }, older)
    useEffect(() => { loadMore = more }, [more])
    return <div ref={ref} data-testid="scroll">{older && <div data-row="old" />}<div data-row="current" /></div>
  }
  const view = render(<View />)
  const el = view.getByTestId('scroll')
  let top = 20
  const row = el.querySelector('[data-row="current"]')!
  row.getBoundingClientRect = () => ({ top, bottom: top + 40 }) as DOMRect
  Object.defineProperty(el, 'scrollHeight', { configurable: true, value: 1000 })
  Object.defineProperty(el, 'clientHeight', { configurable: true, value: 400 })
  el.scrollTop = 50
  fireEvent.scroll(el)
  fireEvent.scroll(el)
  expect(load).toHaveBeenCalledTimes(1)
  expect(unpin).toHaveBeenCalledTimes(1)
  view.rerender(<View loading />)
  top = 220
  view.rerender(<View older />)
  expect(el.scrollTop).toBe(250)
  view.rerender(<View error="offline" />)
  fireEvent.scroll(el)
  expect(load).toHaveBeenCalledTimes(1)
  act(() => loadMore())
  expect(load).toHaveBeenCalledTimes(2)
})

it('keeps loading when prepending only extends a collapsed group, then stops when there is room to scroll', () => {
  const load = vi.fn(async () => {})
  const unpin = vi.fn()
  function View({ before, group }: { before: number; group: string }) {
    const ref = useRef<HTMLDivElement>(null)
    useOlderHistory(ref, unpin, { before, loading: false, error: null, load }, group)
    return <div ref={ref} data-testid="scroll"><div key={group} data-row={group} /></div>
  }
  const view = render(<View before={900} group="tail" />)
  const el = view.getByTestId('scroll')
  let height = 650
  Object.defineProperty(el, 'scrollHeight', { get: () => height })
  Object.defineProperty(el, 'clientHeight', { value: 400 })
  expect(load).not.toHaveBeenCalled()

  fireEvent.scroll(el)
  expect(load).toHaveBeenCalledTimes(1)
  view.rerender(<View before={700} group="older" />)
  expect(el.scrollTop).toBe(0)
  expect(load).toHaveBeenCalledTimes(2)
  view.rerender(<View before={500} group="older-still" />)
  expect(load).toHaveBeenCalledTimes(3)

  height += 180
  view.rerender(<View before={300} group="after-messages" />)
  expect(el.scrollTop).toBe(180)
  expect(load).toHaveBeenCalledTimes(3)
})

it('can start loading with an upward gesture when the tail fits and does not emit a scroll event', () => {
  const load = vi.fn(async () => {})
  const unpin = vi.fn()
  function View() {
    const ref = useRef<HTMLDivElement>(null)
    useOlderHistory(ref, unpin, { before: 400, loading: false, error: null, load }, null)
    return <div ref={ref} data-testid="scroll" />
  }
  const { getAllByTestId } = render(<><View /><View /></>)
  const [wheel, touch] = getAllByTestId('scroll')
  for (const box of [wheel!, touch!]) {
    Object.defineProperty(box, 'scrollHeight', { value: 400 })
    Object.defineProperty(box, 'clientHeight', { value: 400 })
  }
  fireEvent.wheel(wheel!, { deltaY: 20 })
  fireEvent.wheel(wheel!, { deltaY: -20, ctrlKey: true })
  fireEvent.touchStart(touch!, { touches: [{ clientY: 100 }] })
  fireEvent.touchMove(touch!, { touches: [{ clientY: 80 }] })
  expect(load).not.toHaveBeenCalled()

  fireEvent.wheel(wheel!, { deltaY: -20 })
  fireEvent.touchMove(touch!, { touches: [{ clientY: 140 }] })
  expect(load).toHaveBeenCalledTimes(2)
})
