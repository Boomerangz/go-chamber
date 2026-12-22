import { useEffect, useState, type FormEvent } from 'react'
import { getChatDefaults, saveChatDefaults, type AgentKind, type ChatDefaults } from '../../lib/api'
import { isAgentEnabled, missingCLIs, useCLIs } from '../../lib/clis'
import { describeError } from '../../stores/notices'
import { modelCatalogKey, useSessionStore } from '../../stores/session'

const agents: [AgentKind, string][] = [['native', 'Native'], ['claude', 'Claude'], ['codex', 'Codex'], ['opencode', 'OpenCode'], ['antigravity', 'Antigravity']]

export default function ChatDefaultsSettings() {
  const [saved, setSaved] = useState<ChatDefaults>()
  const [draft, setDraft] = useState<ChatDefaults>()
  const [pending, setPending] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [modelQuery, setModelQuery] = useState('')
  const [reload, setReload] = useState(0)
  const clis = useCLIs((s) => s.clis)
  const unavailable = missingCLIs(clis)
  const agent = draft?.agent
  const key = agent && modelCatalogKey(agent)
  const models = useSessionStore((s) => key ? s.models[key] : undefined)
  const modelsStatus = useSessionStore((s) => key ? s.modelsStatus[key] : undefined)
  const modelsError = useSessionStore((s) => key ? s.modelsError[key] : undefined)
  const loadModels = useSessionStore((s) => s.loadModels)

  useEffect(() => {
    let live = true
    void getChatDefaults().then((value) => {
      if (!live) return
      setSaved(value)
      setDraft(value)
    }).catch((err) => {
      if (live) setError(describeError(err))
    })
    return () => { live = false }
  }, [reload])

  useEffect(() => {
    if (agent) void loadModels(agent)
  }, [agent, loadModels])

  const update = (next: ChatDefaults) => {
    setDraft(next)
    setNotice('')
    setError('')
  }
  const model = models?.find((item) => item.id === draft?.model)
  const filter = modelQuery.trim().toLowerCase()
  const matchingModels = models?.filter((item) => item.id === draft?.model || `${item.name} ${item.id} ${item.provider ?? ''}`.toLowerCase().includes(filter))
  const efforts = model?.efforts ?? []
  const dirty = !!draft && (draft.agent !== saved?.agent || draft.model !== saved.model || draft.effort !== saved.effort)

  const submit = async (event: FormEvent) => {
    event.preventDefault()
    if (!draft || pending || !dirty) return
    setPending(true)
    setError('')
    try {
      const value = await saveChatDefaults(draft)
      setSaved(value)
      setDraft(value)
      setNotice('Chat defaults saved')
    } catch (err) {
      setError(describeError(err))
    } finally {
      setPending(false)
    }
  }

  return <section aria-label="Chat defaults" data-setting="chat-defaults" tabIndex={-1}>
    <h4 className="section-title">Chat defaults</h4>
    <p className="settings-detail">Applies to new chats created outside a project.</p>
    {draft ? <form className="chat-defaults-form" onSubmit={(event) => void submit(event)}>
      <label className="settings-row">
        <span className="settings-label">Agent</span>
        <select className="field field-sm" value={draft.agent} disabled={pending}
          onChange={(event) => {
            setModelQuery('')
            update({ agent: event.target.value as AgentKind, model: '', effort: '' })
          }}>
          {agents.filter(([id]) => id === draft.agent || isAgentEnabled(clis, id)).map(([id, name]) => <option key={id} value={id} disabled={unavailable.includes(id)}>{name}</option>)}
        </select>
      </label>
      {!!models?.length && <label className="settings-row">
        <span className="settings-label">Search models</span>
        <input type="search" className="field field-sm" value={modelQuery} onChange={(event) => setModelQuery(event.target.value)} placeholder="Model or provider" />
      </label>}
      <label className="settings-row">
        <span className="settings-label">Model</span>
        <select className="field field-sm" value={draft.model} disabled={pending} onChange={(event) => update({ ...draft, model: event.target.value, effort: '' })}>
          <option value="">Use new session model</option>
          {draft.model && !model && <option value={draft.model}>{draft.model}</option>}
          {matchingModels?.map((item) => <option key={item.id} value={item.id}>{item.name} · {item.id}</option>)}
        </select>
      </label>
      {(efforts.length > 0 || draft.effort) && <label className="settings-row">
        <span className="settings-label">Reasoning effort</span>
        <select className="field field-sm" value={draft.effort} disabled={pending} onChange={(event) => update({ ...draft, effort: event.target.value })}>
          <option value="">Use last effort for this model</option>
          {draft.effort && !efforts.includes(draft.effort) && <option value={draft.effort}>{draft.effort}</option>}
          {efforts.map((effort) => <option key={effort} value={effort}>{effort}</option>)}
        </select>
      </label>}
      {modelsStatus === 'loading' && <p>Loading models…</p>}
      {modelsError && <p>{modelsError} <button type="button" className="btn btn-xs" onClick={() => void loadModels(draft.agent, undefined, true)}>Retry models</button></p>}
      <div className="chat-defaults-actions">
        <button type="submit" className={dirty ? 'btn btn-xs btn-primary' : 'btn btn-xs'} disabled={!dirty || pending}>Save chat defaults</button>
        {notice && <span role="status" className="settings-saved">{notice}</span>}
      </div>
    </form> : !error && <p>Loading chat defaults…</p>}
    {error && <p role="alert">{error}{!draft && <> <button type="button" className="btn btn-xs" onClick={() => { setError(''); setReload(reload + 1) }}>Retry</button></>}</p>}
  </section>
}
