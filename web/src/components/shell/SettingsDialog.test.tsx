import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, expect, it, vi } from 'vitest'
import { resetAppearance, useAppearanceStore } from '../../stores/appearance'
import { resetLayout, useLayoutStore } from '../../stores/layout'
import { resetTerminals, useTerminalStore } from '../../stores/terminals'
import * as fonts from '../../lib/fonts'
import * as api from '../../lib/api'
import SettingsDialog from './SettingsDialog'

beforeEach(() => {
  localStorage.clear()
  resetAppearance()
  HTMLDialogElement.prototype.showModal ||= function (this: HTMLDialogElement) { this.setAttribute('open', '') }
})

it('sets the sheet, the scheme, the text size and the width', async () => {
  render(<SettingsDialog onClose={() => {}} />)
  expect(screen.getByRole('radio', { name: 'System' })).toBeChecked()
  expect(screen.getByRole('radio', { name: /Chamber/ })).toBeChecked()
  await userEvent.click(screen.getByRole('radio', { name: 'Dark' }))
  expect(useAppearanceStore.getState().theme).toBe('dark')
  await userEvent.click(screen.getByRole('radio', { name: /Nord/ }))
  expect(useAppearanceStore.getState().scheme).toBe('nord')
  expect(screen.getByRole('radio', { name: /Nord/ })).toBeChecked()
  await userEvent.click(screen.getByRole('radio', { name: 'Large' }))
  await userEvent.click(screen.getByRole('checkbox', { name: 'Wide transcript' }))
  expect(document.documentElement.dataset).toMatchObject({ theme: 'dark', scheme: 'nord', text: 'large', wide: '' })
})

it('chooses which hooks the transcript shows', async () => {
  resetLayout()
  render(<SettingsDialog onClose={() => {}} />)
  expect(screen.getByRole('radio', { name: 'Objected' })).toBeChecked()
  await userEvent.click(screen.getByRole('radio', { name: 'All' }))
  expect(useLayoutStore.getState().hooks).toBe('all')
})

it('closes from its button', async () => {
  const onClose = vi.fn()
  render(<SettingsDialog onClose={onClose} />)
  await userEvent.click(screen.getByRole('button', { name: 'Close' }))
  expect(onClose).toHaveBeenCalled()
})

it('clears chat model and effort when the default agent changes', async () => {
  const load = vi.spyOn(api, 'getChatDefaults').mockResolvedValue({ agent: 'codex', model: 'old-model', effort: 'high' })
  const list = vi.spyOn(api, 'listModels').mockResolvedValue([{ id: 'next-model', name: 'Next', efforts: ['low'] }])
  const save = vi.spyOn(api, 'saveChatDefaults').mockImplementation(async (defaults) => defaults)
  try {
    render(<SettingsDialog onClose={() => {}} />)
    const region = within(screen.getByRole('region', { name: 'Chat defaults' }))
    const agent = await region.findByLabelText('Agent')
    expect(region.getByLabelText('Model', { exact: true })).toHaveValue('old-model')
    expect(region.getByLabelText('Reasoning effort')).toHaveValue('high')
    await userEvent.selectOptions(agent, 'native')
    expect(region.getByLabelText('Model', { exact: true })).toHaveValue('')
    expect(region.queryByLabelText('Reasoning effort')).toBeNull()
    await userEvent.click(region.getByRole('button', { name: 'Save chat defaults' }))
    expect(save).toHaveBeenCalledWith({ agent: 'native', model: '', effort: '' })
    expect(await region.findByRole('status')).toHaveTextContent('Chat defaults saved')
  } finally {
    load.mockRestore()
    list.mockRestore()
    save.mockRestore()
  }
})

it('remembers the agent icon colour choice', async () => {
  render(<SettingsDialog onClose={() => {}} />)
  await userEvent.click(screen.getByRole('radio', { name: 'Color' }))
  expect(document.documentElement.dataset.agentIcons).toBe('color')
  resetAppearance()
  expect(screen.getByRole('radio', { name: 'Color' })).toBeChecked()
})

it('chooses the terminal font from the ones this client has', async () => {
  resetTerminals()
  vi.spyOn(fonts, 'knownFonts').mockReturnValue(['Menlo'])
  vi.spyOn(fonts, 'allFonts').mockResolvedValue(['Iosevka', 'Menlo'])
  vi.stubGlobal('queryLocalFonts', vi.fn())
  render(<SettingsDialog onClose={() => {}} />)
  const font = screen.getByRole('combobox', { name: 'Terminal font' })
  expect(font).toHaveValue('')
  await userEvent.selectOptions(font, 'Menlo')
  expect(useTerminalStore.getState().fontFamily).toBe('Menlo')
  expect(screen.queryByRole('option', { name: 'Iosevka' })).toBeNull()
  await userEvent.click(screen.getByRole('button', { name: 'All installed fonts' }))
  await userEvent.selectOptions(font, 'Iosevka')
  expect(useTerminalStore.getState().fontFamily).toBe('Iosevka')
  await userEvent.selectOptions(font, 'Default')
  expect(useTerminalStore.getState().fontFamily).toBeNull()
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

it('keeps a chosen font listed and offers no full list where the browser has none', () => {
  resetTerminals()
  useTerminalStore.getState().setFontFamily('Gone Mono')
  render(<SettingsDialog onClose={() => {}} />)
  expect(screen.getByRole('combobox', { name: 'Terminal font' })).toHaveValue('Gone Mono')
  expect(screen.queryByRole('button', { name: 'All installed fonts' })).toBeNull()
})

it('leaves the terminal its system font smoothing until it is switched off, and remembers that', async () => {
  render(<SettingsDialog onClose={() => {}} />)
  const smoothing = screen.getByRole('checkbox', { name: 'System font smoothing in the terminal' })
  expect(smoothing).toBeChecked()
  expect(document.documentElement.dataset.termAntialiased).toBeUndefined()
  await userEvent.click(smoothing)
  expect(document.documentElement.dataset.termAntialiased).toBe('')
  resetAppearance()
  expect(smoothing).not.toBeChecked()
  expect(document.documentElement.dataset.termAntialiased).toBe('')
})

it('leaves the page its system font smoothing until it is switched off, apart from the terminal', async () => {
  render(<SettingsDialog onClose={() => {}} />)
  const smoothing = screen.getByRole('checkbox', { name: 'System font smoothing' })
  expect(smoothing).toBeChecked()
  await userEvent.click(smoothing)
  expect(document.documentElement.dataset.antialiased).toBe('')
  expect(document.documentElement.dataset.termAntialiased).toBeUndefined()
  expect(screen.getByRole('checkbox', { name: 'System font smoothing in the terminal' })).toBeChecked()
  await userEvent.click(smoothing)
  expect(document.documentElement.dataset.antialiased).toBeUndefined()
})

it('persists the single-key shortcuts preference', async () => {
  resetLayout()
  render(<SettingsDialog onClose={() => {}} />)
  const keys = screen.getByRole('checkbox', { name: 'Single-key shortcuts' })
  expect(keys).toBeChecked()
  await userEvent.click(keys)
  expect(keys).not.toBeChecked()
  expect(JSON.parse(localStorage.getItem('gc.layout') ?? '{}').characterShortcuts).toBe(false)
})
