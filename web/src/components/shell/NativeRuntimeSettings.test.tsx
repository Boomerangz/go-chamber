import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'
import NativeRuntimeSettings from './NativeRuntimeSettings'

afterEach(() => vi.unstubAllGlobals())

it('validates the limit, keeps an unsaved draft after an error, and retries', async () => {
  const fetch = vi.fn()
    .mockResolvedValueOnce(Response.json({ turnStepLimit: 100 }))
    .mockResolvedValueOnce(Response.json({ error: 'Could not save turn limit' }, { status: 500 }))
    .mockResolvedValueOnce(Response.json({ turnStepLimit: 250 }))
  vi.stubGlobal('fetch', fetch)
  const user = userEvent.setup()
  render(<NativeRuntimeSettings />)
  const input = screen.getByRole('spinbutton', { name: 'Maximum steps per turn' })
  const save = screen.getByRole('button', { name: 'Save turn limit' })
  expect(await screen.findByDisplayValue('100')).toBe(input)
  expect(save).toBeDisabled()
  expect(fetch).toHaveBeenCalledWith('/api/settings/native', expect.objectContaining({ credentials: 'same-origin' }))
  await user.clear(input)
  await user.type(input, '1001')
  expect(save).toBeDisabled()
  await user.clear(input)
  await user.type(input, '250')
  await user.click(save)
  expect(fetch).toHaveBeenLastCalledWith('/api/settings/native', expect.objectContaining({ method: 'PUT', body: '{"turnStepLimit":250,"persistentShell":false}' }))
  expect(await screen.findByRole('alert')).toHaveTextContent('Could not save turn limit')
  expect(input).toHaveValue(250)
  await user.click(save)
  expect(await screen.findByRole('status')).toHaveTextContent('Turn limit saved')
  expect(save).toBeDisabled()
})

it('shows a load error without offering a save', async () => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(Response.json({ error: 'Could not load turn limit' }, { status: 500 })))
  render(<NativeRuntimeSettings />)
  expect(await screen.findByRole('alert')).toHaveTextContent('Could not load turn limit')
  expect(screen.getByRole('button', { name: 'Save turn limit' })).toBeDisabled()
})

it('saves goal max continuations and validates range 1-200', async () => {
  const fetch = vi.fn()
    .mockResolvedValueOnce(Response.json({ turnStepLimit: 100, persistentShell: false, retryMaxAttempts: 3, goalMaxAutoTurns: 20 }))
    .mockResolvedValueOnce(Response.json({ turnStepLimit: 100, persistentShell: false, retryMaxAttempts: 3, goalMaxAutoTurns: 50 }))
  vi.stubGlobal('fetch', fetch)
  const user = userEvent.setup()
  render(<NativeRuntimeSettings />)
  const goalInput = screen.getByRole('spinbutton', { name: 'Goal max continuations' })
  const save = screen.getByRole('button', { name: 'Save turn limit' })
  expect(await screen.findByDisplayValue('20')).toBe(goalInput)
  await user.clear(goalInput)
  await user.type(goalInput, '201')
  expect(save).toBeDisabled()
  await user.clear(goalInput)
  await user.type(goalInput, '50')
  await user.click(save)
  expect(fetch).toHaveBeenLastCalledWith('/api/settings/native', expect.objectContaining({
    method: 'PUT',
    body: '{"turnStepLimit":100,"persistentShell":false,"goalMaxAutoTurns":50}',
  }))
  expect(await screen.findByRole('status')).toHaveTextContent('Turn limit saved')
})
