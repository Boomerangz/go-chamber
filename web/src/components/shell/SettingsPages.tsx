import { useId, useState, type ComponentType } from 'react'
import { type TextSize, type Theme, isDark, useAppearanceStore } from '../../stores/appearance'
import { CHAMBER_PALETTE, DEFAULT_SCHEME, schemes, type Palette } from '../../lib/schemes'
import type { Hooks } from '../../lib/tree'
import { useLayoutStore } from '../../stores/layout'
import { FONT_DEFAULT, FONT_MAX, FONT_MIN, useTerminalStore } from '../../stores/terminals'
import { allFonts, knownFonts } from '../../lib/fonts'
import { radioKey } from '../../lib/radio'
import NativeMCPSettings from './NativeMCPSettings'
import NativeLSPSettings from './NativeLSPSettings'
import NativePermissionSettings from './NativePermissionSettings'
import NativeUsageSettings from './NativeUsageSettings'
import NativeRuntimeSettings from './NativeRuntimeSettings'
import NativeCompactionSettings from './NativeCompactionSettings'
import NativeHooksSettings from './NativeHooksSettings'
import NativeModelSettings from './NativeModelSettings'
import NativeSkillsSettings from './NativeSkillsSettings'
import NativeWebSettings from './NativeWebSettings'
import AgentPresetsSettings from './AgentPresetsSettings'
import RTCSettings from './RTCSettings'
import ChatDefaultsSettings from './ChatDefaultsSettings'
import CLIAgentEnvSettings from './CLIAgentEnvSettings'
import { GoalDefaults } from '../chat/NativeGoal'
import { OfficeDefaults } from '../composer/OfficeDocuments'
import { WalkthroughDefaults } from '../changes/WalkthroughModel'
import NotifyToggle from '../notify/NotifyToggle'
import SoundToggle from '../notify/SoundToggle'
import { openShortcuts } from './overlay'
import { nativeTabs, type NativeSettingsTab, type SettingsPageId } from './settingsCatalog'

const modes: [Theme, string][] = [['system', 'System'], ['light', 'Light'], ['dark', 'Dark']]
const sizes: [TextSize, string][] = [['small', 'Small'], ['default', 'Default'], ['large', 'Large']]
// hooks: the ones that stopped the agent or failed, every run, or none but failures
const hookChoices: [Hooks, string][] = [['some', 'Blocked or failed'], ['all', 'All'], ['off', 'Failures only']]

function Choice<T extends string>(props: { id: string; label: string; detail?: string; options: [T, string][]; value: T; onChange: (v: T) => void }) {
  return (
    <div className="settings-row" data-setting={props.id}>
      <div className="settings-row-copy">
        <span className="settings-label">{props.label}</span>
        {props.detail && <p className="settings-detail">{props.detail}</p>}
      </div>
      <div className="segmented" role="radiogroup" aria-label={props.label} onKeyDown={radioKey}>
        {props.options.map(([v, word]) => (
          <button key={v} type="button" role="radio" aria-checked={props.value === v} tabIndex={props.value === v ? 0 : -1} onClick={() => props.onChange(v)}>
            {word}
          </button>
        ))}
      </div>
    </div>
  )
}

function ToggleRow(props: { id: string; label: string; detail?: string; checked: boolean; onChange: (v: boolean) => void }) {
  const inputId = useId()
  const hintId = `${inputId}-hint`
  return (
    <div className="settings-row settings-toggle-row" data-setting={props.id}>
      <div className="settings-row-copy">
        <label className="settings-label" htmlFor={inputId}>{props.label}</label>
        {props.detail && <p className="settings-detail" id={hintId}>{props.detail}</p>}
      </div>
      <input
        id={inputId}
        type="checkbox"
        className="settings-switch"
        checked={props.checked}
        aria-describedby={props.detail ? hintId : undefined}
        onChange={(event) => props.onChange(event.target.checked)}
      />
    </div>
  )
}

