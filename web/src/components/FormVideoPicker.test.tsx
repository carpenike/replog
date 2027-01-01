import { afterEach, describe, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import userEvent from '@testing-library/user-event'
import { api, ApiError } from '@/api/client'
import type { FormVideo } from '@/api/schemas'
import { FormVideoPicker } from './FormVideoPicker'

const video: FormVideo = {
  video_id: 'AAAAAAAAAA1', url: 'https://www.youtube.com/watch?v=AAAAAAAAAA1',
  title: '<b>Squat</b> setup', channel: 'Sample Channel', duration_seconds: 100,
  view_count: null, published_at: null,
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

  it('sorts the loaded results without asking again', async () => {
    const row = (n: number, title: string, rest: Partial<FormVideo>): FormVideo =>
      ({ ...video, video_id: `AAAAAAAAAA${n}`, title, ...rest })
    const search = vi.spyOn(api, 'searchFormVideos').mockResolvedValue(answer([
      row(1, 'Long', { duration_seconds: 300, view_count: 50 }),
      row(2, 'Popular', { duration_seconds: 200, view_count: 1_234_567, published_at: '2021-03-04T05:06:07Z' }),
      row(3, 'Short', { duration_seconds: 100 }),
    ]))
    const { onPick } = renderPicker()
    const titles = () => screen.getAllByRole('listitem').map(li => li.textContent?.match(/Long|Popular|Short/)?.[0]).join(' ')
    const picker = () => screen.getByRole('combobox', { name: 'Sort these results' })
    const sortBy = async (name: string) => {
      await userEvent.click(picker())
      await userEvent.click(await screen.findByRole('option', { name }))
    }
    await userEvent.click(await screen.findByRole('button', { name: 'Search' }))
    await screen.findByText('Popular')
    expect(picker().textContent).toContain('Best match')
    expect(titles()).toBe('Long Popular Short')
    expect(screen.getByText(/1\.2M views · Mar 2021/)).toBeTruthy()
    expect(screen.queryByText(/0 views$/)?.textContent).toBe(' · 50 views') // none for the unknown one

    await sortBy('Newest')
    expect(titles()).toBe('Popular Long Short')
    await sortBy('Most viewed')
    expect(titles()).toBe('Popular Long Short')
    await sortBy('Shortest')
    expect(titles()).toBe('Short Popular Long')

    // The row that moved, not the one that was there.
    await userEvent.click(screen.getByText('Short'))
    await userEvent.click(screen.getByRole('button', { name: 'Back to results' }))
    expect(picker().textContent).toContain('Shortest')
    expect(titles()).toBe('Short Popular Long')
    expect(search).toHaveBeenCalledTimes(1)

    await userEvent.click(screen.getByRole('button', { name: 'Search' }))
    await screen.findByText('Short')
    expect(titles()).toBe('Short Popular Long')
    await sortBy('Best match')
    expect(titles()).toBe('Long Popular Short')
    expect(search).toHaveBeenCalledTimes(2)
    await sortBy('Shortest')
    await userEvent.click(screen.getByText('Short'))
    await userEvent.click(screen.getByRole('button', { name: 'Use this video' }))
    expect(onPick).toHaveBeenCalledExactlyOnceWith('https://www.youtube.com/watch?v=AAAAAAAAAA3')
  })

  it('goes back to best match when the sheet closes', async () => {
    vi.spyOn(api, 'searchFormVideos').mockResolvedValue(answer([video, { ...video, video_id: 'AAAAAAAAAA2', title: 'Other' }]))
    const sheet = (open: boolean) => (
      <QueryClientProvider client={new QueryClient()}>
        <FormVideoPicker exerciseId={4} exerciseName="Back Squat" open={open} onOpenChange={() => {}} onPick={() => {}} />
      </QueryClientProvider>
    )
    const { rerender } = render(sheet(true))
    const find = async () => {
      await userEvent.click(await screen.findByRole('button', { name: 'Search' }))
      return screen.findByRole('combobox', { name: 'Sort these results' })
    }
    await userEvent.click(await find())
    await userEvent.click(await screen.findByRole('option', { name: 'Newest' }))
    rerender(sheet(false))
    rerender(sheet(true))
    expect((await find()).textContent).toContain('Best match')
  })

  it('offers no sort for one result', async () => {
    vi.spyOn(api, 'searchFormVideos').mockResolvedValue(answer([video]))
    renderPicker()
    fireEvent.click(await screen.findByRole('button', { name: 'Search' }))
    await screen.findByText(video.title)
    expect(screen.queryByRole('combobox')).toBeNull()
    expect(screen.queryByText(/views/)).toBeNull()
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
