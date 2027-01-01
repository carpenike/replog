import type { FormVideo } from '@/api/schemas'

export type FormVideoSort = 'match' | 'views' | 'shortest' | 'newest'

export const FORM_VIDEO_SORTS: { value: FormVideoSort; label: string }[] = [
  { value: 'match', label: 'Best match' },
  { value: 'views', label: 'Most viewed' },
  { value: 'shortest', label: 'Shortest' },
  { value: 'newest', label: 'Newest' },
]

/** Lower comes first. null is unknown. */
const RANK: Record<Exclude<FormVideoSort, 'match'>, (v: FormVideo) => number | null> = {
  views: v => v.view_count == null ? null : -v.view_count,
  shortest: v => v.duration_seconds,
  newest: v => v.published_at == null ? null : -Date.parse(v.published_at),
}

/**
 * Reorders results that are already loaded. 'match' is YouTube's own order.
 * Unknown values go last, and ties keep YouTube's order.
 */
export function sortFormVideos(videos: FormVideo[], sort: FormVideoSort): FormVideo[] {
  if (sort === 'match') return videos
  const rank = RANK[sort]
  return [...videos].sort((a, b) => {
    const x = rank(a)
    const y = rank(b)
    if (x === null || y === null) return Number(x === null) - Number(y === null)
    return x - y
  })
}

/** Views and upload month, such as "1.2M views · Mar 2021". Leaves out what is unknown. */
export function formVideoFacts(v: FormVideo, locale?: string): string {
  const facts: string[] = []
  if (v.view_count != null) {
    const count = v.view_count.toLocaleString(locale, { notation: 'compact', maximumFractionDigits: 1 })
    facts.push(`${count} ${v.view_count === 1 ? 'view' : 'views'}`)
  }
  if (v.published_at != null) {
    facts.push(new Date(v.published_at).toLocaleDateString(locale, { month: 'short', year: 'numeric', timeZone: 'UTC' }))
  }
  return facts.join(' · ')
}
