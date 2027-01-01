// Demo-video URL parsing for the exercise cues sheet. Pure so the URL rules
// are unit-tested. Only YouTube and Vimeo are embedded (the CSP frame-src
// allows just those players); anything else is shown as a plain link.

import { ApiError } from '@/api/client'

export type DemoVideo =
  | { kind: 'youtube' | 'vimeo'; embedUrl: string; url: string }
  | { kind: 'link'; url: string }

const YT_ID = /^[A-Za-z0-9_-]{11}$/
// Player names for playlists and live channels; they only look like video ids.
const YT_NOT_VIDEOS = ['videoseries', 'live_stream']
/** The latest start time the server accepts. */
const MAX_START_SECONDS = 36000

function youtubeId(u: URL): string | null {
  const host = u.hostname.replace(/^(www\.|m\.|music\.)/, '')
  if (host === 'youtu.be') return u.pathname.slice(1).split('/')[0] || null
  if (host !== 'youtube.com' && host !== 'youtube-nocookie.com') return null
  if (u.pathname === '/watch') return u.searchParams.get('v')
  const m = u.pathname.match(/^\/(embed|shorts|live|v)\/([^/]+)/)
  return m ? m[2] : null
}

/** Seconds from a `t` or `start` parameter: 75, 75s, 1m15s, 1h2m3s. 0 when missing or unreadable. */
function startSeconds(u: URL): number {
  const raw = u.searchParams.get('t') || u.searchParams.get('start') || u.hash.match(/^#t=(.*)$/)?.[1] || ''
  const m = raw.match(/^(?:(\d+)h)?(?:(\d+)m)?(?:(\d+)s?)?$/)
  if (!m) return 0
  const total = Number(m[1] ?? 0) * 3600 + Number(m[2] ?? 0) * 60 + Number(m[3] ?? 0)
  return total <= MAX_START_SECONDS ? total : 0
}

/** The no-cookie player for one video. `rel=0` keeps suggestions to the same channel. */
export function youtubeEmbedUrl(id: string, start = 0): string {
  const params = new URLSearchParams()
  if (start > 0) params.set('start', String(start))
  params.set('rel', '0')
  params.set('playsinline', '1')
  return `https://www.youtube-nocookie.com/embed/${id}?${params}`
}

function vimeoId(u: URL): string | null {
  const host = u.hostname.replace(/^www\./, '')
  if (host === 'vimeo.com') return u.pathname.match(/^\/(\d+)/)?.[1] ?? null
  if (host === 'player.vimeo.com') return u.pathname.match(/^\/video\/(\d+)/)?.[1] ?? null
  return null
}

/** Parse a demo URL into an embeddable player or a link. Non-http(s) URLs are dropped. */
export function parseDemoVideo(raw: string | null | undefined): DemoVideo | null {
  const s = (raw ?? '').trim()
  if (!s) return null
  let u: URL
  try {
    u = new URL(s)
  } catch {
    return null
  }
  if (u.protocol !== 'https:' && u.protocol !== 'http:') return null
  const yt = youtubeId(u)
  if (yt && YT_ID.test(yt) && !YT_NOT_VIDEOS.includes(yt)) {
    return { kind: 'youtube', embedUrl: youtubeEmbedUrl(yt, startSeconds(u)), url: u.href }
  }
  const vm = vimeoId(u)
  if (vm) return { kind: 'vimeo', embedUrl: `https://player.vimeo.com/video/${vm}`, url: u.href }
  return { kind: 'link', url: u.href }
}

/** The server's message about the form video link, ready to show on the field, or ''. */
export function formVideoError(err: unknown): string {
  const message = err instanceof ApiError ? err.details?.demo_url : undefined
  return message ? `This ${message}.` : ''
}

/** The link the server stores for a YouTube video. */
export function youtubeWatchUrl(id: string, start = 0): string {
  return `https://www.youtube.com/watch?v=${id}${start > 0 ? `&t=${start}s` : ''}`
}

/** Seconds as m:ss, or h:mm:ss from an hour up. */
export function formatClock(seconds: number): string {
  const h = Math.floor(seconds / 3600)
  const m = Math.floor((seconds % 3600) / 60)
  const ss = String(seconds % 60).padStart(2, '0')
  return h > 0 ? `${h}:${String(m).padStart(2, '0')}:${ss}` : `${m}:${ss}`
}

/** Seconds from 1:15, 1:02:03 or 75. Empty is 0; anything else is null. */
export function parseClock(text: string): number | null {
  const s = text.trim()
  if (!s) return 0
  const m = s.match(/^(?:(?:(\d{1,2}):)?(\d{1,3}):([0-5]\d)|(\d{1,5}))$/)
  if (!m) return null
  return m[4] !== undefined ? Number(m[4]) : Number(m[1] ?? 0) * 3600 + Number(m[2]) * 60 + Number(m[3])
}
