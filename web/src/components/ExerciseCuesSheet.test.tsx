import { afterEach, describe, expect, it } from 'vitest'
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { ExerciseCuesSheet } from './ExerciseCuesSheet'
import type { Exercise } from '@/api/types'

const lift = (extra: Partial<Exercise>): Exercise => ({
  id: 1, name: 'Back Squat', featured: false, created_at: '', updated_at: '', ...extra,
})

afterEach(cleanup)

describe('ExerciseCuesSheet', () => {
  it('says there is a form video and plays it from the start time', async () => {
    render(<ExerciseCuesSheet name="Back Squat" exercise={lift({ form_notes: 'Brace.', demo_url: 'https://www.youtube.com/watch?v=AAAAAAAAAA1&t=75s' })} />)
    expect(document.querySelector('iframe')).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Form video and cues for Back Squat' }))
    const player = await screen.findByTitle('Back Squat form video')
    expect(player.getAttribute('src')).toBe('https://www.youtube-nocookie.com/embed/AAAAAAAAAA1?start=75&rel=0&playsinline=1')
    expect(player.getAttribute('referrerpolicy')).toBe('strict-origin-when-cross-origin')
    expect(screen.getByText('Brace.')).toBeTruthy()
  })

  it('shows only the cues when there is no video', async () => {
    render(<ExerciseCuesSheet name="Back Squat" exercise={lift({ form_notes: 'Brace.' })} />)
    fireEvent.click(screen.getByRole('button', { name: 'Form cues for Back Squat' }))
    expect(await screen.findByText('Brace.')).toBeTruthy()
    expect(document.querySelector('iframe')).toBeNull()
  })

  it('treats a script link as no video', () => {
    render(<ExerciseCuesSheet name="Back Squat" exercise={lift({ demo_url: 'javascript:alert(1)' })} />)
    expect(screen.getByRole('button', { name: 'Form cues for Back Squat' })).toBeTruthy()
  })
})
