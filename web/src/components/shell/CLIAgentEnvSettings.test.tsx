import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import * as api from '../../lib/api'
import { useCLIs } from '../../lib/clis'
import CLIAgentEnvSettings from './CLIAgentEnvSettings'

beforeEach(() => {
  useCLIs.setState({
    clis: [
      { agent: 'claude', found: true, path: '/bin/claude' },
      { agent: 'codex', found: true, path: '/bin/codex' },
      { agent: 'antigravity', found: true, path: '/bin/agy' },
      { agent: 'opencode', found: true, path: '/bin/opencode' },
      { agent: 'native', found: true },
    ],
  })
})

afterEach(() => {
  vi.restoreAllMocks()
})

it('calls the CLI env REST endpoints via api helpers', async () => {
  const fetchMock = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const url = String(input)
    if (url.endsWith('/api/settings/cli-env') && (!init?.method || init.method === 'GET')) {
      return new Response(JSON.stringify({
        agents: { claude: [{ name: 'HTTPS_PROXY', value: 'http://proxy:8080' }], codex: [], opencode: [], antigravity: [] },
      }), { status: 200, headers: { 'Content-Type': 'application/json' } })
    }
    if (url.endsWith('/api/settings/cli-env/codex') && init?.method === 'PUT') {
      const body = JSON.parse(String(init.body))
      return new Response(JSON.stringify({
        agent: 'codex',
        variables: body.variables.map((v: { name: string; value?: string; secret?: boolean }) =>
          v.secret ? { name: v.name, secret: true, hasValue: true } : { name: v.name, value: v.value ?? '' },
        ),
      }), { status: 200, headers: { 'Content-Type': 'application/json' } })
    }
    return new Response('not found', { status: 404 })
  })

  const loaded = await api.getCLIEnvSettings()
  expect(loaded.agents.claude).toEqual([{ name: 'HTTPS_PROXY', value: 'http://proxy:8080' }])

  const saved = await api.saveCLIEnvSettings('codex', [
    { name: 'OPENAI_BASE_URL', value: 'https://gw.example/v1', secret: false },
    { name: 'OPENAI_API_KEY', value: 'sk-secret', secret: true },
  ])
  expect(saved.agent).toBe('codex')
  expect(saved.variables[1]).toEqual({ name: 'OPENAI_API_KEY', secret: true, hasValue: true })
  expect(fetchMock).toHaveBeenCalledTimes(2)
})

it('manages per-agent plain and write-only secret environment variables', async () => {
  vi.spyOn(api, 'getCLIEnvSettings').mockResolvedValue({
    agents: {
      claude: [
        { name: 'ANTHROPIC_BASE_URL', value: 'https://old.example' },
        { name: 'ANTHROPIC_AUTH_TOKEN', secret: true, hasValue: true },
      ],
      codex: [],
      antigravity: [],
      opencode: [],
    },
  })
  const save = vi.spyOn(api, 'saveCLIEnvSettings').mockImplementation(async (agent, variables) => ({
    agent,
    variables: variables.map((v) => (v.secret ? { name: v.name.trim(), secret: true, hasValue: true } : { name: v.name.trim(), value: v.value ?? '' })),
  }))

  render(<CLIAgentEnvSettings />)

  const region = within(screen.getByRole('region', { name: 'CLI environment variables' }))
  expect(await region.findByDisplayValue('ANTHROPIC_BASE_URL')).toBeVisible()
  expect(region.getByDisplayValue('https://old.example')).toBeVisible()
  // Secret value is write-only: not rendered in an input until Replace is clicked.
  expect(region.getByText(/Saved secret/)).toBeVisible()

  // Edit plain variable while keeping existing secret untouched.
  const urlVal = region.getByDisplayValue('https://old.example')
  await userEvent.clear(urlVal)
  await userEvent.type(urlVal, 'https://new.example')
  await userEvent.click(region.getByRole('button', { name: 'Save Claude environment' }))

  expect(save).toHaveBeenCalledWith('claude', [
    { name: 'ANTHROPIC_BASE_URL', value: 'https://new.example', secret: false },
    { name: 'ANTHROPIC_AUTH_TOKEN', secret: true },
  ])
  expect(await region.findByRole('status')).toHaveTextContent('Claude environment saved')

  // Replace the saved secret value, then cancel with Keep current, then replace for real.
  await userEvent.click(region.getByRole('button', { name: 'Replace' }))
  const secretInput = region.getByPlaceholderText('New secret value')
  await userEvent.type(secretInput, 'discarded')
  await userEvent.click(region.getByRole('button', { name: 'Keep current' }))
  expect(region.getByText(/Saved secret/)).toBeVisible()

  await userEvent.click(region.getByRole('button', { name: 'Replace' }))
  await userEvent.type(region.getByPlaceholderText('New secret value'), 'sk-rotated')
  await userEvent.click(region.getByRole('button', { name: 'Save Claude environment' }))
  expect(save).toHaveBeenLastCalledWith('claude', [
    { name: 'ANTHROPIC_BASE_URL', value: 'https://new.example', secret: false },
    { name: 'ANTHROPIC_AUTH_TOKEN', value: 'sk-rotated', secret: true },
  ])

  // Switch to Antigravity tab and add plain + secret variables.
  await userEvent.click(region.getByRole('radio', { name: /Antigravity/ }))
  expect(region.getByText('No custom environment variables for Antigravity.')).toBeVisible()

  await userEvent.click(region.getByRole('button', { name: 'Add variable' }))
  const nameInputs = region.getAllByPlaceholderText('HTTPS_PROXY')
  await userEvent.type(nameInputs[0]!, 'HTTPS_PROXY')
  await userEvent.type(region.getByPlaceholderText('Value'), 'http://127.0.0.1:8888')

  await userEvent.click(region.getByRole('button', { name: 'Add variable' }))
  const updatedNames = region.getAllByPlaceholderText('HTTPS_PROXY')
  await userEvent.type(updatedNames[1]!, 'PROXY_SECRET')
  const secretToggles = region.getAllByRole('checkbox', { name: 'Secret' })
  await userEvent.click(secretToggles[1]!)
  // Save is disabled while new secret value is empty.
  expect(region.getByRole('button', { name: 'Save Antigravity environment' })).toBeDisabled()

  await userEvent.type(region.getByPlaceholderText('Secret value'), 's3cr3t-agy')
  await userEvent.click(region.getByRole('button', { name: 'Save Antigravity environment' }))
  expect(save).toHaveBeenLastCalledWith('antigravity', [
    { name: 'HTTPS_PROXY', value: 'http://127.0.0.1:8888', secret: false },
    { name: 'PROXY_SECRET', value: 's3cr3t-agy', secret: true },
  ])
})
