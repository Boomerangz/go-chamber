import { useState } from 'react'
import * as api from '../../lib/api'
import { describeError } from '../../stores/notices'

export const HOOK_EVENTS: { value: api.PresetHookEvent; label: string; toolEvent?: boolean }[] = [
  { value: 'turn.before', label: 'turn.before — before user turn' },
  { value: 'turn.after', label: 'turn.after — after turn finishes' },
  { value: 'step.before', label: 'step.before — before model request' },
  { value: 'step.after', label: 'step.after — after model reply' },
  { value: 'tool.before', label: 'tool.before — before tool execution', toolEvent: true },
  { value: 'tool.after', label: 'tool.after — after tool execution', toolEvent: true },
]

export function isToolHookEvent(event: api.PresetHookEvent): boolean {
  return event === 'tool.before' || event === 'tool.after'
}

export function splitLines(value: string): string[] {
  return value.split('\n').map((line) => line.trim()).filter(Boolean)
}

export function splitToolPatterns(value: string): string[] {
  return value.split(/[\n,]+/).map((item) => item.trim()).filter(Boolean)
}

export function HookTestOutput({ result }: { result: api.NativeHookTestResult }) {
  return (
    <div className={`hook-test-result${result.ok ? ' is-ok' : ' is-err'}`} role="status" aria-label="Hook test result">
      <div className="hook-test-head">
        <strong>{result.skipped ? 'Skipped' : result.ok ? 'Passed' : 'Failed'}</strong>
        <span>exit {result.exitCode} · {result.durationMs} ms</span>
        {result.decision && <span className="settings-badge">decision: {result.decision}</span>}
      </div>
      {result.reason && <p className="settings-detail">Reason: {result.reason}</p>}
      {result.feedback && <p className="settings-detail">{result.feedback}</p>}
      {result.instructions && <p className="settings-detail">Instructions: {result.instructions}</p>}
      {result.error && <p className="settings-error">{result.error}</p>}
      {result.stdout && <pre className="hook-test-io">stdout: {result.stdout}</pre>}
      {result.stderr && <pre className="hook-test-io">stderr: {result.stderr}</pre>}
    </div>
  )
}

interface Props {
  hooks: api.PresetHook[]
  onChange: (hooks: api.PresetHook[]) => void
  disabled?: boolean
  location?: api.PresetLocation
}

export default function HookListEditor({ hooks, onChange, disabled, location }: Props) {
  const [testingIndex, setTestingIndex] = useState<number | null>(null)
  const [results, setResults] = useState<Record<number, api.NativeHookTestResult>>({})
  const [testError, setTestError] = useState<Record<number, string>>({})
  const [toolsText, setToolsText] = useState<Record<number, string>>({})

  const update = (index: number, patch: Partial<api.PresetHook>) => {
    onChange(hooks.map((hook, i) => (i === index ? { ...hook, ...patch } : hook)))
  }

  const remove = (index: number) => {
    onChange(hooks.filter((_, i) => i !== index))
    setResults({})
    setTestError({})
    setToolsText({})
  }

  const add = () => {
    onChange([...hooks, { name: '', event: 'tool.before', command: '', args: [], timeoutSeconds: 10, tools: [], enabled: true }])
  }

  const runTest = async (index: number) => {
    const hook = hooks[index]
    if (!hook) return
    setTestingIndex(index)
    setTestError((prev) => ({ ...prev, [index]: '' }))
    try {
      const res = await api.testNativeHook(hook, hook.tools?.[0] || 'bash', location)
      setResults((prev) => ({ ...prev, [index]: res }))
    } catch (err) {
      setTestError((prev) => ({ ...prev, [index]: describeError(err) }))
    } finally {
      setTestingIndex(null)
    }
  }

  return (
    <div className="hook-list-editor" role="group" aria-label="Preset hooks">
      <div className="hook-list-header">
        <span className="settings-label">Command hooks</span>
        <button type="button" className="btn btn-xs" disabled={disabled} onClick={add}>Add hook</button>
      </div>
      {hooks.length === 0 && <p className="settings-detail">No command hooks in this preset.</p>}
      {hooks.map((hook, index) => {
        const enabled = hook.enabled !== false
        const showTools = isToolHookEvent(hook.event)
        return (
          <div className="hook-card" key={index}>
            <div className="hook-card-row">
              <input
                className="field field-sm"
                aria-label={`Hook ${index + 1} name`}
                placeholder="Name (optional)"
                disabled={disabled}
                value={hook.name ?? ''}
                onChange={(e) => update(index, { name: e.target.value })}
              />
              <select
                className="field field-sm"
                aria-label={`Hook ${index + 1} event`}
                disabled={disabled}
                value={hook.event}
                onChange={(e) => update(index, { event: e.target.value as api.PresetHookEvent })}
              >
                {HOOK_EVENTS.map((ev) => <option key={ev.value} value={ev.value}>{ev.label}</option>)}
              </select>
              <label className="hook-inline-toggle">
                <input
                  type="checkbox"
                  className="settings-switch"
                  aria-label={`Hook ${index + 1} enabled`}
                  disabled={disabled}
                  checked={enabled}
                  onChange={(e) => update(index, { enabled: e.target.checked })}
                />
              </label>
            </div>
            <div className="hook-card-row">
              <input
                className="field field-sm"
                aria-label={`Hook ${index + 1} command`}
                placeholder="Executable path (e.g. /usr/local/bin/lint-hook)"
                required
                disabled={disabled}
                value={hook.command}
                onChange={(e) => update(index, { command: e.target.value })}
              />
              <input
                className="field field-sm hook-timeout-input"
                type="number"
                min={1}
                max={60}
                aria-label={`Hook ${index + 1} timeout seconds`}
                placeholder="10s"
                disabled={disabled}
                value={hook.timeoutSeconds ?? 10}
                onChange={(e) => update(index, { timeoutSeconds: Number(e.target.value) || 10 })}
              />
            </div>
            <textarea
              className="field field-sm"
              rows={2}
              aria-label={`Hook ${index + 1} arguments`}
              placeholder="Arguments (one per line)"
              disabled={disabled}
              value={(hook.args ?? []).join('\n')}
              onChange={(e) => update(index, { args: e.target.value === '' ? [] : e.target.value.split('\n') })}
            />
            {showTools && (
              <input
                className="field field-sm"
                aria-label={`Hook ${index + 1} tool filter`}
                placeholder="Tool filter glob patterns (optional, e.g. bash, edit, mcp_*)"
                disabled={disabled}
                value={toolsText[index] ?? (hook.tools ?? []).join(', ')}
                onChange={(e) => {
                  const raw = e.target.value
                  setToolsText((prev) => ({ ...prev, [index]: raw }))
                  update(index, { tools: splitToolPatterns(raw) })
                }}
              />
            )}
            <div className="agent-presets-actions">
              <button
                type="button"
                className="btn btn-xs"
                disabled={disabled || testingIndex === index || !hook.command.trim()}
                onClick={() => void runTest(index)}
              >
                {testingIndex === index ? 'Testing…' : 'Test hook'}
              </button>
              <button type="button" className="btn btn-xs" disabled={disabled} onClick={() => remove(index)}>Remove hook</button>
            </div>
            {testError[index] && <p role="alert" className="settings-error">{testError[index]}</p>}
            {results[index] && <HookTestOutput result={results[index]} />}
          </div>
        )
      })}
    </div>
  )
}
