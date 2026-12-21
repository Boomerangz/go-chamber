import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { resetAppearance, useAppearanceStore } from '../../stores/appearance'
import { resetLayout, useLayoutStore } from '../../stores/layout'
import { resetTerminals, useTerminalStore } from '../../stores/terminals'
import * as fonts from '../../lib/fonts'
import * as api from '../../lib/api'
import SettingsDialog from './SettingsDialog'
import { nativeTabs, pageIds, settingsPages } from './settingsCatalog'

beforeEach(() => {
  localStorage.clear()
  resetAppearance()
  vi.spyOn(api, 'getRTCSettings').mockResolvedValue({ enabled: false, iceServers: [], interface: '' })
  HTMLDialogElement.prototype.showModal ||= function (this: HTMLDialogElement) { this.setAttribute('open', '') }
})

afterEach(() => vi.restoreAllMocks())

it('sets the sheet, the scheme, the text size and the width', async () => {
  render(<SettingsDialog onClose={() => {}} />)
  expect(screen.getByRole('radio', { name: 'System' })).toBeChecked()
  expect(screen.getByRole('radio', { name: /Chamber/ })).toBeChecked()
  await userEvent.click(screen.getByRole('radio', { name: 'Dark' }))
  expect(useAppearanceStore.getState().theme).toBe('dark')
  await userEvent.click(screen.getByRole('radio', { name: /Nord/ }))
  expect(useAppearanceStore.getState().scheme).toBe('nord')
  expect(screen.getByRole('radio', { name: /Nord/ })).toBeChecked()
  await userEvent.click(screen.getByRole('radio', { name: /Lime/ }))
  expect(useAppearanceStore.getState().scheme).toBe('lime')
  expect(document.documentElement.dataset.framed).toBe('')
  await userEvent.click(screen.getByRole('radio', { name: /Nord/ }))
  expect(document.documentElement.dataset.framed).toBeUndefined()
  await userEvent.click(screen.getByRole('radio', { name: 'Large' }))
  await userEvent.click(screen.getByRole('checkbox', { name: 'Wide transcript' }))
  expect(document.documentElement.dataset).toMatchObject({ theme: 'dark', scheme: 'nord', text: 'large', wide: '' })
})

async function category(name: string) {
  await userEvent.click(within(screen.getByRole('navigation', { name: 'Settings sections' })).getByRole('button', { name }))
}

it('chooses which hooks the transcript shows', async () => {
  resetLayout()
  render(<SettingsDialog onClose={() => {}} />)
  await category('Chat')
  expect(screen.getByRole('radio', { name: 'Blocked or failed' })).toBeChecked()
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
    await category('Agents & models')
    const region = within(screen.getByRole('region', { name: 'Chat defaults' }))
    const agent = await region.findByLabelText('Agent')
    expect(region.getByLabelText('Model', { exact: true })).toHaveValue('old-model')
    expect(region.getByLabelText('Reasoning effort')).toHaveValue('high')
    await userEvent.selectOptions(agent, 'native')
    await category('Appearance')
    await category('Agents & models')
    expect(agent).toHaveValue('native')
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
  await category('Terminal & keyboard')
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
})

it('keeps a chosen font listed and offers no full list where the browser has none', async () => {
  resetTerminals()
  useTerminalStore.getState().setFontFamily('Gone Mono')
  render(<SettingsDialog onClose={() => {}} />)
  await category('Terminal & keyboard')
  expect(screen.getByRole('combobox', { name: 'Terminal font' })).toHaveValue('Gone Mono')
  expect(screen.queryByRole('button', { name: 'All installed fonts' })).toBeNull()
})

it('leaves the terminal its system font smoothing until it is switched off, and remembers that', async () => {
  render(<SettingsDialog onClose={() => {}} />)
  await category('Terminal & keyboard')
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
  await category('Terminal & keyboard')
  expect(screen.getByRole('checkbox', { name: 'System font smoothing in the terminal' })).toBeChecked()
  await category('Appearance')
  await userEvent.click(smoothing)
  expect(document.documentElement.dataset.antialiased).toBeUndefined()
})

it('persists the single-key shortcuts preference', async () => {
  resetLayout()
  render(<SettingsDialog onClose={() => {}} />)
  await category('Terminal & keyboard')
  const keys = screen.getByRole('checkbox', { name: 'Single-key shortcuts' })
  expect(keys).toBeChecked()
  await userEvent.click(keys)
  expect(keys).not.toBeChecked()
  expect(JSON.parse(localStorage.getItem('gc.layout') ?? '{}').characterShortcuts).toBe(false)
})


