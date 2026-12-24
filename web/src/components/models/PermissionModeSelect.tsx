import { useEffect, useRef, useState } from 'react'
import type { Session } from '../../lib/api'
import { isDangerousMode } from '../../lib/models'
import { useSessionStore } from '../../stores/session'
import './PermissionModeSelect.css'

// Levels go from inspection to unrestricted execution. Each preset keeps
// its adapter's own wire value and exact capability.
type AutonomyPreset = [value: string, label: string, summary: string]
const autonomy: Partial<Record<Session['agent'], AutonomyPreset>>[] = [
  {
    claude: ['plan', 'Plan only', 'Inspect the project and propose a plan'],
    codex: ['read-only', 'Read only', 'Inspect files in the read-only sandbox'],
    antigravity: ['plan', 'Plan only', 'Plan carefully before executing a task'],
    native: ['read-only', 'Read only', 'Use read-only tools'],
  },
  {
    claude: ['default', 'Ask before changes', 'Ask for approval when Claude requires it'],
    antigravity: ['default', 'Ask before changes', 'Ask before edits and commands, per your permission settings'],
    native: ['auto', 'Ask before changes', 'Ask before running tools that require approval'],
  },
  {
    claude: ['acceptEdits', 'Allow edits', 'Accept edits automatically and keep other approval checks'],
    codex: ['auto', 'Workspace', 'Allow workspace writes and ask for escalated access'],
    antigravity: ['accept-edits', 'Allow edits', 'Approve file edits in the workspace without asking'],
    native: ['safety-net', 'Safety Net', 'Auto-allow workspace edits and safe commands; prompt for risky operations'],
  },
  {
    antigravity: ['auto', 'Auto', 'Approve edits and safe commands; ask before irreversible actions'],
  },
  {
    claude: ['bypassPermissions', 'Full access', 'Skip Claude permission checks'],
    codex: ['full-access', 'Full access', 'Run without sandbox or approvals'],
    antigravity: ['full-access', 'Full access', 'Approve requests without asking'],
    native: ['full-access', 'Full access', 'Run tools without approval prompts'],
  },
]

const dangerTitle = "The agent won't ask before running commands or editing files"

// PermissionModeSelect chooses how the agent asks before acting. The new
// mode shows at once with a busy mark while it saves, and goes back if the
// server refuses it. A mode that never asks is confirmed in place first.
export default function PermissionModeSelect({ session }: { session: Session }) {
  const setMode = useSessionStore((s) => s.setPermissionMode)
  const [pending, setPending] = useState<string | null>(null)
  const [confirming, setConfirming] = useState<string | null>(null)
  const latest = useRef(0)
  const cancel = useRef<HTMLButtonElement>(null)
  const select = useRef<HTMLSelectElement>(null)
  // The safe answer takes focus when the question appears.
  useEffect(() => {
    if (confirming) cancel.current?.focus()
  }, [confirming])
  const antigravityFullAccess = session.agent === 'antigravity' && session.permissionMode === 'full-access'
  const locked = antigravityFullAccess && (session.status === 'running' || (session.backgroundTasks ?? 0) > 0)
  const value = (antigravityFullAccess ? session.permissionMode : pending ?? session.permissionMode) ?? ''
  const danger = isDangerousMode(value)
  const presets = autonomy.flatMap((level) => level[session.agent] ? [level[session.agent]!] : [])
  const selected = presets.find(([mode]) => mode === value)
  const label = (mode: string) => presets.find(([v]) => v === mode)?.[1] ?? mode
  const config = { claude: 'Claude', codex: 'Codex', native: 'Native', opencode: 'OpenCode', antigravity: 'Antigravity' }[session.agent]

  const change = async (mode: string) => {
    const ticket = ++latest.current
    setConfirming(null)
    setPending(mode)
    await setMode(session.id, mode)
    if (ticket === latest.current) setPending(null)
  }
  // Dismissing the question hands focus back to the select it came from.
  const dismiss = () => {
    setConfirming(null)
    select.current?.focus()
  }
  const choose = (mode: string) => {
    if (isDangerousMode(mode) && !isDangerousMode(value)) setConfirming(mode)
    else void change(mode)
  }

  return (
    <span className="mode-select">
      <label className="reviewer">
        {/* The word shows only where the settings stack, on a phone; inline,
            the choice names itself ("Default mode", "plan only"). */}
        <span className="tool-label" aria-hidden="true">
          Autonomy
        </span>
        <select
          ref={select}
          className={`field field-sm${danger ? ' mode-danger' : ''}`}
          aria-label="Permission mode"
          aria-busy={pending !== null || undefined}
          disabled={locked}
          title={locked ? `${dangerTitle}. Stop the turn and wait for background tasks to finish before changing this mode.` : danger ? dangerTitle : selected?.[2] ?? `Permission mode · default: as the ${config} config sets it`}
          value={value}
          onChange={(e) => choose(e.target.value)}
        >
          <option value="">Default mode</option>
          {presets.map(([v, text, summary]) => (
            <option key={v} value={v} title={summary}>
              {text}
            </option>
          ))}
        </select>
        {pending !== null && <span className="busy-mark" aria-hidden="true" />}
      </label>
      {confirming && (
        <span
          className="mode-confirm"
          role="group"
          aria-label={`Confirm ${label(confirming)}`}
          onKeyDown={(e) => {
            if (e.key === 'Escape') {
              e.stopPropagation()
              dismiss()
            }
          }}
        >
          <span>
            {label(confirming)}: the agent won't ask before acting.
            {/* Claude takes this mode only at start, so the session detaches. */}
            {session.agent === 'claude' && ' It restarts to apply it.'}
          </span>
          <button type="button" className="btn btn-xs btn-danger" onClick={() => void change(confirming)}>
            Switch
          </button>
          <button type="button" className="btn btn-xs" ref={cancel} onClick={dismiss}>
            Cancel
          </button>
        </span>
      )}
    </span>
  )
}