function SchemeCard(props: { id: string; name: string; p: Palette; checked: boolean; onSelect: () => void }) {
  const { name, p, checked, onSelect } = props
  const framed = Boolean(p.chrome)
  const chr = p.chrome?.bg ?? p.paper2
  const chrInk = p.chrome?.ink ?? p.ink
  const chrRule = p.chrome?.rule ?? p.rule
  return (
    <button type="button" role="radio" aria-checked={checked} tabIndex={checked ? 0 : -1} className="scheme-card" onClick={onSelect}>
      <span className="scheme-mini" aria-hidden="true" style={{ background: chr, borderColor: chrRule }}>
        <span className="scheme-mini-top" style={{ background: chr, borderColor: framed ? 'transparent' : chrRule }}>
          <span className="scheme-mini-bar" style={{ background: chrInk }} />
          <span className="scheme-mini-bar scheme-mini-bar-wide" style={{ background: chrInk }} />
        </span>
        <span className="scheme-mini-body">
          <span className="scheme-mini-sb" style={{ background: chr, borderRight: framed ? 'none' : `1px solid ${chrRule}` }}>
            <span className="scheme-mini-line" style={{ background: chrInk }} />
            <span className="scheme-mini-active" style={{ background: p.paper, borderColor: framed ? 'transparent' : p.rule }} />
            <span className="scheme-mini-line scheme-mini-line-short" style={{ background: chrInk }} />
          </span>
          <span className={`scheme-mini-doc${framed ? ' framed' : ''}`} style={{ background: p.paper, borderColor: chrRule }}>
            <span className="scheme-mini-lines">
              <span className="scheme-mini-l1" style={{ background: p.ink }} />
              <span className="scheme-mini-l2" style={{ background: p.ink2 }} />
            </span>
            <span className="scheme-mini-dots">
              <i style={{ background: p.act }} />
              <i style={{ background: p.req }} />
              <i style={{ background: p.bad }} />
            </span>
          </span>
        </span>
      </span>
      <span className="scheme-name">{name}</span>
    </button>
  )
}

// Each card previews its scheme on the sheet in use, in its own colours.
function Schemes() {
  const scheme = useAppearanceStore((s) => s.scheme)
  const theme = useAppearanceStore((s) => s.theme)
  const setScheme = useAppearanceStore((s) => s.setScheme)
  const dark = theme === 'system' ? isDark() : theme === 'dark'
  const all = [
    { id: DEFAULT_SCHEME, name: 'Chamber', p: dark ? CHAMBER_PALETTE.dark : CHAMBER_PALETTE.light },
    ...schemes.map((s) => ({ id: s.id, name: s.name, p: dark ? s.dark : s.light })),
  ]
  const classic = all.filter((c) => !c.p.chrome)
  const framed = all.filter((c) => Boolean(c.p.chrome))
  return (
    <div className="scheme-groups" role="radiogroup" aria-label="Color scheme" onKeyDown={radioKey}>
      <div className="scheme-group">
        <span className="scheme-group-label">Classic</span>
        <div className="scheme-grid">
          {classic.map((c) => (
            <SchemeCard key={c.id} id={c.id} name={c.name} p={c.p} checked={scheme === c.id} onSelect={() => setScheme(c.id)} />
          ))}
        </div>
      </div>
      <div className="scheme-group">
        <span className="scheme-group-label">Color frame</span>
        <div className="scheme-grid">
          {framed.map((c) => (
            <SchemeCard key={c.id} id={c.id} name={c.name} p={c.p} checked={scheme === c.id} onSelect={() => setScheme(c.id)} />
          ))}
        </div>
      </div>
    </div>
  )
}

// TerminalFont picks the terminal's font from the ones this browser has:
// the well-known ones at once, every installed one once the owner asks
// (the browser wants a click, and its leave, to list them).
function TerminalFont() {
  const family = useTerminalStore((s) => s.fontFamily)
  const setFamily = useTerminalStore((s) => s.setFontFamily)
  const [fonts, setFonts] = useState(knownFonts)
  const [refused, setRefused] = useState(false)
  const listed = family && !fonts.includes(family) ? [family, ...fonts] : fonts
  return (
    <div className="settings-row" data-setting="terminal-font">
      <span className="settings-label">Terminal font</span>
      <div className="settings-font">
        <select className="field field-sm" aria-label="Terminal font" value={family ?? ''} onChange={(e) => setFamily(e.target.value || null)}>
          <option value="">Default</option>
          {listed.map((f) => <option key={f} value={f} style={{ fontFamily: JSON.stringify(f) }}>{f}</option>)}
        </select>
        {'queryLocalFonts' in window && (
          <button
            type="button"
            className="btn btn-xs"
            title={refused ? 'The browser did not allow listing fonts' : 'List every fixed-width font installed here'}
            onClick={() => void allFonts().then((all) => (all ? setFonts(all) : setRefused(true)))}
          >
            All installed fonts
          </button>
        )}
      </div>
    </div>
  )
}

