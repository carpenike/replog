import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { api, ApiError } from '@/api/client'
import { EditExercise } from './EditExercise'

function renderEdit() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={['/exercises/1/edit']}>
        <Routes>
          <Route path="/exercises/:id/edit" element={<EditExercise />} />
          <Route path="/exercises/:id" element={<p>Saved</p>} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  vi.spyOn(api, 'getExercise').mockResolvedValue({
    id: 1, name: 'Back Squat', tier: 'foundational', form_notes: 'Brace.', rest_seconds: 150, featured: true, created_at: '', updated_at: '',
  })
  vi.spyOn(api, 'listExerciseEquipment').mockResolvedValue([])
  vi.spyOn(api, 'listEquipment').mockResolvedValue([])
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

describe('EditExercise form video link', () => {
  it('shows a refused link on the field', async () => {
    vi.spyOn(api, 'updateExercise').mockRejectedValue(
      new ApiError('validation failed', 400, { demo_url: 'must be a link to a YouTube or Vimeo video' }),
    )
    renderEdit()
    const field = await screen.findByLabelText('Form video link')
    fireEvent.change(field, { target: { value: 'https://example.com/a.mp4' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }))
    const message = await screen.findByText('This must be a link to a YouTube or Vimeo video.')
    expect(field.getAttribute('aria-describedby')).toContain(message.id)
    expect(field.getAttribute('aria-invalid')).toBe('true')
    expect(screen.queryByText('validation failed')).toBeNull()
  })
})
