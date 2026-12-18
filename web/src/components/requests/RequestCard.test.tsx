import { fireEvent, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { fail, resetNotices } from '../../stores/notices'
import RequestCard from './RequestCard'
import * as api from '../../lib/api'
import type { RequestAnswerInput, SessionRequest } from '../../lib/api'


const permission: SessionRequest = {
  id: 'r1',
  sessionId: 's1',
  kind: 'permission',
  state: 'pending',
  title: 'Run command',
  prompt: 'Claude wants to run',
  payload: {
    toolName: 'Bash',
    input: { command: 'ls' },
    suggestions: [{ type: 'addRules' }],
  },
}

const question: SessionRequest = {
  id: 'q1',
  sessionId: 's1',
  kind: 'question',
  state: 'pending',
  payload: {
    input: {
      questions: [
        {
          question: 'Pick?',
          header: 'H',
          multiSelect: false,
          options: [{ label: 'Alpha', description: 'first' }, { label: 'Beta' }],
        },
      ],
    },
  },
}

function setup(request: SessionRequest) {
  const onRespond = vi.fn<(sessionId: string, requestId: string, answer: RequestAnswerInput) => void>()
  const { container } = render(<RequestCard request={request} onRespond={onRespond} />)
  return { onRespond, container }
}

describe('RequestCard headings', () => {
  it('names every card with a heading, for jumping between them', () => {
    const { container } = setup(permission)
    expect(screen.getByRole('heading', { level: 3, name: 'Requires approval Run command' })).toBeInTheDocument()
    container.remove()
    setup(question)
    expect(screen.getByRole('heading', { level: 3, name: 'Requires answer Question' })).toBeInTheDocument()
  })
})

describe('RequestCard permission', () => {
  it('renders the prompt and responds to allow', async () => {
    const { onRespond } = setup(permission)
    expect(screen.getByText('Run command')).toBeInTheDocument()
    expect(screen.getByText('Claude wants to run')).toBeInTheDocument()
    expect(screen.getByText('Bash')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Allow' }))
    expect(onRespond).toHaveBeenCalledWith('s1', 'r1', { behavior: 'allow' })
  })

  it('offers allow-for-session when the agent suggested rules', async () => {
    const { onRespond } = setup(permission)
    await userEvent.click(screen.getByRole('button', { name: /^Allow (\S+ )?for session$/ }))
    expect(onRespond).toHaveBeenCalledWith('s1', 'r1', { behavior: 'allow', allowForSession: true })
  })

  it('prints its keys lowercase, as the help sheet does: a capital reads as Shift', () => {
    const { container } = setup(permission)
    expect([...container.querySelectorAll('kbd')].map((k) => k.textContent)).toEqual(['a', 's', 'd'])
  })

  it('hides allow-for-session without suggestions', () => {
    setup({ ...permission, payload: { toolName: 'Bash', input: {} } })
    expect(screen.queryByRole('button', { name: /^Allow (\S+ )?for session$/ })).toBeNull()
  })

  it('denies with an optional reason', async () => {
    const { onRespond } = setup(permission)
    await userEvent.click(screen.getByRole('button', { name: 'Deny' }))
    await userEvent.type(screen.getByLabelText('Deny reason'), 'not now')
    await userEvent.click(screen.getByRole('button', { name: 'Confirm deny' }))
    expect(onRespond).toHaveBeenCalledWith('s1', 'r1', { behavior: 'deny', message: 'not now' })
  })
})

describe('RequestCard prompt', () => {
  it('drops a prompt that only repeats the command shown below it', () => {
    const { container } = setup({ ...permission, prompt: 'Claude wants to run:  rm -rf build\n&& ls', payload: { toolName: 'Bash', input: { command: 'rm -rf build && ls' } } })
    expect(container.querySelector('.request-prompt')).toBeNull()
    expect(container.querySelector('.request-cmd, pre')).toHaveTextContent('rm -rf build && ls')
  })

  it('keeps a prompt that says more than the command', () => {
    const { container } = setup({ ...permission, prompt: 'Claude wants to delete the build folder', payload: { toolName: 'Bash', input: { command: 'rm -rf build' } } })
    expect(container.querySelector('.request-prompt')).toHaveTextContent('delete the build folder')
  })
})

describe('RequestCard question', () => {
  it('submits a single-choice answer', async () => {
    const { onRespond } = setup(question)
    expect(screen.getByText('Pick?')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('radio', { name: /Alpha/ }))
    await userEvent.click(screen.getByRole('button', { name: 'Submit' }))
    expect(onRespond).toHaveBeenCalledWith('s1', 'q1', { behavior: 'allow', answers: { 'Pick?': ['Alpha'] } })
  })

  it('submits free-form other answers', async () => {
    const { onRespond } = setup(question)
    await userEvent.type(screen.getByLabelText('Other Pick?'), 'Gamma')
    await userEvent.click(screen.getByRole('button', { name: 'Submit' }))
    expect(onRespond).toHaveBeenCalledWith('s1', 'q1', { behavior: 'allow', answers: { 'Pick?': ['Gamma'] } })
  })

  it('collects multiple selections', async () => {
    const multi: SessionRequest = {
      ...question,
      payload: {
        input: {
          questions: [
            {
              question: 'Pick many?',
              multiSelect: true,
              options: [{ label: 'Alpha' }, { label: 'Beta' }],
            },
          ],
        },
      },
    }
    const { onRespond } = setup(multi)
    await userEvent.click(screen.getByRole('checkbox', { name: /Alpha/ }))
    await userEvent.click(screen.getByRole('checkbox', { name: /Beta/ }))
    await userEvent.click(screen.getByRole('button', { name: 'Submit' }))
    expect(onRespond).toHaveBeenCalledWith('s1', 'q1', {
      behavior: 'allow',
      answers: { 'Pick many?': ['Alpha', 'Beta'] },
    })
  })
})

describe('RequestCard audit fixes', () => {
  it.each(['codex','native'] as const)('offers allow-for-session for %s permissions without suggestions', async (agent) => {
    const onRespond = vi.fn()
    render(<RequestCard request={{ ...permission, payload: { toolName: 'command', input: {} } }} agent={agent} onRespond={onRespond} />)
    await userEvent.click(screen.getByRole('button', { name: /^Allow (\S+ )?for session$/ }))
    expect(onRespond).toHaveBeenCalledWith('s1', 'r1', { behavior: 'allow', allowForSession: true })
  })

  it('sends one answer for a single-choice question when other is typed', async () => {
    const { onRespond } = setup(question)
    await userEvent.click(screen.getByRole('radio', { name: /Alpha/ }))
    await userEvent.type(screen.getByLabelText('Other Pick?'), 'Gamma')
    await userEvent.click(screen.getByRole('button', { name: 'Submit' }))
    expect(onRespond).toHaveBeenCalledWith('s1', 'q1', { behavior: 'allow', answers: { 'Pick?': ['Gamma'] } })
  })

  it('keeps radio groups of two cards with the same question apart', async () => {
    render(
      <>
        <RequestCard request={question} onRespond={vi.fn()} />
        <RequestCard request={{ ...question, id: 'q2' }} onRespond={vi.fn()} />
      </>,
    )
    const radios = screen.getAllByRole('radio', { name: /Alpha/ })
    await userEvent.click(radios[0]!)
    await userEvent.click(radios[1]!)
    expect(radios[0]).toBeChecked()
    expect(radios[1]).toBeChecked()
  })

  it('renders an elicitation form and accepts with content', async () => {
    const elicitation: SessionRequest = {
      id: 'e1', sessionId: 's1', kind: 'elicitation', state: 'pending', title: 'Need details',
      payload: {
        message: 'Fill in',
        requestedSchema: {
          type: 'object',
          required: ['name'],
          properties: {
            name: { type: 'string', title: 'Name' },
            count: { type: 'integer', title: 'Count' },
            ok: { type: 'boolean', title: 'OK' },
            color: { type: 'string', title: 'Color', enum: ['red', 'blue'] },
          },
        },
      } as never,
    }
    const { onRespond } = setup(elicitation)
    await userEvent.type(screen.getByLabelText('Name'), 'Ann')
    await userEvent.type(screen.getByLabelText('Count'), '3')
    await userEvent.click(screen.getByLabelText('OK'))
    await userEvent.selectOptions(screen.getByLabelText('Color'), 'blue')
    await userEvent.click(screen.getByRole('button', { name: 'Accept' }))
    expect(onRespond).toHaveBeenCalledWith('s1', 'e1', {
      behavior: 'allow', content: { name: 'Ann', count: 3, ok: true, color: 'blue' },
    })
  })

  it('shows the page a URL elicitation asks the owner to open, host spelled out', async () => {
    const { onRespond } = setup({
      id: 'u1', sessionId: 's1', kind: 'elicitation', state: 'pending', title: 'Sign in to Acme to continue',
      payload: { mode: 'url', url: 'https://login.acme.example/oauth?state=abc', elicitationId: 'el1', message: 'Sign in to Acme to continue' } as never,
    })
    const link = screen.getByRole('link', { name: /login\.acme\.example/ })
    expect(link).toHaveAttribute('href', 'https://login.acme.example/oauth?state=abc')
    expect(link).toHaveAttribute('target', '_blank')
    expect(link).toHaveTextContent('https://login.acme.example/oauth?state=abc')
    expect(screen.queryByRole('button', { name: 'Accept' })).toBeNull()
    await userEvent.click(screen.getByRole('button', { name: 'Done, continue' }))
    expect(onRespond).toHaveBeenCalledWith('s1', 'u1', { behavior: 'allow', content: {} })
  })

  it('draws titled choices, several of many and defaults as the schema gives them', async () => {
    const { onRespond } = setup({
      id: 'e3', sessionId: 's1', kind: 'elicitation', state: 'pending',
      payload: {
        requestedSchema: {
          required: ['env'],
          properties: {
            env: { type: 'string', title: 'Environment', oneOf: [{ const: 'stg', title: 'Staging' }, { const: 'prod', title: 'Production' }] },
            tags: { type: 'array', title: 'Tags', items: { type: 'string', enum: ['a', 'b', 'c'] }, default: ['b'] },
            notify: { type: 'boolean', title: 'Notify', default: true },
            owner: { type: 'string', title: 'Owner', default: 'me' },
          },
        },
      } as never,
    })
    expect(screen.getByLabelText('Notify')).toBeChecked()
    expect(screen.getByLabelText('Owner')).toHaveValue('me')
    await userEvent.selectOptions(screen.getByLabelText('Environment'), 'Production')
    const tags = screen.getByRole('group', { name: 'Tags' })
    expect(within(tags).getByLabelText('b')).toBeChecked()
    await userEvent.click(within(tags).getByLabelText('c'))
    await userEvent.click(screen.getByRole('button', { name: 'Accept' }))
    expect(onRespond).toHaveBeenCalledWith('s1', 'e3', {
      behavior: 'allow', content: { env: 'prod', tags: ['b', 'c'], notify: true, owner: 'me' },
    })
  })

  it('says so, and shows the schema, when a form cannot be drawn', () => {
    setup({
      id: 'e4', sessionId: 's1', kind: 'elicitation', state: 'pending',
      payload: { mode: 'openai/form', message: 'Configure', requestedSchema: { sections: [{ id: 'x', fields: [] }] } } as never,
    })
    expect(screen.getByText(/can.t be drawn here/)).toBeInTheDocument()
    expect(screen.getByLabelText('Requested form')).toHaveTextContent('"sections"')
  })

  it('accepts a required boolean left unchecked as false', async () => {
    const { onRespond } = setup({
      id: 'e2', sessionId: 's1', kind: 'elicitation', state: 'pending',
      payload: { requestedSchema: { required: ['agree'], properties: { agree: { type: 'boolean', title: 'Agree' } } } } as never,
    })
    expect(screen.getByLabelText('Agree')).not.toBeRequired()
    await userEvent.click(screen.getByRole('button', { name: 'Accept' }))
    expect(onRespond).toHaveBeenCalledWith('s1', 'e2', { behavior: 'allow', content: { agree: false } })
  })

  it('shows the plan of an ExitPlanMode request as markdown', () => {
    setup({
      id: 'p1', sessionId: 's1', kind: 'permission', state: 'pending', title: 'Ready to code?',
      payload: { toolName: 'ExitPlanMode', input: { plan: '## Plan\n\n1. **Fix** it' } } as never,
    })
    expect(screen.getByRole('heading', { name: 'Plan' })).toBeInTheDocument()
    expect(screen.getByText('Fix').tagName).toBe('STRONG')
    expect(screen.queryByText(/"plan"/)).not.toBeInTheDocument()
  })

  it('declines an elicitation', async () => {
    const { onRespond } = setup({ id: 'e1', sessionId: 's1', kind: 'elicitation', state: 'pending' })
    await userEvent.click(screen.getByRole('button', { name: 'Decline' }))
    expect(onRespond).toHaveBeenCalledWith('s1', 'e1', { behavior: 'deny' })
  })

  it('keeps the card busy after a successful answer until it leaves', async () => {
    let release: (ok: boolean) => void = () => {}
    const onRespond = vi.fn(() => new Promise<boolean>((r) => (release = r)))
    render(<RequestCard request={permission} onRespond={onRespond} />)
    await userEvent.click(screen.getByRole('button', { name: 'Allow' }))
    const allowing = screen.getByRole('button', { name: 'Allowing…' })
    expect(allowing).toHaveAttribute('aria-busy', 'true')
    expect(screen.getByRole('button', { name: /^Allow (\S+ )?for session$/ })).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Deny' })).toBeDisabled()
    await userEvent.click(allowing)
    expect(onRespond).toHaveBeenCalledTimes(1)
    release(true)
    await new Promise((r) => setTimeout(r, 0))
    expect(screen.getByRole('button', { name: 'Allowing…' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Deny' })).toBeDisabled()
  })
})

describe('RequestCard pending and failure', () => {
  beforeEach(() => resetNotices())

  it('sends once on a same-tick double click', () => {
    const onRespond = vi.fn(() => new Promise<boolean>(() => {}))
    render(<RequestCard request={permission} onRespond={onRespond} />)
    const allow = screen.getByRole('button', { name: 'Allow' })
    fireEvent.click(allow)
    fireEvent.click(allow)
    expect(onRespond).toHaveBeenCalledTimes(1)
  })

  it('names the failure under the actions and lets the owner try again', async () => {
    const onRespond = vi.fn(async () => {
      fail("Couldn't send the answer", new Error('agent gone'))
      return false
    })
    render(<RequestCard request={permission} onRespond={onRespond} />)
    await userEvent.click(screen.getByRole('button', { name: 'Allow' }))
    expect(await screen.findByText("Couldn't send the answer: agent gone")).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Allow' })).toBeEnabled()
    expect(screen.getByRole('button', { name: 'Deny' })).toBeEnabled()
    await userEvent.click(screen.getByRole('button', { name: 'Allow' }))
    expect(onRespond).toHaveBeenCalledTimes(2)
  })

  it('reports a thrown failure too', async () => {
    const onRespond = vi.fn(async () => {
      throw new Error('boom')
    })
    render(<RequestCard request={question} onRespond={onRespond} />)
    await userEvent.click(screen.getByRole('radio', { name: /Alpha/ }))
    await userEvent.click(screen.getByRole('button', { name: 'Submit' }))
    expect(await screen.findByText("Couldn't send the answer: boom")).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Submit' })).toBeEnabled()
  })

  it('labels the sending answer of a question and an elicitation', async () => {
    const onRespond = vi.fn(() => new Promise<boolean>(() => {}))
    const { unmount } = render(<RequestCard request={question} onRespond={onRespond} />)
    await userEvent.click(screen.getByRole('radio', { name: /Alpha/ }))
    await userEvent.click(screen.getByRole('button', { name: 'Submit' }))
    expect(screen.getByRole('button', { name: 'Sending…' })).toHaveAttribute('aria-busy', 'true')
    unmount()
    render(<RequestCard request={{ id: 'e1', sessionId: 's1', kind: 'elicitation', state: 'pending' }} onRespond={onRespond} />)
    await userEvent.click(screen.getByRole('button', { name: 'Decline' }))
    expect(screen.getByRole('button', { name: 'Declining…' })).toHaveAttribute('aria-busy', 'true')
    expect(screen.getByRole('button', { name: 'Accept' })).toBeDisabled()
  })
})

describe('RequestCard keyboard', () => {
  it('answers with A and S while focus is in the card and shows the keys', async () => {
    const { onRespond } = setup(permission)
    expect(screen.getByRole('button', { name: 'Allow' })).toHaveAttribute('aria-keyshortcuts', 'A')
    expect(screen.getByRole('button', { name: /^Allow (\S+ )?for session$/ })).toHaveAttribute('aria-keyshortcuts', 'S')
    expect(screen.getByRole('button', { name: 'Deny' })).toHaveAttribute('aria-keyshortcuts', 'D')
    screen.getByRole('button', { name: 'Deny' }).focus()
    await userEvent.keyboard('s')
    expect(onRespond).toHaveBeenCalledWith('s1', 'r1', { behavior: 'allow', allowForSession: true })
  })

  it('answers allow with A', async () => {
    const { onRespond } = setup(permission)
    screen.getByRole('button', { name: 'Deny' }).focus()
    await userEvent.keyboard('{Meta>}a{/Meta}')
    expect(onRespond).not.toHaveBeenCalled()
    await userEvent.keyboard('a')
    expect(onRespond).toHaveBeenCalledWith('s1', 'r1', { behavior: 'allow' })
  })

  it('ignores S without a per-session option', async () => {
    const { onRespond } = setup({ ...permission, payload: { toolName: 'Bash', input: {} } })
    screen.getByRole('button', { name: 'Allow' }).focus()
    await userEvent.keyboard('s')
    expect(onRespond).not.toHaveBeenCalled()
  })

  it('opens the reason with D; Escape cancels, Enter confirms', async () => {
    const { onRespond } = setup(permission)
    screen.getByRole('button', { name: 'Allow' }).focus()
    await userEvent.keyboard('d')
    const reason = screen.getByLabelText('Deny reason')
    expect(reason).toHaveFocus()
    // typing in the reason is text, not shortcuts
    await userEvent.keyboard('a')
    expect(onRespond).not.toHaveBeenCalled()
    await userEvent.keyboard('{Escape}')
    expect(screen.queryByLabelText('Deny reason')).toBeNull()
    expect(screen.getByRole('button', { name: 'Deny' })).toHaveFocus()
    await userEvent.keyboard('d')
    await userEvent.keyboard('nope{Enter}')
    expect(onRespond).toHaveBeenCalledWith('s1', 'r1', { behavior: 'deny', message: 'nope' })
  })
})

describe('RequestCard question form', () => {
  const two: SessionRequest = {
    ...question,
    payload: {
      input: {
        questions: [
          { question: 'Pick?', header: 'Approach', options: [{ label: 'Alpha', description: 'first', preview: 'alpha()' }, { label: 'Beta' }] },
          { question: 'Name?', options: [] },
        ],
      },
    },
  }

  it('waits for every answer before Submit and counts them', async () => {
    const { onRespond } = setup(two)
    const submit = screen.getByRole('button', { name: 'Submit' })
    expect(submit).toBeDisabled()
    expect(screen.getByText('0 of 2 answered')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('radio', { name: /Alpha/ }))
    expect(screen.getByText('1 of 2 answered')).toBeInTheDocument()
    expect(submit).toBeDisabled()
    await userEvent.type(screen.getByLabelText('Other Name?'), 'Ann{Enter}')
    expect(onRespond).toHaveBeenCalledWith('s1', 'q1', { behavior: 'allow', answers: { 'Pick?': ['Alpha'], 'Name?': ['Ann'] } })
    expect(screen.queryByText(/answered$/)).toBeNull()
  })

  it('shows the header, option descriptions and previews', () => {
    setup(two)
    expect(screen.getByText('Approach')).toHaveClass('question-header')
    expect(screen.getByText('first')).toBeInTheDocument()
    expect(screen.getByText('alpha()')).toHaveClass('option-preview')
  })

  it('clears the radio when Other is typed for a single choice', async () => {
    setup(question)
    const alpha = screen.getByRole('radio', { name: /Alpha/ })
    await userEvent.click(alpha)
    await userEvent.type(screen.getByLabelText('Other Pick?'), 'G')
    expect(alpha).not.toBeChecked()
    await userEvent.click(alpha)
    expect(screen.getByLabelText('Other Pick?')).toHaveValue('')
  })
})

describe('RequestCard arrival', () => {
  afterEach(() => vi.useRealTimers())

  const withField = (value: string) => {
    const field = document.createElement('textarea')
    field.value = value
    document.body.appendChild(field)
    field.focus()
    return field
  }

  it('takes focus when nothing is being written, so A answers at once', () => {
    const { onRespond } = setup(permission)
    expect(document.activeElement).toHaveClass('request')
    fireEvent.keyDown(document.activeElement!, { key: 'a' })
    expect(onRespond).toHaveBeenCalledWith('s1', 'r1', { behavior: 'allow' })
  })

  it('takes no focus on a touch screen: no ring, no keyboard to pop', () => {
    vi.stubGlobal('matchMedia', (q: string) => ({
      matches: q.includes('pointer: coarse'), media: q, addEventListener: () => {}, removeEventListener: () => {},
    }))
    try {
      setup(permission)
      expect(document.activeElement).toBe(document.body)
    } finally {
      vi.unstubAllGlobals()
    }
  })

  it('leaves focus in a field that holds text', () => {
    const field = withField('half a sentence')
    setup(permission)
    expect(document.activeElement).toBe(field)
    field.remove()
  })

  it('leaves focus in another card', () => {
    setup(permission)
    const first = document.activeElement
    render(<RequestCard request={{ ...permission, id: 'r2' }} onRespond={vi.fn()} />)
    expect(document.activeElement).toBe(first)
  })

  it('ignores the keys typed right after it took focus from an empty field', () => {
    vi.useFakeTimers({ now: 1000, toFake: ['Date'] })
    const field = withField('')
    const { onRespond } = setup(permission)
    expect(document.activeElement).toHaveClass('request')
    fireEvent.keyDown(document.activeElement!, { key: 'a' })
    expect(onRespond).not.toHaveBeenCalled()
    vi.setSystemTime(1600)
    fireEvent.keyDown(document.activeElement!, { key: 'a' })
    expect(onRespond).toHaveBeenCalledTimes(1)
    field.remove()
  })

  it('focuses the first option of a question; number keys pick options', async () => {
    const { onRespond } = setup(question)
    expect(document.activeElement).toBe(screen.getByRole('radio', { name: /Alpha/ }))
    fireEvent.keyDown(document.activeElement!, { key: '2' })
    const beta = screen.getByRole('radio', { name: /Beta/ })
    expect(beta).toBeChecked()
    expect(beta).toHaveFocus()
    fireEvent.keyDown(beta, { key: '7' })
    fireEvent.keyDown(beta, { key: '1', ctrlKey: true })
    fireEvent.keyDown(beta, { key: 'x' })
    expect(beta).toBeChecked()
    await userEvent.click(screen.getByRole('button', { name: 'Submit' }))
    expect(onRespond).toHaveBeenCalledWith('s1', 'q1', { behavior: 'allow', answers: { 'Pick?': ['Beta'] } })
  })

  it('shows an edit as a diff whichever agent asks: Codex, Native, OpenCode', () => {
    const ask = (toolName: string, input: Record<string, unknown>) =>
      ({ id: `e-${toolName}`, sessionId: 's1', kind: 'permission', state: 'pending', title: 'Apply file change', payload: { toolName, input } }) as never
    const codex = render(<RequestCard request={ask('fileChange', { path: 'srv/main.go', diff: '@@ -1,2 +1,2 @@\n keep\n-\tmux.Handle("/old")\n+\tmux.Handle("/new")\n' })} agent="codex" onRespond={vi.fn()} />)
    let diff = screen.getByLabelText('diff of srv/main.go')
    expect(diff.querySelectorAll('.idiff-del')).toHaveLength(1)
    expect(diff).toHaveTextContent('mux.Handle("/new")')
    codex.unmount()
    const native = render(<RequestCard request={ask('edit', { path: 'a.txt', old_text: 'one', new_text: 'two' })} agent="native" onRespond={vi.fn()} />)
    diff = screen.getByLabelText('diff of a.txt')
    expect(diff).toHaveTextContent('one')
    expect(diff).toHaveTextContent('two')
    native.unmount()
    render(<RequestCard request={ask('edit', { files: [{ file: 'two.txt', patch: '@@ -0,0 +1,1 @@\n+second\n' }] })} agent="opencode" onRespond={vi.fn()} />)
    expect(screen.getByLabelText('diff of two.txt')).toHaveTextContent('second')
  })

  it('does not say a command twice when the prompt is the command itself', () => {
    const shell = { id: 'o1', sessionId: 's1', kind: 'permission', state: 'pending', title: 'shell', prompt: 'echo  hi', payload: { toolName: 'shell', input: { command: 'echo  hi' } } } as never
    const { container } = render(<RequestCard request={shell} agent="opencode" onRespond={vi.fn()} />)
    expect(container.querySelector('.request-command')).toHaveTextContent('echo hi')
    expect(container.querySelector('.request-prompt')).toBeNull()
  })

  it('says beside the command that it runs outside the sandbox', () => {
    const request = { id: 's9', sessionId: 's1', kind: 'permission', state: 'pending', title: 'Run command', payload: { toolName: 'Bash', input: { command: 'npm test', dangerouslyDisableSandbox: true } } } as never
    render(<RequestCard request={request} agent="claude" onRespond={vi.fn()} />)
    expect(screen.getByText('Runs outside the sandbox')).toBeVisible()
  })

  it('shows what a grant of permissions grants, and why it is asked', () => {
    const grant = {
      id: 'g1', sessionId: 's1', kind: 'permission', state: 'pending', title: 'Grant permissions',
      payload: { itemId: 'p1', reason: 'needs to fetch the registry', permissions: { network: true, fileSystem: { write: ['/srv/data'] } } },
    } as never
    render(<RequestCard request={grant} agent="codex" onRespond={vi.fn()} />)
    expect(screen.getByText('needs to fetch the registry')).toBeInTheDocument()
    const asked = screen.getByLabelText('Permissions asked for')
    expect(asked).toHaveTextContent('network: true')
    expect(asked).toHaveTextContent('fileSystem.write: /srv/data')
  })

  it('picks within the question that has focus, and not while typing Other', () => {
    setup({
      ...question,
      payload: {
        input: {
          questions: [
            { question: 'One?', options: [{ label: 'A1' }, { label: 'A2' }] },
            { question: 'Two?', multiSelect: true, options: [{ label: 'B1' }, { label: 'B2' }] },
          ],
        },
      },
    })
    const b1 = screen.getByRole('checkbox', { name: /B1/ })
    fireEvent.keyDown(b1, { key: '2' })
    expect(screen.getByRole('checkbox', { name: /B2/ })).toBeChecked()
    expect(screen.getByRole('radio', { name: /A2/ })).not.toBeChecked()
    fireEvent.keyDown(screen.getByLabelText('Other One?'), { key: '1' })
    expect(screen.getByRole('radio', { name: /A1/ })).not.toBeChecked()
  })
})

describe('RequestCard details', () => {
  it('skips a question, answering it with a refusal', async () => {
    const { onRespond } = setup(question)
    await userEvent.click(screen.getByRole('button', { name: 'Skip' }))
    expect(onRespond).toHaveBeenCalledWith('s1', 'q1', { behavior: 'deny' })
  })

  it('says which of several requests this is', () => {
    render(<RequestCard request={permission} position={{ index: 2, count: 3 }} onRespond={vi.fn()} />)
    expect(screen.getByText('· 2 of 3')).toHaveClass('request-pos')
  })

  it('says nothing of position for a single request', () => {
    const { container } = render(<RequestCard request={question} position={{ index: 1, count: 1 }} onRespond={vi.fn()} />)
    expect(container.querySelector('.request-pos')).toBeNull()
  })

  it('names the session grant as the tray does: by its tool, what it adds beneath', () => {
    setup({
      ...permission,
      payload: { ...permission.payload, toolName: 'Bash', suggestions: [{ type: 'addRules', rules: [{ toolName: 'Bash' }] }] },
    })
    const grants = screen.getByText('adds rule: Bash')
    expect(screen.getByRole('button', { name: 'Allow Bash for session' })).toHaveAttribute('aria-describedby', grants.id)
  })

  it('says what allowing for the session adds', () => {
    setup({
      ...permission,
      payload: { ...permission.payload, suggestions: [{ type: 'addRules', rules: [{ toolName: 'Bash', ruleContent: 'npm test:*' }] }] },
    })
    const grants = screen.getByText('adds rule: Bash(npm test:*)')
    expect(screen.getByRole('button', { name: /^Allow (\S+ )?for session$/ })).toHaveAttribute('aria-describedby', grants.id)
  })

  it('shows a command as code with its description, the raw input folded', () => {
    const { container } = setup({ ...permission, payload: { toolName: 'Bash', input: { command: 'npm test', description: 'Run the tests' } } })
    expect(container.querySelector('.request-command')).toHaveTextContent('npm test')
    expect(screen.getByText('Run the tests')).toHaveClass('request-desc')
    const raw = screen.getByText('Raw input').closest('details')!
    expect(raw.querySelector('.request-input')!.textContent).toContain('"description": "Run the tests"')
  })

  it('shows an edit as a diff of its file', () => {
    const { container } = setup({
      ...permission,
      payload: { toolName: 'Edit', input: { file_path: '/a.go', old_string: 'a', new_string: 'b' } },
    })
    expect(screen.getByRole('group', { name: 'diff of /a.go' })).toBeInTheDocument()
    expect(container.querySelector('.idiff-del')).toHaveTextContent('a')
    expect(container.querySelector('.idiff-add')).toHaveTextContent('b')
    expect(screen.getByText('Raw input')).toBeInTheDocument()
  })

  it('names a diff without a path', () => {
    setup({ ...permission, payload: { toolName: 'MultiEdit', input: { edits: [{ old_string: 'a', new_string: 'b' }] } } })
    expect(screen.getByRole('group', { name: 'diff' })).toBeInTheDocument()
  })

  it('keeps other input as it came', () => {
    const { container } = setup({ ...permission, payload: { toolName: 'WebFetch', input: { url: 'https://x' } } })
    expect(container.querySelector('.request-input')!.textContent).toContain('"url": "https://x"')
    expect(screen.queryByText('Raw input')).toBeNull()
  })
})

it('honors a native question that disables custom answers', () => {
  setup({ ...question, payload: { input: { questions: [{ question: 'Native?', custom: false, options: [{ label: 'Yes' }] }] } } })
  expect(screen.queryByRole('textbox', { name: 'Other Native?' })).toBeNull()
})

describe('RequestCard half-filled answers', () => {
  it('keeps a half-filled question across a session switch (unmount and remount)', async () => {
    const first = render(<RequestCard request={question} onRespond={vi.fn()} />)
    await userEvent.type(screen.getByLabelText('Other Pick?'), 'Gam')
    first.unmount()
    render(<RequestCard request={question} onRespond={vi.fn()} />)
    expect(screen.getByLabelText('Other Pick?')).toHaveValue('Gam')
  })

  it('keeps a chosen option and an open deny reason', async () => {
    const first = render(<RequestCard request={question} onRespond={vi.fn()} />)
    await userEvent.click(screen.getByRole('radio', { name: /Beta/ }))
    first.unmount()
    const again = render(<RequestCard request={question} onRespond={vi.fn()} />)
    expect(screen.getByRole('radio', { name: /Beta/ })).toBeChecked()
    again.unmount()
    const deny = render(<RequestCard request={permission} onRespond={vi.fn()} />)
    await userEvent.click(screen.getByRole('button', { name: 'Deny' }))
    await userEvent.type(screen.getByLabelText('Deny reason'), 'not yet')
    deny.unmount()
    render(<RequestCard request={permission} onRespond={vi.fn()} />)
    expect(screen.getByLabelText('Deny reason')).toHaveValue('not yet')
  })

  it('keeps half-filled elicitation fields, per request', async () => {
    const form: SessionRequest = { id: 'e9', sessionId: 's1', kind: 'elicitation', state: 'pending', payload: { requestedSchema: { properties: { name: { type: 'string', title: 'Name' } } } } as never }
    const first = render(<RequestCard request={form} onRespond={vi.fn()} />)
    await userEvent.type(screen.getByLabelText('Name'), 'Ann')
    first.unmount()
    const again = render(<RequestCard request={form} onRespond={vi.fn()} />)
    expect(screen.getByLabelText('Name')).toHaveValue('Ann')
    again.unmount()
    render(<RequestCard request={{ ...form, id: 'e10' }} onRespond={vi.fn()} />)
    expect(screen.getByLabelText('Name')).toHaveValue('')
  })
})

describe('Safety Net badge and Allow bash pattern', () => {
  it('renders Safety Net reason badge and saves bash allow pattern before approving', async () => {
    const saveSpy = vi.spyOn(api, 'saveNativePermissionRule').mockResolvedValue({ project: '/p', rules: [] })
    const onRespond = vi.fn().mockResolvedValue(true)
    const req: SessionRequest = {
      id: 'sn-1',
      sessionId: 's1',
      kind: 'permission',
      state: 'pending',
      title: 'Allow bash',
      payload: {
        toolName: 'bash',
        input: { command: 'custom-tool check ./pkg' },
        reason: 'Safety Net: command "custom-tool" requires approval',
        safetyNetReason: 'Safety Net: command "custom-tool" requires approval',
      },
    }
    render(<RequestCard request={req} agent="native" onRespond={onRespond} />)
    expect(screen.getByRole('note')).toHaveTextContent('Safety Net: command "custom-tool" requires approval')
    await userEvent.click(screen.getByRole('button', { name: 'Allow pattern…' }))
    const input = screen.getByLabelText('Bash allow pattern')
    expect(input).toHaveValue('custom-tool check *')
    await userEvent.selectOptions(screen.getByLabelText('Rule scope'), 'project')
    await userEvent.click(screen.getByRole('button', { name: 'Save & Allow' }))
    expect(saveSpy).toHaveBeenCalledWith('s1', {
      id: 0,
      scope: 'project',
      tool: 'bash',
      resource: 'custom-tool check *',
      literal: false,
      effect: 'allow',
    })
    expect(onRespond).toHaveBeenCalledWith('s1', 'sn-1', { behavior: 'allow' })
    saveSpy.mockRestore()
  })

  it('shows save errors and allows cancelling the bash pattern form', async () => {
    const saveSpy = vi.spyOn(api, 'saveNativePermissionRule').mockRejectedValue(new Error('invalid pattern'))
    const onRespond = vi.fn()
    const req: SessionRequest = {
      id: 'sn-2',
      sessionId: 's1',
      kind: 'permission',
      state: 'pending',
      title: 'Allow bash',
      payload: { toolName: 'bash', input: { command: 'pytest -q tests/' } },
    }
    render(<RequestCard request={req} agent="native" onRespond={onRespond} />)
    await userEvent.click(screen.getByRole('button', { name: 'Allow pattern…' }))
    expect(screen.getByLabelText('Bash allow pattern')).toHaveValue('pytest *')
    await userEvent.click(screen.getByRole('button', { name: 'Save & Allow' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('invalid pattern')
    expect(onRespond).not.toHaveBeenCalled()
    await userEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(screen.queryByLabelText('Bash allow pattern')).toBeNull()
    saveSpy.mockRestore()
  })
})

describe('Agent Page request card', () => {
  it('submits and dismisses an interactive page via respondAgentPage', async () => {
    const spy = vi.spyOn(api, 'respondAgentPage').mockResolvedValue({
      page: {
        id: 'pg1', sessionId: 's1', title: 'Choose layout', kind: 'form', body: '<form/>',
        waitForResponse: true, status: 'submitted', response: { pick: 'B' }, createdAt: '2026-01-01T00:00:00Z',
      },
    })
    const req: SessionRequest = {
      id: 'rp1',
      sessionId: 's1',
      kind: 'page',
      state: 'pending',
      title: 'Choose layout',
      payload: { pageId: 'pg1', title: 'Choose layout', kind: 'form', body: '<form/>', waitForResponse: true },
    }
    render(<RequestCard request={req} agent="native" onRespond={vi.fn()} />)
    const iframe = screen.getByTitle('Choose layout') as HTMLIFrameElement
    expect(iframe.getAttribute('sandbox')).toBe('allow-scripts allow-forms')
    const m = /var NONCE = "([^"]+)"/.exec(iframe.getAttribute('srcdoc') ?? '')
    const fakeWin = {} as Window
    Object.defineProperty(iframe, 'contentWindow', { value: fakeWin, configurable: true })
    window.dispatchEvent(new MessageEvent('message', {
      source: fakeWin,
      data: { type: 'agent-page:submit', nonce: m![1], payload: { pick: 'B' } },
    }))
    await vi.waitFor(() => {
      expect(spy).toHaveBeenCalledWith('s1', 'pg1', 'submit', { pick: 'B' })
    })
    await userEvent.click(screen.getByRole('button', { name: 'Dismiss' }))
    expect(spy).toHaveBeenCalledWith('s1', 'pg1', 'dismiss')
    spy.mockRestore()
  })
})
