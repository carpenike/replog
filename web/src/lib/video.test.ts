import { describe, expect, it } from 'vitest'
import { formatClock, parseClock, parseDemoVideo } from './video'

describe('parseDemoVideo', () => {
  it('embeds YouTube watch, short and youtu.be links with the no-cookie player', () => {
    const embed = 'https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ?rel=0&playsinline=1'
    for (const url of [
      'https://www.youtube.com/watch?v=dQw4w9WgXcQ',
      'https://youtu.be/dQw4w9WgXcQ',
      'https://m.youtube.com/shorts/dQw4w9WgXcQ',
      'https://www.youtube.com/embed/dQw4w9WgXcQ',
    ]) {
      expect(parseDemoVideo(url)).toMatchObject({ kind: 'youtube', embedUrl: embed })
    }
  })

  it('carries the start time into the player', () => {
    for (const [query, start] of [['t=75', 75], ['t=75s', 75], ['t=1m15s', 75], ['t=1h2m3s', 3723], ['start=9', 9]] as const) {
      expect(parseDemoVideo(`https://www.youtube.com/watch?v=dQw4w9WgXcQ&${query}`)).toMatchObject({
        embedUrl: `https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ?start=${start}&rel=0&playsinline=1`,
      })
    }
  })

  it('plays from the beginning when the start time is zero, unreadable or too late', () => {
    for (const query of ['t=0', 't=', 't=soon', 't=36001', 't=-5']) {
      expect(parseDemoVideo(`https://youtu.be/dQw4w9WgXcQ?${query}`)).toMatchObject({
        embedUrl: 'https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ?rel=0&playsinline=1',
      })
    }
  })

  it('embeds Vimeo links', () => {
    expect(parseDemoVideo('https://vimeo.com/76979871')).toMatchObject({ kind: 'vimeo', embedUrl: 'https://player.vimeo.com/video/76979871' })
    expect(parseDemoVideo('https://player.vimeo.com/video/76979871?h=abc')).toMatchObject({ kind: 'vimeo' })
  })

  it('falls back to a link for other sites and malformed ids', () => {
    expect(parseDemoVideo('https://example.com/squat.mp4')).toEqual({ kind: 'link', url: 'https://example.com/squat.mp4' })
    expect(parseDemoVideo('https://www.youtube.com/watch?v=bad')).toMatchObject({ kind: 'link' })
    expect(parseDemoVideo('https://www.youtube.com/embed/videoseries?list=PL1')).toMatchObject({ kind: 'link' })
  })

  it('drops empty, invalid and non-http URLs', () => {
    expect(parseDemoVideo('')).toBeNull()
    expect(parseDemoVideo(null)).toBeNull()
    expect(parseDemoVideo('not a url')).toBeNull()
    expect(parseDemoVideo('javascript:alert(1)')).toBeNull()
  })
})

describe('clock times', () => {
  it('reads m:ss, h:mm:ss and seconds', () => {
    for (const [text, seconds] of [['', 0], ['75', 75], ['1:15', 75], [' 0:05 ', 5], ['1:02:03', 3723], ['90:00', 5400]] as const) {
      expect(parseClock(text)).toBe(seconds)
    }
    for (const text of ['soon', '1:75', '1:5', '-3', '1:2:3:4']) expect(parseClock(text)).toBeNull()
  })

  it('writes m:ss and h:mm:ss', () => {
    expect([5, 75, 3723].map(formatClock)).toEqual(['0:05', '1:15', '1:02:03'])
  })
})
