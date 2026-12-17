import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import * as api from '../../lib/api'
import NativeSkillsSettings from './NativeSkillsSettings'

describe('NativeSkillsSettings', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('renders discovered skills and empty state', async () => {
    vi.spyOn(api, 'listNativeSkills').mockResolvedValueOnce({
      project: '/repo',
      skills: [{
        name: 'code-review',
        description: 'Review changes',
        path: '/repo/.agents/skills/code-review/SKILL.md',
        dir: '/repo/.agents/skills/code-review',
        scope: 'project',
        source: 'agents',
        bodySize: 120,
      }],
    })

    render(<NativeSkillsSettings />)
    await screen.findByText('/code-review')
    expect(screen.getByText('Review changes')).toBeTruthy()
    expect(screen.getByText('project · agents')).toBeTruthy()

    cleanup()
    vi.spyOn(api, 'listNativeSkills').mockResolvedValueOnce({ project: '', skills: [] })
    render(<NativeSkillsSettings />)
    await screen.findByText(/No skills found/)
  })
})
