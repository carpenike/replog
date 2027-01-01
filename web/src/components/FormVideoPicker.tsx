import { useState } from 'react'
import { useMutation } from '@tanstack/react-query'
import { ArrowLeft, Loader2, Play, Search } from 'lucide-react'
import { api, ApiError } from '@/api/client'
import type { FormVideo } from '@/api/schemas'
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from '@/components/ui/sheet'
import { Alert } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Field } from '@/components/Field'
import { EnumSelect } from '@/components/EnumSelect'
import { FORM_VIDEO_SORTS, formVideoFacts, sortFormVideos, type FormVideoSort } from '@/lib/formVideoSort'
import { formatClock, parseClock, youtubeEmbedUrl, youtubeWatchUrl } from '@/lib/video'

const QUERY_MAX = 100

interface FormVideoPickerProps {
  exerciseId: number
  exerciseName: string
  open: boolean
  onOpenChange: (open: boolean) => void
  /** Receives the link. Nothing is saved until the form is. */
  onPick: (url: string) => void
}

/** Why a search gave no answer, and what the coach can still do. */
function searchErrorText(err: unknown): string {
  if (!(err instanceof ApiError)) return 'The search did not work. Try again, or paste a link.'
  const at = err.details?.retry_at ? new Date(err.details.retry_at) : null
  switch (err.details?.reason) {
    case 'not_configured':
      return 'Video search is not set up on this server. You can still paste a link.'
    case 'quota':
      return `Out of searches for today. They come back at ${at?.toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' }) ?? 'midnight Pacific time'}. You can still paste a link.`
    case 'rate_limit':
      return 'Too many searches at once. Wait a minute, then try again.'
    case 'refused':
      return 'YouTube refused the search. The server\'s YouTube key needs checking. You can still paste a link.'
    case 'unreachable':
      return 'YouTube did not answer. Try again in a moment, or paste a link.'
  }
  return err.details?.q ? `The search ${err.details.q}.` : err.message
}

/** Search YouTube for a form video, watch it, and put its link in the form. */
export function FormVideoPicker({ open, onOpenChange, ...rest }: FormVideoPickerProps) {
  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent side="bottom" className="max-h-[90dvh] overflow-y-auto pb-[calc(1rem+env(safe-area-inset-bottom))] md:mx-auto md:max-w-2xl md:rounded-t-xl">
        <SheetHeader>
          <SheetTitle>Find form video</SheetTitle>
          <SheetDescription>Watch it before you choose it. Every athlete who does {rest.exerciseName} sees it.</SheetDescription>
        </SheetHeader>
        {open && <PickerBody {...rest} onDone={() => onOpenChange(false)} />}
      </SheetContent>
    </Sheet>
  )
}

function PickerBody({ exerciseId, exerciseName, onPick, onDone }: Omit<FormVideoPickerProps, 'open' | 'onOpenChange'> & { onDone: () => void }) {
  const [query, setQuery] = useState(`${exerciseName} proper form`.slice(0, QUERY_MAX))
  const [chosen, setChosen] = useState<FormVideo | null>(null)
  // Lives as long as the sheet is open, through a played result or a new search.
  const [sort, setSort] = useState<FormVideoSort>('match')
  // Runs on the button only, never while typing: searches are limited.
  const search = useMutation({
    mutationFn: (q: string) => api.searchFormVideos(exerciseId, q),
    meta: { skipGlobalError: true },
  })

  if (chosen) {
    return <ChosenVideo video={chosen} onBack={() => setChosen(null)} onUse={url => { onPick(url); onDone() }} />
  }
  const videos = search.data?.videos
  return (
    <div className="space-y-4 px-4">
      <form role="search" className="flex items-end gap-2" onSubmit={e => { e.preventDefault(); search.mutate(query.trim()) }}>
        <Field label="Search YouTube" className="flex-1">
          {control => <Input {...control} type="search" value={query} maxLength={QUERY_MAX} onChange={e => setQuery(e.target.value)} enterKeyHint="search" />}
        </Field>
        <Button type="submit" size="touch" disabled={search.isPending}>
          {search.isPending ? <Loader2 className="animate-spin" aria-hidden="true" /> : <Search aria-hidden="true" />} Search
        </Button>
      </form>
      <div aria-live="polite">
        {search.isPending && <p className="text-sm text-muted-foreground">Searching YouTube…</p>}
        {search.isError && <Alert variant="warning">{searchErrorText(search.error)}</Alert>}
        {search.isSuccess && !!videos?.length && (
          <p className="sr-only">{videos.length === 1 ? '1 video found' : `${videos.length} videos found`}</p>
        )}
        {search.isSuccess && videos?.length === 0 && (
          <p className="text-sm text-muted-foreground">No videos found. Try other words, or paste a link.</p>
        )}
      </div>
      {search.isSuccess && videos && videos.length > 1 && (
        <Field label="Sort these results">
          {({ id }) => <EnumSelect id={id} value={sort} onChange={value => setSort(value as FormVideoSort)} options={FORM_VIDEO_SORTS} />}
        </Field>
      )}
      {search.isSuccess && videos && videos.length > 0 && (
        <ul className="divide-y divide-border">
          {sortFormVideos(videos, sort).map(v => (
            <li key={v.video_id}>
              <button
                type="button"
                onClick={() => setChosen(v)}
                className="flex min-h-14 w-full items-center gap-3 rounded-lg py-2 text-left outline-none focus-visible:ring-3 focus-visible:ring-ring/50"
              >
                <Play className="size-5 shrink-0 text-primary" aria-hidden="true" />
                <span className="min-w-0 flex-1">
                  <span className="line-clamp-2 text-sm font-medium break-words">{v.title}</span>
                  <ResultFacts video={v} />
                </span>
                <span className="text-xs text-muted-foreground tabular-nums">{formatClock(v.duration_seconds)}</span>
              </button>
            </li>
          ))}
        </ul>
      )}
      <Attribution />
    </div>
  )
}

