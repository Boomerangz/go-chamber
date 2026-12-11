import { useEffect } from 'react'
import { useLayoutStore } from '../../stores/layout'
import { useSessionStore } from '../../stores/session'

export function WalkthroughModel({ label, value, disabled, onChange }: {
  label: string
  value: string
  disabled?: boolean
  onChange: (model: string) => void
}) {
  const catalog = useSessionStore((s) => s.models.native)
  const load = useSessionStore((s) => s.loadModels)
  useEffect(() => { void load('native') }, [load])
  const models = catalog?.filter((model) => model.structuredOutput)
  return <select className="field field-sm" aria-label={label} value={value} disabled={disabled} onChange={(event) => onChange(event.target.value)}>
    <option value="">Automatic</option>
    {value && !models?.some((model) => model.id === value) && <option value={value}>{value}</option>}
    {models?.map((model) => <option key={model.id} value={model.id}>{model.name} · {model.id}</option>)}
  </select>
}

export function WalkthroughDefaults() {
  const model = useLayoutStore((s) => s.walkthroughModel)
  const setModel = useLayoutStore((s) => s.setWalkthroughModel)
  return <section aria-label="Changes walkthrough">
    <h4 className="section-title">Changes walkthrough</h4>
    <label className="settings-row" data-setting="walkthrough-model">
      <span className="settings-label">Default model</span>
      <WalkthroughModel label="Default walkthrough model" value={model} onChange={setModel} />
    </label>
  </section>
}
