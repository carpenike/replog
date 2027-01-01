import { afterEach, describe, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { api, ApiError } from '@/api/client'
import type { FormVideo } from '@/api/schemas'
import { FormVideoPicker } from './FormVideoPicker'

const video: FormVideo = {
  video_id: 'AAAAAAAAAA1', url: 'https://www.youtube.com/watch?v=AAAAAAAAAA1',
  title: '<b>Squat</b> setup', channel: 'Sample Channel', duration_seconds: 100,
}

function renderPicker() {
  const onPick = vi.fn()
  const onOpenChange = vi.fn()
  render(
    <QueryClientProvider client={new QueryClient()}>
      <FormVideoPicker exerciseId={4} exerciseName="Back Squat" open onOpenChange={onOpenChange} onPick={onPick} />
    </QueryClientProvider>,
  )
  return { onPick, onOpenChange }
}

const answer = (videos: FormVideo[]) => ({ query: 'q', source: 'YouTube', returned: videos.length, videos })

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

describe('FormVideoPicker', () => {
  it('searches only on the button, then plays and returns the chosen link', async () => {
    const search = vi.spyOn(api, 'searchFormVideos').mockResolvedValue(answer([video]))
    const { onPick, onOpenChange } = renderPicker()
    const box = await screen.findByLabelText<HTMLInputElement>('Search YouTube')
    expect(box.value).toBe('Back Squat proper form')
    fireEvent.change(box, { target: { value: 'high bar squat' } })
    expect(search).not.toHaveBeenCalled()

    fireEvent.click(screen.getByRole('button', { name: 'Search' }))
    const row = await screen.findByText('<b>Squat</b> setup') // plain text, not markup
    expect(search).toHaveBeenCalledExactlyOnceWith(4, 'high bar squat')
    expect(screen.getByText('1:40')).toBeTruthy()

    fireEvent.click(row)
    const player = screen.getByTitle('<b>Squat</b> setup')
    expect(player.getAttribute('src')).toBe('https://www.youtube-nocookie.com/embed/AAAAAAAAAA1?rel=0&playsinline=1')
    expect(player.getAttribute('referrerpolicy')).toBe('strict-origin-when-cross-origin')

    const start = screen.getByLabelText('Start at')
    const use = screen.getByRole<HTMLButtonElement>('button', { name: 'Use this video' })
    for (const bad of ['soon', '1:40']) {
      fireEvent.change(start, { target: { value: bad } })
      expect(use.disabled).toBe(true)
    }
    fireEvent.change(start, { target: { value: '1:15' } })
    fireEvent.blur(start)
    expect(player.getAttribute('src')).toContain('start=75')
    fireEvent.click(use)
    expect(onPick).toHaveBeenCalledExactlyOnceWith('https://www.youtube.com/watch?v=AAAAAAAAAA1&t=75s')
    expect(onOpenChange).toHaveBeenCalledWith(false)
  })

  it('credits YouTube with its terms and the privacy policy', async () => {
    renderPicker()
    expect((await screen.findByRole('link', { name: 'YouTube Terms of Service' })).getAttribute('href')).toBe('https://www.youtube.com/t/terms')
    expect(screen.getByRole('link', { name: 'Google Privacy Policy' }).getAttribute('href')).toBe('https://policies.google.com/privacy')
  })

  it('says when nothing was found', async () => {
    vi.spyOn(api, 'searchFormVideos').mockResolvedValue(answer([]))
    renderPicker()
    fireEvent.click(await screen.findByRole('button', { name: 'Search' }))
    expect(await screen.findByText(/No videos found/)).toBeTruthy()
  })

  it.each([
    ['not_configured', /not set up on this server/],
    ['quota', /Out of searches for today/],
    ['rate_limit', /Wait a minute/],
    ['refused', /key needs checking/],
    ['unreachable', /YouTube did not answer/],
  ])('explains %s', async (reason, text) => {
    vi.spyOn(api, 'searchFormVideos').mockRejectedValue(new ApiError('no', 503, { reason, retry_at: '2026-07-02T03:00:00-04:00' }))
    renderPicker()
    fireEvent.click(await screen.findByRole('button', { name: 'Search' }))
    expect((await screen.findByRole('alert')).textContent).toMatch(text)
  })
})
