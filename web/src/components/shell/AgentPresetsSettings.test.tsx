import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { resetStore, useSessionStore } from '../../stores/session'
import AgentPresetsSettings from './AgentPresetsSettings'

const catalog = {
  sets: [
    { name: 'default', description: 'All standard', groups: ['files'] },
    { name: 'read-only', description: 'Read only', groups: ['plan'] },
  ],
  groups: ['files', 'plan'],
  tools: [{ name: 'read', group: 'files' }],
}

const initial = {
  project: '/repo',
  presets: [
    { id: 'default', name: 'Default', agent: 'native', scope: 'builtin', builtIn: true, toolSets: ['default'] },
    { id: 'reviewer', name: 'Reviewer', agent: 'native', scope: 'builtin', builtIn: true, toolSets: ['read-only'] },
    { id: 'custom', name: 'Custom', description: 'Mine', agent: 'native', scope: 'personal', builtIn: false, instructions: 'Review', toolSets: ['read-only'], excludeTools: ['bash'], commands: [{ name: 'explain', prompt: 'Explain $ARGUMENTS' }], hooks: [{ event: 'tool.before', command: '/bin/true' }] },
  ],
}

beforeEach(() => {
  resetStore()
  useSessionStore.setState({ activeId: 's1' })
})

afterEach(() => vi.unstubAllGlobals())

function stubApi(overrides: Record<string, Response[]> = {}) {
  const queues: Record<string, Response[]> = {}
  for (const [key, list] of Object.entries(overrides)) queues[key] = [...list]
  return vi.fn(async (url: string, init?: RequestInit) => {
    const key = `${init?.method ?? 'GET'} ${url}`
    const queue = queues[key]
    if (queue?.length) return queue.shift()!
    if (url.startsWith('/api/agent-presets') && (!init?.method || init.method === 'GET')) return Response.json(initial)
    if (url === '/api/native/tool-sets') return Response.json(catalog)
    if (url.startsWith('/api/agent-presets/') && init?.method === 'PUT') {
      const body = JSON.parse(String(init.body)) as Record<string, unknown>
      return Response.json({ project: '/repo', presets: [...initial.presets.filter((p) => p.id !== body.id), { ...body, scope: url.includes('/project/') ? 'project' : 'personal', builtIn: false }] })
    }
    if (url.startsWith('/api/agent-presets/') && init?.method === 'DELETE') {
      const id = decodeURIComponent(url.split('/')[4]!.split('?')[0]!)
      return Response.json({ project: '/repo', presets: initial.presets.filter((p) => p.id !== id) })
    }
    return Response.json({ error: 'unexpected request' }, { status: 500 })
  })
}

it('lists presets, keeps builtin read-only, and creates edits and deletes personal presets', async () => {
  const fetch = stubApi()
  vi.stubGlobal('fetch', fetch)
  const user = userEvent.setup()
  render(<AgentPresetsSettings />)
  expect(await screen.findByText('Custom')).toBeInTheDocument()
  expect(fetch).toHaveBeenCalledWith('/api/agent-presets?session=s1', expect.anything())
  expect(fetch).toHaveBeenCalledWith('/api/native/tool-sets', expect.anything())
  const builtin = screen.getByRole('group', { name: 'Reviewer, builtin' })
  expect(within(builtin).queryByRole('button', { name: 'Edit' })).toBeNull()
  expect(within(builtin).queryByRole('button', { name: 'Delete' })).toBeNull()
  expect(within(builtin).getByText('read-only')).toBeInTheDocument()
  const custom = screen.getByRole('group', { name: 'Custom, personal' })
  expect(within(custom).getByText(/except bash/)).toBeInTheDocument()

  await user.click(screen.getByRole('button', { name: 'Add preset' }))
  await user.type(screen.getByLabelText('Preset id'), 'review2')
  await user.type(screen.getByLabelText('Name'), 'Review two')
  await user.type(screen.getByLabelText('Persona / instructions'), 'Be strict')
  await user.click(screen.getByLabelText(/read-only/))
  await user.type(screen.getByLabelText('Exclude tools, one per line'), 'write\nbash')
  // Add a structured command hook with tool filter
  await user.click(screen.getByRole('button', { name: 'Add hook' }))
  await user.type(screen.getByLabelText('Hook 1 name'), 'Guard bash')
  await user.type(screen.getByLabelText('Hook 1 command'), '/bin/true')
  await user.type(screen.getByLabelText('Hook 1 tool filter'), 'bash, mcp_*')
  await user.click(screen.getByRole('button', { name: 'Add command' }))
  await user.type(screen.getByLabelText('Command 1 name'), 'explain')
  await user.type(screen.getByLabelText('Command 1 prompt'), 'Explain $ARGUMENTS')
  await user.click(screen.getByRole('button', { name: 'Save preset' }))
  expect(await screen.findByText('Review two')).toBeInTheDocument()
  const put = fetch.mock.calls.find(([, init]) => init?.method === 'PUT')
  expect(put?.[0]).toBe('/api/agent-presets/personal/review2?session=s1')
  expect(JSON.parse(String(put?.[1]?.body))).toMatchObject({
    id: 'review2', name: 'Review two', agent: 'native', instructions: 'Be strict',
    toolSets: ['default', 'read-only'], excludeTools: ['write', 'bash'],
    commands: [{ name: 'explain', prompt: 'Explain $ARGUMENTS' }],
    hooks: [{ name: 'Guard bash', event: 'tool.before', command: '/bin/true', timeoutSeconds: 10, tools: ['bash', 'mcp_*'] }],
  })

  await user.click(within(screen.getByRole('group', { name: 'Custom, personal' })).getByRole('button', { name: 'Edit' }))
  const name = screen.getByLabelText('Name')
  expect(name).toHaveValue('Custom')
  await user.clear(name)
  await user.type(name, 'Custom edited')
  await user.click(screen.getByRole('button', { name: 'Save preset' }))
  await waitFor(() => expect(fetch.mock.calls.some(([url, init]) => String(url) === '/api/agent-presets/personal/custom?session=s1' && init?.method === 'PUT')).toBe(true))

  const edited = await screen.findByRole('group', { name: 'Custom edited, personal' })
  await user.click(within(edited).getByRole('button', { name: 'Delete' }))
  await waitFor(() => expect(screen.queryByText('Custom edited')).toBeNull())
  expect(fetch.mock.calls.some(([url, init]) => String(url) === '/api/agent-presets/personal/custom?session=s1' && init?.method === 'DELETE')).toBe(true)
})

it('shows load errors with a retry', async () => {
  const fetch = stubApi({ 'GET /api/agent-presets?session=s1': [Response.json({ error: 'Could not load presets' }, { status: 500 })] })
  vi.stubGlobal('fetch', fetch)
  const user = userEvent.setup()
  render(<AgentPresetsSettings />)
  expect(await screen.findByRole('alert')).toHaveTextContent('Could not load presets')
  await user.click(screen.getByRole('button', { name: 'Retry' }))
  expect(await screen.findByText('Custom')).toBeInTheDocument()
})