/** Channel, views and upload month on one line. A long channel gives way first. */
function ResultFacts({ video }: { video: FormVideo }) {
  const facts = formVideoFacts(video)
  return (
    <span className="flex text-xs text-muted-foreground">
      <span className="truncate">{video.channel}</span>
      {facts && <span className="shrink-0 whitespace-pre">{video.channel && ' · '}{facts}</span>}
    </span>
  )
}

/** The player, where to start, and the button that fills in the link. */
function ChosenVideo({ video, onBack, onUse }: { video: FormVideo; onBack: () => void; onUse: (url: string) => void }) {
  const [startText, setStartText] = useState('')
  const [playFrom, setPlayFrom] = useState(0)
  const id = video.video_id
  const length = video.duration_seconds
  const start = parseClock(startText)
  const error = start === null ? 'Use minutes and seconds, like 1:15.' : start > 0 && start >= length ? `The video is ${formatClock(length)} long.` : ''
  return (
    <div className="space-y-4 px-4">
      {/* YouTube requires at least 200 by 200 px with nothing drawn over the player. */}
      <div className="aspect-video min-h-50 w-full overflow-hidden rounded-lg bg-muted">
        <iframe
          src={youtubeEmbedUrl(id, playFrom)}
          title={video.title}
          className="size-full"
          allow="encrypted-media; picture-in-picture; fullscreen"
          allowFullScreen
          referrerPolicy="strict-origin-when-cross-origin"
        />
      </div>
      <div>
        <p className="text-sm font-medium break-words">{video.title}</p>
        <p className="text-xs text-muted-foreground">{video.channel} · {formatClock(length)}</p>
      </div>
      <Field label="Start at" hint="Minutes and seconds. Leave empty to play from the beginning." error={error}>
        {control => (
          <Input
            {...control}
            value={startText}
            placeholder="0:00"
            className="max-w-32"
            onChange={e => setStartText(e.target.value)}
            onBlur={() => { if (!error) setPlayFrom(start ?? 0) }}
          />
        )}
      </Field>
      <div className="flex flex-wrap gap-2">
        <Button type="button" size="touch" disabled={!!error} onClick={() => onUse(youtubeWatchUrl(id, start ?? 0))}>Use this video</Button>
        <Button type="button" size="touch" variant="outline" onClick={onBack}><ArrowLeft aria-hidden="true" /> Back to results</Button>
      </div>
      <p className="text-xs text-muted-foreground">This fills in the link. Save the exercise to keep it.</p>
      <Attribution />
    </div>
  )
}

/** YouTube's API policies require the source and these two links. */
function Attribution() {
  const link = 'underline underline-offset-4 hover:text-foreground'
  return (
    <p className="text-xs text-muted-foreground">
      Results come from YouTube. By searching you agree to the{' '}
      <a className={link} href="https://www.youtube.com/t/terms" target="_blank" rel="noopener noreferrer">YouTube Terms of Service</a>. See the{' '}
      <a className={link} href="https://policies.google.com/privacy" target="_blank" rel="noopener noreferrer">Google Privacy Policy</a>.
    </p>
  )
}