function TerminalFontSize() {
  const size = useTerminalStore((s) => s.fontSize)
  const setSize = useTerminalStore((s) => s.setFontSize)
  const [draft, setDraft] = useState<string | null>(null)
  const [invalid, setInvalid] = useState(false)
  const id = useId()
  const hint = `${id}-hint`
  const error = `${id}-error`
  const commit = () => {
    if (draft === null) return
    const value = Number(draft)
    if (!Number.isInteger(value) || value < FONT_MIN || value > FONT_MAX) {
      setInvalid(true)
      return
    }
    if (value !== size) setSize(value)
    setDraft(null)
    setInvalid(false)
  }
  return <div className="settings-row" data-setting="terminal-font-size">
    <div>
      <label className="settings-label" htmlFor={id}>Terminal font size</label>
      <p className="settings-detail" id={hint}>Pixels. Default: {FONT_DEFAULT}. Apply with Enter or by leaving the field.</p>
    </div>
    <div className="settings-font-size">
      <input id={id} className="field field-sm" type="number" min={FONT_MIN} max={FONT_MAX} step={1}
        value={draft ?? size} aria-invalid={invalid || undefined} aria-describedby={invalid ? `${hint} ${error}` : hint}
        onChange={(event) => { setDraft(event.target.value); setInvalid(false) }} onBlur={commit}
        onKeyDown={(event) => { if (event.key === 'Enter' && !event.nativeEvent.isComposing) { event.preventDefault(); commit() } }} />
      <button type="button" className="btn btn-xs" onClick={() => { setSize(null); setDraft(null); setInvalid(false) }}>Reset font size</button>
      {invalid && <p id={error} role="alert" className="settings-error">Enter a whole number from {FONT_MIN}–{FONT_MAX}.</p>}
    </div>
  </div>
}

function Appearance() {
  const theme = useAppearanceStore((s) => s.theme)
  const text = useAppearanceStore((s) => s.text)
  const wide = useAppearanceStore((s) => s.wide)
  const agentIcons = useAppearanceStore((s) => s.agentIcons)
  const smoothing = useAppearanceStore((s) => s.smoothing)
  const setTheme = useAppearanceStore((s) => s.setTheme)
  const setText = useAppearanceStore((s) => s.setText)
  const setWide = useAppearanceStore((s) => s.setWide)
  const setAgentIcons = useAppearanceStore((s) => s.setAgentIcons)
  const setSmoothing = useAppearanceStore((s) => s.setSmoothing)
  return <>
    <section>
      <h4 className="section-title">Theme</h4>
      <Choice id="theme" label="Color mode" detail="Follows your OS or stays pinned to Light or Dark." options={modes} value={theme} onChange={setTheme} />
      <div className="settings-stack" data-setting="color-scheme">
        <span className="settings-label">Color scheme</span>
        <Schemes />
      </div>
      <Choice id="agent-icons" label="Agent icons" detail="Subtle monochrome or brand-colored marks." options={[['mono', 'Monochrome'], ['color', 'Color']]} value={agentIcons} onChange={setAgentIcons} />
    </section>
    <section>
      <h4 className="section-title">Reading</h4>
      <Choice id="text-size" label="Text size" detail="Transcript prose scale." options={sizes} value={text} onChange={setText} />
      <ToggleRow id="wide-transcript" label="Wide transcript" detail="Expand the reading column to fit wide tables and logs." checked={wide} onChange={setWide} />
      <ToggleRow id="font-smoothing" label="System font smoothing" detail="Turn off for thinner grayscale antialiasing." checked={smoothing} onChange={setSmoothing} />
    </section>
  </>
}

function Chat() {
  const hooks = useLayoutStore((s) => s.hooks)
  const setHooks = useLayoutStore((s) => s.setHooks)
  return <>
    <section>
      <h4 className="section-title">Transcript</h4>
      <Choice id="hooks" label="Hooks" detail="Choose which lifecycle hook runs appear inline." options={hookChoices} value={hooks} onChange={setHooks} />
    </section>
    <OfficeDefaults />
  </>
}

