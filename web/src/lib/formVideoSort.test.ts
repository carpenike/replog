import { describe, expect, it } from 'vitest'
import type { FormVideo } from '@/api/schemas'
import { formVideoFacts, sortFormVideos } from './formVideoSort'

const row = (video_id: string, view_count: number | null, duration_seconds: number, published_at: string | null): FormVideo => ({
  video_id, url: '', title: video_id, channel: 'Sample', view_count, duration_seconds, published_at,
})
const videos = [
  row('a', null, 90, '2020-01-01T00:00:00Z'),
  row('b', 0, 30, null),
  row('c', 500, 90, '2024-05-01T00:00:00Z'),
  row('d', 2000, 30, '2020-01-01T00:00:00Z'),
  row('e', 500, 60, null),
]

describe('sortFormVideos', () => {
  it.each([
    ['match', 'abcde'],
    ['views', 'dceba'],
    ['shortest', 'bdeac'],
    ['newest', 'cadbe'],
  ] as const)('%s: unknowns last, ties in YouTube order', (sort, want) => {
    expect(sortFormVideos(videos, sort).map(v => v.video_id).join('')).toBe(want)
    expect(videos.map(v => v.video_id).join('')).toBe('abcde') // not reordered in place
  })
})

describe('formVideoFacts', () => {
  it.each([
    [1_234_567, '2021-03-31T23:30:00Z', '1.2M views · Mar 2021'],
    [1, null, '1 view'],
    [0, null, '0 views'],
    [null, '2021-03-01T00:30:00Z', 'Mar 2021'],
    [null, null, ''],
  ])('%s, %s', (views, at, want) => {
    expect(formVideoFacts(row('a', views, 1, at), 'en-US')).toBe(want)
  })
})
