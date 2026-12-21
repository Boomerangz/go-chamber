import { cleanup, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import * as api from '../../lib/api'
import NativeSkillsSettings from './NativeSkillsSettings'

describe('NativeSkillsSettings', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('renders discovered skills, priority order, view/toggle/create/delete flows, and empty state', async () => {
    const skill: api.NativeSkill = {
      name: 'code-review',
      description: 'Review changes',
      path: '/repo/.agents/skills/code-review/SKILL.md',
      dir: '/repo/.agents/skills/code-review',
      scope: 'project',
      source: 'agents',
      bodySize: 120,
      enabled: true,
      editable: true,
    }
    vi.spyOn(api, 'listNativeSkills')
      .mockResolvedValueOnce({ project: '/repo', skills: [skill] })
      .mockResolvedValueOnce({ project: '/repo', skills: [skill] })
      .mockResolvedValueOnce({ project: '/repo', skills: [] })
    vi.spyOn(api, 'getNativeSkill').mockResolvedValue({
      skill,
      content: '---\nname: code-review\n---\n\nCheck diffs.\n',
      body: 'Check diffs.\n',
    })
    const toggleSpy = vi.spyOn(api, 'setNativeSkillEnabled').mockResolvedValue({
      project: '/repo',
      skills: [{ ...skill, enabled: false }],
    })
    const saveSpy = vi.spyOn(api, 'saveNativeSkill').mockResolvedValue({
      skill: { ...skill, name: 'deploy-check' },
      content: '---\nname: deploy-check\n---\n\nRun checks.\n',
      body: 'Run checks.\n',
    })
    const delSpy = vi.spyOn(api, 'deleteNativeSkill').mockResolvedValue(undefined)

    render(<NativeSkillsSettings />)
    await screen.findByText('/code-review')
    expect(screen.getByText('Review changes')).toBeTruthy()
    expect(screen.getByText(/project · agents · enabled/)).toBeTruthy()
    expect(screen.getByText(/project\/\.agents > project\/\.claude > project\/\.codex > user/)).toBeTruthy()

    // View full SKILL.md
    await userEvent.click(screen.getByRole('button', { name: 'View SKILL.md' }))
    expect(await screen.findByText(/Check diffs/)).toBeTruthy()
    await userEvent.click(screen.getByRole('button', { name: 'Close preview' }))

    // Toggle disabled via switch (Personal scope)
    await userEvent.click(screen.getByRole('checkbox', { name: 'Disable skill code-review' }))
    expect(toggleSpy).toHaveBeenCalledWith('code-review', false, undefined)

    // Switch to Project override scope and toggle
    await userEvent.click(within(screen.getByRole('radiogroup', { name: 'Skill toggle scope' })).getByRole('radio', { name: 'Project' }))
    await userEvent.click(screen.getByRole('checkbox', { name: 'Enable skill code-review' }))
    expect(toggleSpy).toHaveBeenCalledWith('code-review', true, undefined, 'project')

    // Create new skill
    await userEvent.click(screen.getByRole('button', { name: 'New skill' }))
    await userEvent.type(screen.getByLabelText('Skill name'), 'deploy-check')
    await userEvent.type(screen.getByLabelText('Skill description'), 'Deploy checks')
    await userEvent.type(screen.getByLabelText('Skill instructions'), 'Run checks.')
    await userEvent.click(screen.getByRole('button', { name: 'Save skill' }))
    expect(saveSpy).toHaveBeenCalledWith('project', 'deploy-check', { description: 'Deploy checks', body: 'Run checks.' }, undefined)

    // Delete with confirmation
    await userEvent.click(screen.getByRole('button', { name: 'Delete skill' }))
    await userEvent.click(screen.getByRole('button', { name: 'Confirm delete' }))
    expect(delSpy).toHaveBeenCalledWith('project', 'code-review', undefined)
    await screen.findByText(/No skills found/)
  })
})
