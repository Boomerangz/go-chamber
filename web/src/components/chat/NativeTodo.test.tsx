import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'
import { NativeTodo } from './NativeTodo'

describe('NativeTodo', () => {
  afterEach(cleanup)

  it('renders nothing when empty and toggles checklist when populated', () => {
    const { container } = render(<NativeTodo todos={[]} />)
    expect(container.firstChild).toBeNull()

    render(
      <NativeTodo
        todos={[
          { content: 'Read files', status: 'completed' },
          { content: 'Apply patch', status: 'in_progress' },
          { content: 'Run tests', status: 'pending' },
        ]}
      />,
    )

    const toggle = screen.getByRole('button', { name: 'Todos 1/3' })
    expect(toggle.getAttribute('aria-expanded')).toBe('false')
    expect(screen.getByText(/Apply patch/)).toBeTruthy()

    fireEvent.click(toggle)
    expect(toggle.getAttribute('aria-expanded')).toBe('true')
    expect(screen.getByText('Read files')).toBeTruthy()
    expect(screen.getByText('Run tests')).toBeTruthy()
  })
})