it('finds a setting by words in any order, focuses it on Enter and marks its category', async () => {
  resetTerminals()
  render(<SettingsDialog onClose={() => {}} />)
  expect(screen.queryByRole('spinbutton', { name: 'Terminal font size' })).toBeNull()
  const search = screen.getByRole('searchbox', { name: 'Search settings' })
  await userEvent.type(search, 'size terminal font')
  expect(screen.getByRole('button', { name: 'Terminal font size' })).toBeVisible()
  await userEvent.keyboard('{Enter}')
  expect(screen.getByRole('spinbutton', { name: 'Terminal font size' })).toHaveFocus()
  expect(screen.getByRole('button', { name: 'Terminal & keyboard' })).toHaveAttribute('aria-current', 'page')
  await userEvent.type(search, 'something unrelated')
  expect(screen.getByText('No settings found.')).toBeVisible()
  await userEvent.click(screen.getByRole('button', { name: 'Clear search' }))
  expect(search).toHaveValue('')
  expect(screen.getByRole('navigation', { name: 'Settings sections' })).toBeVisible()
})

it('saves the terminal font size in the existing store, rejects invalid values and resets it', async () => {
  resetTerminals()
  render(<SettingsDialog onClose={() => {}} />)
  await category('Terminal & keyboard')
  const size = screen.getByRole('spinbutton', { name: 'Terminal font size' })
  expect(size).toHaveValue(13)
  await userEvent.clear(size)
  await userEvent.type(size, '18{Enter}')
  expect(size).toHaveValue(18)
  expect(localStorage.getItem('gc.terminal.fontSize')).toBe('18')
  await userEvent.clear(size)
  await userEvent.type(size, '99')
  await userEvent.tab()
  expect(useTerminalStore.getState().fontSize).toBe(18)
  expect(screen.getByRole('alert')).toHaveTextContent('9–24')
  await userEvent.click(screen.getByRole('button', { name: 'Reset font size' }))
  expect(size).toHaveValue(13)
  expect(localStorage.getItem('gc.terminal.fontSize')).toBeNull()
  expect(screen.queryByRole('alert')).toBeNull()
})


it.each(pageIds)('provides a visible anchor for each search result on %s', async (id) => {
  const { title, items } = settingsPages[id]
  render(<SettingsDialog onClose={() => {}} />)
  await category(title)
  expect(screen.getByRole('heading', { name: title })).toHaveFocus()
  const page = screen.getByRole('heading', { name: title }).closest<HTMLElement>('.settings-page')!
  const found = new Set<string>()
  const collectVisible = () => {
    for (const anchor of Array.from(page.querySelectorAll<HTMLElement>('[data-setting]'))) {
      expect(anchor).toBeVisible()
      if (anchor.dataset.setting) found.add(anchor.dataset.setting)
    }
  }
  if (id === 'native') {
    for (const tab of nativeTabs) {
      await userEvent.click(within(page).getByRole('tab', { name: tab.label }))
      collectVisible()
    }
  } else {
    collectVisible()
  }
  expect(Array.from(found).sort()).toEqual(items.map(([key]) => key).sort())
})

it('finds WebRTC settings, rejects malformed ICE JSON and saves a valid configuration', async () => {
  const save = vi.spyOn(api, 'saveRTCSettings').mockImplementation(async (draft) => draft)
  render(<SettingsDialog onClose={() => {}} />)
  await userEvent.type(screen.getByRole('searchbox', { name: 'Search settings' }), 'turn ice')
  await userEvent.keyboard('{Enter}')
  const settings = within(screen.getByRole('region', { name: 'Terminal WebRTC' }))
  const ice = settings.getByLabelText('ICE servers (JSON)')
  const submit = settings.getByRole('button', { name: 'Save WebRTC settings' })
  await userEvent.type(ice, 'invalid json')
  await userEvent.click(submit)
  expect(settings.getByRole('alert')).toHaveTextContent('ICE servers must be a JSON array.')
  expect(save).not.toHaveBeenCalled()
  await userEvent.clear(ice)
  await userEvent.type(settings.getByLabelText('Server network interface'), 'en12')
  await userEvent.click(settings.getByRole('checkbox', { name: 'Enable WebRTC for terminals' }))
  await userEvent.click(submit)
  expect(save).toHaveBeenCalledWith({ enabled: true, iceServers: [], interface: 'en12' })
  expect(await settings.findByRole('status')).toHaveTextContent('WebRTC settings saved')
})
