import { useEffect, useState } from 'react'
import * as api from '../../lib/api'
import type { Session } from '../../lib/api'
import { useSessionStore } from '../../stores/session'

// PresetSelect switches a Native session's preset; the change applies from
// the next turn (the idle runtime is retired, a running turn is not cut off).
export default function PresetSelect({ session }: { session: Session }) {
  const setPreset = useSessionStore((s) => s.setSessionPreset)
  const [presets, setPresets] = useState<api.AgentPresetEntry[]>([])
  const [pending, setPending] = useState<string | null>(null)

  useEffect(() => {
    if (session.agent !== 'native') return
    const controller = new AbortController()
    void api.listAgentPresets({ session: session.id }, controller.signal).then(
      (result) => { if (!controller.signal.aborted) setPresets(result.presets) },
      () => {},
    )
    return () => controller.abort()
  }, [session.id, session.agent])

  if (session.agent !== 'native') return null
  const selected = pending ?? session.preset ?? ''
  const value = selected === 'default' ? '' : selected
  const options = presets.filter((entry) => !(entry.builtIn && entry.id === 'default'))
  const missing = value !== '' && presets.length > 0 && !options.some((entry) => entry.id === value)
  const change = async (preset: string) => {
    setPending(preset)
    try {
      await setPreset(session.id, preset)
    } finally {
      setPending(null)
    }
  }
  return (
    <label className="reviewer">
      <span className="tool-label" aria-hidden="true">Preset</span>
      <select
        className="field field-sm"
        aria-label="Agent preset"
        title="Agent preset · changes apply from the next turn"
        aria-busy={pending !== null || undefined}
        value={value}
        onChange={(event) => { if (pending === null) void change(event.target.value) }}
      >
        <option value="">Default</option>
        {missing && <option value={value}>{value} (unavailable)</option>}
        {options.map((entry) => (
          <option key={`${entry.scope}:${entry.id}`} value={entry.id}>
            {entry.name}{entry.scope === 'builtin' ? '' : ` · ${entry.scope}`}
          </option>
        ))}
      </select>
      {pending !== null && <span className="busy-mark" aria-hidden="true" />}
    </label>
  )
}
