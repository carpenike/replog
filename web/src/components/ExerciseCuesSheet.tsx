import { useState } from 'react'
import { CirclePlay, ExternalLink, Info } from 'lucide-react'
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle, SheetTrigger } from '@/components/ui/sheet'
import { Button } from '@/components/ui/button'
import { parseDemoVideo } from '@/lib/video'
import type { Exercise } from '@/api/types'

interface ExerciseCuesSheetProps {
  name: string
  exercise?: Exercise
}

/**
 * The button on a session exercise header: a play icon when the lift has a
 * form video, otherwise the ⓘ. It opens the coach's form cues and the video,
 * embedded when it is a YouTube or Vimeo link and linked otherwise.
 */
export function ExerciseCuesSheet({ name, exercise }: ExerciseCuesSheetProps) {
  const [open, setOpen] = useState(false)
  const cues = exercise?.form_notes?.trim()
  const video = parseDemoVideo(exercise?.demo_url)

  return (
    <Sheet open={open} onOpenChange={setOpen}>
      <SheetTrigger
        render={
          <Button
            variant="ghost"
            size="icon-touch"
            className={video ? 'text-primary' : 'text-muted-foreground'}
            aria-label={video ? `Form video and cues for ${name}` : `Form cues for ${name}`}
          />
        }
      >
        {video ? <CirclePlay aria-hidden="true" /> : <Info aria-hidden="true" />}
      </SheetTrigger>
      <SheetContent side="bottom" className="max-h-[85dvh] overflow-y-auto pb-[calc(1rem+env(safe-area-inset-bottom))] md:mx-auto md:max-w-2xl md:rounded-t-xl">
        <SheetHeader>
          <SheetTitle>{name}</SheetTitle>
          <SheetDescription>{video ? 'Form video and cues' : 'Form cues'}</SheetDescription>
        </SheetHeader>
        <div className="space-y-4 px-4">
          {/* Only mount the player while the sheet is open so nothing loads in the background.
              YouTube requires at least 200 by 200 px with nothing drawn over it. */}
          {open && video && video.kind !== 'link' && (
            <div className="aspect-video min-h-50 w-full overflow-hidden rounded-lg bg-muted">
              <iframe
                src={video.embedUrl}
                title={`${name} form video`}
                className="size-full"
                allow="encrypted-media; picture-in-picture; fullscreen"
                allowFullScreen
                referrerPolicy="strict-origin-when-cross-origin"
                loading="lazy"
              />
            </div>
          )}
          {cues ? (
            <div>
              <h3 className="mb-1 text-sm font-medium">Cues</h3>
              <p className="whitespace-pre-line text-sm text-muted-foreground">{cues}</p>
            </div>
          ) : (
            !video && <p className="text-sm text-muted-foreground">No cues or form video for this lift yet. Your coach can add them on the exercise.</p>
          )}
          {video && (
            <a
              href={video.url}
              target="_blank"
              rel="noopener noreferrer"
              className="inline-flex h-11 items-center gap-1.5 text-sm text-primary underline-offset-4 hover:underline"
            >
              <ExternalLink className="size-4" aria-hidden="true" />
              {video.kind === 'link' ? 'Open form video' : 'Open video in a new tab'}
            </a>
          )}
        </div>
      </SheetContent>
    </Sheet>
  )
}
