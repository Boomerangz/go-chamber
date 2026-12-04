import { useId, type ReactNode } from 'react'
import { ChevronDown, X } from 'lucide-react'
import { icon } from '../icon'

export default function WorkflowDetails({ compact, label, children }: {
  compact: boolean
  label: string
  children: ReactNode
}) {
  const id = useId()
  if (!compact) return children
  return <>
    <button type="button" className="btn btn-ghost workflow-trigger" popoverTarget={id} title={label}>
      <span>{label}</span><ChevronDown {...icon(12)} />
    </button>
    <div popover="auto" id={id} className="workflow-details">
      <header><strong>{label}</strong>
        <button type="button" className="btn btn-ghost btn-icon" aria-label="Close details" popoverTarget={id}
          popoverTargetAction="hide"><X {...icon(16)} /></button>
      </header>
      {children}
    </div>
  </>
}
