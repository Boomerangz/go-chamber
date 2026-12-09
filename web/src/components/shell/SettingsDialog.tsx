import { useEffect, useRef, useState } from 'react'
import { X } from 'lucide-react'
import { type TextSize, type Theme, isDark, useAppearanceStore } from '../../stores/appearance'
import { DEFAULT_SCHEME, schemes } from '../../lib/schemes'
import type { Hooks } from '../../lib/tree'
import { useLayoutStore } from '../../stores/layout'
import { useTerminalStore } from '../../stores/terminals'
import { allFonts, knownFonts } from '../../lib/fonts'
import { icon } from '../icon'
import { radioKey } from '../../lib/radio'
import NativeMCPSettings from './NativeMCPSettings'
import NativePermissionSettings from './NativePermissionSettings'
import NativeUsageSettings from './NativeUsageSettings'
import NativeRuntimeSettings from './NativeRuntimeSettings'
import ChatDefaultsSettings from './ChatDefaultsSettings'
import { GoalDefaults } from '../chat/NativeGoal'
import { OfficeDefaults } from '../composer/OfficeDocuments'
import { WalkthroughDefaults } from '../changes/WalkthroughModel'
import './shell.css'

const modes: [Theme, string][] = [['system', 'System'], ['light', 'Light'], ['dark', 'Dark']]
const sizes: [TextSize, string][] = [['small', 'Small'], ['default', 'Default'], ['large', 'Large']]
// hooks: the ones that stopped the agent or failed, every run, or none but failures
const hookChoices: [Hooks, string][] = [['some', 'Objected'], ['all', 'All'], ['off', 'None']]

function Choice<T extends string>(props: { label: string; options: [T, string][]; value: T; onChange: (v: T) => void }) {
  return (
    <div className="settings-row">
      <span className="settings-label">{props.label}</span>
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

// Each card previews its scheme on the sheet in use, in its own colours.
function Schemes() {
  const { scheme, theme, setScheme } = useAppearanceStore()
  const dark = theme === 'system' ? isDark() : theme === 'dark'
  const cards = [
    { id: DEFAULT_SCHEME, name: 'Chamber', p: null },
    ...schemes.map((s) => ({ id: s.id, name: s.name, p: dark ? s.dark : s.light })),
  ]
  return (
    <div className="scheme-grid" role="radiogroup" aria-label="Color scheme" onKeyDown={radioKey}>
      {cards.map(({ id, name, p }) => (
        <button key={id} type="button" role="radio" aria-checked={scheme === id} tabIndex={scheme === id ? 0 : -1} className="scheme-card" onClick={() => setScheme(id)}>
          <span
            className="scheme-swatch"
            data-default={p ? undefined : ''}
            style={p ? { background: p.paper, color: p.ink, borderColor: p.rule } : undefined}
          >
            <span>Aa</span>
            <i style={p ? { background: p.act } : undefined} />
            <i style={p ? { background: p.req } : undefined} />
            <i style={p ? { background: p.bad } : undefined} />
          </span>
          <span className="scheme-name">{name}</span>
        </button>
      ))}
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
    <div className="settings-row">
      <span className="settings-label">Font</span>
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

// SettingsDialog is the owner's setup, over the app: how the page looks and
// what the transcript shows. It opens from the sidebar footer or with a comma.
export default function SettingsDialog({ onClose }: { onClose: () => void }) {
  const ref = useRef<HTMLDialogElement>(null)
  const { theme, text, wide, agentIcons, smoothing, termSmoothing, setTheme, setText, setWide, setAgentIcons, setSmoothing, setTermSmoothing } = useAppearanceStore()
  const keys = useLayoutStore((s) => s.characterShortcuts)
  const setKeys = useLayoutStore((s) => s.setCharacterShortcuts)
  const sections = ['Appearance', 'Transcript', 'Terminal', 'Keyboard', 'Chat defaults', 'Native']
  const body = useRef<HTMLDivElement>(null)
  const hooks = useLayoutStore((s) => s.hooks)
  const setHooks = useLayoutStore((s) => s.setHooks)
  useEffect(() => {
    const d = ref.current
    if (d && !d.open) d.showModal()
  }, [])
  return (
    <dialog
      ref={ref}
      className="settings"
      aria-label="Settings"
      onClose={onClose}
      onCancel={onClose}
      onMouseDown={(e) => e.target === e.currentTarget && onClose()}
    >
      <header className="shortcut-head">
        <h2>Settings</h2>
        <button type="button" className="btn btn-ghost btn-icon" aria-label="Close" title="Close" onClick={onClose} autoFocus>
          <X {...icon(16)} />
        </button>
      </header>
      <nav className="settings-nav" aria-label="Settings sections">
        {sections.map((name) => <button type="button" className="btn btn-xs" key={name} onClick={() => {
          const section = body.current?.querySelector<HTMLElement>(`[aria-label="${name}"]`)
          section?.focus({ preventScroll: true })
          section?.scrollIntoView?.({ block: 'start' })
        }}>{name}</button>)}
      </nav>
      <div className="settings-body" ref={body}>
        <section aria-label="Appearance" tabIndex={-1}>
          <h3 className="section-title">Appearance</h3>
          <Choice label="Sheet" options={modes} value={theme} onChange={setTheme} />
          <div className="settings-row settings-row-top">
            <span className="settings-label">Color scheme</span>
            <Schemes />
          </div>
          <Choice label="Agent icons" options={[['mono', 'Monochrome'], ['color', 'Color']]} value={agentIcons} onChange={setAgentIcons} />
          <Choice label="Text" options={sizes} value={text} onChange={setText} />
          <label className="settings-check">
            <input type="checkbox" checked={wide} onChange={(e) => setWide(e.target.checked)} />
            Wide transcript
          </label>
          <label className="settings-check">
            <input type="checkbox" checked={smoothing} onChange={(e) => setSmoothing(e.target.checked)} />
            System font smoothing
          </label>
        </section>
        <section aria-label="Transcript" tabIndex={-1}>
          <h3 className="section-title">Transcript</h3>
          <Choice label="Hooks" options={hookChoices} value={hooks} onChange={setHooks} />
        </section>
        <section aria-label="Terminal" tabIndex={-1}>
          <h3 className="section-title">Terminal</h3>
          <TerminalFont />
          <label className="settings-check">
            <input type="checkbox" checked={termSmoothing} onChange={(e) => setTermSmoothing(e.target.checked)} />
            System font smoothing in the terminal
          </label>
        </section>
        <section aria-label="Keyboard" tabIndex={-1}>
          <h3 className="section-title">Keyboard</h3>
          <label className="settings-check">
            <input type="checkbox" checked={keys} onChange={(e) => setKeys(e.target.checked)} />
            Single-key shortcuts
          </label>
        </section>
        <ChatDefaultsSettings />
        <GoalDefaults />
        <OfficeDefaults />
        <WalkthroughDefaults />
        <section aria-label="Native" tabIndex={-1}>
          <h3 className="section-title">Native</h3>
          <NativeRuntimeSettings />
          <NativeMCPSettings />
          <NativePermissionSettings />
          <NativeUsageSettings />
        </section>
      </div>
    </dialog>
  )
}
