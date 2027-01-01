import { afterEach, describe, expect, it } from 'vitest'
import { cleanup, render, screen } from '@testing-library/react'
import { ImportWarnings } from './ImportWarnings'

afterEach(cleanup)

describe('ImportWarnings', () => {
  it('lists each warning as plain text', () => {
    render(<ImportWarnings warnings={[{ entity: 'exercise', field: 'demo_url', message: 'Row: <b>dropped</b>' }]} />)
    expect(screen.getByRole('listitem').textContent).toBe('Row: <b>dropped</b>')
  })

  it('shows nothing without warnings', () => {
    expect(render(<ImportWarnings warnings={[]} />).container.innerHTML).toBe('')
  })
})
