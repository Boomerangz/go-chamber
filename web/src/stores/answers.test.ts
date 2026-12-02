import { act, renderHook } from '@testing-library/react'
import { beforeEach, expect, it } from 'vitest'
import { answerKey, forgetAnswer, forgetSessionAnswers, resetAnswers, useAnswerDraft } from './answers'

beforeEach(() => resetAnswers())

it('keeps a field per request across remounts, starting from the initial value', () => {
  const first = renderHook(() => useAnswerDraft('s1/r1', 'reason', ''))
  expect(first.result.current[0]).toBe('')
  act(() => first.result.current[1]('half'))
  first.unmount()
  const again = renderHook(() => useAnswerDraft('s1/r1', 'reason', ''))
  expect(again.result.current[0]).toBe('half')
  act(() => again.result.current[1]((prev) => prev + ' more'))
  expect(again.result.current[0]).toBe('half more')
  expect(renderHook(() => useAnswerDraft('s1/r2', 'reason', '')).result.current[0]).toBe('')
})

it('forgets a resolved request and every request of a removed session', () => {
  const a = renderHook(() => useAnswerDraft('s1/r1', 'x', 0))
  const b = renderHook(() => useAnswerDraft('s1/r2', 'x', 0))
  const c = renderHook(() => useAnswerDraft('s2/r1', 'x', 0))
  act(() => { a.result.current[1](1); b.result.current[1](2); c.result.current[1](3) })
  act(() => forgetAnswer('s1/r1'))
  expect(a.result.current[0]).toBe(0)
  expect(b.result.current[0]).toBe(2)
  act(() => forgetSessionAnswers('s1'))
  expect(b.result.current[0]).toBe(0)
  expect(c.result.current[0]).toBe(3)
  expect(answerKey({ sessionId: 's', id: 'r' })).toBe('s/r')
})