function TerminalAndKeyboard() {
  const smoothing = useAppearanceStore((s) => s.termSmoothing)
  const setSmoothing = useAppearanceStore((s) => s.setTermSmoothing)
  const keys = useLayoutStore((s) => s.characterShortcuts)
  const setKeys = useLayoutStore((s) => s.setCharacterShortcuts)
  return <>
    <section>
      <h4 className="section-title">Terminal</h4>
      <TerminalFont />
      <TerminalFontSize />
      <ToggleRow id="terminal-smoothing" label="System font smoothing in the terminal" detail="Separate from the page text setting." checked={smoothing} onChange={setSmoothing} />
    </section>
    <RTCSettings />
    <section>
      <h4 className="section-title">Keyboard</h4>
      <ToggleRow id="single-key-shortcuts" label="Single-key shortcuts" detail="Use plain letter hotkeys outside text fields." checked={keys} onChange={setKeys} />
      <div className="settings-row">
        <div className="settings-row-copy">
          <span className="settings-label">Shortcut reference</span>
          <p className="settings-detail">Browse navigation, chat, and terminal keybindings.</p>
        </div>
        <div><button type="button" className="btn btn-xs" data-setting="keyboard-shortcuts" onClick={openShortcuts}>Show keyboard shortcuts</button></div>
      </div>
    </section>
  </>
}

const pages = {
  appearance: Appearance,
  chat: Chat,
  agents: function Agents({ onAccounts }: PageActions) {
    return <>
      <ChatDefaultsSettings />
      <CLIAgentEnvSettings />
      <section>
        <h4 className="section-title">Native models</h4>
        <NativeModelSettings />
      </section>
      <section>
        <h4 className="section-title">Accounts &amp; usage</h4>
        <div><button type="button" className="btn" data-setting="accounts" onClick={onAccounts}>Open accounts &amp; quotas</button></div>
        <NativeUsageSettings />
      </section>
    </>
  },
  native: function NativeAgent({ nativeTab = 'runtime', onNativeTab }: PageActions) {
    return <>
      <div className="native-tabs" role="tablist" aria-label="Native agent settings sections">
        {nativeTabs.map((tab) => (
          <button
            key={tab.id}
            type="button"
            role="tab"
            aria-selected={nativeTab === tab.id}
            className="native-tab"
            onClick={() => onNativeTab?.(tab.id)}
          >
            {tab.label}
          </button>
        ))}
      </div>
      {nativeTab === 'runtime' && (
        <>
          <section>
            <h4 className="section-title">Native runtime</h4>
            <NativeRuntimeSettings />
          </section>
          <NativeCompactionSettings />
        </>
      )}
      {nativeTab === 'skills' && <NativeSkillsSettings />}
      {nativeTab === 'mcp' && <NativeMCPSettings />}
      {nativeTab === 'hooks' && <NativeHooksSettings />}
      {nativeTab === 'presets' && (
        <section>
          <h4 className="section-title">Agent presets</h4>
          <AgentPresetsSettings />
        </section>
      )}
      {nativeTab === 'integrations' && (
        <>
          <NativePermissionSettings />
          <NativeWebSettings />
          <NativeLSPSettings />
        </>
      )}
    </>
  },
  terminal: TerminalAndKeyboard,
  notifications: function Notifications() {
    return <>
      <section className="settings-row" data-setting="push" tabIndex={-1}>
        <div><h4 className="section-title">Web push</h4><p className="settings-detail">Receive alerts when you are not watching a session.</p></div>
        <NotifyToggle labelled showStatus />
      </section>
      <section className="settings-row" data-setting="sounds">
        <div><h4 className="section-title">Chimes</h4><p className="settings-detail">Play a sound when an agent needs you or finishes.</p></div>
        <div><SoundToggle labelled /></div>
      </section>
    </>
  },
  projects: function Projects() {
    return <><GoalDefaults /><WalkthroughDefaults /></>
  },
} satisfies Record<SettingsPageId, ComponentType<PageActions>>

interface PageActions {
  onAccounts: () => void
  nativeTab?: NativeSettingsTab
  onNativeTab?: (tab: NativeSettingsTab) => void
}

export default function SettingsPage({ page, onAccounts, nativeTab, onNativeTab }: PageActions & { page: SettingsPageId }) {
  const Content = pages[page]
  return <Content onAccounts={onAccounts} nativeTab={nativeTab} onNativeTab={onNativeTab} />
}
